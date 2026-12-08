package exams

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
)

// Score is a mark or percentage in hundredths (61.5 → 6150): exact, never float maths. It travels as a JSON number.
type Score int64

// MarshalJSON writes 6150 as 61.5.
func (s Score) MarshalJSON() ([]byte, error) { return []byte(s.String()), nil }

func (s Score) String() string {
	neg := ""
	v := int64(s)
	if v < 0 {
		neg, v = "-", -v
	}
	whole, frac := v/100, v%100
	switch {
	case frac == 0:
		return fmt.Sprintf("%s%d", neg, whole)
	case frac%10 == 0:
		return fmt.Sprintf("%s%d.%d", neg, whole, frac/10)
	default:
		return fmt.Sprintf("%s%d.%02d", neg, whole, frac)
	}
}

// UnmarshalJSON reads a JSON number with at most two decimals.
func (s *Score) UnmarshalJSON(b []byte) error {
	v, err := ParseScore(string(bytes.TrimSpace(b)))
	if err != nil {
		return err
	}
	*s = v
	return nil
}

// ParseScore parses "61.5" → 6150. More than two decimals or exponents are rejected.
func ParseScore(in string) (Score, error) {
	str := in
	neg := strings.HasPrefix(str, "-")
	str = strings.TrimPrefix(str, "-")
	whole, frac, _ := strings.Cut(str, ".")
	if whole == "" || len(frac) > 2 || strings.ContainsAny(str, "eE+") {
		return 0, fmt.Errorf("invalid mark %q: use a number with at most two decimals", in)
	}
	w, err := strconv.ParseInt(whole, 10, 64)
	if err != nil || w > 1_000_000 {
		return 0, fmt.Errorf("invalid mark %q", in)
	}
	f := int64(0)
	if frac != "" {
		if f, err = strconv.ParseInt(frac, 10, 64); err != nil {
			return 0, fmt.Errorf("invalid mark %q", in)
		}
		if len(frac) == 1 {
			f *= 10
		}
	}
	v := w*100 + f
	if neg {
		v = -v
	}
	return Score(v), nil
}

// optScore maps the SQL -1 sentinel to nil.
func optScore(x int64) *Score {
	if x < 0 {
		return nil
	}
	s := Score(x)
	return &s
}

func scoreOr(s *Score, def int64) int64 {
	if s == nil {
		return def
	}
	return int64(*s)
}

// Date is a calendar date (YYYY-MM-DD in JSON).
type Date struct{ time.Time }

// MarshalJSON writes YYYY-MM-DD.
func (d Date) MarshalJSON() ([]byte, error) { return json.Marshal(d.Format(time.DateOnly)) }

func fe(field, code, msg string) apperr.FieldError {
	return apperr.FieldError{Field: field, Code: code, Message: msg}
}

// ── Grading scales ──────────────────────────────────────────────────────

// Band is one grade of a scale: [min, max] percent, inclusive.
type Band struct {
	Min        Score  `json:"min_percent"`
	Max        Score  `json:"max_percent"`
	Grade      string `json:"grade"`
	GradePoint *Score `json:"grade_point"`
	Remark     string `json:"remark"`
	IsFail     bool   `json:"is_fail"`
}

// validateBands checks a scale covers 0–100 % with no gaps or overlaps (bands meet at 0.01 steps), grades are
// unique, GPA scales carry grade points, and at least one band passes.
func validateBands(kind string, bands []Band) []apperr.FieldError {
	var errs []apperr.FieldError
	if len(bands) == 0 {
		return []apperr.FieldError{fe("bands", "required", "Add at least one grade.")}
	}
	seen := map[string]bool{}
	pass := false
	for i, b := range bands {
		f := fmt.Sprintf("bands[%d]", i)
		g := strings.TrimSpace(b.Grade)
		switch {
		case g == "":
			errs = append(errs, fe(f+".grade", "required", "Name the grade."))
		case seen[strings.ToLower(g)]:
			errs = append(errs, fe(f+".grade", "duplicate", "Grade "+g+" appears twice."))
		}
		seen[strings.ToLower(g)] = true
		if b.Min < 0 || b.Max > 10000 || b.Min > b.Max {
			errs = append(errs, fe(f, "range", "Percent range must be within 0–100 and min ≤ max."))
		}
		if kind == "gpa" && b.GradePoint == nil {
			errs = append(errs, fe(f+".grade_point", "required", "GPA scales need a grade point for every grade."))
		}
		if b.GradePoint != nil && (*b.GradePoint < 0 || *b.GradePoint > 500) {
			errs = append(errs, fe(f+".grade_point", "range", "Grade points run from 0 to 5."))
		}
		if !b.IsFail {
			pass = true
		}
	}
	if errs != nil {
		return errs
	}
	if !pass {
		return []apperr.FieldError{fe("bands", "no_pass", "At least one grade must be a pass.")}
	}
	sorted := slices.Clone(bands)
	slices.SortFunc(sorted, func(a, b Band) int { return int(a.Min - b.Min) })
	if sorted[0].Min != 0 {
		errs = append(errs, fe("bands", "gap", "The lowest grade must start at 0%."))
	}
	if sorted[len(sorted)-1].Max != 10000 {
		errs = append(errs, fe("bands", "gap", "The highest grade must reach 100%."))
	}
	for i := 1; i < len(sorted); i++ {
		prev, cur := sorted[i-1], sorted[i]
		switch {
		case cur.Min <= prev.Max:
			errs = append(errs, fe("bands", "overlap", fmt.Sprintf("%s and %s overlap.", prev.Grade, cur.Grade)))
		case cur.Min > prev.Max+1:
			errs = append(errs, fe("bands", "gap", fmt.Sprintf("No grade covers %s%%–%s%%.", prev.Max+1, cur.Min-1)))
		}
	}
	return errs
}

// gradeFor finds the band for a percentage (hundredths); bands are any order.
func gradeFor(bands []Band, pct Score) (Band, bool) {
	for _, b := range bands {
		if pct >= b.Min && pct <= b.Max {
			return b, true
		}
	}
	return Band{}, false
}

// defaultBands is the scale seeded for a new school (D035).
func defaultBands() []Band {
	pt := func(v int64) *Score { s := Score(v); return &s }
	return []Band{
		{Min: 9000, Max: 10000, Grade: "A+", GradePoint: pt(400), Remark: "Outstanding"},
		{Min: 8000, Max: 8999, Grade: "A", GradePoint: pt(360), Remark: "Excellent"},
		{Min: 7000, Max: 7999, Grade: "B", GradePoint: pt(300), Remark: "Very good"},
		{Min: 6000, Max: 6999, Grade: "C", GradePoint: pt(250), Remark: "Good"},
		{Min: 5000, Max: 5999, Grade: "D", GradePoint: pt(200), Remark: "Satisfactory"},
		{Min: 3300, Max: 4999, Grade: "E", GradePoint: pt(100), Remark: "Pass"},
		{Min: 0, Max: 3299, Grade: "F", GradePoint: pt(0), Remark: "Fail", IsFail: true},
	}
}

// AssessmentCodes are the kinds of assessment (assessment_types.code).
var AssessmentCodes = []string{"term", "midterm", "final", "monthly_test", "class_test", "quiz", "practical", "project", "assignment"}

type defaultType struct {
	name, code string
	weight     int64 // hundredths; -1 = none
}

func defaultTypes() []defaultType {
	return []defaultType{
		{"Mid-term", "midterm", 3000}, {"Final term", "final", 7000}, {"Monthly test", "monthly_test", -1},
		{"Class test", "class_test", -1}, {"Quiz", "quiz", -1}, {"Practical", "practical", -1},
		{"Project", "project", -1}, {"Assignment", "assignment", -1},
	}
}

// ── Exams ───────────────────────────────────────────────────────────────

// Exam statuses in 2.3; computed/published/locked arrive with results (2.4).
const (
	StatusDraft      = "draft"
	StatusScheduled  = "scheduled"
	StatusOngoing    = "ongoing"
	StatusMarksEntry = "marks_entry"
)

// transitions lists the statuses an exam may move to from each status.
var transitions = map[string][]string{
	StatusDraft:      {StatusScheduled},
	StatusScheduled:  {StatusDraft, StatusOngoing, StatusMarksEntry},
	StatusOngoing:    {StatusScheduled, StatusMarksEntry},
	StatusMarksEntry: {StatusOngoing, StatusScheduled},
}

func canMove(from, to string) bool { return slices.Contains(transitions[from], to) }

// marksOpen: marks can be entered while the exam is being sat or in marks entry.
func marksOpen(status string) bool { return status == StatusOngoing || status == StatusMarksEntry }

// dateSheetEditable: papers can change until results are computed.
func dateSheetEditable(status string) bool {
	return status == StatusDraft || status == StatusScheduled || status == StatusOngoing || status == StatusMarksEntry
}

// Component is one part of a paper (theory, practical …).
type Component struct {
	Code string `json:"code"`
	Name string `json:"name"`
	Max  Score  `json:"max"`
}

func validateComponents(field string, max Score, cs []Component) []apperr.FieldError {
	if len(cs) == 0 {
		return nil
	}
	var errs []apperr.FieldError
	if len(cs) == 1 {
		return []apperr.FieldError{fe(field, "min", "Use two or more components, or none.")}
	}
	seen := map[string]bool{}
	var sum Score
	for i, c := range cs {
		f := fmt.Sprintf("%s[%d]", field, i)
		code := strings.TrimSpace(c.Code)
		switch {
		case code == "" || len(code) > 20:
			errs = append(errs, fe(f+".code", "required", "Give the component a short code."))
		case seen[code]:
			errs = append(errs, fe(f+".code", "duplicate", "Component "+code+" appears twice."))
		}
		seen[code] = true
		if strings.TrimSpace(c.Name) == "" {
			errs = append(errs, fe(f+".name", "required", "Name the component."))
		}
		if c.Max <= 0 {
			errs = append(errs, fe(f+".max", "min", "Maximum marks must be above 0."))
		}
		sum += c.Max
	}
	if errs == nil && sum != max {
		errs = append(errs, fe(field, "sum", fmt.Sprintf("Components add up to %s; the paper is out of %s.", sum, max)))
	}
	return errs
}

// hhmm parses HH:MM to minutes.
func hhmm(s string) (int, bool) {
	t, err := time.Parse("15:04", s)
	if err != nil || len(s) != 5 {
		return 0, false
	}
	return t.Hour()*60 + t.Minute(), true
}

// overlaps reports whether two HH:MM spans on the same day overlap.
func overlaps(aStart, aEnd, bStart, bEnd string) bool {
	as, ok1 := hhmm(aStart)
	ae, ok2 := hhmm(aEnd)
	bs, ok3 := hhmm(bStart)
	be, ok4 := hhmm(bEnd)
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return false
	}
	return as < be && bs < ae
}

// ── Marks ───────────────────────────────────────────────────────────────

// MarkInput is one student's entry on a mark sheet.
type MarkInput struct {
	EnrollmentID string           `json:"enrollment_id"`
	Marks        *Score           `json:"marks_obtained"`
	Components   map[string]Score `json:"component_marks"`
	Grade        string           `json:"grade"`
	IsAbsent     bool             `json:"is_absent"`
	IsExempt     bool             `json:"is_exempt"`
	// AbsenceReason says why an absent student missed the paper: absent (default), medical or leave. Result rules can
	// excuse a medical absence instead of failing it.
	AbsenceReason string `json:"absence_reason"`
	Remarks       string `json:"remarks"`
}

// blank: nothing entered — the row is cleared.
func (m MarkInput) blank() bool {
	return m.Marks == nil && len(m.Components) == 0 && strings.TrimSpace(m.Grade) == "" && !m.IsAbsent && !m.IsExempt &&
		strings.TrimSpace(m.Remarks) == ""
}

// complete: the student has a result on this paper (a mark, a grade, or absent/exempt).
func (m MarkInput) complete(gradeMode bool) bool {
	if m.IsAbsent || m.IsExempt {
		return true
	}
	if gradeMode {
		return strings.TrimSpace(m.Grade) != ""
	}
	return m.Marks != nil
}

// PaperRules are what a mark is checked against.
type PaperRules struct {
	Max        Score
	Components []Component
	GradeMode  bool
	Grades     []string // valid grades for grade-only subjects
}

// normalize checks one entry and fills derived fields: components sum into marks_obtained; absent/exempt rows carry
// no mark. field prefixes error fields (records[3]).
func normalize(field string, r PaperRules, m MarkInput) (MarkInput, []apperr.FieldError) {
	var errs []apperr.FieldError
	m.Grade = strings.TrimSpace(m.Grade)
	m.Remarks = strings.TrimSpace(m.Remarks)
	if len(m.Remarks) > 200 {
		errs = append(errs, fe(field+".remarks", "max", "Keep remarks under 200 characters."))
	}
	if m.IsAbsent && m.IsExempt {
		return m, append(errs, fe(field, "flags", "A student can't be both absent and exempt."))
	}
	m.AbsenceReason = strings.TrimSpace(m.AbsenceReason)
	switch {
	case !m.IsAbsent && m.AbsenceReason != "":
		errs = append(errs, fe(field+".absence_reason", "not_absent", "Only absent students have an absence reason."))
	case m.IsAbsent && m.AbsenceReason == "":
		m.AbsenceReason = "absent"
	case m.IsAbsent && m.AbsenceReason != "absent" && m.AbsenceReason != "medical" && m.AbsenceReason != "leave":
		errs = append(errs, fe(field+".absence_reason", "oneof", "Choose absent, medical or leave."))
	}
	if m.IsAbsent || m.IsExempt {
		if m.Marks != nil || len(m.Components) > 0 || m.Grade != "" {
			errs = append(errs, fe(field, "flagged_with_marks", "Absent or exempt students have no marks."))
		}
		return m, errs
	}
	if r.GradeMode {
		if m.Marks != nil || len(m.Components) > 0 {
			errs = append(errs, fe(field+".marks_obtained", "grade_only", "This subject is graded, not marked."))
		}
		if m.Grade != "" && !slices.Contains(r.Grades, m.Grade) {
			errs = append(errs, fe(field+".grade", "invalid", "Use a grade from the exam's grading scale."))
		}
		return m, errs
	}
	if m.Grade != "" {
		errs = append(errs, fe(field+".grade", "marks_only", "Enter marks; the grade is worked out from them."))
	}
	if len(r.Components) > 0 && len(m.Components) > 0 {
		var sum Score
		for code := range m.Components {
			if !slices.ContainsFunc(r.Components, func(c Component) bool { return c.Code == code }) {
				errs = append(errs, fe(field+".component_marks."+code, "unknown", "This paper has no "+code+" component."))
			}
		}
		for _, c := range r.Components {
			v, ok := m.Components[c.Code]
			if !ok {
				errs = append(errs, fe(field+".component_marks."+c.Code, "required", "Enter "+c.Name+" marks."))
				continue
			}
			if v < 0 || v > c.Max {
				errs = append(errs, fe(field+".component_marks."+c.Code, "range", fmt.Sprintf("%s is out of %s.", c.Name, c.Max)))
			}
			sum += v
		}
		if m.Marks != nil && *m.Marks != sum {
			errs = append(errs, fe(field+".marks_obtained", "sum", "Marks must equal the sum of the components."))
		}
		m.Marks = &sum
		return m, errs
	}
	if len(m.Components) > 0 {
		errs = append(errs, fe(field+".component_marks", "no_components", "This paper isn't split into components."))
	}
	if len(r.Components) > 0 && m.Marks != nil {
		errs = append(errs, fe(field+".component_marks", "required", "Enter marks per component."))
	}
	if m.Marks != nil && (*m.Marks < 0 || *m.Marks > r.Max) {
		errs = append(errs, fe(field+".marks_obtained", "range", fmt.Sprintf("Marks run from 0 to %s.", r.Max)))
	}
	return m, errs
}
