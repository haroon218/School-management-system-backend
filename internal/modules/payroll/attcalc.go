package payroll

import (
	"fmt"
	"math/big"
	"time"

	"github.com/google/uuid"
)

// Attendance rules into pay (P2, D106). Pure so it can be unit-tested; the service loads the rules and marks.

// Synthetic line codes for late marks, early leaving and overtime.
const (
	CodeLate     = "LATE"
	CodeEarly    = "EARLY"
	CodeOvertime = "OVERTIME"
)

// Overtime bases.
const (
	OvertimeOff       = "off"
	OvertimeGross     = "gross"
	OvertimeComponent = "component"
	OvertimeHourly    = "hourly"
)

// AttendanceRules turn late marks, early leaving and overtime into pay. Zero counts switch docking off.
type AttendanceRules struct {
	LateCount            int        `json:"late_count"`  // every N lates …
	LateHalves           int        `json:"late_halves"` // … dock this many half days (1 or 2)
	EarlyCount           int        `json:"early_count"`
	EarlyHalves          int        `json:"early_halves"`
	OvertimeBasis        string     `json:"overtime_basis"` // off | gross | component | hourly
	OvertimeComponentID  *uuid.UUID `json:"overtime_component_id"`
	OvertimeHourlyMinor  *int64     `json:"overtime_hourly_minor"`
	OvertimeMultiplierBp int        `json:"overtime_multiplier_bp"` // 15000 = 1.5 ×
	WorkMinutes          int        `json:"work_minutes"`           // a working day, for the hourly rate
	OvertimeTaxable      bool       `json:"overtime_taxable"`
}

// DefaultAttendanceRules is what a school has before it saves any: nothing docked, no overtime.
func DefaultAttendanceRules() AttendanceRules {
	return AttendanceRules{LateHalves: 1, EarlyHalves: 1, OvertimeBasis: OvertimeOff, OvertimeMultiplierBp: 15000,
		WorkMinutes: 480, OvertimeTaxable: true}
}

// Mark is a staff attendance mark that may affect pay beyond absence: a late arrival, early leaving or overtime.
type Mark struct {
	Date            time.Time
	Late            bool
	Early           bool
	OvertimeMinutes int
}

// docked is the half days docked for count marks at every-N → halves: 7 lates at 3 → ½ day = 2 half days.
func docked(count, every, halves int) int {
	if every <= 0 || count < every {
		return 0
	}
	return count / every * halves
}

// mulDiv is a × b × c ÷ d rounded half up, without overflow.
func mulDiv(a, b, c, d int64) int64 {
	if d <= 0 {
		return 0
	}
	n := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	n.Mul(n, big.NewInt(c))
	n.Add(n, big.NewInt(d/2))
	return n.Quo(n, big.NewInt(d)).Int64()
}

// OvertimePay is the pay for minutes of overtime: the basis per hour (monthly ÷ days in month ÷ working hours, or
// a fixed hourly rate) × hours × multiplier, rounded half up.
func OvertimePay(r AttendanceRules, monthlyBasis int64, dim, minutes int) int64 {
	if minutes <= 0 {
		return 0
	}
	mult := int64(r.OvertimeMultiplierBp)
	switch r.OvertimeBasis {
	case OvertimeHourly:
		if r.OvertimeHourlyMinor == nil {
			return 0
		}
		return mulDiv(*r.OvertimeHourlyMinor, int64(minutes), mult, 60*10000)
	case OvertimeGross, OvertimeComponent:
		if monthlyBasis <= 0 || dim <= 0 || r.WorkMinutes <= 0 {
			return 0
		}
		return mulDiv(monthlyBasis, int64(minutes), mult, int64(dim)*int64(r.WorkMinutes)*10000)
	}
	return 0
}

// HoursLabel renders minutes as hours: 90 → "1.5 h", 125 → "2 h 5 min".
func HoursLabel(minutes int) string {
	h, m := minutes/60, minutes%60
	switch {
	case m == 0:
		return fmt.Sprintf("%d h", h)
	case m == 30:
		return fmt.Sprintf("%d.5 h", h)
	case h == 0:
		return fmt.Sprintf("%d min", m)
	}
	return fmt.Sprintf("%d h %d min", h, m)
}

// halfWord renders docked half days: 1 → "half a day", 3 → "1.5 days".
func halfWord(h int) string {
	if h == 1 {
		return "half a day"
	}
	return daysWord(h)
}

// applyAttendance docks late marks and early leaving at the monthly gross per half day (capped at avail, the pay
// left after structure deductions and leave) and adds overtime as an earning. lastGross and basis are monthly.
func (sl *Slip) applyAttendance(r AttendanceRules, marks []Mark, counted func(time.Time) bool, lastGross, basis int64, avail *int64) {
	var lates, earlies, minutes int
	for _, m := range marks {
		if !counted(day(m.Date)) {
			continue
		}
		if m.Late {
			lates++
		}
		if m.Early {
			earlies++
		}
		minutes += m.OvertimeMinutes
	}
	dock := func(code, what string, n, halves int) {
		if halves == 0 {
			return
		}
		amt := min(halvesAmount(lastGross, halves, sl.DaysInMonth), *avail)
		if amt <= 0 {
			return
		}
		*avail -= amt
		sl.DeductionsMinor += amt
		sl.NetMinor -= amt
		sl.Lines = append(sl.Lines, Line{ComponentID: uuid.Nil, Code: code, Kind: "deduction", AmountMinor: amt,
			Name: what + " (" + fmt.Sprint(n) + " → " + halfWord(halves) + ")"})
	}
	sl.LateMarks, sl.EarlyLeaves, sl.OvertimeMinutes = lates, earlies, minutes
	sl.LateHalves = docked(lates, r.LateCount, r.LateHalves)
	sl.EarlyHalves = docked(earlies, r.EarlyCount, r.EarlyHalves)
	dock(CodeLate, "Late arrivals", lates, sl.LateHalves)
	dock(CodeEarly, "Early leaving", earlies, sl.EarlyHalves)
	if r.OvertimeBasis == OvertimeOff {
		return
	}
	if pay := OvertimePay(r, basis, sl.DaysInMonth, minutes); pay > 0 {
		sl.Lines = append(sl.Lines, Line{ComponentID: uuid.Nil, Code: CodeOvertime, Kind: "earning", Taxable: r.OvertimeTaxable,
			AmountMinor: pay, Name: "Overtime (" + HoursLabel(minutes) + ")"})
		sl.GrossMinor += pay
		sl.NetMinor += pay
	}
}

// overtimeBasis is the monthly amount overtime is paid on: the gross of the last revision, or one component of it.
func overtimeBasis(r AttendanceRules, segs []Segment) int64 {
	if len(segs) == 0 {
		return 0
	}
	last := segs[len(segs)-1]
	switch r.OvertimeBasis {
	case OvertimeGross:
		return last.GrossMinor
	case OvertimeComponent:
		if r.OvertimeComponentID == nil {
			return 0
		}
		for _, l := range last.Lines {
			if l.ComponentID == *r.OvertimeComponentID {
				return l.AmountMinor
			}
		}
	}
	return 0
}

// ValidateAttendanceRules returns a field and message for the first problem, or "".
func ValidateAttendanceRules(r AttendanceRules) (string, string) {
	switch {
	case r.LateCount < 0 || r.LateCount > 31:
		return "late_count", "Use 0 (off) to 31."
	case r.LateHalves != 1 && r.LateHalves != 2:
		return "late_halves", "Dock half a day or a full day."
	case r.EarlyCount < 0 || r.EarlyCount > 31:
		return "early_count", "Use 0 (off) to 31."
	case r.EarlyHalves != 1 && r.EarlyHalves != 2:
		return "early_halves", "Dock half a day or a full day."
	case r.OvertimeMultiplierBp < 10000 || r.OvertimeMultiplierBp > 40000:
		return "overtime_multiplier_bp", "Use a multiplier from 1 to 4."
	case r.WorkMinutes < 60 || r.WorkMinutes > 960:
		return "work_minutes", "A working day is 1 to 16 hours."
	case r.OvertimeBasis == OvertimeComponent && r.OvertimeComponentID == nil:
		return "overtime_component_id", "Choose the component overtime is paid on."
	case r.OvertimeBasis == OvertimeHourly && (r.OvertimeHourlyMinor == nil || *r.OvertimeHourlyMinor <= 0):
		return "overtime_hourly_minor", "Enter the hourly rate."
	}
	return "", ""
}
