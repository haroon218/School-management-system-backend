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

// Expense bills (D054): draft → pending → approved (posts Dr expense lines / Cr accounts payable) or rejected →
// edited → pending again. Approved bills are paid from a bank or cash account in one or more payments (Dr AP /
// Cr money). An approved bill with no live payments can be voided, which reverses its posting.

var (
	errBill    = apperr.NotFound("Bill")
	errPayment = apperr.NotFound("Payment")
)

func errBillStatus(action, status string) error {
	return apperr.Conflict("invalid_status", "A "+status+" bill can't be "+action+".")
}

// BillSummary is a row of the bill list.
type BillSummary struct {
	ID         uuid.UUID  `json:"id"`
	Number     string     `json:"number"`
	BillDate   Date       `json:"bill_date"`
	DueDate    Date       `json:"due_date"`
	BranchID   uuid.UUID  `json:"branch_id"`
	BranchName string     `json:"branch_name"`
	VendorID   *uuid.UUID `json:"vendor_id"`
	VendorName *string    `json:"vendor_name"`
	Reference  *string    `json:"reference"`
	Memo       *string    `json:"memo"`
	TotalMinor int64      `json:"total_minor"`
	PaidMinor  int64      `json:"paid_minor"`
	DueMinor   int64      `json:"due_minor"`
	Status     string     `json:"status"`
	CreatedAt  time.Time  `json:"created_at"`
}

// BillLine is a line of a bill.
type BillLine struct {
	LineNo      int16     `json:"line_no"`
	AccountID   uuid.UUID `json:"account_id"`
	AccountCode string    `json:"account_code"`
	AccountName string    `json:"account_name"`
	Description *string   `json:"description"`
	AmountMinor int64     `json:"amount_minor"`
}

// BillPayment is money paid against a bill.
type BillPayment struct {
	ID               uuid.UUID `json:"id"`
	PaidOn           Date      `json:"paid_on"`
	AmountMinor      int64     `json:"amount_minor"`
	Reference        *string   `json:"reference"`
	Status           string    `json:"status"`
	MoneyAccountID   uuid.UUID `json:"money_account_id"`
	MoneyAccountName string    `json:"money_account_name"`
	JournalNumber    *string   `json:"journal_number"`
	CreatedAt        time.Time `json:"created_at"`
}

// Bill is a bill in full.
type Bill struct {
	BillSummary
	Lines          []BillLine    `json:"lines"`
	Payments       []BillPayment `json:"payments"`
	RejectReason   *string       `json:"reject_reason"`
	CreatedByName  string        `json:"created_by_name"`
	SubmittedAt    *time.Time    `json:"submitted_at"`
	DecidedByName  string        `json:"decided_by_name"`
	DecidedAt      *time.Time    `json:"decided_at"`
	VoidedAt       *time.Time    `json:"voided_at"`
	JournalEntryID *uuid.UUID    `json:"journal_entry_id"`
	JournalNumber  *string       `json:"journal_number"`
}

type billLineRequest struct {
	AccountID   string  `json:"account_id" validate:"required,uuid"`
	Description *string `json:"description" validate:"omitempty,max=300"`
	AmountMinor int64   `json:"amount_minor" validate:"min=1"`
}

type billRequest struct {
	BranchID  string            `json:"branch_id" validate:"required,uuid"`
	VendorID  *string           `json:"vendor_id" validate:"omitempty,uuid"`
	BillDate  string            `json:"bill_date" validate:"required,datetime=2006-01-02"`
	DueDate   *string           `json:"due_date" validate:"omitempty,datetime=2006-01-02"`
	Reference *string           `json:"reference" validate:"omitempty,max=60"`
	Memo      *string           `json:"memo" validate:"omitempty,max=500"`
	Lines     []billLineRequest `json:"lines" validate:"required,min=1,max=50,dive"`
	// Submit sends the bill for approval straight away.
	Submit bool `json:"submit"`
}

type paymentRequest struct {
	MoneyAccountID string  `json:"money_account_id" validate:"required,uuid"`
	PaidOn         string  `json:"paid_on" validate:"required,datetime=2006-01-02"`
	AmountMinor    int64   `json:"amount_minor" validate:"min=1"`
	Reference      *string `json:"reference" validate:"omitempty,max=60"`
}

// BillFilter narrows the bill list.
type BillFilter struct {
	BranchID *uuid.UUID
	VendorID *uuid.UUID
	Status   string
	Unpaid   bool
	From, To *time.Time
	Q        string
}

// billIn is a validated bill request.
type billIn struct {
	BranchID uuid.UUID
	VendorID *uuid.UUID
	Date     time.Time
	Due      *time.Time
	Total    int64
	Lines    []billLineRequest
}

func parseBill(p *auth.Principal, in billRequest) (billIn, error) {
	var out billIn
	var err error
	if out.Date, err = parseDate("bill_date", in.BillDate); err != nil {
		return out, err
	}
	if in.DueDate != nil && *in.DueDate != "" {
		d, err := parseDate("due_date", *in.DueDate)
		if err != nil {
			return out, err
		}
		if d.Before(out.Date) {
			return out, fieldErr("due_date", "before_bill", "The due date can't be before the bill date.")
		}
		out.Due = &d
	}
	out.BranchID = uuid.MustParse(in.BranchID)
	if !p.CanAccessBranch(out.BranchID) {
		return out, errBranch
	}
	if in.VendorID != nil && *in.VendorID != "" {
		v := uuid.MustParse(*in.VendorID)
		out.VendorID = &v
	}
	for _, l := range in.Lines {
		out.Total += l.AmountMinor
	}
	out.Lines = in.Lines
	return out, nil
}

// checkBill makes sure the vendor is active and each line books to an active expense or asset posting account
// that isn't a bank or cash account.
func checkBill(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, in billIn) error {
	if in.VendorID != nil {
		v, err := q.AxVendor(ctx, sqlc.AxVendorParams{TenantID: tenantID, ID: *in.VendorID})
		if database.IsNoRows(err) {
			return fieldErr("vendor_id", "not_found", "Choose a vendor.")
		} else if err != nil {
			return err
		}
		if !v.IsActive {
			return fieldErr("vendor_id", "inactive", v.Name+" is inactive.")
		}
	}
	for i, l := range in.Lines {
		field := "lines[" + strconv.Itoa(i) + "].account_id"
		a, err := q.AcAccount(ctx, sqlc.AcAccountParams{TenantID: tenantID, ID: uuid.MustParse(l.AccountID)})
		if database.IsNoRows(err) {
			return fieldErr(field, "not_found", "Choose an account.")
		} else if err != nil {
			return err
		}
		switch {
		case a.Type != TypeExpense && a.Type != TypeAsset:
			return fieldErr(field, "not_expense", "Bills book to expense or asset accounts.")
		case a.IsGroup:
			return fieldErr(field, "group", a.Name+" is a group; choose an account under it.")
		case a.MoneyKind != nil:
			return fieldErr(field, "money", "Pay from a bank or cash account with a payment, not a bill line.")
		case !a.IsActive:
			return fieldErr(field, "inactive", a.Name+" is inactive.")
		}
	}
	return nil
}

func (s *Service) writeBillLines(ctx context.Context, q *sqlc.Queries, tenantID, billID uuid.UUID, lines []billLineRequest) error {
	for i, l := range lines {
		if err := q.AxInsertBillLine(ctx, sqlc.AxInsertBillLineParams{ID: uuid.Must(uuid.NewV7()), TenantID: tenantID,
			BillID: billID, LineNo: int16(i + 1), AccountID: uuid.MustParse(l.AccountID), //nolint:gosec // ≤ 50
			Description: trimPtr(l.Description), AmountMinor: l.AmountMinor}); err != nil {
			return err
		}
	}
	return nil
}

func billSummary(r sqlc.AxBillsRow) BillSummary {
	return BillSummary{ID: r.ID, Number: r.Number, BillDate: fromPG(r.BillDate), DueDate: fromPG(r.DueDate),
		BranchID: r.BranchID, BranchName: r.BranchName, VendorID: r.VendorID, VendorName: r.VendorName,
		Reference: r.Reference, Memo: r.Memo, TotalMinor: r.TotalMinor, PaidMinor: r.PaidMinor,
		DueMinor: billDue(r.Status, r.TotalMinor, r.PaidMinor), Status: r.Status, CreatedAt: r.CreatedAt}
}

func billDue(status string, total, paid int64) int64 {
	if status != "approved" {
		return 0
	}
	return total - paid
}

func (s *Service) bill(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Bill, error) {
	b, err := q.AxBill(ctx, sqlc.AxBillParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(b.BranchID)) {
		return Bill{}, errBill
	} else if err != nil {
		return Bill{}, err
	}
	out := Bill{BillSummary: BillSummary{ID: b.ID, Number: b.Number, BillDate: fromPG(b.BillDate),
		DueDate: fromPG(b.DueDate), BranchID: b.BranchID, BranchName: b.BranchName, VendorID: b.VendorID,
		VendorName: b.VendorName, Reference: b.Reference, Memo: b.Memo, TotalMinor: b.TotalMinor, PaidMinor: b.PaidMinor,
		DueMinor: billDue(b.Status, b.TotalMinor, b.PaidMinor), Status: b.Status, CreatedAt: b.CreatedAt},
		RejectReason: b.RejectReason, CreatedByName: b.CreatedByName, SubmittedAt: b.SubmittedAt,
		DecidedByName: b.DecidedByName, DecidedAt: b.DecidedAt, VoidedAt: b.VoidedAt, JournalEntryID: b.JournalEntryID,
		JournalNumber: b.JournalNumber, Lines: []BillLine{}, Payments: []BillPayment{}}
	lines, err := q.AxBillLines(ctx, sqlc.AxBillLinesParams{TenantID: p.TenantID, BillID: id})
	if err != nil {
		return out, err
	}
	for _, l := range lines {
		out.Lines = append(out.Lines, BillLine(l))
	}
	pays, err := q.AxPayments(ctx, sqlc.AxPaymentsParams{TenantID: p.TenantID, BillID: id})
	for _, r := range pays {
		out.Payments = append(out.Payments, BillPayment{ID: r.ID, PaidOn: fromPG(r.PaidOn), AmountMinor: r.AmountMinor,
			Reference: r.Reference, Status: r.Status, MoneyAccountID: r.MoneyAccountID, MoneyAccountName: r.MoneyAccountName,
			JournalNumber: r.JournalNumber, CreatedAt: r.CreatedAt})
	}
	return out, err
}

func (s *Service) lockBill(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.ExpenseBill, error) {
	b, err := q.AxLockBill(ctx, sqlc.AxLockBillParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(b.BranchID)) {
		return b, errBill
	}
	return b, err
}

// Bills lists bills newest first, keyset-paginated by (bill date, id).
func (s *Service) Bills(ctx context.Context, p *auth.Principal, f BillFilter, page httpx.PageParams) ([]BillSummary, httpx.ListMeta, error) {
	arg := sqlc.AxBillsParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, BranchID: f.BranchID, VendorID: f.VendorID,
		Unpaid: f.Unpaid, Lim: int32(page.Limit + 1)} //nolint:gosec // ≤ 101
	if f.Status != "" {
		arg.Status = &f.Status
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
	out := []BillSummary{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.AxBills(ctx, arg)
		for _, r := range rows {
			out = append(out, billSummary(r))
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
		meta.HasMore, meta.NextCursor = true, httpx.Cursor{T: last.BillDate.Time, ID: last.ID}.Encode()
	}
	return out, meta, nil
}

// Bill returns one bill with its lines and payments.
func (s *Service) Bill(ctx context.Context, p *auth.Principal, id uuid.UUID) (Bill, error) {
	var out Bill
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = s.bill(ctx, q, p, id)
		return err
	})
	return out, err
}

func (s *Service) submittedAt(submit bool) (string, *time.Time) {
	if !submit {
		return "draft", nil
	}
	now := s.clock.Now()
	return "pending", &now
}

// CreateBill records a bill as a draft (or pending with submit), numbered BIL- per branch.
func (s *Service) CreateBill(ctx context.Context, p *auth.Principal, in billRequest, m audit.Meta) (Bill, error) {
	b, err := parseBill(p, in)
	if err != nil {
		return Bill{}, err
	}
	var out Bill
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		if err := checkBill(ctx, q, p.TenantID, b); err != nil {
			return err
		}
		number, err := s.numbers.NextNumber(ctx, tx, p.TenantID, "bill", &b.BranchID)
		if err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		status, at := s.submittedAt(in.Submit)
		arg := sqlc.AxInsertBillParams{ID: id, TenantID: p.TenantID, BranchID: b.BranchID, VendorID: b.VendorID,
			Number: number, BillDate: pgDate(b.Date), Reference: trimPtr(in.Reference), Memo: trimPtr(in.Memo),
			TotalMinor: b.Total, Status: status, SubmittedAt: at, CreatedBy: &p.UserID}
		if b.Due != nil {
			arg.DueDate = pgDate(*b.Due)
		}
		if err := q.AxInsertBill(ctx, arg); err != nil {
			return err
		}
		if err := s.writeBillLines(ctx, q, p.TenantID, id, b.Lines); err != nil {
			return err
		}
		if out, err = s.bill(ctx, q, p, id); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, p, "accounts.bill.create", "expense_bill", id, &b.BranchID, nil,
			map[string]any{"number": number, "total_minor": b.Total, "status": status}, m); err != nil {
			return err
		}
		return s.syncApproval(ctx, tx, q, p, approval.TypeBill, id)
	})
	return out, err
}

// UpdateBill replaces a draft, pending or rejected bill; it goes back to draft (or pending with submit).
func (s *Service) UpdateBill(ctx context.Context, p *auth.Principal, id uuid.UUID, in billRequest, m audit.Meta) (Bill, error) {
	b, err := parseBill(p, in)
	if err != nil {
		return Bill{}, err
	}
	var out Bill
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		cur, err := s.lockBill(ctx, q, p, id)
		if err != nil {
			return err
		}
		if cur.Status == "approved" || cur.Status == "void" {
			return errBillStatus("edited", cur.Status)
		}
		if cur.BranchID != b.BranchID {
			return fieldErr("branch_id", "fixed", "A bill's branch can't change; it's numbered for its branch.")
		}
		if err := checkBill(ctx, q, p.TenantID, b); err != nil {
			return err
		}
		status, at := s.submittedAt(in.Submit)
		arg := sqlc.AxUpdateBillParams{BranchID: b.BranchID, VendorID: b.VendorID, BillDate: pgDate(b.Date),
			Reference: trimPtr(in.Reference), Memo: trimPtr(in.Memo), TotalMinor: b.Total, Status: status,
			SubmittedAt: at, TenantID: p.TenantID, ID: id}
		if b.Due != nil {
			arg.DueDate = pgDate(*b.Due)
		}
		if err := q.AxUpdateBill(ctx, arg); err != nil {
			return err
		}
		if err := q.AxDeleteBillLines(ctx, sqlc.AxDeleteBillLinesParams{TenantID: p.TenantID, BillID: id}); err != nil {
			return err
		}
		if err := s.writeBillLines(ctx, q, p.TenantID, id, b.Lines); err != nil {
			return err
		}
		if out, err = s.bill(ctx, q, p, id); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, p, "accounts.bill.update", "expense_bill", id, &b.BranchID,
			map[string]any{"total_minor": cur.TotalMinor, "status": cur.Status},
			map[string]any{"total_minor": b.Total, "status": status}, m); err != nil {
			return err
		}
		return s.syncApproval(ctx, tx, q, p, approval.TypeBill, id)
	})
	return out, err
}

// DeleteBill removes a draft or rejected bill (its number is not reused).
func (s *Service) DeleteBill(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		cur, err := s.lockBill(ctx, q, p, id)
		if err != nil {
			return err
		}
		if cur.Status != "draft" && cur.Status != "rejected" {
			return errBillStatus("deleted", cur.Status)
		}
		if err := q.AxDeleteBill(ctx, sqlc.AxDeleteBillParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "accounts.bill.delete", "expense_bill", id, &cur.BranchID,
			map[string]any{"number": cur.Number, "total_minor": cur.TotalMinor}, nil, m)
	})
}

func billMemo(b sqlc.ExpenseBill, vendor *string) *string {
	memo := "Bill " + b.Number
	if vendor != nil {
		memo += " · " + *vendor
	}
	return &memo
}

// BillTransition submits, approves, rejects or voids a bill. Approving posts it on its bill date; voiding an
// approved bill with nothing paid reverses that posting on the next open day.
func (s *Service) BillTransition(ctx context.Context, p *auth.Principal, id uuid.UUID, action, reason string, m audit.Meta) (Bill, error) {
	var out Bill
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) (err error) {
		out, err = s.billTransition(ctx, tx, q, p, id, action, reason, m, true)
		return err
	})
	return out, err
}

// billTransition runs a transition in the caller's transaction; gate=false when the approval workflow already decided.
func (s *Service) billTransition(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, id uuid.UUID, action, reason string,
	m audit.Meta, gate bool) (out Bill, err error) {
	cur, err := s.lockBill(ctx, q, p, id)
	if err != nil {
		return out, err
	}
	if gate && (action == "approve" || action == "reject") {
		wait, err := s.gateDecision(ctx, tx, q, p, approval.TypeBill, id, cur.Status, action == "approve", reason)
		if err != nil {
			return out, err
		}
		if wait {
			return s.bill(ctx, q, p, id)
		}
	}
	key := struct{ TenantID, ID uuid.UUID }{p.TenantID, id}
	var vendor *string
	if cur.VendorID != nil {
		if v, err := q.AxVendor(ctx, sqlc.AxVendorParams{TenantID: p.TenantID, ID: *cur.VendorID}); err == nil {
			vendor = &v.Name
		}
	}
	switch action {
	case "submit":
		if cur.Status != "draft" && cur.Status != "rejected" {
			return out, errBillStatus("submitted", cur.Status)
		}
		err = q.AxSubmitBill(ctx, sqlc.AxSubmitBillParams(key))
	case "approve":
		if cur.Status != "draft" && cur.Status != "pending" {
			return out, errBillStatus("approved", cur.Status)
		}
		lines, err := q.AxBillLines(ctx, sqlc.AxBillLinesParams{TenantID: p.TenantID, BillID: id})
		if err != nil {
			return out, err
		}
		req := make([]billLineRequest, len(lines))
		for i, l := range lines {
			req[i] = billLineRequest{AccountID: l.AccountID.String(), Description: l.Description, AmountMinor: l.AmountMinor}
		}
		if err := checkBill(ctx, q, p.TenantID, billIn{VendorID: cur.VendorID, Lines: req}); err != nil {
			return out, err
		}
		ap, err := s.systemAccount(ctx, q, p.TenantID, KeyAccountsPayable)
		if err != nil {
			return out, err
		}
		memo := billMemo(cur, vendor)
		jl := make([]LineIn, 0, len(lines)+1)
		for _, l := range lines {
			jl = append(jl, LineIn{AccountID: l.AccountID, DebitMinor: l.AmountMinor, Memo: l.Description})
		}
		jl = append(jl, LineIn{AccountID: ap, CreditMinor: cur.TotalMinor, Memo: vendor})
		jid, _, err := s.Post(ctx, tx, p.TenantID, &p.UserID, entryIn{BranchID: cur.BranchID, Date: cur.BillDate.Time,
			SourceType: "expense", SourceID: &id, Memo: memo, Lines: jl})
		if err != nil {
			return out, err
		}
		err = q.AxApproveBill(ctx, sqlc.AxApproveBillParams{DecidedBy: &p.UserID, JournalEntryID: &jid,
			TenantID: p.TenantID, ID: id})
		if err != nil {
			return out, err
		}
	case "reject":
		if cur.Status != "pending" {
			return out, errBillStatus("rejected", cur.Status)
		}
		err = q.AxRejectBill(ctx, sqlc.AxRejectBillParams{DecidedBy: &p.UserID, Reason: &reason, TenantID: p.TenantID, ID: id})
	case "void":
		if cur.Status != "approved" {
			return out, errBillStatus("voided", cur.Status)
		}
		if cur.PaidMinor > 0 {
			return out, apperr.Conflict("bill_paid", "Void the bill's payments first.")
		}
		if err := s.ReverseAuto(ctx, tx, p.TenantID, &p.UserID, "expense", id, "expense", s.clock.Now(),
			"Void of "+*billMemo(cur, vendor)); err != nil {
			return out, err
		}
		err = q.AxVoidBill(ctx, sqlc.AxVoidBillParams(key))
	}
	if err != nil {
		return out, err
	}
	if out, err = s.bill(ctx, q, p, id); err != nil {
		return out, err
	}
	after := map[string]any{"status": out.Status}
	if reason != "" {
		after["reason"] = reason
	}
	err = s.audit(ctx, tx, p, "accounts.bill."+action, "expense_bill", id, &cur.BranchID,
		map[string]any{"status": cur.Status}, after, m)
	if err != nil {
		return out, err
	}
	if action == "submit" {
		err = s.syncApproval(ctx, tx, q, p, approval.TypeBill, id)
	}
	return out, err
}

// PayBill records a payment against an approved bill from a bank or cash account, posted on its date.
func (s *Service) PayBill(ctx context.Context, p *auth.Principal, id uuid.UUID, in paymentRequest, m audit.Meta) (Bill, error) {
	paidOn, err := parseDate("paid_on", in.PaidOn)
	if err != nil {
		return Bill{}, err
	}
	var out Bill
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		cur, err := s.lockBill(ctx, q, p, id)
		if err != nil {
			return err
		}
		if cur.Status != "approved" {
			return errBillStatus("paid", cur.Status)
		}
		if due := cur.TotalMinor - cur.PaidMinor; in.AmountMinor > due {
			return fieldErr("amount_minor", "over_due", "That's more than the "+strconv.FormatInt(due, 10)+" still due.")
		}
		money, err := moneyAccount(ctx, q, p.TenantID, uuid.MustParse(in.MoneyAccountID), "money_account_id")
		if err != nil {
			return err
		}
		ap, err := s.systemAccount(ctx, q, p.TenantID, KeyAccountsPayable)
		if err != nil {
			return err
		}
		pid := uuid.Must(uuid.NewV7())
		memo := "Payment for bill " + cur.Number
		jid, _, err := s.Post(ctx, tx, p.TenantID, &p.UserID, entryIn{BranchID: cur.BranchID, Date: paidOn,
			SourceType: "expense", SourceID: &pid, Memo: &memo, Lines: []LineIn{
				{AccountID: ap, DebitMinor: in.AmountMinor}, {AccountID: money.ID, CreditMinor: in.AmountMinor}}})
		if err != nil {
			return err
		}
		if err := q.AxInsertPayment(ctx, sqlc.AxInsertPaymentParams{ID: pid, TenantID: p.TenantID, BillID: id,
			MoneyAccountID: money.ID, PaidOn: pgDate(paidOn), AmountMinor: in.AmountMinor, Reference: trimPtr(in.Reference),
			JournalEntryID: &jid, CreatedBy: &p.UserID}); err != nil {
			return err
		}
		if err := q.AxAddBillPaid(ctx, sqlc.AxAddBillPaidParams{Delta: in.AmountMinor, TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		if out, err = s.bill(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "accounts.bill.pay", "expense_bill", id, &cur.BranchID,
			map[string]any{"paid_minor": cur.PaidMinor},
			map[string]any{"paid_minor": out.PaidMinor, "payment_id": pid, "money_account": money.Name}, m)
	})
	return out, err
}

// VoidBillPayment reverses a payment's posting on the next open day and puts the amount back on the bill.
func (s *Service) VoidBillPayment(ctx context.Context, p *auth.Principal, billID, paymentID uuid.UUID, m audit.Meta) (Bill, error) {
	var out Bill
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		cur, err := s.lockBill(ctx, q, p, billID)
		if err != nil {
			return err
		}
		pay, err := q.AxLockPayment(ctx, sqlc.AxLockPaymentParams{TenantID: p.TenantID, ID: paymentID, BillID: billID})
		if database.IsNoRows(err) {
			return errPayment
		} else if err != nil {
			return err
		}
		if pay.Status != "posted" {
			return apperr.Conflict("invalid_status", "This payment is already void.")
		}
		if err := s.ReverseAuto(ctx, tx, p.TenantID, &p.UserID, "expense", paymentID, "expense", s.clock.Now(),
			"Void of payment for bill "+cur.Number); err != nil {
			return err
		}
		if err := q.AxVoidPayment(ctx, sqlc.AxVoidPaymentParams{TenantID: p.TenantID, ID: paymentID}); err != nil {
			return err
		}
		if err := q.AxAddBillPaid(ctx, sqlc.AxAddBillPaidParams{Delta: -pay.AmountMinor, TenantID: p.TenantID, ID: billID}); err != nil {
			return err
		}
		if out, err = s.bill(ctx, q, p, billID); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "accounts.bill.payment_void", "expense_bill", billID, &cur.BranchID,
			map[string]any{"paid_minor": cur.PaidMinor, "payment_id": paymentID},
			map[string]any{"paid_minor": out.PaidMinor}, m)
	})
	return out, err
}
