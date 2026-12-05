package fees

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// GeneralLedger posts fee events to the general ledger (accounts module, D053) inside the fee transaction.
type GeneralLedger interface {
	PostFees(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, by *uuid.UUID, e GLEntry) error
	// ReverseFees mirrors the latest posting of origType for sourceID (nothing when there is none).
	ReverseFees(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, by *uuid.UUID, origType string, sourceID uuid.UUID,
		sourceType string, at time.Time, memo string) error
}

// GLEntry is a balanced posting by system account key; give On (a local day) or At (an instant).
type GLEntry struct {
	BranchID   uuid.UUID
	On         time.Time
	At         *time.Time
	SourceType string
	SourceID   *uuid.UUID
	Memo       string
	Lines      []GLLine
}

// GLLine is one side of a posting.
type GLLine struct {
	Key         string
	DebitMinor  int64
	CreditMinor int64
}

// System account keys (accounts module) the fee postings use.
const (
	acctCash       = "cash"
	acctBank       = "bank"
	acctReceivable = "fees_receivable"
	acctAdvances   = "fee_advances"
	acctFeeIncome  = "fee_income"
	acctFineIncome = "fine_income"
	acctDiscounts  = "fee_discounts"
	srcInvoice     = "fee_invoice"
	srcPayment     = "fee_payment"
	srcPaymentUndo = "fee_reversal"
	srcCreditApply = "fee_credit"
	modeCash       = "cash"
	modeAdjustment = "adjustment"
)

func dr(key string, amt int64) GLLine { return GLLine{Key: key, DebitMinor: amt} }
func cr(key string, amt int64) GLLine { return GLLine{Key: key, CreditMinor: amt} }

func (s *Service) post(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, by *uuid.UUID, e GLEntry) error {
	if s.ledger == nil {
		return nil
	}
	return s.ledger.PostFees(ctx, tx, tenantID, by, e)
}

// postIssue: the invoice is receivable at its net, its discounts are an expense, its gross is fee income; an advance
// used on it moves from advances to the receivable.
func (s *Service) postIssue(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, by *uuid.UUID, branchID, id uuid.UUID,
	number, label string, issue time.Time, t Totals, credit int64) error {
	err := s.post(ctx, tx, tenantID, by, GLEntry{BranchID: branchID, On: issue, SourceType: srcInvoice, SourceID: &id,
		Memo: "Invoice " + number + " · " + label, Lines: []GLLine{
			dr(acctReceivable, t.NetMinor), dr(acctDiscounts, t.DiscountMinor), cr(acctFeeIncome, t.GrossMinor)}})
	if err != nil || credit == 0 {
		return err
	}
	return s.post(ctx, tx, tenantID, by, GLEntry{BranchID: branchID, On: issue, SourceType: srcCreditApply, SourceID: &id,
		Memo: "Advance applied to " + number, Lines: []GLLine{dr(acctAdvances, credit), cr(acctReceivable, credit)}})
}

// paymentAccount is where money received in a mode lands: the till for cash, the bank for the rest, and a write-off
// for an adjustment (no money changes hands).
func paymentAccount(mode string) string {
	switch mode {
	case modeCash:
		return acctCash
	case modeAdjustment:
		return acctDiscounts
	}
	return acctBank
}
