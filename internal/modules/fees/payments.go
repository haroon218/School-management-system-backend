package fees

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// ── API types ────────────────────────────────────────────────────────────

type allocationRequest struct {
	InvoiceID   string `json:"invoice_id" validate:"required,uuid"`
	AmountMinor int64  `json:"amount_minor" validate:"required,min=1"`
}

type paymentRequest struct {
	StudentID       string              `json:"student_id" validate:"required,uuid"`
	AmountMinor     int64               `json:"amount_minor" validate:"required,min=1,max=100000000000"`
	Mode            string              `json:"mode" validate:"required,oneof=cash cheque bank_deposit bank_transfer card online wallet adjustment"`
	Reference       *string             `json:"reference" validate:"omitempty,max=120"`
	PaidAt          *time.Time          `json:"paid_at"` // default now
	PayerGuardianID *string             `json:"payer_guardian_id" validate:"omitempty,uuid"`
	Notes           *string             `json:"notes" validate:"omitempty,max=500"`
	IdempotencyKey  *string             `json:"idempotency_key" validate:"omitempty,min=8,max=100"`
	Allocations     []allocationRequest `json:"allocations" validate:"max=100,dive"` // optional; the rest goes FIFO
}

type reverseRequest struct {
	Reason string `json:"reason" validate:"required,min=3,max=500"`
}

type lateFeeRequest struct {
	BranchID *string `json:"branch_id" validate:"omitempty,uuid"`
	AsOf     *string `json:"as_of" validate:"omitempty,datetime=2006-01-02"` // default today
}

type waiveRequest struct {
	AmountMinor int64  `json:"amount_minor" validate:"required,min=1"`
	Reason      string `json:"reason" validate:"required,min=3,max=500"`
}

// Allocation is the part of a payment applied to one invoice.
type Allocation struct {
	InvoiceID   uuid.UUID `json:"invoice_id"`
	Number      string    `json:"invoice_number"`
	PeriodLabel string    `json:"period_label"`
	AmountMinor int64     `json:"amount_minor"`
}

// PaymentSummary is a row of the payment list.
type PaymentSummary struct {
	ID          uuid.UUID `json:"id"`
	BranchID    uuid.UUID `json:"branch_id"`
	StudentID   uuid.UUID `json:"student_id"`
	StudentName string    `json:"student_name"`
	AdmissionNo string    `json:"admission_no"`
	ReceiptNo   string    `json:"receipt_no"`
	AmountMinor int64     `json:"amount_minor"`
	Mode        string    `json:"mode"`
	Reference   *string   `json:"reference"`
	PaidAt      time.Time `json:"paid_at"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"created_at"`
}

// Payment is a receipt with its allocations.
type Payment struct {
	PaymentSummary
	PayerGuardianID *uuid.UUID   `json:"payer_guardian_id"`
	PayerName       *string      `json:"payer_name"`
	ReceivedBy      *uuid.UUID   `json:"received_by"`
	Notes           *string      `json:"notes"`
	ReversedReason  *string      `json:"reversed_reason"`
	ReversedBy      *uuid.UUID   `json:"reversed_by"`
	ReversedAt      *time.Time   `json:"reversed_at"`
	CreditMinor     int64        `json:"credit_minor"` // overpayment kept as advance
	Allocations     []Allocation `json:"allocations"`
}

// InvoiceFine is a late fee or waiver on an invoice.
type InvoiceFine struct {
	ID          uuid.UUID  `json:"id"`
	Kind        string     `json:"kind"` // late_fee | waiver
	AmountMinor int64      `json:"amount_minor"`
	Reason      *string    `json:"reason"`
	CreatedBy   *uuid.UUID `json:"created_by"`
	CreatedAt   time.Time  `json:"created_at"`
}

// LateFeeResult summarises a late-fee run.
type LateFeeResult struct {
	AsOf       Date  `json:"as_of"`
	Invoices   int   `json:"invoices"`
	TotalMinor int64 `json:"total_minor"`
}

// LedgerStudent identifies a student in a ledger.
type LedgerStudent struct {
	ID          uuid.UUID `json:"id"`
	FullName    string    `json:"full_name"`
	AdmissionNo string    `json:"admission_no"`
}

// LedgerEntry is one line of a statement; balance is the running total (positive = owed).
type LedgerEntry struct {
	StudentID    uuid.UUID `json:"student_id"`
	At           time.Time `json:"at"`
	Kind         string    `json:"kind"` // invoice | invoice_void | payment | payment_reversal
	RefID        uuid.UUID `json:"ref_id"`
	Ref          string    `json:"ref"`
	Detail       string    `json:"detail"`
	DebitMinor   int64     `json:"debit_minor"`
	CreditMinor  int64     `json:"credit_minor"`
	BalanceMinor int64     `json:"balance_minor"`
}

// Ledger is a student's or family's statement.
type Ledger struct {
	Students             []LedgerStudent `json:"students"`
	Entries              []LedgerEntry   `json:"entries"`
	BalanceMinor         int64           `json:"balance_minor"`          // owed (negative = advance)
	AvailableCreditMinor int64           `json:"available_credit_minor"` // advance not yet applied
}

var (
	errPaymentFound    = apperr.NotFound("Payment")
	errGuardianFound   = apperr.NotFound("Guardian")
	errAlreadyReversed = apperr.Conflict("payment_reversed", "This payment is already reversed.")
	errCreditUsed      = apperr.Rule("credit_already_used",
		"Part of this payment's advance was already applied to later invoices; void or credit those first.")
	errFutureDate = fieldErr("paid_at", "not_future", "The payment date can't be in the future.")
)

// ── Payments ─────────────────────────────────────────────────────────────

// CreatePayment records a payment, allocates it to the chosen invoices then the oldest dues first (FIFO), and keeps
// any overpayment as the student's advance credit. A repeated idempotency_key returns the original payment.
func (s *Service) CreatePayment(ctx context.Context, p *auth.Principal, in paymentRequest, m audit.Meta) (Payment, error) {
	studentID, _ := uuid.Parse(in.StudentID)
	now := s.clock.Now()
	paidAt := now
	if in.PaidAt != nil {
		if in.PaidAt.After(now.Add(5 * time.Minute)) {
			return Payment{}, errFutureDate
		}
		paidAt = *in.PaidAt
	}
	if in.IdempotencyKey != nil {
		if out, ok, err := s.paymentByKey(ctx, p, *in.IdempotencyKey); err != nil || ok {
			return out, err
		}
	}
	var out Payment
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		st, err := q.FeesStudent(ctx, sqlc.FeesStudentParams{TenantID: p.TenantID, ID: studentID})
		if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(st.BranchID)) {
			return fieldErr("student_id", "exists", "Student not found.")
		}
		if err != nil {
			return err
		}
		var payer *uuid.UUID
		if in.PayerGuardianID != nil {
			gid := uuid.MustParse(*in.PayerGuardianID)
			ok, err := q.GuardianOfStudent(ctx, sqlc.GuardianOfStudentParams{TenantID: p.TenantID, StudentID: studentID, GuardianID: gid})
			if err != nil {
				return err
			}
			if !ok {
				return fieldErr("payer_guardian_id", "linked", "The payer must be one of the student's guardians.")
			}
			payer = &gid
		}
		open, err := q.OpenInvoicesForUpdate(ctx, sqlc.OpenInvoicesForUpdateParams{TenantID: p.TenantID, StudentID: studentID})
		if err != nil {
			return err
		}
		allocs, credit, err := allocate(open, in.AmountMinor, in.Allocations)
		if err != nil {
			return err
		}
		receipt, err := s.numbers.NextNumber(ctx, tx, p.TenantID, "receipt", &st.BranchID)
		if err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.InsertPayment(ctx, sqlc.InsertPaymentParams{
			ID: id, TenantID: p.TenantID, BranchID: st.BranchID, StudentID: studentID, PayerGuardianID: payer, ReceiptNo: receipt,
			AmountMinor: in.AmountMinor, Mode: in.Mode, Reference: trimPtr(in.Reference), PaidAt: paidAt, ReceivedBy: &p.UserID,
			IdempotencyKey: in.IdempotencyKey, Notes: trimPtr(in.Notes),
		}); err != nil {
			return err
		}
		for _, a := range allocs {
			if err := q.InsertPaymentAllocation(ctx, sqlc.InsertPaymentAllocationParams{
				ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID, PaymentID: id, InvoiceID: a.InvoiceID, AmountMinor: a.AmountMinor,
			}); err != nil {
				return err
			}
			if err := q.AddInvoicePaid(ctx, sqlc.AddInvoicePaidParams{Delta: a.AmountMinor, TenantID: p.TenantID, ID: a.InvoiceID}); err != nil {
				return err
			}
		}
		if credit > 0 {
			if err := q.InsertStudentCredit(ctx, sqlc.InsertStudentCreditParams{
				ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID, StudentID: studentID, Source: "overpayment", AmountMinor: credit, PaymentID: &id,
			}); err != nil {
				return err
			}
		}
		if err := s.post(ctx, tx, p.TenantID, &p.UserID, GLEntry{BranchID: st.BranchID, At: &paidAt, SourceType: srcPayment,
			SourceID: &id, Memo: "Receipt " + receipt, Lines: []GLLine{dr(paymentAccount(in.Mode), in.AmountMinor),
				cr(acctReceivable, in.AmountMinor-credit), cr(acctAdvances, credit)}}); err != nil {
			return err
		}
		if out, err = loadPayment(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "fees.payment.create", "payment", id, &st.BranchID, nil, out, m)
	})
	if _, dup := database.IsUniqueViolation(err); dup && in.IdempotencyKey != nil { // a concurrent retry won the race
		if prev, ok, err2 := s.paymentByKey(ctx, p, *in.IdempotencyKey); err2 == nil && ok {
			return prev, nil
		}
	}
	return out, err
}

func (s *Service) paymentByKey(ctx context.Context, p *auth.Principal, key string) (Payment, bool, error) {
	var out Payment
	found := false
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		id, err := q.PaymentByIdempotencyKey(ctx, sqlc.PaymentByIdempotencyKeyParams{TenantID: p.TenantID, IdempotencyKey: &key})
		if database.IsNoRows(err) {
			return nil
		}
		if err != nil {
			return err
		}
		found = true
		out, err = loadPayment(ctx, q, p, id)
		return err
	})
	return out, found, err
}

// allocate splits amount over the open invoices: explicit allocations first, the rest oldest due first; what is
// left over becomes credit.
func allocate(open []sqlc.OpenInvoicesForUpdateRow, amount int64, explicit []allocationRequest) ([]Allocation, int64, error) {
	balance := map[uuid.UUID]int64{}
	for _, inv := range open {
		balance[inv.ID] = inv.NetMinor - inv.PaidMinor
	}
	byInvoice := map[uuid.UUID]int64{}
	left := amount
	for i, a := range explicit {
		id := uuid.MustParse(a.InvoiceID)
		field := "allocations." + itoa(i) + ".amount_minor"
		if _, ok := balance[id]; !ok {
			return nil, 0, fieldErr("allocations."+itoa(i)+".invoice_id", "open_invoice", "Not an unpaid invoice of this student.")
		}
		if a.AmountMinor > balance[id] {
			return nil, 0, fieldErr(field, "max_balance", "More than the invoice's balance.")
		}
		if a.AmountMinor > left {
			return nil, 0, fieldErr(field, "max_payment", "Allocations exceed the payment amount.")
		}
		balance[id] -= a.AmountMinor
		byInvoice[id] += a.AmountMinor
		left -= a.AmountMinor
	}
	for _, inv := range open {
		if left == 0 {
			break
		}
		x := min(left, balance[inv.ID])
		if x > 0 {
			byInvoice[inv.ID] += x
			left -= x
		}
	}
	var out []Allocation
	for _, inv := range open { // in FIFO order for a stable receipt
		if x := byInvoice[inv.ID]; x > 0 {
			out = append(out, Allocation{InvoiceID: inv.ID, Number: inv.Number, AmountMinor: x})
		}
	}
	return out, left, nil
}

func itoa(i int) string { return strconv.Itoa(i) }

func loadPayment(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Payment, error) {
	r, err := q.GetPayment(ctx, sqlc.GetPaymentParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(r.BranchID)) {
		return Payment{}, errPaymentFound
	}
	if err != nil {
		return Payment{}, err
	}
	out := Payment{
		PaymentSummary: PaymentSummary{
			ID: r.ID, BranchID: r.BranchID, StudentID: r.StudentID, StudentName: r.StudentName, AdmissionNo: r.AdmissionNo,
			ReceiptNo: r.ReceiptNo, AmountMinor: r.AmountMinor, Mode: r.Mode, Reference: r.Reference, PaidAt: r.PaidAt,
			Status: r.Status, CreatedAt: r.CreatedAt,
		},
		PayerGuardianID: r.PayerGuardianID, PayerName: r.PayerName, ReceivedBy: r.ReceivedBy, Notes: r.Notes,
		ReversedReason: r.ReversedReason, ReversedBy: r.ReversedBy, ReversedAt: r.ReversedAt, CreditMinor: r.CreditMinor,
		Allocations: []Allocation{},
	}
	rows, err := q.ListPaymentAllocations(ctx, sqlc.ListPaymentAllocationsParams{TenantID: p.TenantID, PaymentID: id})
	for _, a := range rows {
		out.Allocations = append(out.Allocations, Allocation{InvoiceID: a.InvoiceID, Number: a.Number, PeriodLabel: a.PeriodLabel, AmountMinor: a.AmountMinor})
	}
	return out, err
}

// GetPayment returns a payment (the receipt).
func (s *Service) GetPayment(ctx context.Context, p *auth.Principal, id uuid.UUID) (Payment, error) {
	var out Payment
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = loadPayment(ctx, q, p, id)
		return err
	})
	return out, err
}

// PaymentFilter narrows the payment list.
type PaymentFilter struct {
	BranchID, StudentID, InvoiceID *uuid.UUID
	Mode, Status, Q                string
	From, To                       *time.Time
}

// ListPayments returns payments, latest first (keyset on paid_at).
func (s *Service) ListPayments(ctx context.Context, p *auth.Principal, f PaymentFilter, page httpx.PageParams) ([]PaymentSummary, httpx.ListMeta, error) {
	arg := sqlc.ListPaymentsParams{
		TenantID: p.TenantID, BranchID: f.BranchID, StudentID: f.StudentID, InvoiceID: f.InvoiceID, FromTs: f.From, ToTs: f.To,
		Lim: int32(page.Limit + 1), //nolint:gosec // ≤ 101
	}
	if len(p.BranchIDs) > 0 {
		arg.BranchIds = p.BranchIDs
	}
	for _, x := range []struct {
		v   string
		dst **string
	}{{f.Mode, &arg.Mode}, {f.Status, &arg.Status}, {f.Q, &arg.Q}} {
		if x.v != "" {
			v := x.v
			*x.dst = &v
		}
	}
	if page.Cursor != nil {
		arg.CursorTs, arg.CursorID = &page.Cursor.T, &page.Cursor.ID
	}
	out := []PaymentSummary{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.ListPayments(ctx, arg)
		for _, r := range rows {
			out = append(out, PaymentSummary(r))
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
		meta.HasMore, meta.NextCursor = true, httpx.Cursor{T: last.PaidAt, ID: last.ID}.Encode()
	}
	return out, meta, nil
}

// ReversePayment undoes a payment (bounced cheque, wrong student…): its allocations are taken off the invoices and
// its unused advance is cancelled. The receipt stays, marked reversed.
func (s *Service) ReversePayment(ctx context.Context, p *auth.Principal, id uuid.UUID, in reverseRequest, m audit.Meta) (Payment, error) {
	var out Payment
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := loadPayment(ctx, q, p, id)
		if err != nil {
			return err
		}
		now := s.clock.Now()
		n, err := q.ReversePayment(ctx, sqlc.ReversePaymentParams{Reason: &in.Reason, ReversedBy: &p.UserID, ReversedAt: &now, TenantID: p.TenantID, ID: id})
		if err != nil {
			return err
		}
		if n == 0 {
			return errAlreadyReversed
		}
		cr, err := q.PaymentCreditForUpdate(ctx, sqlc.PaymentCreditForUpdateParams{TenantID: p.TenantID, PaymentID: &id})
		switch {
		case err == nil && cr.RemainingMinor < cr.AmountMinor:
			return errCreditUsed
		case err == nil:
			if err := q.UseCredit(ctx, sqlc.UseCreditParams{Amount: cr.RemainingMinor, TenantID: p.TenantID, ID: cr.ID}); err != nil {
				return err
			}
		case !database.IsNoRows(err):
			return err
		}
		ids := make([]uuid.UUID, len(before.Allocations))
		for i, a := range before.Allocations {
			ids[i] = a.InvoiceID
		}
		if err := q.LockInvoices(ctx, sqlc.LockInvoicesParams{TenantID: p.TenantID, Ids: ids}); err != nil {
			return err
		}
		for _, a := range before.Allocations {
			if err := q.AddInvoicePaid(ctx, sqlc.AddInvoicePaidParams{Delta: -a.AmountMinor, TenantID: p.TenantID, ID: a.InvoiceID}); err != nil {
				return err
			}
		}
		if s.ledger != nil {
			if err := s.ledger.ReverseFees(ctx, tx, p.TenantID, &p.UserID, srcPayment, id, srcPaymentUndo, now,
				"Reversal of receipt "+before.ReceiptNo); err != nil {
				return err
			}
		}
		if out, err = loadPayment(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "fees.payment.reverse", "payment", id, &before.BranchID, before.PaymentSummary, out.PaymentSummary, m)
	})
	return out, err
}

// applyCredits uses the student's advance on a newly issued invoice (oldest credit first). Runs inside issue().
func applyCredits(ctx context.Context, q *sqlc.Queries, tenantID, studentID, invoiceID uuid.UUID, due int64) (int64, error) {
	credits, err := q.AvailableCreditsForUpdate(ctx, sqlc.AvailableCreditsForUpdateParams{TenantID: tenantID, StudentID: studentID})
	if err != nil {
		return 0, err
	}
	var used int64
	for _, c := range credits {
		if used == due {
			break
		}
		x := min(c.RemainingMinor, due-used)
		if err := q.UseCredit(ctx, sqlc.UseCreditParams{Amount: x, TenantID: tenantID, ID: c.ID}); err != nil {
			return 0, err
		}
		if err := q.InsertCreditApplication(ctx, sqlc.InsertCreditApplicationParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, CreditID: c.ID, InvoiceID: invoiceID, AmountMinor: x,
		}); err != nil {
			return 0, err
		}
		used += x
	}
	if used == 0 {
		return 0, nil
	}
	return used, q.AddInvoicePaid(ctx, sqlc.AddInvoicePaidParams{Delta: used, TenantID: tenantID, ID: invoiceID})
}

// ── Fines ────────────────────────────────────────────────────────────────

// lateFeePolicy is the fees.late_fee_policy setting.
type lateFeePolicy struct {
	Enabled        bool        `json:"enabled"`
	GraceDays      int         `json:"grace_days"`
	Type           string      `json:"type"` // fixed | per_day | percentage
	AmountMinor    int64       `json:"amount_minor"`
	Percent        json.Number `json:"percent"`
	MaxAmountMinor int64       `json:"max_amount_minor"`
}

// lateFee is the total late fee an invoice should carry daysLate days after its grace period.
func (lp lateFeePolicy) lateFee(base int64, daysLate int) int64 {
	if !lp.Enabled || daysLate <= 0 {
		return 0
	}
	var fee int64
	switch lp.Type {
	case "fixed":
		fee = lp.AmountMinor
	case "per_day":
		fee = lp.AmountMinor * int64(daysLate)
	case "percentage":
		if pct, ok := parsePercent(lp.Percent); ok {
			fee = base * pct / 10000
		}
	}
	if lp.MaxAmountMinor > 0 {
		fee = min(fee, lp.MaxAmountMinor)
	}
	return max(fee, 0)
}

// ApplyLateFees brings every overdue invoice's late fee up to what the branch policy says it should be on as_of.
// Running it again the same day adds nothing; waived amounts are never charged again.
func (s *Service) ApplyLateFees(ctx context.Context, p *auth.Principal, in lateFeeRequest, m audit.Meta) (LateFeeResult, error) {
	var asOf time.Time
	if in.AsOf != nil {
		asOf, _ = time.Parse(time.DateOnly, *in.AsOf)
	} else {
		asOf = s.today(ctx, p.TenantID)
	}
	arg := sqlc.OverdueInvoicesForUpdateParams{TenantID: p.TenantID, Before: pgDate(asOf)}
	if in.BranchID != nil {
		b := uuid.MustParse(*in.BranchID)
		if !p.CanAccessBranch(b) {
			return LateFeeResult{}, errBranchScope
		}
		arg.BranchID = &b
	}
	if len(p.BranchIDs) > 0 {
		arg.BranchIds = p.BranchIDs
	}
	out := LateFeeResult{AsOf: Date{asOf}}
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.OverdueInvoicesForUpdate(ctx, arg)
		if err != nil {
			return err
		}
		policies := map[uuid.UUID]lateFeePolicy{}
		fines := map[uuid.UUID]int64{}
		reason := "Late fee as of " + asOf.Format(time.DateOnly)
		for _, r := range rows {
			lp, ok := policies[r.BranchID]
			if !ok {
				lp = setting(ctx, q, p.TenantID, r.BranchID, "fees.late_fee_policy", lateFeePolicy{})
				policies[r.BranchID] = lp
			}
			days := int(asOf.Sub(r.DueDate.Time).Hours()/24) - lp.GraceDays
			delta := lp.lateFee(r.NetMinor-r.FineMinor, days) - r.ChargedMinor
			if delta <= 0 {
				continue
			}
			if err := q.InsertInvoiceFine(ctx, sqlc.InsertInvoiceFineParams{
				ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID, InvoiceID: r.ID, Kind: "late_fee", AmountMinor: delta,
				Reason: &reason, CreatedBy: &p.UserID,
			}); err != nil {
				return err
			}
			if err := q.AddInvoiceFine(ctx, sqlc.AddInvoiceFineParams{Delta: delta, TenantID: p.TenantID, ID: r.ID}); err != nil {
				return err
			}
			out.Invoices++
			out.TotalMinor += delta
			fines[r.BranchID] += delta
		}
		if out.Invoices == 0 {
			return nil
		}
		for branch, amt := range fines {
			if err := s.post(ctx, tx, p.TenantID, &p.UserID, GLEntry{BranchID: branch, On: asOf, SourceType: srcInvoice,
				Memo: reason, Lines: []GLLine{dr(acctReceivable, amt), cr(acctFineIncome, amt)}}); err != nil {
				return err
			}
		}
		return s.audit(ctx, tx, p, "fees.late_fee.apply", "invoice", uuid.Nil, arg.BranchID, nil, out, m)
	})
	return out, err
}

// WaiveFine forgives part of an invoice's fine.
func (s *Service) WaiveFine(ctx context.Context, p *auth.Principal, id uuid.UUID, in waiveRequest, m audit.Meta) (Invoice, error) {
	var out Invoice
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		if err := q.LockInvoices(ctx, sqlc.LockInvoicesParams{TenantID: p.TenantID, Ids: []uuid.UUID{id}}); err != nil {
			return err
		}
		before, err := loadInvoice(ctx, q, p, id)
		if err != nil {
			return err
		}
		if before.Status == "void" {
			return errInvoiceFound
		}
		if in.AmountMinor > before.FineMinor || in.AmountMinor > before.BalanceMinor {
			return fieldErr("amount_minor", "max_fine", "You can waive at most the unpaid part of the fine.")
		}
		if err := q.InsertInvoiceFine(ctx, sqlc.InsertInvoiceFineParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID, InvoiceID: id, Kind: "waiver", AmountMinor: in.AmountMinor,
			Reason: &in.Reason, CreatedBy: &p.UserID,
		}); err != nil {
			return err
		}
		if err := q.AddInvoiceFine(ctx, sqlc.AddInvoiceFineParams{Delta: -in.AmountMinor, TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		if err := s.post(ctx, tx, p.TenantID, &p.UserID, GLEntry{BranchID: before.BranchID, On: s.today(ctx, p.TenantID),
			SourceType: srcInvoice, SourceID: &id, Memo: "Fine waived on " + before.Number,
			Lines: []GLLine{dr(acctFineIncome, in.AmountMinor), cr(acctReceivable, in.AmountMinor)}}); err != nil {
			return err
		}
		if out, err = loadInvoice(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "fees.fine.waive", "invoice", id, &before.BranchID, before.InvoiceSummary, out.InvoiceSummary, m)
	})
	return out, err
}

// ── Ledgers ──────────────────────────────────────────────────────────────

// StudentLedger is a student's running statement.
func (s *Service) StudentLedger(ctx context.Context, p *auth.Principal, studentID uuid.UUID) (Ledger, error) {
	var out Ledger
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		st, err := q.FeesStudent(ctx, sqlc.FeesStudentParams{TenantID: p.TenantID, ID: studentID})
		if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(st.BranchID)) {
			return apperr.NotFound("Student")
		}
		if err != nil {
			return err
		}
		out, err = ledger(ctx, q, p, []LedgerStudent{{ID: studentID, FullName: st.FullName, AdmissionNo: st.AdmissionNo}})
		return err
	})
	return out, err
}

// FamilyLedger is the combined statement of a guardian's wards (siblings) visible to the caller.
func (s *Service) FamilyLedger(ctx context.Context, p *auth.Principal, guardianID uuid.UUID) (Ledger, error) {
	var out Ledger
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.FamilyStudents(ctx, sqlc.FamilyStudentsParams{TenantID: p.TenantID, GuardianID: guardianID})
		if err != nil {
			return err
		}
		var sts []LedgerStudent
		for _, r := range rows {
			if p.CanAccessBranch(r.BranchID) {
				sts = append(sts, LedgerStudent{ID: r.ID, FullName: r.FullName, AdmissionNo: r.AdmissionNo})
			}
		}
		if len(sts) == 0 {
			return errGuardianFound
		}
		out, err = ledger(ctx, q, p, sts)
		return err
	})
	return out, err
}

func ledger(ctx context.Context, q *sqlc.Queries, p *auth.Principal, sts []LedgerStudent) (Ledger, error) {
	out := Ledger{Students: sts, Entries: []LedgerEntry{}}
	ids := make([]uuid.UUID, len(sts))
	for i, st := range sts {
		ids[i] = st.ID
		c, err := q.StudentCreditBalance(ctx, sqlc.StudentCreditBalanceParams{TenantID: p.TenantID, StudentID: st.ID})
		if err != nil {
			return out, err
		}
		out.AvailableCreditMinor += c
	}
	rows, err := q.LedgerEntries(ctx, sqlc.LedgerEntriesParams{TenantID: p.TenantID, StudentIds: ids})
	if err != nil {
		return out, err
	}
	for _, r := range rows {
		e := LedgerEntry{StudentID: r.StudentID, At: r.At, Kind: r.Kind, RefID: r.RefID, Ref: r.Ref, Detail: r.Detail}
		if r.AmountMinor >= 0 {
			e.DebitMinor = r.AmountMinor
		} else {
			e.CreditMinor = -r.AmountMinor
		}
		out.BalanceMinor += r.AmountMinor
		e.BalanceMinor = out.BalanceMinor
		out.Entries = append(out.Entries, e)
	}
	return out, nil
}

// Defaulter is a student with overdue fees.
type Defaulter struct {
	StudentID     uuid.UUID `json:"student_id"`
	FullName      string    `json:"full_name"`
	AdmissionNo   string    `json:"admission_no"`
	BranchID      uuid.UUID `json:"branch_id"`
	ClassName     *string   `json:"class_name"`
	SectionName   *string   `json:"section_name"`
	GuardianName  *string   `json:"guardian_name"`
	GuardianPhone *string   `json:"guardian_phone"`
	OverdueMinor  int64     `json:"overdue_minor"`
	OldestDueDate Date      `json:"oldest_due_date"`
	DaysOverdue   int       `json:"days_overdue"`
	Invoices      int       `json:"invoices"`
}

// DefaulterFilter narrows the defaulters list.
type DefaulterFilter struct {
	BranchID, AcademicYearID, ClassID, SectionID *uuid.UUID
	MinDays                                      int
	Q                                            string
}

// ListDefaulters returns students with overdue balances today, longest overdue first. meta.total counts all matches
// on the first page.
func (s *Service) ListDefaulters(ctx context.Context, p *auth.Principal, f DefaulterFilter, page httpx.PageParams) ([]Defaulter, httpx.ListMeta, error) {
	today := s.today(ctx, p.TenantID)
	arg := sqlc.ListDefaultersParams{
		TenantID: p.TenantID, BranchID: f.BranchID, AcademicYearID: f.AcademicYearID, ClassID: f.ClassID,
		SectionID: f.SectionID, Today: pgDate(today), MinDays: int32(f.MinDays), //nolint:gosec // validated ≤ 3650
		Lim: int32(page.Limit + 1), //nolint:gosec // ≤ 101
	}
	if len(p.BranchIDs) > 0 {
		arg.BranchIds = p.BranchIDs
	}
	if f.Q != "" {
		arg.Q = &f.Q
	}
	if page.Cursor != nil {
		arg.CursorDue, arg.CursorID = pgDate(page.Cursor.T), &page.Cursor.ID
	}
	out := []Defaulter{}
	var total int64
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.ListDefaulters(ctx, arg)
		for _, r := range rows {
			total = r.Total
			out = append(out, Defaulter{
				StudentID: r.ID, FullName: r.FullName, AdmissionNo: r.AdmissionNo, BranchID: r.BranchID,
				ClassName: r.ClassName, SectionName: r.SectionName, GuardianName: nonEmpty(r.GuardianName),
				GuardianPhone: nonEmpty(r.GuardianPhone), OverdueMinor: r.OverdueMinor,
				OldestDueDate: Date{r.OldestDueDate.Time}, DaysOverdue: int(today.Sub(r.OldestDueDate.Time).Hours() / 24),
				Invoices: int(r.Invoices),
			})
		}
		return err
	})
	if err != nil {
		return nil, httpx.ListMeta{}, err
	}
	meta := httpx.ListMeta{Limit: page.Limit}
	if page.Cursor == nil {
		meta.Total = &total
	}
	if len(out) > page.Limit {
		out = out[:page.Limit]
		last := out[len(out)-1]
		meta.HasMore, meta.NextCursor = true, httpx.Cursor{T: last.OldestDueDate.Time, ID: last.StudentID}.Encode()
	}
	return out, meta, nil
}

func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// OverdueByStudent returns each listed student's overdue balance today (students with none are left out).
// Exams use it to hold back defaulters' admit cards (E4, D097).
func (s *Service) OverdueByStudent(ctx context.Context, p *auth.Principal, studentIDs []uuid.UUID) (map[uuid.UUID]int64, error) {
	out := map[uuid.UUID]int64{}
	if len(studentIDs) == 0 {
		return out, nil
	}
	today := s.today(ctx, p.TenantID)
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.OverdueByStudent(ctx, sqlc.OverdueByStudentParams{TenantID: p.TenantID, StudentIds: studentIDs, Today: pgDate(today)})
		for _, r := range rows {
			out[r.StudentID] = r.OverdueMinor
		}
		return err
	})
	return out, err
}
