package payroll

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func d(s string) time.Time { t, _ := time.Parse(time.DateOnly, s); return t }

var b, h, e = uuid.New(), uuid.New(), uuid.New()

func segment(from string, to *string, basic int64) Segment {
	rate := int32(4500)
	lines := []Line{
		{ComponentID: b, Code: "BASIC", Name: "Basic", Kind: "earning", AmountMinor: basic},
		{ComponentID: h, Code: "HRA", Name: "HRA", Kind: "earning", AmountMinor: percentOf(basic, rate), RateBp: &rate},
		{ComponentID: e, Code: "EOBI", Name: "EOBI", Kind: "deduction", AmountMinor: 37000},
	}
	var tp *time.Time
	if to != nil {
		t := d(*to)
		tp = &t
	}
	return Segment{From: d(from), To: tp, Lines: lines, GrossMinor: basic + percentOf(basic, rate)}
}

func TestComputeSlipFullMonth(t *testing.T) {
	s, ok := ComputeSlip(SlipInput{PeriodStart: d("2026-03-01"), Joining: d("2020-01-01"),
		Segments: []Segment{segment("2024-01-01", nil, 10000000)}})
	if !ok || s.GrossMinor != 14500000 || s.DeductionsMinor != 37000 || s.NetMinor != 14463000 || s.PayableHalves != 62 {
		t.Fatalf("%+v", s)
	}
}

func TestComputeSlipJoinMidMonthAndLeave(t *testing.T) {
	// Joins 16 March (16 of 31 days); 2 days unpaid leave over a Sunday (closed) and one absence.
	closed := map[time.Time]bool{d("2026-03-22"): true}
	s, ok := ComputeSlip(SlipInput{PeriodStart: d("2026-03-01"), Joining: d("2026-03-16"), Closed: closed,
		Segments:    []Segment{segment("2026-03-16", nil, 3100000)},
		UnpaidLeave: []LeaveSpan{{From: d("2026-03-21"), To: d("2026-03-23")}, {From: d("2026-03-10"), To: d("2026-03-10")}},
		Absences:    []Absence{{Date: d("2026-03-25")}, {Date: d("2026-03-26"), Half: true}, {Date: d("2026-03-21")}}})
	if !ok {
		t.Fatal("skipped")
	}
	// Basic 3,100,000 × 16/31 = 1,600,000; HRA 1,395,000 × 16/31 = 720,000.
	if s.GrossMinor != 2320000 || s.UnpaidHalves != 4 || s.AbsentHalves != 3 || s.PayableHalves != 32-7 {
		t.Fatalf("%+v", s)
	}
	// Daily gross 4,495,000/31 = 145,000: leave 2 days 290,000, absence 1.5 days 217,500.
	if s.Lines[3].Code != CodeUnpaidLeave || s.Lines[3].AmountMinor != 290000 || s.Lines[4].AmountMinor != 217500 ||
		s.Lines[4].Name != "Absence (1.5 days)" {
		t.Fatalf("%+v", s.Lines)
	}
	if s.NetMinor != 2320000-19097-290000-217500 { // EOBI 37,000 × 16/31 = 19,096.77 → 19,097
		t.Fatalf("net %d", s.NetMinor)
	}
}

func TestComputeSlipRevisionMidMonthAndExit(t *testing.T) {
	to := "2026-04-14"
	s, ok := ComputeSlip(SlipInput{PeriodStart: d("2026-04-01"), Joining: d("2020-01-01"), Exit: ptr(d("2026-04-20")),
		Segments: []Segment{segment("2025-01-01", &to, 3000000), segment("2026-04-15", nil, 6000000)}})
	if !ok {
		t.Fatal("skipped")
	}
	// 14 days at 3,000,000 + 6 days at 6,000,000 over 30: basic 1,400,000 + 1,200,000.
	if s.Lines[0].AmountMinor != 2600000 || s.PayableHalves != 40 || len(s.Lines) != 3 {
		t.Fatalf("%+v", s)
	}
}

func TestComputeSlipCapsDeductionsAndSkips(t *testing.T) {
	if _, ok := ComputeSlip(SlipInput{PeriodStart: d("2026-04-01"), Joining: d("2020-01-01"),
		Segments: []Segment{segment("2026-05-01", nil, 100)}}); ok {
		t.Fatal("no revision covers April")
	}
	var abs []Absence
	for i := 1; i <= 30; i++ {
		abs = append(abs, Absence{Date: time.Date(2026, 4, i, 0, 0, 0, 0, time.UTC)})
	}
	s, _ := ComputeSlip(SlipInput{PeriodStart: d("2026-04-01"), Joining: d("2020-01-01"),
		Segments: []Segment{segment("2025-01-01", nil, 3000000)}, Absences: abs})
	if s.NetMinor != 0 || s.PayableHalves != 0 {
		t.Fatalf("%+v", s)
	}
	if HalvesLabel(3) != "1.5" || HalvesLabel(4) != "2" {
		t.Fatal("labels")
	}
}

func ptr[T any](v T) *T { return &v }
