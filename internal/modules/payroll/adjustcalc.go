package payroll

import (
	"strings"

	"github.com/google/uuid"
)

// One-time earnings and deductions on a run's payslips (P1, D105). Pure so it can be unit-tested.

// Adjustment categories by kind.
var (
	earningCategories   = []string{"bonus", "arrears", "allowance", "overtime", "other"}
	deductionCategories = []string{"fine", "recovery", "other"}
	categoryLabels      = map[string]string{"bonus": "Bonus", "arrears": "Arrears", "allowance": "Allowance",
		"overtime": "Overtime", "fine": "Fine", "recovery": "Recovery", "other": "Other"}
)

// OneTime is a one-time payslip line for one employee.
type OneTime struct {
	ID          uuid.UUID
	Kind        string // earning | deduction
	Category    string
	Label       string
	AmountMinor int64
	Taxable     bool
}

// oneTimeCode is the line code of a one-time item; the prefix keeps it apart from salary component codes.
func oneTimeCode(kind, category string) string {
	if kind == "deduction" {
		return "OT_D_" + strings.ToUpper(category)
	}
	return "OT_E_" + strings.ToUpper(category)
}

// IsOneTime reports whether a payslip line came from a one-time adjustment.
func IsOneTime(l Line) bool { return l.RefID != nil || strings.HasPrefix(l.Code, "OT_") }

// validCategory reports whether category belongs to kind.
func validCategory(kind, category string) bool {
	list := earningCategories
	if kind == "deduction" {
		list = deductionCategories
	} else if kind != "earning" {
		return false
	}
	for _, c := range list {
		if c == category {
			return true
		}
	}
	return false
}

// kindOf infers the kind from a category that only one kind has ("" for other or unknown).
func kindOf(category string) string {
	switch category {
	case "bonus", "arrears", "allowance", "overtime":
		return "earning"
	case "fine", "recovery":
		return "deduction"
	}
	return ""
}

// Earn adds one-time earnings to a slip, before tax so taxable ones are taxed.
func (sl *Slip) Earn(items []OneTime) {
	for _, it := range items {
		if it.Kind != "earning" || it.AmountMinor <= 0 {
			continue
		}
		id := it.ID
		sl.Lines = append(sl.Lines, Line{ComponentID: uuid.Nil, Code: oneTimeCode(it.Kind, it.Category), Name: it.Label,
			Kind: "earning", Taxable: it.Taxable, AmountMinor: it.AmountMinor, RefID: &id})
		sl.GrossMinor += it.AmountMinor
		sl.NetMinor += it.AmountMinor
	}
}

// DeductOneTime takes one-time deductions in order, each capped at what's left of net pay. It returns the
// amount taken per item; an item that finds nothing left adds no line.
func (sl *Slip) DeductOneTime(items []OneTime) map[uuid.UUID]int64 {
	out := map[uuid.UUID]int64{}
	for _, it := range items {
		if it.Kind != "deduction" {
			continue
		}
		amt := min(it.AmountMinor, sl.NetMinor)
		if amt <= 0 {
			continue
		}
		id := it.ID
		sl.Lines = append(sl.Lines, Line{ComponentID: uuid.Nil, Code: oneTimeCode(it.Kind, it.Category), Name: it.Label,
			Kind: "deduction", AmountMinor: amt, RefID: &id})
		sl.DeductionsMinor += amt
		sl.NetMinor -= amt
		out[it.ID] = amt
	}
	return out
}

// RecoveryWant is what a loan recovers this run: the override when set, else the instalment, never more than
// the outstanding balance.
func RecoveryWant(installment, outstanding int64, override *int64) int64 {
	want := installment
	if override != nil {
		want = *override
	}
	return max(0, min(want, outstanding))
}
