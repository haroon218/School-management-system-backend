package inventory

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
)

// Purchase orders (4.12b, D073): draft → ordered → partial → received, or cancelled before anything
// arrives, or closed short once part has arrived. Each goods receipt is a "receive" stock entry tied to the
// order that raises a pending vendor bill for its value (Dr Inventory / Cr Accounts payable on approval).

const permPurchase = "inventory.purchase"

// Purchase order statuses.
const (
	PODraft     = "draft"
	POOrdered   = "ordered"
	POPartial   = "partial"
	POReceived  = "received"
	POClosed    = "closed"
	POCancelled = "cancelled"
)

var (
	errPO           = apperr.NotFound("Purchase order")
	errVendor       = fieldErr("vendor_id", "not_found", "Choose an active vendor.")
	errPOState      = apperr.Conflict("po_state", "The purchase order can't do that now; refresh to see where it is.")
	errNotOnOrder   = fieldErr("lines", "not_on_order", "Receive only items on the order.")
	errOverReceipt  = apperr.Rule("over_receipt", "That's more than is still to come on the order.")
	errBeforeOrder  = fieldErr("received_on", "before_order", "Goods can't arrive before the order date.")
	errExpectedDate = fieldErr("expected_date", "before_order", "The expected date can't be before the order date.")
)

// PurchaseBillLine is one received item on the bill a receipt raises.
type PurchaseBillLine struct {
	Description string
	AmountMinor int64
}

// PurchaseBill is the vendor bill for a goods receipt.
type PurchaseBill struct {
	BranchID, VendorID, OrderID uuid.UUID
	On                          time.Time
	Reference, Memo             string
	Lines                       []PurchaseBillLine
}

// Bills raises vendor bills in Accounts (M14), adapted in internal/app.
type Bills interface {
	RaisePurchaseBill(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, by *uuid.UUID, b PurchaseBill) (uuid.UUID, string, error)
}

// Vendor is a supplier to order from.
type Vendor struct {
	ID    uuid.UUID `json:"id"`
	Name  string    `json:"name"`
	Phone string    `json:"phone"`
}

// POLine is an item on an order.
type POLine struct {
	LineNo        int16     `json:"line_no"`
	ItemID        uuid.UUID `json:"item_id"`
	ItemName      string    `json:"item_name"`
	UnitSymbol    string    `json:"unit_symbol"`
	Decimals      bool      `json:"decimals"`
	Qty           float64   `json:"qty"`
	UnitCostMinor int64     `json:"unit_cost_minor"`
	ValueMinor    int64     `json:"value_minor"`
	ReceivedQty   float64   `json:"received_qty"`
	PendingQty    float64   `json:"pending_qty"`
}

// Receipt is goods received against an order.
type Receipt struct {
	EntryID       uuid.UUID  `json:"entry_id"`
	EntryNo       string     `json:"entry_no"`
	ReceivedOn    Date       `json:"received_on"`
	Reference     string     `json:"reference"`
	ValueMinor    int64      `json:"value_minor"`
	BillID        *uuid.UUID `json:"bill_id"`
	BillNumber    string     `json:"bill_number"`
	BillStatus    string     `json:"bill_status"`
	CreatedByName string     `json:"created_by_name"`
	CreatedAt     time.Time  `json:"created_at"`
}

// PurchaseOrder is an order to a vendor.
type PurchaseOrder struct {
	ID            uuid.UUID  `json:"id"`
	BranchID      uuid.UUID  `json:"branch_id"`
	PONo          string     `json:"po_no"`
	VendorID      uuid.UUID  `json:"vendor_id"`
	VendorName    string     `json:"vendor_name"`
	StoreID       uuid.UUID  `json:"store_id"`
	StoreName     string     `json:"store_name"`
	OrderDate     Date       `json:"order_date"`
	ExpectedDate  *Date      `json:"expected_date"`
	Status        string     `json:"status"`
	Notes         string     `json:"notes"`
	CreatedByName string     `json:"created_by_name"`
	OrderedAt     *time.Time `json:"ordered_at"`
	ClosedAt      *time.Time `json:"closed_at"`
	CreatedAt     time.Time  `json:"created_at"`
	LineCount     int32      `json:"line_count"`
	TotalMinor    int64      `json:"total_minor"`
	ReceivedMinor int64      `json:"received_minor"`
	Lines         []POLine   `json:"lines,omitempty"`
	Receipts      []Receipt  `json:"receipts,omitempty"`
}

type poLineRequest struct {
	ItemID        string  `json:"item_id" validate:"required,uuid"`
	Qty           float64 `json:"qty" validate:"gt=0,max=999999999"`
	UnitCostMinor int64   `json:"unit_cost_minor" validate:"min=0"`
}

type poRequest struct {
	VendorID     string          `json:"vendor_id" validate:"required,uuid"`
	StoreID      string          `json:"store_id" validate:"required,uuid"`
	OrderDate    string          `json:"order_date" validate:"required,datetime=2006-01-02"`
	ExpectedDate *string         `json:"expected_date" validate:"omitempty,datetime=2006-01-02"`
	Notes        *string         `json:"notes" validate:"omitempty,max=500"`
	Lines        []poLineRequest `json:"lines" validate:"required,min=1,max=100,dive"`
	// Place sends the order to the vendor straight away.
	Place bool `json:"place"`
}

type receiveLineRequest struct {
	ItemID        string  `json:"item_id" validate:"required,uuid"`
	Qty           float64 `json:"qty" validate:"gt=0,max=999999999"`
	UnitCostMinor *int64  `json:"unit_cost_minor" validate:"omitempty,min=0"`
}

type receiveRequest struct {
	ReceivedOn string               `json:"received_on" validate:"required,datetime=2006-01-02"`
	Reference  *string              `json:"reference" validate:"omitempty,max=80"`
	Notes      *string              `json:"notes" validate:"omitempty,max=500"`
	Lines      []receiveLineRequest `json:"lines" validate:"required,min=1,max=100,dive"`
}

// POFilter narrows the order list. Status "open" means ordered or partly received.
type POFilter struct {
	VendorID, StoreID *uuid.UUID
	Status, Q         string
}

// receivedStatus is where an order stands from its lines' ordered and received thousandths.
func receivedStatus(ordered, received []int64) string {
	some, all := false, true
	for i := range ordered {
		if received[i] > 0 {
			some = true
		}
		if received[i] < ordered[i] {
			all = false
		}
	}
	switch {
	case all:
		return POReceived
	case some:
		return POPartial
	}
	return POOrdered
}
