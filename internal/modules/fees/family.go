package fees

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// MyFees is a child's fee account as their family sees it.
type MyFees struct {
	Student              LedgerStudent    `json:"student"`
	BalanceMinor         int64            `json:"balance_minor"`          // owed (negative = advance)
	AvailableCreditMinor int64            `json:"available_credit_minor"` // advance not yet applied
	OverdueMinor         int64            `json:"overdue_minor"`          // owed on invoices past their due date
	NextDue              *Date            `json:"next_due"`               // earliest due date of an open invoice
	Invoices             []InvoiceSummary `json:"invoices"`               // latest first, voided ones left out
	Payments             []PaymentSummary `json:"payments"`               // receipts, latest first
}

const myFeesLimit = 24

// guardianOf checks that the caller is an active guardian of the student and returns an unscoped principal for
// reading that student's records (a family isn't limited to staff branches).
func (s *Service) guardianOf(ctx context.Context, p *auth.Principal, studentID uuid.UUID) (*auth.Principal, error) {
	var ok bool
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		ok, err = q.FeesGuardianOf(ctx, sqlc.FeesGuardianOfParams{TenantID: p.TenantID, StudentID: studentID, UserID: &p.UserID})
		return err
	})
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, apperr.NotFound("Student")
	}
	return &auth.Principal{TenantID: p.TenantID, UserID: p.UserID}, nil
}

// MyFees returns a guardian's child's balance, recent invoices and receipts.
func (s *Service) MyFees(ctx context.Context, p *auth.Principal, studentID uuid.UUID) (MyFees, error) {
	all, err := s.guardianOf(ctx, p, studentID)
	if err != nil {
		return MyFees{}, err
	}
	led, err := s.StudentLedger(ctx, all, studentID)
	if err != nil {
		return MyFees{}, err
	}
	page := httpx.PageParams{Limit: myFeesLimit}
	invs, _, err := s.ListInvoices(ctx, all, InvoiceFilter{StudentID: &studentID}, page)
	if err != nil {
		return MyFees{}, err
	}
	pays, _, err := s.ListPayments(ctx, all, PaymentFilter{StudentID: &studentID}, page)
	if err != nil {
		return MyFees{}, err
	}
	out := MyFees{
		BalanceMinor: led.BalanceMinor, AvailableCreditMinor: led.AvailableCreditMinor,
		Invoices: []InvoiceSummary{}, Payments: pays,
	}
	if len(led.Students) > 0 {
		out.Student = led.Students[0]
	}
	out.OverdueMinor, out.NextDue = dues(invs, s.today(ctx, p.TenantID))
	for _, inv := range invs {
		if inv.Status != "void" {
			out.Invoices = append(out.Invoices, inv)
		}
	}
	return out, nil
}

// dues sums what's past due on open invoices and finds the next due date still to come.
func dues(invs []InvoiceSummary, today time.Time) (overdue int64, next *Date) {
	for _, inv := range invs {
		if inv.Status == "void" || inv.BalanceMinor <= 0 {
			continue
		}
		if inv.DueDate.Before(today) {
			overdue += inv.BalanceMinor
			continue
		}
		if next == nil || inv.DueDate.Before(next.Time) {
			d := inv.DueDate
			next = &d
		}
	}
	return overdue, next
}

// MyInvoice returns one of a guardian's children's invoices with its lines.
func (s *Service) MyInvoice(ctx context.Context, p *auth.Principal, id uuid.UUID) (Invoice, error) {
	all := &auth.Principal{TenantID: p.TenantID, UserID: p.UserID}
	inv, err := s.GetInvoice(ctx, all, id)
	if err != nil {
		return Invoice{}, err
	}
	if _, err := s.guardianOf(ctx, p, inv.StudentID); err != nil {
		return Invoice{}, errInvoiceFound
	}
	return inv, nil
}

// MyPayment returns one of a guardian's children's receipts.
func (s *Service) MyPayment(ctx context.Context, p *auth.Principal, id uuid.UUID) (Payment, error) {
	all := &auth.Principal{TenantID: p.TenantID, UserID: p.UserID}
	pay, err := s.GetPayment(ctx, all, id)
	if err != nil {
		return Payment{}, err
	}
	if _, err := s.guardianOf(ctx, p, pay.StudentID); err != nil {
		return Payment{}, errPaymentFound
	}
	return pay, nil
}
