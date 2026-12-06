package inventory

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
)

// School store sales (4.13, D074): saleable items sold to a student (or, for cash, anyone named) from a store.
// The stock leaves through an "issue" entry; the money is cash (Dr Cash / Cr Store sales) or a one-line
// invoice on the student's fee account.

const permSell = "inventory.sell"

// Ways a sale is paid.
const (
	PayCash      = "cash"
	PayFeeLedger = "fee_ledger"
)

var (
	errSale        = apperr.NotFound("Sale")
	errNotSaleable = apperr.Rule("not_saleable", "Only items marked for sale in the school store can be sold.")
	errNoPrice     = fieldErr("lines", "price", "Give a price for items without a sale price.")
	errBuyer       = fieldErr("student_id", "required", "Choose the student, or name the buyer for a cash sale.")
	errLedgerBuyer = fieldErr("student_id", "required", "Only a student's sale can go on the fee account.")
	errStudent     = fieldErr("student_id", "not_found", "Choose a student.")
)

// StoreCharge is a sale charged to a student's fee account.
type StoreCharge struct {
	StudentID   uuid.UUID
	SaleNo      string
	Description string
	AmountMinor int64
	On          time.Time
}

// Fees invoices store sales to the fee account (Fees, adapted in internal/app). A student with no enrollment to
// bill gets the fees module's not_enrolled error.
type Fees interface {
	ChargeStoreSale(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, by *uuid.UUID, c StoreCharge) (uuid.UUID, string, error)
}

// CashSale is a cash sale to post to the ledger.
type CashSale struct {
	BranchID, SaleID uuid.UUID
	On               time.Time
	Memo             string
	AmountMinor      int64
}

// Ledger posts cash sales (Accounts, adapted in internal/app).
type Ledger interface {
	PostCashSale(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, by *uuid.UUID, s CashSale) error
	// PostDepreciation posts a branch's depreciation for a month (D075).
	PostDepreciation(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, by *uuid.UUID, d Depreciation) error
}

// SaleLine is an item sold.
type SaleLine struct {
	LineNo         int16     `json:"line_no"`
	ItemID         uuid.UUID `json:"item_id"`
	ItemName       string    `json:"item_name"`
	UnitSymbol     string    `json:"unit_symbol"`
	Qty            float64   `json:"qty"`
	UnitPriceMinor int64     `json:"unit_price_minor"`
	AmountMinor    int64     `json:"amount_minor"`
}

// Sale is a store sale.
type Sale struct {
	ID            uuid.UUID  `json:"id"`
	BranchID      uuid.UUID  `json:"branch_id"`
	SaleNo        string     `json:"sale_no"`
	StoreID       uuid.UUID  `json:"store_id"`
	StoreName     string     `json:"store_name"`
	StudentID     *uuid.UUID `json:"student_id"`
	BuyerName     string     `json:"buyer_name"`
	AdmissionNo   string     `json:"admission_no"`
	SaleDate      Date       `json:"sale_date"`
	Payment       string     `json:"payment"`
	TotalMinor    int64      `json:"total_minor"`
	EntryID       uuid.UUID  `json:"entry_id"`
	EntryNo       string     `json:"entry_no"`
	InvoiceID     *uuid.UUID `json:"invoice_id"`
	InvoiceNo     string     `json:"invoice_no"`
	Notes         string     `json:"notes"`
	CreatedByName string     `json:"created_by_name"`
	CreatedAt     time.Time  `json:"created_at"`
	LineCount     int32      `json:"line_count"`
	Lines         []SaleLine `json:"lines,omitempty"`
}

// MyPurchase is a child's store purchase, for families.
type MyPurchase struct {
	ID          uuid.UUID `json:"id"`
	SaleNo      string    `json:"sale_no"`
	StudentID   uuid.UUID `json:"student_id"`
	StudentName string    `json:"student_name"`
	SaleDate    Date      `json:"sale_date"`
	Payment     string    `json:"payment"`
	TotalMinor  int64     `json:"total_minor"`
	InvoiceNo   string    `json:"invoice_no"`
}

type saleLineRequest struct {
	ItemID         string  `json:"item_id" validate:"required,uuid"`
	Qty            float64 `json:"qty" validate:"gt=0,max=999999999"`
	UnitPriceMinor *int64  `json:"unit_price_minor" validate:"omitempty,min=0"`
}

type saleRequest struct {
	StoreID   string            `json:"store_id" validate:"required,uuid"`
	StudentID *string           `json:"student_id" validate:"omitempty,uuid"`
	BuyerName *string           `json:"buyer_name" validate:"omitempty,max=120"`
	SaleDate  string            `json:"sale_date" validate:"required,datetime=2006-01-02"`
	Payment   string            `json:"payment" validate:"required,oneof=cash fee_ledger"`
	Notes     *string           `json:"notes" validate:"omitempty,max=500"`
	Lines     []saleLineRequest `json:"lines" validate:"required,min=1,max=50,dive"`
}

// SaleFilter narrows the sales list.
type SaleFilter struct {
	StudentID, StoreID *uuid.UUID
	Payment, Q         string
	From, To           *time.Time
}

// lineAmount is a line's amount: quantity (thousandths) × unit price, rounded.
func lineAmount(dm, price int64) int64 { return divRound(dm*price, 1000) }
