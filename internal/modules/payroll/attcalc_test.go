package payroll

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func apr(day int) time.Time { return time.Date(2026, 4, day, 0, 0, 0, 0, time.UTC) }

func TestAttendanceRulesOnSlip(t *testing.T) {
	basic, hra := uuid.New(), uuid.New()
	seg := Segment{From: apr(1), GrossMinor: 300_000, Lines: []Line{
		{ComponentID: basic, Code: "BASIC", Kind: "earning", Taxable: true, AmountMinor: 200_000},
		{ComponentID: hra, Code: "HRA", Kind: "earning", AmountMinor: 100_000},
	}}
	rules := DefaultAttendanceRules()
	rules.LateCount, rules.LateHalves = 3, 1   // 3 lates = ½ day
	rules.EarlyCount, rules.EarlyHalves = 2, 2 // 2 early = 1 day
	rules.OvertimeBasis, rules.OvertimeComponentID = OvertimeComponent, &basic
	var marks []Mark
	for i := 1; i <= 7; i++ {
		marks = append(marks, Mark{Date: apr(i), Late: true})
	}
	marks = append(marks, Mark{Date: apr(8), Early: true}, Mark{Date: apr(9), Early: true},
		Mark{Date: apr(10), OvertimeMinutes: 90}, Mark{Date: apr(11), OvertimeMinutes: 30},
		Mark{Date: apr(20), Late: true, OvertimeMinutes: 600}) // on unpaid leave: not counted
	sl, ok := ComputeSlip(SlipInput{PeriodStart: apr(1), Joining: apr(1), Segments: []Segment{seg},
		UnpaidLeave: []LeaveSpan{{From: apr(20), To: apr(20)}}, Rules: &rules, Marks: marks})
	if !ok {
		t.Fatal("skipped")
	}
	// 30 days: 10,000 a day. Leave 10,000; 7 lates → 2 halves = 10,000; 2 early → 1 day = 10,000.
	// Overtime: 200,000 ÷ 30 ÷ 8 h × 2 h × 1.5 = 2,500.
	want := map[string]int64{CodeUnpaidLeave: 10_000, CodeLate: 10_000, CodeEarly: 10_000, CodeOvertime: 2_500}
	for _, l := range sl.Lines {
		if w, ok := want[l.Code]; ok {
			if l.AmountMinor != w {
				t.Errorf("%s = %d, want %d (%s)", l.Code, l.AmountMinor, w, l.Name)
			}
			delete(want, l.Code)
		}
	}
	if len(want) > 0 {
		t.Fatalf("missing lines %v in %+v", want, sl.Lines)
	}
	if sl.LateMarks != 7 || sl.LateHalves != 2 || sl.EarlyLeaves != 2 || sl.EarlyHalves != 2 || sl.OvertimeMinutes != 120 {
		t.Fatalf("counts: %+v", sl)
	}
	if sl.GrossMinor != 302_500 || sl.DeductionsMinor != 30_000 || sl.NetMinor != 272_500 {
		t.Fatalf("totals: gross %d ded %d net %d", sl.GrossMinor, sl.DeductionsMinor, sl.NetMinor)
	}
	// Taxable: basic 200k less (30k docked × 200/300) = 180k, plus taxable overtime 2.5k.
	if got := TaxableMinor(sl); got != 182_500 {
		t.Fatalf("taxable = %d", got)
	}
}

func TestAttendanceRulesOffAndCaps(t *testing.T) {
	seg := Segment{From: apr(1), GrossMinor: 30_000, Lines: []Line{{ComponentID: uuid.New(), Kind: "earning", AmountMinor: 30_000}}}
	def := DefaultAttendanceRules()
	marks := []Mark{{Date: apr(1), Late: true}, {Date: apr(2), Late: true}, {Date: apr(3), Early: true, OvertimeMinutes: 60}}
	sl, _ := ComputeSlip(SlipInput{PeriodStart: apr(1), Joining: apr(1), Segments: []Segment{seg}, Rules: &def, Marks: marks})
	if len(sl.Lines) != 1 || sl.NetMinor != 30_000 || sl.LateMarks != 2 || sl.OvertimeMinutes != 60 {
		t.Fatalf("defaults should change nothing: %+v", sl)
	}
	// Docking never goes below zero: 1 late = 1 day on a joiner with one day of pay.
	r := def
	r.LateCount, r.LateHalves = 1, 2
	sl, _ = ComputeSlip(SlipInput{PeriodStart: apr(1), Joining: apr(30), Segments: []Segment{seg}, Rules: &r,
		Marks: []Mark{{Date: apr(30), Late: true}, {Date: apr(1), Late: true}}})
	if sl.NetMinor != 0 || sl.LateMarks != 1 {
		t.Fatalf("capped: %+v", sl)
	}
}

func TestOvertimePay(t *testing.T) {
	rate := int64(1_000)
	r := DefaultAttendanceRules()
	r.OvertimeBasis, r.OvertimeHourlyMinor = OvertimeHourly, &rate
	if got := OvertimePay(r, 0, 30, 90); got != 2_250 {
		t.Fatalf("hourly = %d", got)
	}
	r.OvertimeBasis = OvertimeGross
	if got := OvertimePay(r, 9_000_000_000_000, 31, 960*31); got <= 0 {
		t.Fatalf("large basis overflowed: %d", got)
	}
	if HoursLabel(90) != "1.5 h" || HoursLabel(125) != "2 h 5 min" || HoursLabel(45) != "45 min" || HoursLabel(120) != "2 h" {
		t.Fatal("labels")
	}
	if docked(7, 3, 1) != 2 || docked(2, 3, 1) != 0 || docked(5, 0, 2) != 0 {
		t.Fatal("docked")
	}
	bad := DefaultAttendanceRules()
	bad.OvertimeBasis = OvertimeComponent
	if f, _ := ValidateAttendanceRules(bad); f != "overtime_component_id" {
		t.Fatalf("validate: %s", f)
	}
}
