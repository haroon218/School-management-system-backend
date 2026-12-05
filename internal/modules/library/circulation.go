package library

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Charge is a fine or replacement charge billed to a student's fee account.
type Charge struct {
	StudentID   uuid.UUID
	Description string
	AmountMinor int64
	Label       string // unique per student and year
	IssueDate   time.Time
}

// Fees is what the library needs from Fees (adapted in internal/app): bill a charge inside the transaction.
// enrolled is false (and nothing is billed) when the student has no active enrollment to bill.
type Fees interface {
	ChargeStudent(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, by *uuid.UUID, c Charge) (invoiceID uuid.UUID, number string, enrolled bool, err error)
}

func (s *Service) policy(ctx context.Context, q *sqlc.Queries, tenantID, branchID uuid.UUID) Policy {
	raw, err := q.LbSetting(ctx, sqlc.LbSettingParams{TenantID: tenantID, Key: "library.policy", BranchID: &branchID})
	if err != nil {
		return defaultPolicy
	}
	return parsePolicy(raw)
}

// today is the school's calendar date (at UTC midnight).
func (s *Service) today(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) time.Time {
	loc := time.UTC
	if tz, err := q.LbTenantZone(ctx, tenantID); err == nil {
		if l, err := time.LoadLocation(tz); err == nil {
			loc = l
		}
	}
	n := s.clock.Now().In(loc)
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
}

func pgDay(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }

func borrowerType(studentID *uuid.UUID) string {
	if studentID != nil {
		return BorrowerStudent
	}
	return BorrowerEmployee
}

func issueOf(r sqlc.LbIssueRow, today time.Time) Issue {
	i := Issue{ID: r.ID, BranchID: r.BranchID, CopyID: r.CopyID, BookID: r.BookID, Title: r.Title, AccessionNo: r.AccessionNo,
		BorrowerType: borrowerType(r.StudentID), StudentID: r.StudentID, EmployeeID: r.EmployeeID, BorrowerName: r.BorrowerName,
		BorrowerCode: r.BorrowerCode, IssuedAt: r.IssuedAt, DueOn: Date{r.DueOn.Time}, Renewals: int(r.Renewals),
		ReturnedAt: r.ReturnedAt, ReturnCondition: r.ReturnCondition, FineMinor: r.FineMinor, ChargeMinor: r.ChargeMinor,
		FineStatus: r.FineStatus, FineInvoiceID: r.FineInvoiceID, FineInvoiceNo: r.FineInvoiceNo, Note: r.Note}
	if r.ReturnedAt == nil {
		i.DaysOverdue = daysLate(r.DueOn.Time, today)
		i.Overdue = i.DaysOverdue > 0
	}
	return i
}

func issueListOf(r sqlc.LbIssueListRow, today time.Time) Issue {
	return issueOf(sqlc.LbIssueRow{ID: r.ID, BranchID: r.BranchID, CopyID: r.CopyID, BookID: r.BookID, StudentID: r.StudentID,
		EmployeeID: r.EmployeeID, IssuedAt: r.IssuedAt, DueOn: r.DueOn, Renewals: r.Renewals, ReturnedAt: r.ReturnedAt,
		ReturnCondition: r.ReturnCondition, FineMinor: r.FineMinor, ChargeMinor: r.ChargeMinor, FineStatus: r.FineStatus,
		AccessionNo: r.AccessionNo, Title: r.Title, BorrowerName: r.BorrowerName, BorrowerCode: r.BorrowerCode}, today)
}

func reservationOf(r sqlc.LbReservationListRow) Reservation {
	out := Reservation{ID: r.ID, BranchID: r.BranchID, BookID: r.BookID, Title: r.Title, BorrowerType: borrowerType(r.StudentID),
		StudentID: r.StudentID, EmployeeID: r.EmployeeID, BorrowerName: r.BorrowerName, BorrowerCode: r.BorrowerCode,
		Status: r.Status, CopyAccessionNo: r.CopyAccessionNo, ReadyUntil: dateOf(r.ReadyUntil), CreatedAt: r.CreatedAt}
	if r.Status == ResWaiting {
		out.QueuePosition = int(r.QueuePosition)
	}
	return out
}

// borrower loads a student or employee; exactly one id must be given.
func (s *Service) borrower(ctx context.Context, q *sqlc.Queries, p *auth.Principal, studentID, employeeID *uuid.UUID) (Borrower, bool, error) {
	switch {
	case studentID != nil && employeeID == nil:
		r, err := q.LbStudentBorrower(ctx, sqlc.LbStudentBorrowerParams{TenantID: p.TenantID, ID: *studentID})
		if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(r.BranchID) {
			return Borrower{}, false, errBorrower
		}
		return Borrower{Type: BorrowerStudent, ID: r.ID, Name: r.FullName, Code: r.AdmissionNo, Detail: r.ClassName,
			BranchID: r.BranchID}, r.Status == "active", err
	case employeeID != nil && studentID == nil:
		r, err := q.LbEmployeeBorrower(ctx, sqlc.LbEmployeeBorrowerParams{TenantID: p.TenantID, ID: *employeeID})
		if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(r.BranchID) {
			return Borrower{}, false, errBorrower
		}
		return Borrower{Type: BorrowerEmployee, ID: r.ID, Name: r.FullName, Code: r.EmployeeCode, Detail: r.Designation,
			BranchID: r.BranchID}, r.Status == "active" || r.Status == "on_leave", err
	}
	return Borrower{}, false, fieldErr("student_id", "required", "Choose a student or a staff member.")
}

func ids(b Borrower) (*uuid.UUID, *uuid.UUID) {
	id := b.ID
	if b.Type == BorrowerStudent {
		return &id, nil
	}
	return nil, &id
}

// release puts a copy back: held for the next waiting reservation of its title in its branch, else on the shelf.
// It returns the reserver's name when the copy is held.
func (s *Service) release(ctx context.Context, q *sqlc.Queries, p *auth.Principal, copyID, bookID, branchID uuid.UUID, today time.Time) (string, error) {
	next, err := q.LbNextWaiting(ctx, sqlc.LbNextWaitingParams{TenantID: p.TenantID, BookID: bookID, BranchID: branchID})
	if database.IsNoRows(err) {
		return "", q.LbSetCopyStatus(ctx, sqlc.LbSetCopyStatusParams{TenantID: p.TenantID, ID: copyID, Status: CopyAvailable})
	}
	if err != nil {
		return "", err
	}
	hold := s.policy(ctx, q, p.TenantID, branchID).HoldDays
	if err := q.LbMakeReady(ctx, sqlc.LbMakeReadyParams{TenantID: p.TenantID, ID: next, CopyID: &copyID,
		ReadyUntil: pgDay(today.AddDate(0, 0, hold))}); err != nil {
		return "", err
	}
	if err := q.LbSetCopyStatus(ctx, sqlc.LbSetCopyStatusParams{TenantID: p.TenantID, ID: copyID, Status: CopyOnHold}); err != nil {
		return "", err
	}
	r, err := q.LbReservation(ctx, sqlc.LbReservationParams{TenantID: p.TenantID, ID: next})
	if err != nil {
		return "", err
	}
	b, _, err := s.borrower(ctx, q, &auth.Principal{TenantID: p.TenantID}, r.StudentID, r.EmployeeID)
	return b.Name, err
}

// sweep expires holds whose pick-up date has passed, passing each copy to the next in line (lazy, D060).
func (s *Service) sweep(ctx context.Context, q *sqlc.Queries, p *auth.Principal, today time.Time) error {
	rows, err := q.LbExpiredHolds(ctx, sqlc.LbExpiredHoldsParams{TenantID: p.TenantID, Today: pgDay(today)})
	if err != nil {
		return err
	}
	for _, r := range rows {
		if err := q.LbEndReservation(ctx, sqlc.LbEndReservationParams{TenantID: p.TenantID, ID: r.ID, Status: ResExpired}); err != nil {
			return err
		}
		if r.CopyID != nil {
			if _, err := s.release(ctx, q, p, *r.CopyID, r.BookID, r.BranchID, today); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) loadIssue(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID, today time.Time) (sqlc.LbIssueRow, Issue, error) {
	r, err := q.LbIssue(ctx, sqlc.LbIssueParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(r.BranchID) {
		return r, Issue{}, errIssue
	}
	if err != nil {
		return r, Issue{}, err
	}
	return r, issueOf(r, today), nil
}

// IssueBook lends a copy (by id, accession number or barcode) to a student or staff member.
func (s *Service) IssueBook(ctx context.Context, p *auth.Principal, in issueRequest, m audit.Meta) (Issue, error) {
	var copyID *uuid.UUID
	if in.CopyID != nil {
		id := uuid.MustParse(*in.CopyID)
		copyID = &id
	}
	code := trimPtr(in.Code)
	if copyID == nil && code == nil {
		return Issue{}, fieldErr("code", "required", "Scan or type the copy's accession number.")
	}
	var studentID, employeeID *uuid.UUID
	if in.StudentID != nil {
		id := uuid.MustParse(*in.StudentID)
		studentID = &id
	}
	if in.EmployeeID != nil {
		id := uuid.MustParse(*in.EmployeeID)
		employeeID = &id
	}
	var out Issue
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		today := s.today(ctx, q, p.TenantID)
		if err := s.sweep(ctx, q, p, today); err != nil {
			return err
		}
		c, err := q.LbCopyForUpdate(ctx, sqlc.LbCopyForUpdateParams{TenantID: p.TenantID, ID: copyID, Code: code})
		if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(c.BranchID) {
			return errCopy
		}
		if err != nil {
			return err
		}
		b, active, err := s.borrower(ctx, q, p, studentID, employeeID)
		if err != nil {
			return err
		}
		if !active {
			return errInactive
		}
		sid, eid := ids(b)
		var reservation *sqlc.BookReservation
		switch c.Status {
		case CopyAvailable:
		case CopyOnHold:
			r, err := q.LbReadyForCopy(ctx, sqlc.LbReadyForCopyParams{TenantID: p.TenantID, CopyID: &c.ID})
			if err != nil && !database.IsNoRows(err) {
				return err
			}
			if err != nil || !sameBorrower(r.StudentID, r.EmployeeID, sid, eid) {
				return errOnHold
			}
			reservation = &r
		default:
			return errNotAvailable
		}
		pol := s.policy(ctx, q, p.TenantID, c.BranchID)
		counts, err := q.LbOpenCounts(ctx, sqlc.LbOpenCountsParams{TenantID: p.TenantID, StudentID: sid, EmployeeID: eid, Today: pgDay(today)})
		if err != nil {
			return err
		}
		if pol.BlockWhenOverdue && counts.Overdue > 0 {
			return errOverdueBlock
		}
		if int(counts.Open) >= pol.maxBooks(b.Type) {
			return errLimit
		}
		due := today.AddDate(0, 0, pol.loanDays(b.Type))
		if in.DueOn != nil {
			if due, err = time.Parse(time.DateOnly, *in.DueOn); err != nil {
				return fieldErr("due_on", "date", "Must be a date (YYYY-MM-DD).")
			}
			if due.Before(today) {
				return errDueInPast
			}
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.LbInsertIssue(ctx, sqlc.LbInsertIssueParams{ID: id, TenantID: p.TenantID, BranchID: c.BranchID, CopyID: c.ID,
			BookID: c.BookID, StudentID: sid, EmployeeID: eid, IssuedAt: s.clock.Now(), DueOn: pgDay(due),
			Note: trimPtr(in.Note), IssuedBy: &p.UserID}); err != nil {
			return err
		}
		if err := q.LbSetCopyStatus(ctx, sqlc.LbSetCopyStatusParams{TenantID: p.TenantID, ID: c.ID, Status: CopyIssued}); err != nil {
			return err
		}
		if reservation != nil {
			if err := q.LbEndReservation(ctx, sqlc.LbEndReservationParams{TenantID: p.TenantID, ID: reservation.ID, Status: ResFulfilled}); err != nil {
				return err
			}
		}
		if _, out, err = s.loadIssue(ctx, q, p, id, today); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "book_issue", "library.issue", id, &c.BranchID, nil, out, m)
	})
	return out, err
}

func sameBorrower(rs, re, s, e *uuid.UUID) bool {
	eq := func(a, b *uuid.UUID) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }
	return eq(rs, s) && eq(re, e)
}

// ReturnBook takes a book back (by issue id, or the copy's accession number or barcode). Overdue fines and
// replacement charges are invoiced to a student's fee account (or left due at the desk when there is no
// enrollment to bill, and always for staff) unless waived. The copy goes to the next reservation, if any.
func (s *Service) ReturnBook(ctx context.Context, p *auth.Principal, in returnRequest, m audit.Meta) (Issue, error) {
	code := trimPtr(in.Code)
	if in.IssueID == nil && code == nil {
		return Issue{}, fieldErr("code", "required", "Scan or type the copy's accession number.")
	}
	cond := in.Condition
	if cond == "" {
		cond = "ok"
	}
	var out Issue
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		today := s.today(ctx, q, p.TenantID)
		if err := s.sweep(ctx, q, p, today); err != nil {
			return err
		}
		var issueID uuid.UUID
		if in.IssueID != nil {
			issueID = uuid.MustParse(*in.IssueID)
		} else {
			c, err := q.LbCopyForUpdate(ctx, sqlc.LbCopyForUpdateParams{TenantID: p.TenantID, Code: code})
			if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(c.BranchID) {
				return errCopy
			}
			if err != nil {
				return err
			}
			if issueID, err = q.LbOpenIssueOfCopy(ctx, sqlc.LbOpenIssueOfCopyParams{TenantID: p.TenantID, CopyID: c.ID}); database.IsNoRows(err) {
				return errReturned
			} else if err != nil {
				return err
			}
		}
		r, before, err := s.loadIssue(ctx, q, p, issueID, today)
		if err != nil {
			return err
		}
		if r.ReturnedAt != nil {
			return errReturned
		}
		pol := s.policy(ctx, q, p.TenantID, r.BranchID)
		fine := pol.fine(r.DueOn.Time, today)
		var charge int64
		switch {
		case in.ChargeMinor != nil && cond != "ok":
			charge = *in.ChargeMinor
		case cond == "lost" && r.PriceMinor != nil:
			charge = *r.PriceMinor
		}
		status, invoiceID := FineNone, (*uuid.UUID)(nil)
		switch total := fine + charge; {
		case total == 0:
		case in.WaiveFine:
			status = FineWaived
		case r.StudentID != nil:
			desc := "Library: " + r.Title + " (" + r.AccessionNo + ")"
			if fine > 0 {
				desc += ", " + itoa(daysLate(r.DueOn.Time, today)) + " days late"
			}
			if charge > 0 {
				desc += ", " + map[string]string{"lost": "lost", "damaged": "damaged"}[cond] + " copy"
			}
			id, _, enrolled, err := s.fees.ChargeStudent(ctx, tx, p.TenantID, &p.UserID, Charge{StudentID: *r.StudentID,
				Description: desc, AmountMinor: total, Label: "Library " + r.AccessionNo + " #" + strings.ToUpper(r.ID.String()[24:]),
				IssueDate: today})
			if err != nil {
				return err
			}
			if enrolled {
				status, invoiceID = FineInvoiced, &id
			} else {
				status = FineDue
			}
		default:
			status = FineDue
		}
		if err := q.LbReturnIssue(ctx, sqlc.LbReturnIssueParams{TenantID: p.TenantID, ID: r.ID, ReturnedAt: ptr(s.clock.Now()),
			ReturnCondition: &cond, FineMinor: fine, ChargeMinor: charge, FineStatus: status, FineInvoiceID: invoiceID,
			ReturnedBy: &p.UserID, Note: trimPtr(in.Note)}); err != nil {
			return err
		}
		held := ""
		switch cond {
		case "lost":
			err = q.LbSetCopyStatus(ctx, sqlc.LbSetCopyStatusParams{TenantID: p.TenantID, ID: r.CopyID, Status: CopyLost})
		case "damaged":
			err = q.LbSetCopyStatus(ctx, sqlc.LbSetCopyStatusParams{TenantID: p.TenantID, ID: r.CopyID, Status: CopyDamaged})
		default:
			held, err = s.release(ctx, q, p, r.CopyID, r.BookID, r.BranchID, today)
		}
		if err != nil {
			return err
		}
		if _, out, err = s.loadIssue(ctx, q, p, r.ID, today); err != nil {
			return err
		}
		out.HeldFor = held
		return s.audit(ctx, tx, p, "book_issue", "library.return", r.ID, &r.BranchID, before, out, m)
	})
	return out, err
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

// Renew extends a loan from today, unless it is overdue, renewed too often or someone is waiting for the title.
func (s *Service) Renew(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (Issue, error) {
	var out Issue
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		today := s.today(ctx, q, p.TenantID)
		r, before, err := s.loadIssue(ctx, q, p, id, today)
		if err != nil {
			return err
		}
		if r.ReturnedAt != nil {
			return errReturned
		}
		if before.Overdue {
			return errRenewOverdue
		}
		pol := s.policy(ctx, q, p.TenantID, r.BranchID)
		if int(r.Renewals) >= pol.MaxRenewals {
			return errRenewLimit
		}
		waiting, err := q.LbWaitingCount(ctx, sqlc.LbWaitingCountParams{TenantID: p.TenantID, BookID: r.BookID, BranchID: r.BranchID})
		if err != nil {
			return err
		}
		if waiting > 0 {
			return errRenewReserved
		}
		due := today.AddDate(0, 0, pol.loanDays(before.BorrowerType))
		if due.Before(r.DueOn.Time) {
			due = r.DueOn.Time
		}
		if err := q.LbRenewIssue(ctx, sqlc.LbRenewIssueParams{TenantID: p.TenantID, ID: id, DueOn: pgDay(due)}); err != nil {
			return err
		}
		if _, out, err = s.loadIssue(ctx, q, p, id, today); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "book_issue", "library.renew", id, &r.BranchID, before, out, m)
	})
	return out, err
}

// SettleFine marks a fine left due at the desk as collected or waived.
func (s *Service) SettleFine(ctx context.Context, p *auth.Principal, id uuid.UUID, in fineRequest, m audit.Meta) (Issue, error) {
	var out Issue
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		today := s.today(ctx, q, p.TenantID)
		r, before, err := s.loadIssue(ctx, q, p, id, today)
		if err != nil {
			return err
		}
		if r.FineStatus != FineDue {
			return errNoFineDue
		}
		status := FineCollected
		if in.Action == "waive" {
			status = FineWaived
		}
		if err := q.LbSetFineStatus(ctx, sqlc.LbSetFineStatusParams{TenantID: p.TenantID, ID: id, FineStatus: status}); err != nil {
			return err
		}
		if _, out, err = s.loadIssue(ctx, q, p, id, today); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "book_issue", "library.fine."+in.Action, id, &r.BranchID,
			map[string]any{"fine_status": before.FineStatus}, map[string]any{"fine_status": status, "amount_minor": r.FineMinor + r.ChargeMinor}, m)
	})
	return out, err
}

// IssueFilter narrows the loans list.
type IssueFilter struct {
	Status                        string
	StudentID, EmployeeID, BookID *uuid.UUID
}

// Issues lists loans, newest first.
func (s *Service) Issues(ctx context.Context, p *auth.Principal, f IssueFilter, page httpx.PageParams) ([]Issue, httpx.ListMeta, error) {
	arg := sqlc.LbIssueListParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, StudentID: f.StudentID, EmployeeID: f.EmployeeID,
		BookID: f.BookID, Lim: int32(page.Limit + 1)} //nolint:gosec // ≤ 101
	if f.Status != "" {
		arg.Status = &f.Status
	}
	if page.Cursor != nil {
		arg.CursorAt, arg.CursorID = &page.Cursor.T, &page.Cursor.ID
	}
	out := []Issue{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		today := s.today(ctx, q, p.TenantID)
		arg.Today = pgDay(today)
		rows, err := q.LbIssueList(ctx, arg)
		for _, r := range rows {
			out = append(out, issueListOf(r, today))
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
		meta.HasMore, meta.NextCursor = true, httpx.Cursor{T: last.IssuedAt, ID: last.ID}.Encode()
	}
	return out, meta, nil
}

// SearchBorrowers finds active students and staff by name, admission number or employee code.
func (s *Service) SearchBorrowers(ctx context.Context, p *auth.Principal, query string) ([]Borrower, error) {
	query = strings.TrimSpace(query)
	out := []Borrower{}
	if len([]rune(query)) < 2 {
		return out, nil
	}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.LbBorrowerSearch(ctx, sqlc.LbBorrowerSearchParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, Q: query})
		for _, r := range rows {
			out = append(out, Borrower{Type: r.Type, ID: r.ID, Name: r.FullName, Code: r.Code, Detail: r.Detail, BranchID: r.BranchID})
		}
		return err
	})
	return out, err
}

func (s *Service) reservations(ctx context.Context, q *sqlc.Queries, p *auth.Principal, sid, eid *uuid.UUID, active bool) ([]Reservation, error) {
	rows, err := q.LbReservationList(ctx, sqlc.LbReservationListParams{TenantID: p.TenantID, BranchIds: p.BranchIDs,
		StudentID: sid, EmployeeID: eid, Active: active})
	out := []Reservation{}
	for _, r := range rows {
		out = append(out, reservationOf(r))
	}
	return out, err
}

func (s *Service) account(ctx context.Context, q *sqlc.Queries, p *auth.Principal, sid, eid *uuid.UUID, today time.Time) ([]Issue, []Issue, error) {
	open, history := []Issue{}, []Issue{}
	rows, err := q.LbIssueList(ctx, sqlc.LbIssueListParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, StudentID: sid,
		EmployeeID: eid, Today: pgDay(today), Lim: 60})
	for _, r := range rows {
		i := issueListOf(r, today)
		if i.ReturnedAt == nil {
			open = append(open, i)
		} else if len(history) < 20 {
			history = append(history, i)
		}
	}
	return open, history, err
}

// Card is a borrower's account at the desk: books out, recent returns, reservations, fines due and whether they
// may borrow now.
func (s *Service) Card(ctx context.Context, p *auth.Principal, typ string, id uuid.UUID) (BorrowerCard, error) {
	var studentID, employeeID *uuid.UUID
	switch typ {
	case BorrowerStudent:
		studentID = &id
	case BorrowerEmployee:
		employeeID = &id
	default:
		return BorrowerCard{}, errBorrower
	}
	var out BorrowerCard
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		today := s.today(ctx, q, p.TenantID)
		if err := s.sweep(ctx, q, p, today); err != nil {
			return err
		}
		b, active, err := s.borrower(ctx, q, p, studentID, employeeID)
		if err != nil {
			return err
		}
		out = BorrowerCard{Borrower: b}
		if out.Issues, out.History, err = s.account(ctx, q, p, studentID, employeeID, today); err != nil {
			return err
		}
		if out.Reservations, err = s.reservations(ctx, q, p, studentID, employeeID, true); err != nil {
			return err
		}
		for _, i := range append(append([]Issue{}, out.Issues...), out.History...) {
			if i.FineStatus == FineDue {
				out.FinesDueMinor += i.FineMinor + i.ChargeMinor
			}
			if i.Overdue {
				out.OverdueCount++
			}
		}
		out.Open = len(out.Issues)
		pol := s.policy(ctx, q, p.TenantID, b.BranchID)
		out.MaxBooks = pol.maxBooks(b.Type)
		switch {
		case !active:
			out.Blocked = "inactive"
		case pol.BlockWhenOverdue && out.OverdueCount > 0:
			out.Blocked = "overdue"
		case out.Open >= out.MaxBooks:
			out.Blocked = "limit"
		}
		out.CanBorrow = out.Blocked == ""
		return nil
	})
	return out, err
}

// Reserve queues a borrower for a title in a branch when no copy is on the shelf there.
func (s *Service) Reserve(ctx context.Context, p *auth.Principal, in reservationRequest, m audit.Meta) (Reservation, error) {
	bookID, branchID := uuid.MustParse(in.BookID), uuid.MustParse(in.BranchID)
	var studentID, employeeID *uuid.UUID
	if in.StudentID != nil {
		id := uuid.MustParse(*in.StudentID)
		studentID = &id
	}
	if in.EmployeeID != nil {
		id := uuid.MustParse(*in.EmployeeID)
		employeeID = &id
	}
	var out Reservation
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		today := s.today(ctx, q, p.TenantID)
		if err := s.sweep(ctx, q, p, today); err != nil {
			return err
		}
		if !p.CanAccessBranch(branchID) {
			return fieldErr("branch_id", "not_found", "Choose a branch.")
		}
		if _, err := q.LbBook(ctx, sqlc.LbBookParams{TenantID: p.TenantID, ID: bookID}); database.IsNoRows(err) {
			return errBook
		} else if err != nil {
			return err
		}
		b, active, err := s.borrower(ctx, q, p, studentID, employeeID)
		if err != nil {
			return err
		}
		if !active {
			return errInactive
		}
		sid, eid := ids(b)
		if ok, err := q.LbAvailableCopy(ctx, sqlc.LbAvailableCopyParams{TenantID: p.TenantID, BookID: bookID, BranchID: branchID}); err != nil {
			return err
		} else if ok {
			return errCopyAvailable
		}
		if has, err := q.LbHasOpenIssueOfBook(ctx, sqlc.LbHasOpenIssueOfBookParams{TenantID: p.TenantID, BookID: bookID,
			StudentID: sid, EmployeeID: eid}); err != nil {
			return err
		} else if has {
			return errAlreadyBorrowed
		}
		if has, err := q.LbHasActiveReservation(ctx, sqlc.LbHasActiveReservationParams{TenantID: p.TenantID, BookID: bookID,
			StudentID: sid, EmployeeID: eid}); err != nil {
			return err
		} else if has {
			return errAlreadyReserved
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.LbInsertReservation(ctx, sqlc.LbInsertReservationParams{ID: id, TenantID: p.TenantID, BranchID: branchID,
			BookID: bookID, StudentID: sid, EmployeeID: eid, CreatedBy: &p.UserID}); err != nil {
			return err
		}
		list, err := s.reservations(ctx, q, p, sid, eid, true)
		if err != nil {
			return err
		}
		for _, r := range list {
			if r.ID == id {
				out = r
			}
		}
		return s.audit(ctx, tx, p, "book_reservation", "library.reserve", id, &branchID, nil, out, m)
	})
	return out, err
}

// CancelReservation ends a waiting or ready reservation; a held copy goes to the next in line.
func (s *Service) CancelReservation(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, err := q.LbReservation(ctx, sqlc.LbReservationParams{TenantID: p.TenantID, ID: id})
		if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(r.BranchID) {
			return errReservation
		}
		if err != nil {
			return err
		}
		if r.Status != ResWaiting && r.Status != ResReady {
			return errResClosed
		}
		if err := q.LbEndReservation(ctx, sqlc.LbEndReservationParams{TenantID: p.TenantID, ID: id, Status: ResCancelled}); err != nil {
			return err
		}
		if r.Status == ResReady && r.CopyID != nil {
			if _, err := s.release(ctx, q, p, *r.CopyID, r.BookID, r.BranchID, s.today(ctx, q, p.TenantID)); err != nil {
				return err
			}
		}
		return s.audit(ctx, tx, p, "book_reservation", "library.reservation.cancel", id, &r.BranchID,
			map[string]any{"status": r.Status}, map[string]any{"status": ResCancelled}, m)
	})
}

// Reservations lists active reservations (ready ones first).
func (s *Service) Reservations(ctx context.Context, p *auth.Principal) ([]Reservation, error) {
	var out []Reservation
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if err := s.sweep(ctx, q, p, s.today(ctx, q, p.TenantID)); err != nil {
			return err
		}
		var err error
		out, err = s.reservations(ctx, q, p, nil, nil, true)
		return err
	})
	return out, err
}

// Summary counts copies by status, overdue loans and fines due in the caller's branches.
func (s *Service) Summary(ctx context.Context, p *auth.Principal) (Summary, error) {
	var out Summary
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		r, err := q.LbSummary(ctx, sqlc.LbSummaryParams{TenantID: p.TenantID, BranchIds: p.BranchIDs,
			Today: pgDay(s.today(ctx, q, p.TenantID))})
		out = Summary{Titles: int(r.Titles), Copies: int(r.Copies), Available: int(r.Available), Issued: int(r.Issued),
			OnHold: int(r.OnHold), Lost: int(r.Lost), Damaged: int(r.Damaged), Overdue: int(r.Overdue), FinesDueMinor: r.FinesDueMinor}
		return err
	})
	return out, err
}

// PopularBooks lists the 20 most borrowed titles between two dates (default: the last 90 days).
func (s *Service) PopularBooks(ctx context.Context, p *auth.Principal, from, to *time.Time) ([]Popular, error) {
	out := []Popular{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		today := s.today(ctx, q, p.TenantID)
		f, t := today.AddDate(0, 0, -90), today
		if from != nil {
			f = *from
		}
		if to != nil {
			t = *to
		}
		if t.Before(f) {
			return apperr.BadRequest("invalid_range", "to must not be before from.")
		}
		rows, err := q.LbPopular(ctx, sqlc.LbPopularParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, FromAt: f,
			ToAt: t.AddDate(0, 0, 1)})
		for _, r := range rows {
			out = append(out, Popular{BookID: r.ID, Title: r.Title, Authors: r.Authors, Issues: int(r.Issues)})
		}
		return err
	})
	return out, err
}

// MyLibrary is a child's loans and reservations, for their guardian (no permission; own children only).
func (s *Service) MyLibrary(ctx context.Context, p *auth.Principal, studentID uuid.UUID) (MyLibrary, error) {
	var out MyLibrary
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		ok, err := q.LbGuardianOf(ctx, sqlc.LbGuardianOfParams{TenantID: p.TenantID, StudentID: studentID, UserID: &p.UserID})
		if err != nil {
			return err
		}
		if !ok {
			return apperr.NotFound("Student")
		}
		all := &auth.Principal{TenantID: p.TenantID, UserID: p.UserID}
		today := s.today(ctx, q, p.TenantID)
		if out.Issues, out.History, err = s.account(ctx, q, all, &studentID, nil, today); err != nil {
			return err
		}
		out.Reservations, err = s.reservations(ctx, q, all, &studentID, nil, true)
		return err
	})
	return out, err
}

func ptr[T any](v T) *T { return &v }
