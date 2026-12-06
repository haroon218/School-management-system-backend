// Package school implements M02 School Setup: profile, branches, academic years and terms,
// the settings registry and gap-free number sequences.
package school

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

// Defaults used when a school is created.
const (
	mainBranchName  = "Main Campus"
	mainBranchCode  = "MAIN"
	sequencePadding = 5
)

// sequenceKinds get a number sequence per branch, with their default prefixes.
var sequenceKinds = []struct{ kind, prefix string }{
	{"admission", "ADM-"},
	{"invoice", "INV-"},
	{"receipt", "RCT-"},
	{"employee", "EMP-"},
	{"certificate", "CRT-"},
	{"voucher", "VCH-"},
	{"application", "APP-"},
	{"credit_note", "CN-"},
	{"bill", "BIL-"},
	{"income", "INC-"},
	{"accession", "ACC-"},
	{"gate_pass", "GP-"},
	{"complaint", "CMP-"},
	{"stock_entry", "STK-"},
	{"purchase_order", "PO-"},
	{"store_sale", "SAL-"},
	{"asset", "AST-"},
}

// SequenceKind values accepted by NextNumber (must match the number_sequences.kind CHECK).
func validKind(k string) bool {
	return slices.ContainsFunc(sequenceKinds, func(s struct{ kind, prefix string }) bool { return s.kind == k })
}

// NumberScope selects the sequence to draw from. The most specific match wins:
// (branch, year) > (branch) > tenant-wide.
type NumberScope struct {
	TenantID       uuid.UUID
	Kind           string
	BranchID       *uuid.UUID
	AcademicYearID *uuid.UUID
}

// BootstrapResult is what a new school starts with.
type BootstrapResult struct {
	BranchID       uuid.UUID
	AcademicYearID uuid.UUID
}

// formatNumber renders prefix + zero-padded value, e.g. ("INV-", 42, 5) → "INV-00042".
func formatNumber(prefix string, value int64, padding int16) string {
	return fmt.Sprintf("%s%0*d", prefix, int(padding), value)
}

// defaultAcademicYear starts on the 1st of the current month and runs 12 months.
func defaultAcademicYear(now time.Time) (name string, start, end time.Time) {
	start = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	end = start.AddDate(1, 0, -1)
	if start.Year() == end.Year() {
		return fmt.Sprintf("%d", start.Year()), start, end
	}
	return fmt.Sprintf("%d-%02d", start.Year(), end.Year()%100), start, end
}

func pgDate(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }

// Date is a calendar date serialised as YYYY-MM-DD.
type Date struct{ time.Time }

// MarshalJSON writes YYYY-MM-DD.
func (d Date) MarshalJSON() ([]byte, error) { return json.Marshal(d.Format(time.DateOnly)) }

func fromPG(d pgtype.Date) Date { return Date{d.Time} }

func parseDate(s string) (time.Time, error) { return time.Parse(time.DateOnly, strings.TrimSpace(s)) }

// ── Settings registry ───────────────────────────────────────────────────

// settingDef describes one known setting: its default value and a validator for new values.
type settingDef struct {
	Key         string
	Description string
	Default     any
	BranchLevel bool // may be overridden per branch
	validate    func(json.RawMessage) bool
}

func oneOf(vals ...string) func(json.RawMessage) bool {
	return func(raw json.RawMessage) bool {
		var s string
		return json.Unmarshal(raw, &s) == nil && slices.Contains(vals, s)
	}
}

func isString(maxLen int) func(json.RawMessage) bool {
	return func(raw json.RawMessage) bool {
		var s string
		return json.Unmarshal(raw, &s) == nil && strings.TrimSpace(s) != "" && len(s) <= maxLen
	}
}

func isObject(raw json.RawMessage) bool {
	var m map[string]any
	return json.Unmarshal(raw, &m) == nil && m != nil
}

func intRange(lo, hi int) func(json.RawMessage) bool {
	return func(raw json.RawMessage) bool {
		var n int
		return json.Unmarshal(raw, &n) == nil && n >= lo && n <= hi
	}
}

// isCoScholastic checks exams.co_scholastic: {areas: up to 12 distinct names ≤ 40 chars, grades: 1–10 distinct
// labels ≤ 8 chars}.
func isCoScholastic(raw json.RawMessage) bool {
	var v struct {
		Areas  []string `json:"areas"`
		Grades []string `json:"grades"`
	}
	if json.Unmarshal(raw, &v) != nil || len(v.Areas) > 12 || len(v.Grades) == 0 || len(v.Grades) > 10 {
		return false
	}
	distinct := func(xs []string, maxLen int) bool {
		seen := map[string]bool{}
		for _, x := range xs {
			k := strings.ToLower(strings.TrimSpace(x))
			if k == "" || len(x) > maxLen || seen[k] {
				return false
			}
			seen[k] = true
		}
		return true
	}
	return distinct(v.Areas, 40) && distinct(v.Grades, 8)
}

// isLateFeePolicy checks fees.late_fee_policy: {enabled, grace_days 0..365, type fixed|per_day|percentage,
// amount_minor ≥ 0, percent 0..100 (up to 2 decimals), max_amount_minor ≥ 0}.
func isLateFeePolicy(raw json.RawMessage) bool {
	var v struct {
		Enabled        *bool       `json:"enabled"`
		GraceDays      int         `json:"grace_days"`
		Type           string      `json:"type"`
		AmountMinor    int64       `json:"amount_minor"`
		Percent        json.Number `json:"percent"`
		MaxAmountMinor int64       `json:"max_amount_minor"`
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if dec.Decode(&v) != nil || v.Enabled == nil || v.GraceDays < 0 || v.GraceDays > 365 || v.AmountMinor < 0 || v.MaxAmountMinor < 0 {
		return false
	}
	switch v.Type {
	case "fixed", "per_day":
		return true
	case "percentage":
		f, err := v.Percent.Float64()
		return err == nil && f >= 0 && f <= 100 && percentRe.MatchString(v.Percent.String())
	}
	return false
}

// isLibraryPolicy checks library.policy (D060): every field present and in range.
func isLibraryPolicy(raw json.RawMessage) bool {
	var v struct {
		LoanDaysStudent  *int   `json:"loan_days_student"`
		LoanDaysStaff    *int   `json:"loan_days_staff"`
		MaxBooksStudent  *int   `json:"max_books_student"`
		MaxBooksStaff    *int   `json:"max_books_staff"`
		MaxRenewals      *int   `json:"max_renewals"`
		FinePerDayMinor  *int64 `json:"fine_per_day_minor"`
		MaxFineMinor     *int64 `json:"max_fine_minor"`
		GraceDays        *int   `json:"grace_days"`
		HoldDays         *int   `json:"hold_days"`
		BlockWhenOverdue *bool  `json:"block_when_overdue"`
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if dec.Decode(&v) != nil || v.LoanDaysStudent == nil || v.LoanDaysStaff == nil || v.MaxBooksStudent == nil ||
		v.MaxBooksStaff == nil || v.MaxRenewals == nil || v.FinePerDayMinor == nil || v.MaxFineMinor == nil ||
		v.GraceDays == nil || v.HoldDays == nil || v.BlockWhenOverdue == nil {
		return false
	}
	in := func(x, lo, hi int) bool { return x >= lo && x <= hi }
	return in(*v.LoanDaysStudent, 1, 365) && in(*v.LoanDaysStaff, 1, 365) && in(*v.MaxBooksStudent, 0, 20) &&
		in(*v.MaxBooksStaff, 0, 50) && in(*v.MaxRenewals, 0, 10) && *v.FinePerDayMinor >= 0 && *v.MaxFineMinor >= 0 &&
		in(*v.GraceDays, 0, 60) && in(*v.HoldDays, 1, 30)
}

var percentRe = regexp.MustCompile(`^\d{1,3}(\.\d{1,2})?$`)

// settingsRegistry is the closed list of settings. Modules add their keys here as they are built.
var settingsRegistry = []settingDef{
	{"attendance.mode", "Take attendance once a day or per period.", "daily", true, oneOf("daily", "period")},
	{"attendance.edit_window_days", "Days after a date that its attendance can still be changed without override.", 7, true, intRange(0, 365)},
	{"attendance.late_after_minutes", "Minutes after start when a student counts as late.", 15, true, intRange(0, 240)},
	{"academics.roll_number_format", "Roll numbers: sequential in the section, or alphabetical by name.", "sequential", false,
		oneOf("sequential", "alphabetical")},
	{"students.admission_number_format", "Template for admission numbers; {seq} is the number sequence.", "{seq}", false, isString(60)},
	{"exams.grading_scale", "Default grading scale for report cards.", map[string]any{
		"type": "percentage", "bands": []map[string]any{
			{"min": 90, "grade": "A+"}, {"min": 80, "grade": "A"}, {"min": 70, "grade": "B"},
			{"min": 60, "grade": "C"}, {"min": 50, "grade": "D"}, {"min": 0, "grade": "F"}}}, false, isObject},
	{"exams.compartment_max_subjects", "Students who fail up to this many subjects get a compartment (supplementary) result instead of fail; 0 turns compartments off.", 0, true, intRange(0, 5)},
	{"exams.co_scholastic", "Co-scholastic areas graded on report cards, and the grades they take.", map[string]any{
		"areas":  []string{"Discipline", "Punctuality", "Neatness", "Participation", "Sports"},
		"grades": []string{"A", "B", "C", "D", "E"}}, false, isCoScholastic},
	{"fees.late_fee_policy", "Late fee after the due date.", map[string]any{
		"enabled": false, "grace_days": 0, "type": "fixed", "amount_minor": 0}, true, isLateFeePolicy},
	{"fees.invoice_due_day", "Day of month monthly invoices fall due.", 10, true, intRange(1, 28)},
	{"fees.discount_stacking", "Several discounts on one invoice line: apply only the best one, or add them up to the cap.",
		"stack_with_cap", false, oneOf("best_only", "stack_with_cap")},
	{"fees.discount_cap_percent", "With stacking, total discounts can't exceed this % of a line's gross amount.", 100, false,
		intRange(0, 100)},
	{"accounts.fiscal_year_start_month", "Month (1–12) the accounting year starts; used for new fiscal years.", 7, false, intRange(1, 12)},
	{"payroll.fiscal_year_start_month", "Month (1–12) the tax year starts; July in Pakistan.", 7, false, intRange(1, 12)},
	{"library.policy", "Library loans: days and number of books for students and staff, renewals, overdue fine per day (0 = none) with an optional cap, grace days, and how long a reserved copy is held.",
		map[string]any{"loan_days_student": 14, "loan_days_staff": 30, "max_books_student": 2, "max_books_staff": 5,
			"max_renewals": 2, "fine_per_day_minor": 0, "max_fine_minor": 0, "grace_days": 0, "hold_days": 3,
			"block_when_overdue": true}, true, isLibraryPolicy},
	{"school.week_start", "First day of the school week.", "monday", false,
		oneOf("monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday")},
}

func lookupSetting(key string) (settingDef, bool) {
	i := slices.IndexFunc(settingsRegistry, func(d settingDef) bool { return d.Key == key })
	if i < 0 {
		return settingDef{}, false
	}
	return settingsRegistry[i], true
}

// defaultWeeklyOffs for a new branch (Sunday).
var defaultWeeklyOffs = []int16{int16(time.Sunday)}

// defaultDepartments and defaultDesignations are seeded for a new school; schools edit them freely.
var defaultDepartments = []struct{ name, code string }{
	{"Administration", "ADMIN"}, {"Academics", "ACAD"}, {"Accounts", "ACCT"}, {"Support Staff", "SUPPORT"},
}

var defaultDesignations = []struct {
	name, code string
	teaching   bool
}{
	{"Principal", "PRINCIPAL", false}, {"Vice Principal", "VP", false}, {"Teacher", "TEACHER", true},
	{"Senior Teacher", "SR_TEACHER", true}, {"Accountant", "ACCOUNTANT", false}, {"Clerk", "CLERK", false},
	{"Librarian", "LIBRARIAN", false}, {"Driver", "DRIVER", false}, {"Peon", "PEON", false},
}

// maxRangeDays bounds calendar queries.
const maxRangeDays = 400

// normCode upper-cases a code and turns spaces/hyphens into underscores ("sr teacher" → "SR_TEACHER").
func normCode(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	return strings.NewReplacer(" ", "_", "-", "_").Replace(s)
}
