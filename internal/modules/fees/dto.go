package fees

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// ── Requests ─────────────────────────────────────────────────────────────

type feeHeadRequest struct {
	Name         *string `json:"name" validate:"omitempty,min=2,max=80"`
	Code         *string `json:"code" validate:"omitempty,min=1,max=20"`
	Frequency    *string `json:"frequency" validate:"omitempty,oneof=one_time monthly quarterly term yearly"`
	IsRefundable *bool   `json:"is_refundable"`
	IsTaxable    *bool   `json:"is_taxable"`
	GLAccountID  *string `json:"gl_account_id" validate:"omitempty,max=36"`
	Sort         *int32  `json:"sort" validate:"omitempty,min=0,max=10000"`
}

type lineRequest struct {
	FeeHeadID        string  `json:"fee_head_id" validate:"required,uuid"`
	AmountMinor      int64   `json:"amount_minor" validate:"min=0,max=100000000000"`
	Frequency        *string `json:"frequency" validate:"omitempty,oneof=one_time monthly quarterly term yearly"` // defaults to the head's
	ApplicableMonths []int16 `json:"applicable_months" validate:"omitempty,max=12,dive,min=1,max=12"`
	DueDay           *int16  `json:"due_day" validate:"omitempty,min=1,max=28"`
}

type structureRequest struct {
	BranchID        string        `json:"branch_id" validate:"required,uuid"`
	AcademicYearID  string        `json:"academic_year_id" validate:"required,uuid"`
	ClassID         string        `json:"class_id" validate:"required,uuid"`
	StudentCategory *string       `json:"student_category" validate:"omitempty,max=40"`
	Name            string        `json:"name" validate:"required,min=2,max=120"`
	IsActive        *bool         `json:"is_active"`
	Lines           []lineRequest `json:"lines" validate:"max=50,dive"`
}

type structurePatch struct {
	Name            *string `json:"name" validate:"omitempty,min=2,max=120"`
	StudentCategory *string `json:"student_category" validate:"omitempty,max=40"` // "" = default structure
	IsActive        *bool   `json:"is_active"`
}

type linesRequest struct {
	Lines []lineRequest `json:"lines" validate:"max=50,dive"`
}

type installmentInput struct {
	Label   string      `json:"label" validate:"required,max=40"`
	DueDate string      `json:"due_date" validate:"required,datetime=2006-01-02"`
	Percent json.Number `json:"percent" validate:"required"`
}

type planRequest struct {
	Name         *string            `json:"name" validate:"omitempty,min=1,max=80"`
	IsDefault    *bool              `json:"is_default"`
	Installments []installmentInput `json:"installments" validate:"omitempty,min=1,max=24,dive"`
}

// ── Responses ────────────────────────────────────────────────────────────

// FeeHead is a kind of charge (tuition, transport …).
type FeeHead struct {
	ID           uuid.UUID  `json:"id"`
	Name         string     `json:"name"`
	Code         string     `json:"code"`
	Frequency    string     `json:"frequency"`
	IsRefundable bool       `json:"is_refundable"`
	IsTaxable    bool       `json:"is_taxable"`
	GLAccountID  *uuid.UUID `json:"gl_account_id"`
	Sort         int32      `json:"sort"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// StructureSummary is a row in the structure list.
type StructureSummary struct {
	ID              uuid.UUID `json:"id"`
	BranchID        uuid.UUID `json:"branch_id"`
	AcademicYearID  uuid.UUID `json:"academic_year_id"`
	ClassID         uuid.UUID `json:"class_id"`
	ClassName       string    `json:"class_name"`
	StudentCategory *string   `json:"student_category"`
	Name            string    `json:"name"`
	IsActive        bool      `json:"is_active"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
	LineCount       int32     `json:"line_count"`
}

// Line is one fee head in a structure.
type Line struct {
	ID               uuid.UUID `json:"id"`
	FeeHeadID        uuid.UUID `json:"fee_head_id"`
	FeeHeadName      string    `json:"fee_head_name"`
	FeeHeadCode      string    `json:"fee_head_code"`
	AmountMinor      int64     `json:"amount_minor"`
	Frequency        string    `json:"frequency"`
	ApplicableMonths []int16   `json:"applicable_months"`
	DueDay           *int16    `json:"due_day"`
	AnnualMinor      int64     `json:"annual_minor"` // amount × times charged in the year
}

// Installment is one part of a plan, with its share of the structure's yearly-billed lines.
type Installment struct {
	Seq         int         `json:"seq"`
	Label       string      `json:"label"`
	DueDate     string      `json:"due_date"`
	Percent     json.Number `json:"percent"`
	AmountMinor int64       `json:"amount_minor"`
}

// Plan is an installment plan.
type Plan struct {
	ID             uuid.UUID     `json:"id"`
	FeeStructureID uuid.UUID     `json:"fee_structure_id"`
	Name           string        `json:"name"`
	IsDefault      bool          `json:"is_default"`
	Installments   []Installment `json:"installments"`
	CreatedAt      time.Time     `json:"created_at"`
	UpdatedAt      time.Time     `json:"updated_at"`
}

// Structure is a fee structure with lines, totals and installment plans.
type Structure struct {
	StructureSummary
	Lines []Line `json:"lines"`
	// AnnualTotalMinor is the year's fees (what installment plans divide).
	AnnualTotalMinor int64  `json:"annual_total_minor"`
	Plans            []Plan `json:"installment_plans"`
}

// storedInstallment is the jsonb shape (percent kept as hundredths to avoid floats).
type storedInstallment struct {
	Seq       int    `json:"seq"`
	Label     string `json:"label"`
	DueDate   string `json:"due_date"`
	PercentBP int64  `json:"percent_hundredths"`
}
