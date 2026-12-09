package payroll

import (
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Payslip maths (D050). Pure so it can be unit-tested; the service gathers the inputs.

// Segment is a salary revision clipped to nothing yet: its validity and monthly breakdown.
type Segment struct {
	From       time.Time
	To         *time.Time // nil = open-ended
	Lines      []Line
	GrossMinor int64 // monthly gross of the revision (earnings)
}

// LeaveSpan is approved unpaid leave.
type LeaveSpan struct {
	From, To time.Time
	Half     bool
}

// Absence is a staff attendance mark that loses pay.
type Absence struct {
	Date time.Time
	Half bool
}

// SlipInput is everything one payslip needs.
type SlipInput struct {
	PeriodStart time.Time // first of the month
	Joining     time.Time
	Exit        *time.Time
	Segments    []Segment // sorted by From
	Closed      map[time.Time]bool
	UnpaidLeave []LeaveSpan
	Absences    []Absence
	Rules       *AttendanceRules // nil = no late, early or overtime rules (D106)
	Marks       []Mark
}

// Slip is a computed payslip. Day counts are in half days.
type Slip struct {
	DaysInMonth     int
	PayableHalves   int
	UnpaidHalves    int
	AbsentHalves    int
	LateMarks       int // P2 (D106): counted marks and the half days they docked
	EarlyLeaves     int
	LateHalves      int
	EarlyHalves     int
	OvertimeMinutes int
	Lines           []Line
	GrossMinor      int64
	DeductionsMinor int64
	NetMinor        int64
}

// Synthetic deduction codes (not salary components).
const (
	CodeUnpaidLeave = "UNPAID"
	CodeAbsence     = "ABSENT"
)

func day(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC) }

func maxDate(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func minDate(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func daysBetween(from, to time.Time) int { return int(to.Sub(from).Hours()/24) + 1 }

// prorate is amount × days / dim, rounded half-up; a full month is exact.
func prorate(amount int64, days, dim int) int64 {
	if days == dim {
		return amount
	}
	return (amount*int64(days) + int64(dim)/2) / int64(dim)
}

// halvesAmount is the pay for `halves` half days at gross/dim a day, rounded half-up.
func halvesAmount(gross int64, halves, dim int) int64 {
	den := int64(2 * dim)
	return (gross*int64(halves) + den/2) / den
}

// HalvesLabel renders half days: 3 → "1.5", 4 → "2".
func HalvesLabel(h int) string {
	if h%2 == 0 {
		return fmt.Sprint(h / 2)
	}
	return fmt.Sprintf("%d.5", h/2)
}

func daysWord(h int) string {
	if h == 2 {
		return "1 day"
	}
	return HalvesLabel(h) + " days"
}

// ComputeSlip prorates the month's salary over the days employed and under each revision, then deducts unpaid
// leave (working days) and absences at the monthly gross ÷ days in month. ok is false when no revision covers
// any employed day (the employee is skipped).
func ComputeSlip(in SlipInput) (Slip, bool) {
	start := day(in.PeriodStart)
	end := start.AddDate(0, 1, -1)
	dim := end.Day()
	winStart := maxDate(start, day(in.Joining))
	winEnd := end
	if in.Exit != nil {
		winEnd = minDate(end, day(*in.Exit))
	}
	out := Slip{DaysInMonth: dim}
	if winEnd.Before(winStart) {
		return out, false
	}
	type acc struct {
		line  Line
		order int
	}
	merged := map[string]*acc{}
	covered := map[time.Time]bool{}
	var lastGross int64
	for _, sg := range in.Segments {
		s := maxDate(winStart, day(sg.From))
		e := winEnd
		if sg.To != nil {
			e = minDate(winEnd, day(*sg.To))
		}
		if e.Before(s) {
			continue
		}
		d := daysBetween(s, e)
		for t := s; !t.After(e); t = t.AddDate(0, 0, 1) {
			covered[t] = true
		}
		lastGross = sg.GrossMinor
		for _, l := range sg.Lines {
			key := l.ComponentID.String()
			a, ok := merged[key]
			if !ok {
				a = &acc{line: l, order: len(merged)}
				a.line.AmountMinor = 0
				merged[key] = a
			}
			a.line.AmountMinor += prorate(l.AmountMinor, d, dim)
			if l.RateBp != nil {
				a.line.RateBp = l.RateBp
			}
		}
	}
	if len(covered) == 0 {
		return out, false
	}
	out.Lines = make([]Line, len(merged))
	for _, a := range merged {
		out.Lines[a.order] = a.line
	}
	var other int64
	for _, l := range out.Lines {
		if l.Kind == "deduction" {
			other += l.AmountMinor
		} else {
			out.GrossMinor += l.AmountMinor
		}
	}
	leaveDay := map[time.Time]bool{}
	for _, lv := range in.UnpaidLeave {
		for t := maxDate(day(lv.From), winStart); !t.After(minDate(day(lv.To), winEnd)); t = t.AddDate(0, 0, 1) {
			if !covered[t] || in.Closed[t] || leaveDay[t] {
				continue
			}
			leaveDay[t] = true
			if lv.Half {
				out.UnpaidHalves++
			} else {
				out.UnpaidHalves += 2
			}
		}
	}
	for _, ab := range in.Absences {
		t := day(ab.Date)
		if !covered[t] || leaveDay[t] {
			continue
		}
		if ab.Half {
			out.AbsentHalves++
		} else {
			out.AbsentHalves += 2
		}
	}
	out.PayableHalves = max(0, 2*len(covered)-out.UnpaidHalves-out.AbsentHalves)
	avail := max(0, out.GrossMinor-other)
	add := func(code, name string, halves int) {
		if halves == 0 {
			return
		}
		amt := min(halvesAmount(lastGross, halves, dim), avail)
		avail -= amt
		if amt == 0 {
			return
		}
		other += amt
		out.Lines = append(out.Lines, Line{ComponentID: uuid.Nil, Code: code, Name: name, Kind: "deduction", AmountMinor: amt})
	}
	add(CodeUnpaidLeave, "Unpaid leave ("+daysWord(out.UnpaidHalves)+")", out.UnpaidHalves)
	add(CodeAbsence, "Absence ("+daysWord(out.AbsentHalves)+")", out.AbsentHalves)
	out.DeductionsMinor = other
	out.NetMinor = out.GrossMinor - other
	if out.NetMinor < 0 { // structure deductions alone exceed a part month's pay
		out.NetMinor = 0
	}
	if in.Rules != nil {
		left := avail
		out.applyAttendance(*in.Rules, in.Marks, func(t time.Time) bool { return covered[t] && !leaveDay[t] },
			lastGross, overtimeBasis(*in.Rules, in.Segments), &left)
	}
	return out, true
}

// PeriodLabel renders a period: "March 2026".
func PeriodLabel(t time.Time) string { return t.Format("January 2006") }

// csvSafe keeps a value from being read as a spreadsheet formula.
func csvSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}
