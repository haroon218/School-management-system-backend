package payroll

import (
	"strings"
	"testing"
)

func testSlip() Payslip {
	return Payslip{PayslipRow: PayslipRow{EmployeeName: "Nadia", EmployeeCode: "EMP-001", DesignationName: "Teacher",
		PayableDays: 58, GrossMinor: 15800000, DeductionsMinor: 37000, NetMinor: 15763000, PayMode: "bank"},
		Period: "2026-03", DaysInMonth: 31, Lines: []Line{
			{Name: "Basic", Kind: "earning", AmountMinor: 15800000}, {Name: "EOBI", Kind: "deduction", AmountMinor: 37000}}}
}

func TestSlipText(t *testing.T) {
	sl := testSlip()
	got := SlipText(sl, "PKR", "Main Campus", "1 Apr 2026")
	for _, want := range []string{"Payslip · March 2026 · Main Campus", "Nadia (EMP-001) · Teacher", "Paid days: 29 of 31",
		"  Basic: PKR 158,000", "  Gross: PKR 158,000", "  EOBI: PKR 370", "Net pay: PKR 157,630",
		"Paid on 1 Apr 2026 · Bank transfer"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "Year to date") || strings.Contains(got, "Leave balance") || strings.Contains(got, "Attendance") {
		t.Fatal("extras shown though not chosen")
	}

	sl.YTD = &SlipYTD{FiscalYear: "2025–26", Months: 9, GrossMinor: 142200000, TaxMinor: 900000, DeductionsMinor: 1233000, NetMinor: 140967000}
	sl.Leave = []SlipLeave{{Name: "Casual", Allowed: 20, Used: 3, Remaining: 17}}
	sl.Attendance = &SlipAttendance{Marked: 24, Present: 20, Late: 2, Absent: 1, OnLeave: 1, OvertimeMinutes: 95}
	got = SlipText(sl, "PKR", "Main Campus", "")
	for _, want := range []string{"Year to date (tax year 2025–26, 9 months)", "  Income tax: PKR 9,000", "  Net: PKR 1,409,670",
		"  Casual: 8.5 of 10 days left", "20 present · 2 late · 1 absent · 1 on leave · 1h 35m overtime"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "Paid on") {
		t.Fatal("paid line without a date")
	}
}

func TestAttendanceTextAndPDFExtras(t *testing.T) {
	if AttendanceText(SlipAttendance{}) != "No attendance marked" {
		t.Fatal("empty month")
	}
	sl := testSlip()
	sl.YTD = &SlipYTD{FiscalYear: "2025–26", Months: 1, GrossMinor: 100, NetMinor: 100}
	sl.Leave = []SlipLeave{{Name: "Sick <leave>", Allowed: 16, Used: 1, Remaining: 15}}
	sl.Attendance = &SlipAttendance{Marked: 2, Present: 1, HalfDay: 1}
	html, err := RenderPayslips(SlipDoc{School: "S", Currency: "PKR", Period: "March 2026", Status: "locked", Slips: []Payslip{sl}})
	if err != nil {
		t.Fatal(err)
	}
	s := string(html)
	for _, want := range []string{"tax year 2025–26 (1 month)", "Sick &lt;leave&gt;", "<td class=\"n\">7.5</td>",
		"1 present · 1 half day"} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q", want)
		}
	}
}
