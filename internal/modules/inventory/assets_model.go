package inventory

import (
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
)

// Fixed assets (4.14, D075): tagged assets per branch with cost, salvage and useful life, placed in a room and/or
// with an employee (every change kept as a move), depreciated straight-line from the month after purchase and
// posted monthly (Dr Depreciation / Cr Accumulated depreciation), and disposed of.

const permAssets = "inventory.assets"

// Asset statuses.
const (
	AssetInUse    = "in_use"
	AssetInStore  = "in_store"
	AssetRepair   = "under_repair"
	AssetDisposed = "disposed"
)

// Depreciation methods.
const (
	StraightLine = "straight_line"
	NoDepr       = "none"
)

var (
	errAsset         = apperr.NotFound("Asset")
	errAssetDisposed = apperr.Conflict("asset_disposed", "This asset has been disposed of.")
	errDepreciated   = apperr.Rule("depreciated", "Depreciation has been posted, so cost, salvage, life and purchase date are fixed.")
	errLife          = fieldErr("useful_life_months", "required", "Give the useful life in months for straight-line depreciation.")
	errSalvage       = fieldErr("salvage_minor", "above_cost", "The salvage value can't be more than the cost.")
	errRoom          = fieldErr("room_id", "not_found", "Choose a room at the asset's branch.")
	errHolder        = fieldErr("employee_id", "invalid", "Choose a current employee of the asset's branch.")
	errDisposeDate   = fieldErr("disposed_on", "invalid", "The disposal date must be after the purchase and not in the future.")
	errRunMonth      = fieldErr("month", "future", "Depreciation can only be run up to the current month.")
)

// Depreciation is a run's posting to the ledger for a branch.
type Depreciation struct {
	BranchID    uuid.UUID
	Month       time.Time // first day
	AmountMinor int64
}

// Asset is a fixed asset.
type Asset struct {
	ID                 uuid.UUID   `json:"id"`
	BranchID           uuid.UUID   `json:"branch_id"`
	BranchName         string      `json:"branch_name"`
	AssetTag           string      `json:"asset_tag"`
	Name               string      `json:"name"`
	Category           string      `json:"category"`
	SerialNo           string      `json:"serial_no"`
	VendorID           *uuid.UUID  `json:"vendor_id"`
	VendorName         string      `json:"vendor_name"`
	PurchaseDate       Date        `json:"purchase_date"`
	CostMinor          int64       `json:"cost_minor"`
	SalvageMinor       int64       `json:"salvage_minor"`
	DepreciationMethod string      `json:"depreciation_method"`
	UsefulLifeMonths   *int32      `json:"useful_life_months"`
	MonthlyMinor       int64       `json:"monthly_minor"`
	DepreciatedMinor   int64       `json:"depreciated_minor"`
	BookValueMinor     int64       `json:"book_value_minor"`
	DepreciatedThrough *Date       `json:"depreciated_through"`
	RoomID             *uuid.UUID  `json:"room_id"`
	RoomName           string      `json:"room_name"`
	EmployeeID         *uuid.UUID  `json:"employee_id"`
	EmployeeName       string      `json:"employee_name"`
	Status             string      `json:"status"`
	DisposedOn         *Date       `json:"disposed_on"`
	DisposalValueMinor *int64      `json:"disposal_value_minor"`
	DisposalNote       string      `json:"disposal_note"`
	Notes              string      `json:"notes"`
	CreatedAt          time.Time   `json:"created_at"`
	Moves              []AssetMove `json:"moves,omitempty"`
	Schedule           []DeprMonth `json:"schedule,omitempty"`
}

// AssetMove is a change of place, holder or status.
type AssetMove struct {
	ID            uuid.UUID `json:"id"`
	MovedOn       Date      `json:"moved_on"`
	Status        string    `json:"status"`
	RoomName      string    `json:"room_name"`
	EmployeeName  string    `json:"employee_name"`
	Note          string    `json:"note"`
	CreatedByName string    `json:"created_by_name"`
	CreatedAt     time.Time `json:"created_at"`
}

// DeprMonth is a month of the depreciation schedule, posted or still to come.
type DeprMonth struct {
	Month       Date  `json:"month"`
	AmountMinor int64 `json:"amount_minor"`
	Posted      bool  `json:"posted"`
	BookMinor   int64 `json:"book_value_minor"`
}

// DepreciationRun is what a run posted.
type DepreciationRun struct {
	Month       Date  `json:"month"`
	Assets      int   `json:"assets"`
	Months      int   `json:"months"`
	AmountMinor int64 `json:"amount_minor"`
}

type assetRequest struct {
	BranchID           string  `json:"branch_id" validate:"required,uuid"`
	Name               string  `json:"name" validate:"required,max=120"`
	Category           string  `json:"category" validate:"required,max=60"`
	SerialNo           *string `json:"serial_no" validate:"omitempty,max=80"`
	VendorID           *string `json:"vendor_id" validate:"omitempty,uuid"`
	PurchaseDate       string  `json:"purchase_date" validate:"required,datetime=2006-01-02"`
	CostMinor          int64   `json:"cost_minor" validate:"min=1"`
	SalvageMinor       int64   `json:"salvage_minor" validate:"min=0"`
	DepreciationMethod string  `json:"depreciation_method" validate:"required,oneof=straight_line none"`
	UsefulLifeMonths   *int32  `json:"useful_life_months" validate:"omitempty,min=1,max=600"`
	RoomID             *string `json:"room_id" validate:"omitempty,uuid"`
	EmployeeID         *string `json:"employee_id" validate:"omitempty,uuid"`
	Status             string  `json:"status" validate:"omitempty,oneof=in_use in_store under_repair"`
	Notes              *string `json:"notes" validate:"omitempty,max=500"`
}

type moveRequest struct {
	MovedOn    string  `json:"moved_on" validate:"required,datetime=2006-01-02"`
	Status     string  `json:"status" validate:"required,oneof=in_use in_store under_repair"`
	RoomID     *string `json:"room_id" validate:"omitempty,uuid"`
	EmployeeID *string `json:"employee_id" validate:"omitempty,uuid"`
	Note       *string `json:"note" validate:"omitempty,max=300"`
}

type disposeRequest struct {
	DisposedOn         string  `json:"disposed_on" validate:"required,datetime=2006-01-02"`
	DisposalValueMinor *int64  `json:"disposal_value_minor" validate:"omitempty,min=0"`
	Note               *string `json:"note" validate:"omitempty,max=300"`
}

type runRequest struct {
	Month string `json:"month" validate:"required,datetime=2006-01"`
}

// AssetFilter narrows the register. Status "active" means anything not disposed.
type AssetFilter struct {
	BranchID, RoomID, EmployeeID *uuid.UUID
	Category, Status, Q          string
}

// ── Straight-line depreciation (pure) ──

// firstOf is the first day of t's month.
func firstOf(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC) }

// deprStart is the first month charged: the month after purchase.
func deprStart(purchase time.Time) time.Time { return firstOf(purchase).AddDate(0, 1, 0) }

// monthlyCharge is month n's (0-based) charge of a life: an even share, the last month taking the remainder so
// the total is exactly cost − salvage.
func monthlyCharge(depreciable int64, life, n int) int64 {
	if life <= 0 || n < 0 || n >= life || depreciable <= 0 {
		return 0
	}
	base := depreciable / int64(life)
	if n == life-1 {
		return depreciable - base*int64(life-1)
	}
	return base
}

// dueMonths lists the months still to charge after done of them, through upTo's month, stopping before a
// disposal month and at the end of life.
func dueMonths(purchase time.Time, life, done int, upTo time.Time, disposed *time.Time) []time.Time {
	var out []time.Time
	start, last := deprStart(purchase), firstOf(upTo)
	for n := done; n < life; n++ {
		m := start.AddDate(0, n, 0)
		if m.After(last) || disposed != nil && !m.Before(firstOf(*disposed)) {
			break
		}
		out = append(out, m)
	}
	return out
}
