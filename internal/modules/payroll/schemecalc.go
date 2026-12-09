package payroll

import (
	"strings"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Statutory and voluntary schemes on payslips (P3, D107). Pure so it can be unit-tested.

// Scheme categories; gratuity is employer-only and accrues to a provision rather than a payable.
var schemeCategories = []string{"provident_fund", "eobi", "social_security", "pension", "health_insurance", "gratuity", "other"}

const categoryGratuity = "gratuity"

// codeSchemePrefix marks an employee-share deduction line.
const codeSchemePrefix = "SC_"

// Scheme is a contribution scheme as the calculator sees it.
type Scheme struct {
	ID            uuid.UUID
	Code          string
	Name          string
	Category      string
	Base          string // basic | gross
	EmployeeCalc  string // none | percent | fixed
	EmployeeRate  *int32
	EmployeeFixed *int64
	EmployerCalc  string
	EmployerRate  *int32
	EmployerFixed *int64
	Ceiling       *int64 // the base is capped here before percentages apply
	EmployeeCap   *int64
	EmployerCap   *int64
	TaxDeductible bool // the employee share is taken off taxable pay
}

// Contribution is what one payslip pays into a scheme.
type Contribution struct {
	SchemeID      uuid.UUID `json:"scheme_id"`
	Code          string    `json:"code"`
	Name          string    `json:"name"`
	Category      string    `json:"category"`
	BaseMinor     int64     `json:"base_minor"`
	EmployeeMinor int64     `json:"employee_minor"`
	EmployerMinor int64     `json:"employer_minor"`
}

// IsSchemeLine reports whether a payslip line is a scheme's employee share.
func IsSchemeLine(l Line) bool {
	return l.Kind == "deduction" && strings.HasPrefix(l.Code, codeSchemePrefix)
}

func share(calc string, rate *int32, fixed *int64, base int64, limit *int64) int64 {
	var v int64
	switch calc {
	case "percent":
		if rate != nil {
			v = (base*int64(*rate) + 5000) / 10000
		}
	case "fixed":
		if fixed != nil {
			v = *fixed
		}
	}
	if limit != nil && v > *limit {
		v = *limit
	}
	return max(0, v)
}

// Contribute works out both shares on a monthly base (capped at the ceiling first).
func (s Scheme) Contribute(base int64) Contribution {
	base = max(0, base)
	if s.Ceiling != nil && base > *s.Ceiling {
		base = *s.Ceiling
	}
	return Contribution{SchemeID: s.ID, Code: s.Code, Name: s.Name, Category: s.Category, BaseMinor: base,
		EmployeeMinor: share(s.EmployeeCalc, s.EmployeeRate, s.EmployeeFixed, base, s.EmployeeCap),
		EmployerMinor: share(s.EmployerCalc, s.EmployerRate, s.EmployerFixed, base, s.EmployerCap)}
}

// SchemeBases are a slip's earned basic and regular gross: regular earnings (not one-time pay or overtime) less
// what leave, absence, lates and early leaving docked, with basic docked in proportion.
func SchemeBases(sl Slip, basic map[uuid.UUID]bool) (basicMinor, grossMinor int64) {
	var docked int64
	for _, l := range sl.Lines {
		switch {
		case l.Kind != "deduction" && !IsOneTime(l) && l.Code != CodeOvertime && l.Code != CodeArrears && l.Code != CodeClaim:
			grossMinor += l.AmountMinor
			if basic[l.ComponentID] {
				basicMinor += l.AmountMinor
			}
		case l.Code == CodeUnpaidLeave || l.Code == CodeAbsence || l.Code == CodeLate || l.Code == CodeEarly:
			docked += l.AmountMinor
		}
	}
	if grossMinor == 0 {
		return 0, 0
	}
	basicMinor -= (docked*basicMinor + grossMinor/2) / grossMinor
	grossMinor -= docked
	return max(0, basicMinor), max(0, grossMinor)
}

// ValidateScheme returns the first problem as a field and message, or "".
func ValidateScheme(s Scheme) (string, string) {
	okCat := false
	for _, c := range schemeCategories {
		okCat = okCat || c == s.Category
	}
	checkShare := func(prefix, calc string, rate *int32, fixed *int64) (string, string) {
		switch calc {
		case "percent":
			if rate == nil || *rate < 1 || *rate > 10000 {
				return prefix + "_rate_bp", "Enter a rate above 0 % and up to 100 %."
			}
		case "fixed":
			if fixed == nil || *fixed <= 0 {
				return prefix + "_fixed_minor", "Enter an amount above zero."
			}
		case "none":
		default:
			return prefix + "_calc", "Choose percent, fixed or none."
		}
		return "", ""
	}
	switch {
	case !okCat:
		return "category", "Choose a category."
	case s.Base != "basic" && s.Base != "gross":
		return "base", "Contributions are on basic or gross pay."
	case s.EmployeeCalc == "none" && s.EmployerCalc == "none":
		return "employee_calc", "Give the employee, the school or both a share."
	case s.Category == categoryGratuity && s.EmployeeCalc != "none":
		return "employee_calc", "Gratuity is paid by the school only."
	}
	if f, m := checkShare("employee", s.EmployeeCalc, s.EmployeeRate, s.EmployeeFixed); f != "" {
		return f, m
	}
	if f, m := checkShare("employer", s.EmployerCalc, s.EmployerRate, s.EmployerFixed); f != "" {
		return f, m
	}
	for f, v := range map[string]*int64{"base_ceiling_minor": s.Ceiling, "employee_cap_minor": s.EmployeeCap, "employer_cap_minor": s.EmployerCap} {
		if v != nil && *v <= 0 {
			return f, "Leave it empty for no limit, or enter an amount above zero."
		}
	}
	return "", ""
}

// schemeOf maps a stored scheme to the calculator's.
func schemeOf(r sqlc.PayrollScheme) Scheme {
	return Scheme{ID: r.ID, Code: r.Code, Name: r.Name, Category: r.Category, Base: r.Base, EmployeeCalc: r.EmployeeCalc,
		EmployeeRate: r.EmployeeRateBp, EmployeeFixed: r.EmployeeFixedMinor, EmployerCalc: r.EmployerCalc,
		EmployerRate: r.EmployerRateBp, EmployerFixed: r.EmployerFixedMinor, Ceiling: r.BaseCeilingMinor,
		EmployeeCap: r.EmployeeCapMinor, EmployerCap: r.EmployerCapMinor, TaxDeductible: r.EmployeeTaxDeductible}
}

// slipSchemes works out every scheme an employee belongs to on a slip, before tax.
func slipSchemes(sl Slip, schemes []Scheme, member func(Scheme) bool, basic map[uuid.UUID]bool) []Contribution {
	b, g := SchemeBases(sl, basic)
	var out []Contribution
	for _, s := range schemes {
		if !member(s) {
			continue
		}
		base := b
		if s.Base == "gross" {
			base = g
		}
		if c := s.Contribute(base); c.EmployeeMinor > 0 || c.EmployerMinor > 0 {
			out = append(out, c)
		}
	}
	return out
}
