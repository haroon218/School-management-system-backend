package inventory

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
)

// Inventory (M19, 4.12a, D072): items in units and categories, stores per branch, and stock entries that
// move items in, out and between stores. Each store × item keeps a balance at moving average cost.

const (
	permView   = "inventory.view"
	permManage = "inventory.manage"
	permStock  = "inventory.stock"
)

// Entry types.
const (
	TypeReceive  = "receive"
	TypeIssue    = "issue"
	TypeTransfer = "transfer"
	TypeAdjust   = "adjust"
	TypeReturn   = "return"
)

var (
	errCategory       = apperr.NotFound("Category")
	errUnit           = apperr.NotFound("Unit")
	errItem           = apperr.NotFound("Item")
	errStore          = apperr.NotFound("Store")
	errEntry          = apperr.NotFound("Stock entry")
	errCategoryTaken  = apperr.Conflict("duplicate_category", "A category with this name already exists.")
	errUnitTaken      = apperr.Conflict("duplicate_unit", "A unit with this name already exists.")
	errItemTaken      = apperr.Conflict("duplicate_item", "An item with this name already exists.")
	errSkuTaken       = apperr.Conflict("duplicate_sku", "Another item already has this SKU.")
	errStoreTaken     = apperr.Conflict("duplicate_store", "A store with this name already exists at the branch.")
	errCategoryUsed   = apperr.Conflict("category_in_use", "Items use this category; archive it instead.")
	errUnitUsed       = apperr.Conflict("unit_in_use", "Items are counted in this unit.")
	errItemUsed       = apperr.Conflict("item_in_use", "This item has stock history; archive it instead.")
	errStoreUsed      = apperr.Conflict("store_in_use", "This store has stock history; archive it instead.")
	errInStock        = apperr.Rule("in_stock", "There is still stock; issue or adjust it to zero first.")
	errFractions      = apperr.Rule("fractions_in_use", "Some stock in this unit is fractional, so it must allow decimals.")
	errInactive       = apperr.Rule("inactive", "The item or store is archived.")
	errWholeOnly      = apperr.Rule("whole_units", "This item is counted in whole units.")
	errInsufficient   = apperr.Rule("insufficient_stock", "There isn't enough stock in the store for this.")
	errFutureDate     = fieldErr("entry_date", "future", "The date can't be in the future.")
	errDuplicateLine  = fieldErr("lines", "duplicate", "Each item can appear only once.")
	errIssuedTo       = fieldErr("issued_to", "required", "Say who the stock was issued to.")
	errAdjustReason   = fieldErr("notes", "required", "Say why the stock is being adjusted.")
	errTransferTarget = fieldErr("to_store_id", "required", "Choose a different store to move the stock to.")
	errKeeper         = fieldErr("keeper_employee_id", "invalid", "Choose a current employee of the store's branch.")
	errQty            = fieldErr("lines", "qty", "Quantities must be more than zero (adjustments can't be zero).")
)

func fieldErr(field, code, msg string) error {
	return apperr.Validation([]apperr.FieldError{{Field: field, Code: code, Message: msg}})
}

func trimPtr(s *string) *string {
	if s == nil {
		return nil
	}
	t := strings.TrimSpace(*s)
	if t == "" {
		return nil
	}
	return &t
}

func squeeze(s string) string { return strings.Join(strings.Fields(s), " ") }

// Date is a calendar date written as YYYY-MM-DD.
type Date struct{ time.Time }

// MarshalJSON writes YYYY-MM-DD.
func (d Date) MarshalJSON() ([]byte, error) { return json.Marshal(d.Format(time.DateOnly)) }

// Numbers gives stock entries their STK- numbers (School Setup, adapted in internal/app).
type Numbers interface {
	NextNumber(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, kind string, branchID *uuid.UUID) (string, error)
}

// ── Masters ──

// Category groups items.
type Category struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	Active bool      `json:"active"`
	Items  int32     `json:"items"`
}

type categoryRequest struct {
	Name   string `json:"name" validate:"required,max=80"`
	Active *bool  `json:"active"`
}

// Unit is what an item is counted in.
type Unit struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	Symbol   string    `json:"symbol"`
	Decimals bool      `json:"decimals"`
	Items    int32     `json:"items"`
}

type unitRequest struct {
	Name     string `json:"name" validate:"required,max=40"`
	Symbol   string `json:"symbol" validate:"required,max=12"`
	Decimals bool   `json:"decimals"`
}

// DefaultUnits are offered on an empty list.
var DefaultUnits = []unitRequest{
	{"Piece", "pcs", false}, {"Box", "box", false}, {"Packet", "pkt", false}, {"Ream", "ream", false},
	{"Set", "set", false}, {"Dozen", "doz", false}, {"Kilogram", "kg", true}, {"Litre", "L", true}, {"Metre", "m", true},
}

// Item is something the school keeps in stock.
type Item struct {
	ID             uuid.UUID  `json:"id"`
	CategoryID     *uuid.UUID `json:"category_id"`
	CategoryName   string     `json:"category_name"`
	UnitID         uuid.UUID  `json:"unit_id"`
	UnitName       string     `json:"unit_name"`
	UnitSymbol     string     `json:"unit_symbol"`
	Decimals       bool       `json:"decimals"`
	Name           string     `json:"name"`
	SKU            string     `json:"sku"`
	Description    string     `json:"description"`
	ReorderLevel   *float64   `json:"reorder_level"`
	IsSaleable     bool       `json:"is_saleable"`
	SalePriceMinor *int64     `json:"sale_price_minor"`
	Active         bool       `json:"active"`
	Qty            float64    `json:"qty"`
	ValueMinor     int64      `json:"value_minor"`
	Low            bool       `json:"low"`
	CreatedAt      time.Time  `json:"created_at"`
}

type itemRequest struct {
	CategoryID     *string  `json:"category_id" validate:"omitempty,uuid"`
	UnitID         string   `json:"unit_id" validate:"required,uuid"`
	Name           string   `json:"name" validate:"required,max=120"`
	SKU            *string  `json:"sku" validate:"omitempty,max=40"`
	Description    *string  `json:"description" validate:"omitempty,max=500"`
	ReorderLevel   *float64 `json:"reorder_level" validate:"omitempty,min=0,max=999999999"`
	IsSaleable     bool     `json:"is_saleable"`
	SalePriceMinor *int64   `json:"sale_price_minor" validate:"omitempty,min=0"`
	Active         *bool    `json:"active"`
}

// ItemFilter narrows the item list.
type ItemFilter struct {
	CategoryID, StoreID *uuid.UUID
	Q                   string
	Archived, Saleable  bool
	Low                 bool
}

// Store is a place stock is kept, at a branch.
type Store struct {
	ID         uuid.UUID  `json:"id"`
	BranchID   uuid.UUID  `json:"branch_id"`
	BranchName string     `json:"branch_name"`
	Name       string     `json:"name"`
	Location   string     `json:"location"`
	KeeperID   *uuid.UUID `json:"keeper_employee_id"`
	KeeperName string     `json:"keeper_name"`
	Active     bool       `json:"active"`
	Items      int32      `json:"items"`
	ValueMinor int64      `json:"value_minor"`
}

type storeRequest struct {
	BranchID string  `json:"branch_id" validate:"required,uuid"`
	Name     string  `json:"name" validate:"required,max=80"`
	Location *string `json:"location" validate:"omitempty,max=200"`
	KeeperID *string `json:"keeper_employee_id" validate:"omitempty,uuid"`
	Active   *bool   `json:"active"`
}

// ── Stock ──

// Entry is a stock document: one store (two for a transfer), one date, several items.
type Entry struct {
	ID                 uuid.UUID  `json:"id"`
	BranchID           uuid.UUID  `json:"branch_id"`
	EntryNo            string     `json:"entry_no"`
	Type               string     `json:"type"`
	StoreID            uuid.UUID  `json:"store_id"`
	StoreName          string     `json:"store_name"`
	ToStoreID          *uuid.UUID `json:"to_store_id"`
	ToStoreName        string     `json:"to_store_name"`
	EntryDate          Date       `json:"entry_date"`
	IssuedToEmployeeID *uuid.UUID `json:"issued_to_employee_id"`
	IssuedTo           string     `json:"issued_to"`
	Reference          string     `json:"reference"`
	Notes              string     `json:"notes"`
	CreatedByName      string     `json:"created_by_name"`
	CreatedAt          time.Time  `json:"created_at"`
	LineCount          int32      `json:"line_count"`
	ValueMinor         int64      `json:"value_minor"`
	Lines              []Line     `json:"lines,omitempty"`
}

// Line is one item of an entry, as it moved in or out of the entry's (first) store.
type Line struct {
	ItemID        uuid.UUID `json:"item_id"`
	ItemName      string    `json:"item_name"`
	UnitSymbol    string    `json:"unit_symbol"`
	Qty           float64   `json:"qty"`
	UnitCostMinor int64     `json:"unit_cost_minor"`
	ValueMinor    int64     `json:"value_minor"`
}

type lineRequest struct {
	ItemID        string  `json:"item_id" validate:"required,uuid"`
	Qty           float64 `json:"qty" validate:"min=-999999999,max=999999999"`
	UnitCostMinor *int64  `json:"unit_cost_minor" validate:"omitempty,min=0"`
}

type entryRequest struct {
	Type               string        `json:"type" validate:"required,oneof=receive issue transfer adjust return"`
	StoreID            string        `json:"store_id" validate:"required,uuid"`
	ToStoreID          *string       `json:"to_store_id" validate:"omitempty,uuid"`
	EntryDate          string        `json:"entry_date" validate:"required,datetime=2006-01-02"`
	IssuedToEmployeeID *string       `json:"issued_to_employee_id" validate:"omitempty,uuid"`
	IssuedTo           *string       `json:"issued_to" validate:"omitempty,max=120"`
	Reference          *string       `json:"reference" validate:"omitempty,max=80"`
	Notes              *string       `json:"notes" validate:"omitempty,max=500"`
	Lines              []lineRequest `json:"lines" validate:"required,min=1,max=100,dive"`
}

// EntryFilter narrows the entry list.
type EntryFilter struct {
	StoreID  *uuid.UUID
	Type, Q  string
	From, To *time.Time
}

// Balance is what a store holds of an item.
type Balance struct {
	StoreID      uuid.UUID `json:"store_id"`
	StoreName    string    `json:"store_name"`
	ItemID       uuid.UUID `json:"item_id"`
	ItemName     string    `json:"item_name"`
	SKU          string    `json:"sku"`
	CategoryName string    `json:"category_name"`
	UnitSymbol   string    `json:"unit_symbol"`
	Qty          float64   `json:"qty"`
	ValueMinor   int64     `json:"value_minor"`
	AvgCostMinor int64     `json:"avg_cost_minor"`
	Low          bool      `json:"low"`
}

// Movement is one line of an item's stock card.
type Movement struct {
	ID            uuid.UUID `json:"id"`
	EntryID       uuid.UUID `json:"entry_id"`
	EntryNo       string    `json:"entry_no"`
	Type          string    `json:"type"`
	StoreID       uuid.UUID `json:"store_id"`
	StoreName     string    `json:"store_name"`
	Date          Date      `json:"date"`
	Qty           float64   `json:"qty"`
	UnitCostMinor int64     `json:"unit_cost_minor"`
	ValueMinor    int64     `json:"value_minor"`
	BalanceQty    float64   `json:"balance_qty"`
	IssuedTo      string    `json:"issued_to"`
	Reference     string    `json:"reference"`
	CreatedAt     time.Time `json:"created_at"`
}

// ── Moving average (pure) ──

// milli turns a quantity into thousandths.
func milli(q float64) int64 { return int64(math.Round(q * 1000)) }

func fromMilli(m int64) float64 { return float64(m) / 1000 }

// whole says whether a quantity has no fractional part (to the thousandth).
func whole(q float64) bool { return milli(q)%1000 == 0 }

// divRound is a/b rounded half away from zero (b > 0).
func divRound(a, b int64) int64 {
	if a < 0 {
		return -divRound(-a, b)
	}
	return (a + b/2) / b
}

// stockState is a store's balance of an item.
type stockState struct {
	Milli int64 // quantity in thousandths
	Value int64 // minor units
}

// avgCost is the moving average cost per whole unit.
func (s stockState) avgCost() int64 {
	if s.Milli <= 0 {
		return 0
	}
	return divRound(s.Value*1000, s.Milli)
}

// move applies a signed quantity (thousandths). Inbound uses cost when given, else the average; outbound
// takes value at the average (all of it when the store is emptied). It returns the new state, the
// signed value moved and the unit cost.
func move(s stockState, dm int64, cost *int64) (stockState, int64, int64, error) {
	if dm > 0 {
		c := s.avgCost()
		if cost != nil {
			c = *cost
		}
		v := divRound(dm*c, 1000)
		return stockState{s.Milli + dm, s.Value + v}, v, c, nil
	}
	out := -dm
	if out > s.Milli {
		return s, 0, 0, errInsufficient
	}
	v := s.Value
	if out < s.Milli {
		v = divRound(s.Value*out, s.Milli)
	}
	return stockState{s.Milli - out, s.Value - v}, -v, divRound(v*1000, out), nil
}

// low says whether stock has fallen to the reorder level.
func low(qty float64, level *float64) bool { return level != nil && milli(qty) <= milli(*level) }
