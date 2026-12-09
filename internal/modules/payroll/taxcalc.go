package payroll

import (
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Income tax and extra payslip deductions (3.5, D051). Pure so it can be unit-tested.

// Synthetic deduction codes for tax and loan recovery.
const (
	CodeTax     = "TAX"
	CodeLoan    = "LOAN"
	CodeAdvance = "ADVANCE"
)

// Slab is one band of a yearly tax table: income above From (up to To) pays Fixed + Rate × (income − From).
type Slab struct {
	FromMinor  int64  `json:"from_minor"`
	ToMinor    *int64 `json:"to_minor"`
	FixedMinor int64  `json:"fixed_minor"`
	RateBp     int32  `json:"rate_bp"`
}

// AnnualTax is the yearly tax on income under slabs sorted by FromMinor; the band is the last one starting at or
// below the income. Rounded half up to the minor unit.
func AnnualTax(slabs []Slab, income int64) int64 {
	if income <= 0 {
		return 0
	}
	var band *Slab
	for i := range slabs {
		if slabs[i].FromMinor <= income {
			band = &slabs[i]
		}
	}
	if band == nil {
		return 0
	}
	return band.FixedMinor + ((income-band.FromMinor)*int64(band.RateBp)+5000)/10000
}

// MonthlyTax withholds a twelfth of the yearly tax on this month's taxable pay annualised (× 12).
func MonthlyTax(slabs []Slab, monthlyTaxable int64) int64 {
	return (AnnualTax(slabs, monthlyTaxable*12) + 6) / 12
}

// ValidateSlabs checks a tax table: the first band starts at 0, each next band starts where the previous one ends,
// and only the last band is open-ended. It returns the offending index and a message, or -1.
func ValidateSlabs(slabs []Slab) (int, string) {
	for i, s := range slabs {
		switch {
		case i == 0 && s.FromMinor != 0:
			return i, "The first slab must start at 0."
		case i > 0 && (slabs[i-1].ToMinor == nil || *slabs[i-1].ToMinor != s.FromMinor):
			return i, "Each slab must start where the previous one ends."
		case s.ToMinor != nil && *s.ToMinor <= s.FromMinor:
			return i, "A slab must end above where it starts."
		case s.ToMinor == nil && i != len(slabs)-1:
			return i, "Only the last slab can be open-ended."
		case s.ToMinor != nil && i == len(slabs)-1:
			return i, "The last slab must be open-ended."
		case s.RateBp < 0 || s.RateBp > 10000 || s.FixedMinor < 0:
			return i, "Rates are 0–100 % and fixed amounts can't be negative."
		}
	}
	return -1, ""
}

// TaxableMinor is the taxable share of a slip's pay: taxable earnings, less unpaid-leave and absence deductions in
// proportion to taxable ÷ gross earnings, plus taxable one-time earnings and overtime in full (D105, D106; leave docks regular pay only).
func TaxableMinor(sl Slip) int64 {
	var taxable, docked, oneTime, gross int64
	for _, l := range sl.Lines {
		switch {
		case l.Kind != "deduction" && (IsOneTime(l) || l.Code == CodeOvertime || l.Code == CodeArrears || l.Code == CodeClaim):
			if l.Taxable {
				oneTime += l.AmountMinor
			}
		case l.Kind != "deduction":
			gross += l.AmountMinor
			if l.Taxable {
				taxable += l.AmountMinor
			}
		case l.Code == CodeUnpaidLeave || l.Code == CodeAbsence || l.Code == CodeLate || l.Code == CodeEarly:
			docked += l.AmountMinor
		}
	}
	if gross == 0 || taxable == 0 {
		return oneTime
	}
	return max(0, taxable-(docked*taxable+gross/2)/gross) + oneTime
}

// FiscalYear is the calendar year the tax year containing period starts in.
func FiscalYear(period time.Time, startMonth int) int {
	if int(period.Month()) >= startMonth {
		return period.Year()
	}
	return period.Year() - 1
}

// FiscalYearLabel renders a tax year: "2026–27" (or "2026" when it runs January to December).
func FiscalYearLabel(year, startMonth int) string {
	if startMonth == 1 {
		return fmt.Sprint(year)
	}
	return fmt.Sprintf("%d–%02d", year, (year+1)%100)
}

// Deduct adds a deduction line, capped at what's left of net pay, and returns the amount taken.
func (sl *Slip) Deduct(code, name string, want int64) int64 {
	amt := min(want, sl.NetMinor)
	if amt <= 0 {
		return 0
	}
	sl.Lines = append(sl.Lines, Line{ComponentID: uuid.Nil, Code: code, Name: name, Kind: "deduction", AmountMinor: amt})
	sl.DeductionsMinor += amt
	sl.NetMinor -= amt
	return amt
}
