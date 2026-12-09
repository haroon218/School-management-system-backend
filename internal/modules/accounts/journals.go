package accounts

import (
	"context"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/approval"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Journals (D052): manual vouchers go draft → pending → posted (or rejected → edited → pending again); posting
// gives the branch's next voucher number and makes the entry immutable; a posted voucher is undone by a reversal.

func errStatus(action, status string) error {
	return apperr.Conflict("invalid_status", "A "+status+" journal can't be "+action+".")
}

// JournalSummary is a row of the journal list.
type JournalSummary struct {
	ID            uuid.UUID `json:"id"`
	Number        *string   `json:"number"`
	Date          Date      `json:"date"`
	BranchID      uuid.UUID `json:"branch_id"`
	BranchName    string    `json:"branch_name"`
	SourceType    string    `json:"source_type"`
	Memo          *string   `json:"memo"`
	Status        string    `json:"status"`
	TotalMinor    int64     `json:"total_minor"`
	CreatedAt     time.Time `json:"created_at"`
	CreatedByName string    `json:"created_by_name"`
}

// JournalLine is a line of a journal with its account.
type JournalLine struct {
	LineNo      int16     `json:"line_no"`
	AccountID   uuid.UUID `json:"account_id"`
	AccountCode string    `json:"account_code"`
	AccountName string    `json:"account_name"`
	AccountType string    `json:"account_type"`
	DebitMinor  int64     `json:"debit_minor"`
	CreditMinor int64     `json:"credit_minor"`
	Memo        *string   `json:"memo"`
}

// Ref points at another journal.
type Ref struct {
	ID     uuid.UUID `json:"id"`
	Number *string   `json:"number"`
}

// Journal is a journal entry in full.
type Journal struct {
	JournalSummary
	FiscalYearID  uuid.UUID     `json:"fiscal_year_id"`
	SourceID      *uuid.UUID    `json:"source_id"`
	Lines         []JournalLine `json:"lines"`
	SubmittedAt   *time.Time    `json:"submitted_at"`
	DecidedByName string        `json:"decided_by_name"`
	DecidedAt     *time.Time    `json:"decided_at"`
	RejectReason  *string       `json:"reject_reason"`
	PostedAt      *time.Time    `json:"posted_at"`
	ReversalOf    *Ref          `json:"reversal_of"`
	ReversedBy    *Ref          `json:"reversed_by"`
}

type voucherRequest struct {
	BranchID string   `json:"branch_id" validate:"required,uuid"`
	Date     string   `json:"date" validate:"required,datetime=2006-01-02"`
	Memo     *string  `json:"memo" validate:"omitempty,max=500"`
	Lines    []LineIn `json:"lines" validate:"required,min=2,max=100"`
	// Submit sends the new voucher for approval straight away.
	Submit bool `json:"submit"`
}

type rejectRequest struct {
	Reason string `json:"reason" validate:"required,max=500"`
}

type reverseRequest struct {
	Date string  `json:"date" validate:"omitempty,datetime=2006-01-02"`
	Memo *string `json:"memo" validate:"omitempty,max=500"`
}

// JournalFilter narrows the journal list.
type JournalFilter struct {
	BranchID   *uuid.UUID
	AccountID  *uuid.UUID
	Status     string
	SourceType string
	From, To   *time.Time
	Q          string
}

// entryIn is a journal before it's stored.
type entryIn struct {
	BranchID   uuid.UUID
	Date       time.Time
	SourceType string
	SourceID   *uuid.UUID
	Memo       *string
	Lines      []LineIn
	ReversalOf *uuid.UUID
}

// check validates an entry against the books: balanced lines on active posting accounts, in an open fiscal year
// after its locked months (closing entries may land on a locked day). It returns the year and the total.
func (s *Service) check(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, in entryIn, closing bool) (sqlc.FiscalYear, int64, error) {
	total, bad, msg := CheckLines(in.Lines)
	if msg != "" {
		field := "lines"
		if bad >= 0 {
			field = "lines[" + strconv.Itoa(bad) + "]"
		}
		return sqlc.FiscalYear{}, 0, fieldErr(field, "invalid", msg)
	}
	accts, err := q.AcAccounts(ctx, tenantID)
	if err != nil {
		return sqlc.FiscalYear{}, 0, err
	}
	byID := make(map[uuid.UUID]sqlc.AcAccountsRow, len(accts))
	for _, a := range accts {
		byID[a.ID] = a
	}
	for i, l := range in.Lines {
		a, ok := byID[l.AccountID]
		field := "lines[" + strconv.Itoa(i) + "].account_id"
		switch {
		case !ok:
			return sqlc.FiscalYear{}, 0, fieldErr(field, "not_found", "Choose an account from the chart.")
		case a.IsGroup:
			return sqlc.FiscalYear{}, 0, fieldErr(field, "group", a.Code+" "+a.Name+" is a group; post to an account under it.")
		case !a.IsActive:
			return sqlc.FiscalYear{}, 0, fieldErr(field, "inactive", a.Code+" "+a.Name+" is inactive.")
		}
	}
	fy, err := q.AcFiscalYearOn(ctx, sqlc.AcFiscalYearOnParams{TenantID: tenantID, OnDate: pgDate(in.Date)})
	if database.IsNoRows(err) {
		return fy, 0, apperr.Rule("no_fiscal_year", "No fiscal year covers "+in.Date.Format("2 Jan 2006")+"; add one first.")
	} else if err != nil {
		return fy, 0, err
	}
	if fy.Status == "closed" {
		return fy, 0, apperr.Rule("year_closed", fy.Name+" is closed.")
	}
	if !closing && fy.LockedThrough.Valid && !in.Date.After(fy.LockedThrough.Time) {
		return fy, 0, apperr.Rule("period_locked", "The books are locked through "+fy.LockedThrough.Time.Format("2 Jan 2006")+".")
	}
	return fy, total, nil
}

func (s *Service) insert(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, by *uuid.UUID, fy sqlc.FiscalYear,
	total int64, in entryIn) (uuid.UUID, error) {
	id := uuid.Must(uuid.NewV7())
	if err := q.AcInsertEntry(ctx, sqlc.AcInsertEntryParams{ID: id, TenantID: tenantID, BranchID: in.BranchID,
		FiscalYearID: fy.ID, Date: pgDate(in.Date), SourceType: in.SourceType, SourceID: in.SourceID, Memo: trimPtr(in.Memo),
		TotalMinor: total, ReversalOf: in.ReversalOf, CreatedBy: by}); err != nil {
		if database.IsForeignKeyViolation(err) {
			return id, errBranch
		}
		return id, err
	}
	return id, s.insertLines(ctx, q, tenantID, id, in.Lines)
}

func (s *Service) insertLines(ctx context.Context, q *sqlc.Queries, tenantID, entryID uuid.UUID, lines []LineIn) error {
	for i, l := range lines {
		if err := q.AcInsertLine(ctx, sqlc.AcInsertLineParams{ID: uuid.Must(uuid.NewV7()), TenantID: tenantID,
			JournalEntryID: entryID, LineNo: int16(i + 1), AccountID: l.AccountID, //nolint:gosec // ≤ 100 lines
			DebitMinor: l.DebitMinor, CreditMinor: l.CreditMinor, Memo: trimPtr(l.Memo)}); err != nil {
			return err
		}
	}
	return nil
}

// post numbers and posts a stored entry; the deferred trigger re-checks the balance at commit.
func (s *Service) post(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, tenantID, id, branchID uuid.UUID, by *uuid.UUID) (string, error) {
	number, err := s.numbers.NextNumber(ctx, tx, tenantID, "voucher", &branchID)
	if err != nil {
		return "", err
	}
	return number, q.AcPost(ctx, sqlc.AcPostParams{Number: &number, DecidedBy: by, TenantID: tenantID, ID: id})
}

// Post records and posts an entry in the caller's transaction. Other modules use it for automatic postings
// (3.7) through a consumer interface; by is nil for system postings.
func (s *Service) Post(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, by *uuid.UUID, in entryIn) (uuid.UUID, string, error) {
	q := sqlc.New(tx)
	if err := s.ensureSetup(ctx, q, tenantID, by); err != nil {
		return uuid.Nil, "", err
	}
	fy, total, err := s.check(ctx, q, tenantID, in, in.SourceType == "closing")
	if err != nil {
		return uuid.Nil, "", err
	}
	id, err := s.insert(ctx, q, tenantID, by, fy, total, in)
	if err != nil {
		return id, "", err
	}
	number, err := s.post(ctx, tx, q, tenantID, id, in.BranchID, by)
	return id, number, err
}

func (s *Service) journal(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Journal, error) {
	e, err := q.AcEntry(ctx, sqlc.AcEntryParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(e.BranchID)) {
		return Journal{}, errJournal
	} else if err != nil {
		return Journal{}, err
	}
	out := Journal{JournalSummary: JournalSummary{ID: e.ID, Number: e.Number, Date: fromPG(e.Date), BranchID: e.BranchID,
		BranchName: e.BranchName, SourceType: e.SourceType, Memo: e.Memo, Status: e.Status, TotalMinor: e.TotalMinor,
		CreatedAt: e.CreatedAt, CreatedByName: e.CreatedByName}, FiscalYearID: e.FiscalYearID, SourceID: e.SourceID,
		SubmittedAt: e.SubmittedAt, DecidedByName: e.DecidedByName, DecidedAt: e.DecidedAt, RejectReason: e.RejectReason,
		PostedAt: e.PostedAt, Lines: []JournalLine{}}
	if e.ReversalOf != nil {
		out.ReversalOf = &Ref{ID: *e.ReversalOf, Number: e.ReversalOfNumber}
	}
	if e.ReversedBy != nil {
		out.ReversedBy = &Ref{ID: *e.ReversedBy, Number: e.ReversedByNumber}
	}
	lines, err := q.AcLines(ctx, sqlc.AcLinesParams{TenantID: p.TenantID, JournalEntryID: id})
	for _, l := range lines {
		out.Lines = append(out.Lines, JournalLine(l))
	}
	return out, err
}

func (s *Service) lockJournal(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.JournalEntry, error) {
	e, err := q.AcLockEntry(ctx, sqlc.AcLockEntryParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(e.BranchID)) {
		return e, errJournal
	}
	return e, err
}

// Journals lists journals newest first, keyset-paginated by (date, id).
func (s *Service) Journals(ctx context.Context, p *auth.Principal, f JournalFilter, page httpx.PageParams) ([]JournalSummary, httpx.ListMeta, error) {
	arg := sqlc.AcListEntriesParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, BranchID: f.BranchID,
		AccountID: f.AccountID, Lim: int32(page.Limit + 1)} //nolint:gosec // ≤ 101
	if f.Status != "" {
		arg.Status = &f.Status
	}
	if f.SourceType != "" {
		arg.SourceType = &f.SourceType
	}
	if f.Q != "" {
		arg.Q = &f.Q
	}
	if f.From != nil {
		arg.FromDate = pgDate(*f.From)
	}
	if f.To != nil {
		arg.ToDate = pgDate(*f.To)
	}
	if page.Cursor != nil {
		arg.CursorDate, arg.CursorID = pgDate(page.Cursor.T), &page.Cursor.ID
	}
	out := []JournalSummary{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.AcListEntries(ctx, arg)
		for _, r := range rows {
			out = append(out, JournalSummary{ID: r.ID, Number: r.Number, Date: fromPG(r.Date), BranchID: r.BranchID,
				BranchName: r.BranchName, SourceType: r.SourceType, Memo: r.Memo, Status: r.Status, TotalMinor: r.TotalMinor,
				CreatedAt: r.CreatedAt, CreatedByName: r.CreatedByName})
		}
		return err
	})
	if err != nil {
		return nil, httpx.ListMeta{}, err
	}
	meta := httpx.ListMeta{Limit: page.Limit}
	if len(out) > page.Limit {
		out = out[:page.Limit]
		last := out[len(out)-1]
		meta.HasMore, meta.NextCursor = true, httpx.Cursor{T: last.Date.Time, ID: last.ID}.Encode()
	}
	return out, meta, nil
}

// Journal returns one journal with its lines.
func (s *Service) Journal(ctx context.Context, p *auth.Principal, id uuid.UUID) (Journal, error) {
	var out Journal
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = s.journal(ctx, q, p, id)
		return err
	})
	return out, err
}

func voucherEntry(p *auth.Principal, in voucherRequest) (entryIn, error) {
	date, err := parseDate("date", in.Date)
	if err != nil {
		return entryIn{}, err
	}
	branchID := uuid.MustParse(in.BranchID)
	if !p.CanAccessBranch(branchID) {
		return entryIn{}, errBranch
	}
	return entryIn{BranchID: branchID, Date: date, SourceType: "manual", Memo: in.Memo, Lines: in.Lines}, nil
}

// CreateVoucher saves a manual voucher as a draft, or submits it for approval.
func (s *Service) CreateVoucher(ctx context.Context, p *auth.Principal, in voucherRequest, m audit.Meta) (Journal, error) {
	e, err := voucherEntry(p, in)
	if err != nil {
		return Journal{}, err
	}
	var out Journal
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		fy, total, err := s.check(ctx, q, p.TenantID, e, false)
		if err != nil {
			return err
		}
		id, err := s.insert(ctx, q, p.TenantID, &p.UserID, fy, total, e)
		if err != nil {
			return err
		}
		if in.Submit {
			if err := q.AcSubmit(ctx, sqlc.AcSubmitParams{TenantID: p.TenantID, ID: id}); err != nil {
				return err
			}
		}
		if out, err = s.journal(ctx, q, p, id); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, p, "accounts.journal.create", "journal_entry", id, &e.BranchID, nil,
			map[string]any{"date": in.Date, "total_minor": total, "status": out.Status, "lines": len(e.Lines)}, m); err != nil {
			return err
		}
		return s.syncApproval(ctx, tx, q, p, approval.TypeJournal, id)
	})
	return out, err
}

// UpdateVoucher replaces a draft or rejected voucher; it goes back to draft (or straight to pending with submit).
func (s *Service) UpdateVoucher(ctx context.Context, p *auth.Principal, id uuid.UUID, in voucherRequest, m audit.Meta) (Journal, error) {
	e, err := voucherEntry(p, in)
	if err != nil {
		return Journal{}, err
	}
	var out Journal
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		cur, err := s.lockJournal(ctx, q, p, id)
		if err != nil {
			return err
		}
		if cur.SourceType != "manual" || (cur.Status != "draft" && cur.Status != "rejected") {
			return errStatus("edited", cur.Status)
		}
		fy, total, err := s.check(ctx, q, p.TenantID, e, false)
		if err != nil {
			return err
		}
		if err := q.AcDeleteLines(ctx, sqlc.AcDeleteLinesParams{TenantID: p.TenantID, JournalEntryID: id}); err != nil {
			return err
		}
		if err := q.AcUpdateDraft(ctx, sqlc.AcUpdateDraftParams{BranchID: e.BranchID, FiscalYearID: fy.ID,
			Date: pgDate(e.Date), Memo: trimPtr(e.Memo), TotalMinor: total, TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		if err := s.insertLines(ctx, q, p.TenantID, id, e.Lines); err != nil {
			return err
		}
		if in.Submit {
			if err := q.AcSubmit(ctx, sqlc.AcSubmitParams{TenantID: p.TenantID, ID: id}); err != nil {
				return err
			}
		}
		if out, err = s.journal(ctx, q, p, id); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, p, "accounts.journal.update", "journal_entry", id, &e.BranchID,
			map[string]any{"status": cur.Status, "total_minor": cur.TotalMinor},
			map[string]any{"date": in.Date, "total_minor": total, "status": out.Status}, m); err != nil {
			return err
		}
		return s.syncApproval(ctx, tx, q, p, approval.TypeJournal, id)
	})
	return out, err
}

// DeleteVoucher removes a draft or rejected voucher.
func (s *Service) DeleteVoucher(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		cur, err := s.lockJournal(ctx, q, p, id)
		if err != nil {
			return err
		}
		if cur.SourceType != "manual" || (cur.Status != "draft" && cur.Status != "rejected") {
			return errStatus("deleted", cur.Status)
		}
		if err := q.AcDeleteEntry(ctx, sqlc.AcDeleteEntryParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "accounts.journal.delete", "journal_entry", id, &cur.BranchID,
			map[string]any{"status": cur.Status, "total_minor": cur.TotalMinor}, nil, m)
	})
}

func storedLines(ctx context.Context, q *sqlc.Queries, tenantID, id uuid.UUID) ([]LineIn, error) {
	rows, err := q.AcLines(ctx, sqlc.AcLinesParams{TenantID: tenantID, JournalEntryID: id})
	out := make([]LineIn, len(rows))
	for i, r := range rows {
		out[i] = LineIn{AccountID: r.AccountID, DebitMinor: r.DebitMinor, CreditMinor: r.CreditMinor, Memo: r.Memo}
	}
	return out, err
}

// Transition moves a voucher along: submit (draft/rejected → pending), approve (draft/pending → posted),
// reject (pending → rejected, with a reason).
func (s *Service) Transition(ctx context.Context, p *auth.Principal, id uuid.UUID, action, reason string, m audit.Meta) (Journal, error) {
	var out Journal
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) (err error) {
		out, err = s.journalTransition(ctx, tx, q, p, id, action, reason, m, true)
		return err
	})
	return out, err
}

// journalTransition runs a transition in the caller's transaction; gate=false when the approval workflow already decided.
func (s *Service) journalTransition(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, id uuid.UUID, action, reason string,
	m audit.Meta, gate bool) (out Journal, err error) {
	cur, err := s.lockJournal(ctx, q, p, id)
	if err != nil {
		return out, err
	}
	if gate && (action == "approve" || action == "reject") {
		wait, err := s.gateDecision(ctx, tx, q, p, approval.TypeJournal, id, cur.Status, action == "approve", reason)
		if err != nil {
			return out, err
		}
		if wait {
			return s.journal(ctx, q, p, id)
		}
	}
	key := struct{ TenantID, ID uuid.UUID }{p.TenantID, id}
	switch action {
	case "submit":
		if cur.Status != "draft" && cur.Status != "rejected" {
			return out, errStatus("submitted", cur.Status)
		}
		err = q.AcSubmit(ctx, sqlc.AcSubmitParams(key))
	case "approve":
		if cur.Status != "draft" && cur.Status != "pending" {
			return out, errStatus("approved", cur.Status)
		}
		lines, err := storedLines(ctx, q, p.TenantID, id)
		if err != nil {
			return out, err
		}
		// Re-check: the month may have been locked or an account deactivated since it was drafted.
		if _, _, err := s.check(ctx, q, p.TenantID, entryIn{BranchID: cur.BranchID, Date: cur.Date.Time,
			SourceType: cur.SourceType, Lines: lines}, false); err != nil {
			return out, err
		}
		_, err = s.post(ctx, tx, q, p.TenantID, id, cur.BranchID, &p.UserID)
		if err != nil {
			return out, err
		}
	case "reject":
		if cur.Status != "pending" {
			return out, errStatus("rejected", cur.Status)
		}
		err = q.AcReject(ctx, sqlc.AcRejectParams{DecidedBy: &p.UserID, RejectReason: &reason, TenantID: p.TenantID, ID: id})
	}
	if err != nil {
		return out, err
	}
	if out, err = s.journal(ctx, q, p, id); err != nil {
		return out, err
	}
	after := map[string]any{"status": out.Status, "number": out.Number}
	if reason != "" {
		after["reason"] = reason
	}
	err = s.audit(ctx, tx, p, "accounts.journal."+action, "journal_entry", id, &cur.BranchID,
		map[string]any{"status": cur.Status}, after, m)
	if err != nil {
		return out, err
	}
	if action == "submit" {
		err = s.syncApproval(ctx, tx, q, p, approval.TypeJournal, id)
	}
	return out, err
}

// Reverse posts the mirror image of a posted manual voucher (on its date, or the given one) and marks it reversed.
func (s *Service) Reverse(ctx context.Context, p *auth.Principal, id uuid.UUID, in reverseRequest, m audit.Meta) (Journal, error) {
	var out Journal
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		cur, err := s.lockJournal(ctx, q, p, id)
		if err != nil {
			return err
		}
		if cur.Status != "posted" {
			return errStatus("reversed", cur.Status)
		}
		if cur.SourceType != "manual" {
			return apperr.Conflict("not_manual", "Automatic postings are reversed from the fee, payroll or expense record.")
		}
		date := cur.Date.Time
		if in.Date != "" {
			if date, err = parseDate("date", in.Date); err != nil {
				return err
			}
		}
		lines, err := storedLines(ctx, q, p.TenantID, id)
		if err != nil {
			return err
		}
		memo := in.Memo
		if trimPtr(memo) == nil {
			m := "Reversal of " + *cur.Number
			memo = &m
		}
		rid, _, err := s.Post(ctx, tx, p.TenantID, &p.UserID, entryIn{BranchID: cur.BranchID, Date: date,
			SourceType: "reversal", SourceID: &id, Memo: memo, Lines: Reverse(lines), ReversalOf: &id})
		if err != nil {
			return err
		}
		if err := q.AcMarkReversed(ctx, sqlc.AcMarkReversedParams{ReversedBy: &rid, TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		if out, err = s.journal(ctx, q, p, rid); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "accounts.journal.reverse", "journal_entry", id, &cur.BranchID,
			map[string]any{"status": "posted"}, map[string]any{"status": "reversed", "reversal": out.Number}, m)
	})
	return out, err
}
