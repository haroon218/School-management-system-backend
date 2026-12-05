package accounts

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// RaisedLine is a line of a bill another module raises, booked to a system account.
type RaisedLine struct {
	Key         string
	Description string
	AmountMinor int64
}

// RaisedBill is a vendor bill another module raises inside its own transaction (D073: goods received
// against a purchase order). It goes in as pending, so the accountant approves it (which posts it) as usual.
type RaisedBill struct {
	BranchID   uuid.UUID
	VendorID   uuid.UUID
	On         time.Time
	Reference  string
	Memo       string
	SourceType string
	SourceID   uuid.UUID
	Lines      []RaisedLine
}

// RaiseBill records a pending bill and returns its id and number. Zero-value lines are dropped; a bill
// with nothing left is not raised (uuid.Nil, "").
func (s *Service) RaiseBill(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, by *uuid.UUID, b RaisedBill) (uuid.UUID, string, error) {
	q := sqlc.New(tx)
	if err := s.ensureSetup(ctx, q, tenantID, by); err != nil {
		return uuid.Nil, "", err
	}
	type line struct {
		account uuid.UUID
		desc    string
		amount  int64
	}
	var lines []line
	var total int64
	for _, l := range b.Lines {
		if l.AmountMinor <= 0 {
			continue
		}
		id, err := s.systemAccount(ctx, q, tenantID, l.Key)
		if err != nil {
			return uuid.Nil, "", err
		}
		lines = append(lines, line{id, l.Description, l.AmountMinor})
		total += l.AmountMinor
	}
	if total == 0 {
		return uuid.Nil, "", nil
	}
	number, err := s.numbers.NextNumber(ctx, tx, tenantID, "bill", &b.BranchID)
	if err != nil {
		return uuid.Nil, "", err
	}
	id := uuid.Must(uuid.NewV7())
	now := s.clock.Now()
	vendor := b.VendorID
	if err := q.AxInsertBill(ctx, sqlc.AxInsertBillParams{ID: id, TenantID: tenantID, BranchID: b.BranchID, VendorID: &vendor,
		Number: number, BillDate: pgDate(b.On), Reference: trimPtr(&b.Reference), Memo: trimPtr(&b.Memo),
		TotalMinor: total, Status: "pending", SubmittedAt: &now, CreatedBy: by}); err != nil {
		return uuid.Nil, "", err
	}
	for i, l := range lines {
		desc := l.desc
		if err := q.AxInsertBillLine(ctx, sqlc.AxInsertBillLineParams{ID: uuid.Must(uuid.NewV7()), TenantID: tenantID,
			BillID: id, LineNo: int16(i + 1), AccountID: l.account, //nolint:gosec // a receipt has few lines
			Description: trimPtr(&desc), AmountMinor: l.amount}); err != nil {
			return uuid.Nil, "", err
		}
	}
	return id, number, audit.Write(ctx, tx, audit.Entry{TenantID: tenantID, ActorID: by, Action: "accounts.bill.raise",
		EntityType: "expense_bill", EntityID: &id, BranchID: &b.BranchID,
		After: map[string]any{"number": number, "total_minor": total, "status": "pending", "source_type": b.SourceType,
			"source_id": b.SourceID}}, audit.Meta{})
}
