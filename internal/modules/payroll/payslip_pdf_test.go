package payroll

import (
	"strings"
	"testing"
)

func TestRenderPayslips(t *testing.T) {
	acct := "PK36SCBL0000001123456702"
	html, err := RenderPayslips(SlipDoc{School: "Greenfield <School>", Branch: "Main", Currency: "PKR", Period: "March 2026",
		Status: "computed", Slips: []Payslip{{PayslipRow: PayslipRow{EmployeeName: "Nadia", EmployeeCode: "EMP-001",
			PayableDays: 59, UnpaidLeaveDays: 2, AbsentDays: 1, GrossMinor: 15800000, DeductionsMinor: 37000, NetMinor: 15763000,
			PayMode: "bank"}, DaysInMonth: 31, AccountNumber: &acct, Lines: []Line{
			{Name: "Basic", Kind: "earning", AmountMinor: 10000000}, {Name: "EOBI", Kind: "deduction", AmountMinor: 37000}}}}})
	if err != nil {
		t.Fatal(err)
	}
	s := string(html)
	for _, want := range []string{"Greenfield &lt;School&gt;", "Payslip · March 2026", "Draft", "29.5 of 31", "PKR 157,630",
		"PKR 370", "Bank transfer", acct} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q", want)
		}
	}
	if formatMinor(1234550, "") != "12,345.50" || decimal(1234505) != "12345.05" || csvSafe("=cmd") != "'=cmd" {
		t.Fatal("format helpers")
	}
}
