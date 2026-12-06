package fees

import (
	"strconv"
	"time"

	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

// CSV columns of the fee exports (5.4). Amounts are plain decimals in the school's currency.

var invoiceColumns = []httpx.Column[InvoiceSummary]{
	{Header: "Invoice no", Value: func(i InvoiceSummary) string { return i.Number }},
	{Header: "Admission no", Value: func(i InvoiceSummary) string { return i.AdmissionNo }},
	{Header: "Student", Value: func(i InvoiceSummary) string { return i.StudentName }},
	{Header: "Period", Value: func(i InvoiceSummary) string { return i.PeriodLabel }},
	{Header: "Issued", Value: func(i InvoiceSummary) string { return i.IssueDate.Format(time.DateOnly) }},
	{Header: "Due", Value: func(i InvoiceSummary) string { return i.DueDate.Format(time.DateOnly) }},
	{Header: "Gross", Value: func(i InvoiceSummary) string { return httpx.CSVMoney(i.GrossMinor) }},
	{Header: "Discount", Value: func(i InvoiceSummary) string { return httpx.CSVMoney(i.DiscountMinor) }},
	{Header: "Fine", Value: func(i InvoiceSummary) string { return httpx.CSVMoney(i.FineMinor) }},
	{Header: "Net", Value: func(i InvoiceSummary) string { return httpx.CSVMoney(i.NetMinor) }},
	{Header: "Paid", Value: func(i InvoiceSummary) string { return httpx.CSVMoney(i.PaidMinor) }},
	{Header: "Balance", Value: func(i InvoiceSummary) string { return httpx.CSVMoney(i.BalanceMinor) }},
	{Header: "Status", Value: func(i InvoiceSummary) string { return i.Status }},
}

var paymentColumns = []httpx.Column[PaymentSummary]{
	{Header: "Receipt no", Value: func(p PaymentSummary) string { return p.ReceiptNo }},
	{Header: "Paid at", Value: func(p PaymentSummary) string { return p.PaidAt.UTC().Format(time.RFC3339) }},
	{Header: "Admission no", Value: func(p PaymentSummary) string { return p.AdmissionNo }},
	{Header: "Student", Value: func(p PaymentSummary) string { return p.StudentName }},
	{Header: "Amount", Value: func(p PaymentSummary) string { return httpx.CSVMoney(p.AmountMinor) }},
	{Header: "Mode", Value: func(p PaymentSummary) string { return p.Mode }},
	{Header: "Reference", Value: func(p PaymentSummary) string { return httpx.CSVText(p.Reference) }},
	{Header: "Status", Value: func(p PaymentSummary) string { return p.Status }},
}

var defaulterColumns = []httpx.Column[Defaulter]{
	{Header: "Admission no", Value: func(d Defaulter) string { return d.AdmissionNo }},
	{Header: "Student", Value: func(d Defaulter) string { return d.FullName }},
	{Header: "Class", Value: func(d Defaulter) string { return httpx.CSVText(d.ClassName) }},
	{Header: "Section", Value: func(d Defaulter) string { return httpx.CSVText(d.SectionName) }},
	{Header: "Guardian", Value: func(d Defaulter) string { return httpx.CSVText(d.GuardianName) }},
	{Header: "Guardian phone", Value: func(d Defaulter) string { return httpx.CSVText(d.GuardianPhone) }},
	{Header: "Overdue", Value: func(d Defaulter) string { return httpx.CSVMoney(d.OverdueMinor) }},
	{Header: "Oldest due", Value: func(d Defaulter) string { return d.OldestDueDate.Format(time.DateOnly) }},
	{Header: "Days overdue", Value: func(d Defaulter) string { return strconv.Itoa(d.DaysOverdue) }},
	{Header: "Invoices", Value: func(d Defaulter) string { return strconv.Itoa(d.Invoices) }},
}
