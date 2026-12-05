package payroll

import (
	"strings"
	"testing"
	"time"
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

func TestRenderTaxCertificate(t *testing.T) {
	c := TaxCertificate{EmployeeName: "Nadia <N>", EmployeeCode: "EMP-001", Label: "2026–27", From: "2026-07", To: "2027-06",
		Months:     []TaxMonth{{Period: "2026-07", GrossMinor: 15000000, TaxableMinor: 15000000, TaxMinor: 1000000}},
		GrossMinor: 15000000, TaxableMinor: 15000000, TaxMinor: 1000000, school: "Greenfield", currency: "PKR"}
	html, err := RenderTaxCertificate(c, time.Date(2027, 7, 5, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	s := string(html)
	for _, want := range []string{"Nadia &lt;N&gt;", "Tax year 2026–27", "July 2026 to June 2027", "PKR 10,000", "5 Jul 2027"} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q", want)
		}
	}
}
