package payroll

import (
	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
)

// Component is a salary component as the calculator sees it.
type Component struct {
	ID       uuid.UUID
	Code     string
	Name     string
	Kind     string // earning | deduction
	Calc     string // fixed | percent_of_basic
	RateBp   int32  // percent_of_basic: basis points (4500 = 45 %)
	IsBasic  bool
	Taxable  bool
	Sort     int32
	IsActive bool
}

// StructureLine is one component in a structure: a fixed amount (optional, may come per employee) or a rate override.
type StructureLine struct {
	ComponentID uuid.UUID
	AmountMinor *int64
	RateBp      *int32
}

// Line is one computed amount on a salary.
type Line struct {
	ComponentID uuid.UUID `json:"component_id"`
	Code        string    `json:"code"`
	Name        string    `json:"name"`
	Kind        string    `json:"kind"`
	Taxable     bool      `json:"is_taxable"`
	AmountMinor int64     `json:"amount_minor"`
	// RateBp is set for percent-of-basic lines.
	RateBp *int32 `json:"rate_bp,omitempty"`
	// RefID links a one-time line to its payroll adjustment (P1, D105).
	RefID *uuid.UUID `json:"ref_id,omitempty"`
}

// Breakdown is a computed monthly salary.
type Breakdown struct {
	Lines           []Line `json:"lines"`
	GrossMinor      int64  `json:"gross_minor"`
	DeductionsMinor int64  `json:"deductions_minor"`
	NetMinor        int64  `json:"net_minor"`
}

// percentOf rounds basic × rate half up to the minor unit, in integers.
func percentOf(basic int64, rateBp int32) int64 {
	return (basic*int64(rateBp) + 5000) / 10000
}

// Compute builds a salary from components (in display order), a structure's lines and per-employee amounts for
// fixed components. Fixed components need an amount from the employee or the structure; percent components use the
// structure's rate override or the component's rate.
func Compute(components []Component, lines []StructureLine, amounts map[uuid.UUID]int64) (Breakdown, error) {
	byComp := make(map[uuid.UUID]StructureLine, len(lines))
	for _, l := range lines {
		byComp[l.ComponentID] = l
	}
	for id := range amounts {
		if _, ok := byComp[id]; !ok {
			return Breakdown{}, apperr.Rule("amount_not_in_structure", "An amount was given for a component that isn't in the structure.")
		}
	}
	var basic int64
	hasBasic := false
	for _, c := range components {
		if l, ok := byComp[c.ID]; ok && c.IsBasic {
			v, err := fixedAmount(c, l, amounts)
			if err != nil {
				return Breakdown{}, err
			}
			basic, hasBasic = v, true
		}
	}
	if !hasBasic {
		return Breakdown{}, apperr.Rule("no_basic", "The structure needs the basic salary component.")
	}
	var b Breakdown
	for _, c := range components {
		l, ok := byComp[c.ID]
		if !ok {
			continue
		}
		line := Line{ComponentID: c.ID, Code: c.Code, Name: c.Name, Kind: c.Kind, Taxable: c.Taxable}
		switch c.Calc {
		case "percent_of_basic":
			if _, given := amounts[c.ID]; given {
				return Breakdown{}, apperr.Rule("amount_not_fixed", c.Name+" is a percentage of basic; it can't take an amount.")
			}
			rate := c.RateBp
			if l.RateBp != nil {
				rate = *l.RateBp
			}
			line.RateBp = &rate
			line.AmountMinor = percentOf(basic, rate)
		default:
			v, err := fixedAmount(c, l, amounts)
			if err != nil {
				return Breakdown{}, err
			}
			line.AmountMinor = v
		}
		if c.Kind == "deduction" {
			b.DeductionsMinor += line.AmountMinor
		} else {
			b.GrossMinor += line.AmountMinor
		}
		b.Lines = append(b.Lines, line)
	}
	b.NetMinor = b.GrossMinor - b.DeductionsMinor
	if b.NetMinor < 0 {
		return Breakdown{}, apperr.Rule("negative_net", "Deductions are more than the gross salary.")
	}
	return b, nil
}

func fixedAmount(c Component, l StructureLine, amounts map[uuid.UUID]int64) (int64, error) {
	if v, ok := amounts[c.ID]; ok {
		if v < 0 {
			return 0, apperr.Rule("negative_amount", c.Name+" can't be negative.")
		}
		return v, nil
	}
	if l.AmountMinor != nil {
		return *l.AmountMinor, nil
	}
	return 0, apperr.Rule("amount_required", c.Name+" needs an amount for this person.")
}
