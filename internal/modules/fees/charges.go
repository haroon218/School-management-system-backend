package fees

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Charge is a one-off fee another module bills to a student (library fines, D060; later transport, store sales).
type Charge struct {
	StudentID   uuid.UUID
	HeadCode    string // fee head used for the line; created (one_time) on first use
	HeadName    string
	Description string
	AmountMinor int64
	Label       string // the invoice's period label: unique per student and year, so a retry can't bill twice
	IssueDate   time.Time
	DueDays     int
}

// ErrNotEnrolled: the student has no active enrollment in an open year to bill.
var ErrNotEnrolled = apperr.Rule("not_enrolled", "The student isn't enrolled in an open academic year, so the charge can't be invoiced.")

// ChargeStudent issues a one-line invoice for the charge inside the caller's transaction, posts it to the ledger
// and applies any advance. It returns the invoice id and number.
func (s *Service) ChargeStudent(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, by *uuid.UUID, c Charge) (uuid.UUID, string, error) {
	q := sqlc.New(tx)
	e, err := q.FeesCurrentEnrollment(ctx, sqlc.FeesCurrentEnrollmentParams{TenantID: tenantID, StudentID: c.StudentID})
	if database.IsNoRows(err) {
		return uuid.Nil, "", ErrNotEnrolled
	}
	if err != nil {
		return uuid.Nil, "", err
	}
	headID, err := q.FeesHeadByCode(ctx, sqlc.FeesHeadByCodeParams{TenantID: tenantID, Code: c.HeadCode})
	if database.IsNoRows(err) {
		headID = uuid.Must(uuid.NewV7())
		err = q.InsertFeeHead(ctx, sqlc.InsertFeeHeadParams{ID: headID, TenantID: tenantID, Name: c.HeadName, Code: c.HeadCode,
			Frequency: "one_time", Sort: 900, CreatedBy: by})
	}
	if err != nil {
		return uuid.Nil, "", err
	}
	number, err := s.numbers.NextNumber(ctx, tx, tenantID, "invoice", &e.BranchID)
	if err != nil {
		return uuid.Nil, "", err
	}
	id := uuid.Must(uuid.NewV7())
	issue := time.Date(c.IssueDate.Year(), c.IssueDate.Month(), c.IssueDate.Day(), 0, 0, 0, 0, time.UTC)
	if err := q.InsertInvoice(ctx, sqlc.InsertInvoiceParams{ID: id, TenantID: tenantID, BranchID: e.BranchID,
		AcademicYearID: e.AcademicYearID, StudentID: c.StudentID, EnrollmentID: e.ID, Number: number, PeriodLabel: c.Label,
		IssueDate: pgDate(issue), DueDate: pgDate(issue.AddDate(0, 0, c.DueDays)), GrossMinor: c.AmountMinor,
		NetMinor: c.AmountMinor, CreatedBy: by}); err != nil {
		return uuid.Nil, "", err
	}
	bd, _ := json.Marshal([]any{})
	if err := q.InsertInvoiceLine(ctx, sqlc.InsertInvoiceLineParams{ID: uuid.Must(uuid.NewV7()), TenantID: tenantID,
		InvoiceID: id, FeeHeadID: headID, Description: c.Description, GrossMinor: c.AmountMinor, NetMinor: c.AmountMinor,
		DiscountBreakdown: bd}); err != nil {
		return uuid.Nil, "", err
	}
	used, err := applyCredits(ctx, q, tenantID, c.StudentID, id, c.AmountMinor)
	if err != nil {
		return uuid.Nil, "", err
	}
	totals := Totals{GrossMinor: c.AmountMinor, NetMinor: c.AmountMinor}
	return id, number, s.postIssue(ctx, tx, tenantID, by, e.BranchID, id, number, c.Label, issue, totals, used)
}
