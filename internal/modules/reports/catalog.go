package reports

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/rbac"
)

// The report catalog (D092). A report is data: its parameters, columns and the query that fills them. The engine
// validates every parameter the same way, scopes it to the caller's branches, runs the query in the tenant's
// transaction and serves the rows as JSON, CSV or Excel. Adding a report is one Definition — no handler, no
// screen: the web app builds the filter bar, table, totals, chart and exports from the definition.

// ParamKind is how a parameter is entered and checked.
type ParamKind string

// Parameter kinds. Entity kinds (class, section, …) are UUIDs checked against the tenant (and the academic year
// where they belong to one); their options come with the definition.
const (
	PDate       ParamKind = "date"       // YYYY-MM-DD
	PDateRange  ParamKind = "date_range" // <key>_from and <key>_to, YYYY-MM-DD
	PMonth      ParamKind = "month"      // YYYY-MM
	PSelect     ParamKind = "select"     // one of Options
	PNumber     ParamKind = "number"     // integer between Min and Max
	PBool       ParamKind = "bool"       // true|false
	PClass      ParamKind = "class"
	PSection    ParamKind = "section"
	PExam       ParamKind = "exam"
	PRoute      ParamKind = "route"
	PDepartment ParamKind = "department"
	PStore      ParamKind = "store"
	PLeaveType  ParamKind = "leave_type"
)

// Option is one choice of a select or entity parameter. Parent links a section to its class.
type Option struct {
	Value  string `json:"value"`
	Label  string `json:"label"`
	Parent string `json:"parent,omitempty"`
}

// Param is one filter of a report.
type Param struct {
	Key      string    `json:"key"`
	Label    string    `json:"label"`
	Kind     ParamKind `json:"kind"`
	Required bool      `json:"required"`
	// Default is a literal value or a token: today, month_start, last_month, this_month (month), year_start.
	Default string   `json:"default,omitempty"`
	Options []Option `json:"options,omitempty"`
	Min     *int     `json:"min,omitempty"`
	Max     *int     `json:"max,omitempty"`
	// MaxDays caps a date range.
	MaxDays int `json:"max_days,omitempty"`
	// DependsOn names the parameter that narrows this one's options (section → class).
	DependsOn string `json:"depends_on,omitempty"`
	Help      string `json:"help,omitempty"`
}

// ColumnType is how a value is displayed and exported.
type ColumnType string

// Column types. Money is minor units; percent is a number 0–100.
const (
	CText     ColumnType = "text"
	CNumber   ColumnType = "number"
	CMoney    ColumnType = "money"
	CPercent  ColumnType = "percent"
	CDate     ColumnType = "date"
	CDateTime ColumnType = "datetime"
	CBadge    ColumnType = "badge"
	CBool     ColumnType = "bool"
)

// Column is one output column; Key is the query's column name.
type Column struct {
	Key   string     `json:"key"`
	Label string     `json:"label"`
	Type  ColumnType `json:"type"`
	// Total sums the column into the totals row.
	Total bool `json:"total,omitempty"`
	// Hidden columns are exported but not shown by default.
	Hidden bool `json:"hidden,omitempty"`
}

// Chart suggests a chart of the rows: X is a column key, Y are numeric column keys.
type Chart struct {
	Type string   `json:"type"` // bar|line
	X    string   `json:"x"`
	Y    []string `json:"y"`
}

// Definition is one report.
type Definition struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Category    string `json:"category"`
	// Permissions: the caller needs any one of them.
	Permissions []rbac.Permission `json:"-"`
	// Year: the report reads one academic year (academic_year_id, defaulting to the branch's current year).
	Year bool `json:"needs_year"`
	// Link points at a dedicated screen instead of the generic runner (e.g. financial statements).
	Link    string   `json:"link,omitempty"`
	Params  []Param  `json:"params"`
	Columns []Column `json:"columns"`
	Chart   *Chart   `json:"chart,omitempty"`
	// Custom adds the school's custom fields of this entity as columns (D093); the query returns custom_fields.
	Custom string `json:"-"`
	run    runner
}

// allowed reports whether p may run d.
func (d *Definition) allowed(p *auth.Principal) bool {
	return slices.ContainsFunc(d.Permissions, p.Can)
}

// ── Parameter parsing ─────────────────────────────────────────────────────────

var (
	monthRe = regexp.MustCompile(`^\d{4}-(0[1-9]|1[0-2])$`)
	// reserved query keys handled by the engine itself.
	reserved = map[string]bool{"branch_id": true, "academic_year_id": true, "format": true}
)

// values is a validated parameter set.
type values map[string]any

func (v values) uuid(k string) *uuid.UUID {
	if x, ok := v[k].(uuid.UUID); ok {
		return &x
	}
	return nil
}

func (v values) str(k string) *string {
	if x, ok := v[k].(string); ok && x != "" {
		return &x
	}
	return nil
}

func (v values) date(k string) time.Time { x, _ := v[k].(time.Time); return x }

func (v values) month(k string) time.Time { x, _ := v[k].(month); return x.Time }

func (v values) num(k string) int { x, _ := v[k].(int); return x }

func (v values) boolean(k string) *bool {
	if x, ok := v[k].(bool); ok {
		return &x
	}
	return nil
}

// echo renders the values back as strings (dates as YYYY-MM-DD) so the caller sees the defaults that applied.
func (v values) echo() map[string]string {
	out := make(map[string]string, len(v))
	for k, x := range v {
		switch t := x.(type) {
		case month:
			out[k] = t.Format("2006-01")
		case time.Time:
			out[k] = t.Format(time.DateOnly)
		case uuid.UUID:
			out[k] = t.String()
		case bool:
			out[k] = strconv.FormatBool(t)
		case int:
			out[k] = strconv.Itoa(t)
		case string:
			out[k] = t
		}
	}
	return out
}

// defaultDate resolves a date default token in the school's calendar (today is UTC midnight of the school date).
func defaultDate(tok string, today time.Time, year *yearInfo) (time.Time, bool) {
	switch tok {
	case "today":
		return today, true
	case "month_start":
		return time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.UTC), true
	case "this_month":
		return time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.UTC), true
	case "last_month":
		return time.Date(today.Year(), today.Month()-1, 1, 0, 0, 0, 0, time.UTC), true
	case "year_start":
		if year != nil {
			return year.Start, true
		}
		return time.Date(today.Year(), 1, 1, 0, 0, 0, 0, time.UTC), true
	}
	if t, err := time.Parse(time.DateOnly, tok); err == nil {
		return t, true
	}
	return time.Time{}, false
}

// parse checks the query against d's parameters. Unknown keys, bad formats, out-of-range numbers, values outside
// a select's options, reversed or over-long date ranges and missing required values are all reported together as
// field errors (422), keyed by the query parameter name. Entity ids are format-checked here; ownership is checked
// against the database by the service.
func (d *Definition) parse(q url.Values, today time.Time, year *yearInfo) (values, []apperr.FieldError) {
	var errs []apperr.FieldError
	bad := func(field, code, msg string) {
		errs = append(errs, apperr.FieldError{Field: field, Code: code, Message: msg})
	}
	known := map[string]bool{}
	out := values{}

	for _, p := range d.Params {
		if p.Kind == PDateRange {
			known[p.Key+"_from"], known[p.Key+"_to"] = true, true
			from, okFrom := parseDateParam(q, p.Key+"_from", "month_start", today, year, bad)
			to, okTo := parseDateParam(q, p.Key+"_to", "today", today, year, bad)
			if okFrom && okTo {
				switch {
				case to.Before(from):
					bad(p.Key+"_to", "before_start", "The end date is before the start date.")
				case p.MaxDays > 0 && int(to.Sub(from).Hours()/24)+1 > p.MaxDays:
					bad(p.Key+"_to", "range_too_long", fmt.Sprintf("Choose at most %d days.", p.MaxDays))
				default:
					out[p.Key+"_from"], out[p.Key+"_to"] = from, to
				}
			}
			continue
		}
		known[p.Key] = true
		raw := strings.TrimSpace(q.Get(p.Key))
		if raw == "" {
			raw = p.Default
		}
		if raw == "" {
			if p.Required {
				bad(p.Key, "required", p.Label+" is required.")
			}
			continue
		}
		switch p.Kind {
		case PDate:
			t, ok := defaultDate(raw, today, year)
			if !ok {
				bad(p.Key, "invalid_date", "Enter a date as YYYY-MM-DD.")
				continue
			}
			out[p.Key] = t
		case PMonth:
			if t, ok := defaultDate(raw, today, year); ok && (raw == "this_month" || raw == "last_month") {
				out[p.Key] = month{t}
				continue
			}
			if !monthRe.MatchString(raw) {
				bad(p.Key, "invalid_month", "Enter a month as YYYY-MM.")
				continue
			}
			t, _ := time.Parse("2006-01", raw)
			out[p.Key] = month{t}
		case PSelect:
			if !slices.ContainsFunc(p.Options, func(o Option) bool { return o.Value == raw }) {
				bad(p.Key, "invalid_option", "Choose one of the listed options.")
				continue
			}
			out[p.Key] = raw
		case PNumber:
			n, err := strconv.Atoi(raw)
			if err != nil {
				bad(p.Key, "invalid_number", "Enter a whole number.")
				continue
			}
			if (p.Min != nil && n < *p.Min) || (p.Max != nil && n > *p.Max) {
				bad(p.Key, "out_of_range", fmt.Sprintf("Enter a number from %d to %d.", deref(p.Min), deref(p.Max)))
				continue
			}
			out[p.Key] = n
		case PBool:
			b, err := strconv.ParseBool(raw)
			if err != nil {
				bad(p.Key, "invalid_bool", "Use true or false.")
				continue
			}
			out[p.Key] = b
		default: // entity ids
			id, err := uuid.Parse(raw)
			if err != nil {
				bad(p.Key, "invalid_id", "Choose a "+strings.ToLower(p.Label)+" from the list.")
				continue
			}
			out[p.Key] = id
		}
	}
	for k := range q {
		if !known[k] && !reserved[k] {
			bad(k, "unknown_param", "This report has no filter called "+k+".")
		}
	}
	return out, errs
}

func parseDateParam(q url.Values, key, def string, today time.Time, year *yearInfo, bad func(string, string, string)) (time.Time, bool) {
	raw := strings.TrimSpace(q.Get(key))
	if raw == "" {
		raw = def
	}
	t, ok := defaultDate(raw, today, year)
	if !ok {
		bad(key, "invalid_date", "Enter a date as YYYY-MM-DD.")
	}
	return t, ok
}

func deref(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

func intp(n int) *int { return &n }

// month is a YYYY-MM parameter value (first of the month).
type month struct{ time.Time }
