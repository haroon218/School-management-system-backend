// Package accounts is the general ledger (M14): chart of accounts, fiscal years and double-entry journals.
package accounts

import (
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
)

// Account types and the side their balance normally sits on.
const (
	TypeAsset     = "asset"
	TypeLiability = "liability"
	TypeEquity    = "equity"
	TypeIncome    = "income"
	TypeExpense   = "expense"
)

// DebitNormal reports whether an account type's balance grows with debits (assets and expenses).
func DebitNormal(typ string) bool { return typ == TypeAsset || typ == TypeExpense }

// Balance is the signed balance on the account's normal side: debit − credit for assets/expenses, else the reverse.
func Balance(typ string, debit, credit int64) int64 {
	if DebitNormal(typ) {
		return debit - credit
	}
	return credit - debit
}

// System keys other modules post to (3.7). Their accounts can be renamed but not removed.
const (
	KeyCash              = "cash"
	KeyBank              = "bank"
	KeyFeesReceivable    = "fees_receivable"
	KeyStaffLoans        = "staff_loans"
	KeySalariesPayable   = "salaries_payable"
	KeyTaxPayable        = "tax_payable"
	KeyAccountsPayable   = "accounts_payable"
	KeyFeeAdvances       = "fee_advances"
	KeyRetainedEarnings  = "retained_earnings"
	KeyFeeIncome         = "fee_income"
	KeyFineIncome        = "fine_income"
	KeyOtherIncome       = "other_income"
	KeySalariesExpense   = "salaries_expense"
	KeyFeeDiscounts      = "fee_discounts"
	KeyDeductionsPayable = "deductions_payable"
	KeyInventory         = "inventory"
	KeyStoreSales        = "store_sales"
	KeyDepreciation      = "depreciation"
	KeyAccumDepreciation = "accumulated_depreciation"
	KeySchemesPayable    = "contributions_payable"
	KeyGratuity          = "gratuity_provision"
	KeyEmployerContrib   = "employer_contributions"
	KeyReimbursements    = "staff_reimbursements"
)

type seedAccount struct {
	code, name, parent, typ, key string
	group                        bool
}

// defaultChart is seeded the first time accounting is opened (D052). Codes are the usual 4-digit scheme.
var defaultChart = []seedAccount{
	{"1000", "Assets", "", TypeAsset, "", true},
	{"1100", "Cash and bank", "1000", TypeAsset, "", true},
	{"1110", "Cash in hand", "1100", TypeAsset, KeyCash, false},
	{"1120", "Bank accounts", "1100", TypeAsset, KeyBank, false},
	{"1200", "Fees receivable", "1000", TypeAsset, KeyFeesReceivable, false},
	{"1300", "Staff loans and advances", "1000", TypeAsset, KeyStaffLoans, false},
	{"1400", "Prepayments and deposits", "1000", TypeAsset, "", false},
	{"1500", "Fixed assets", "1000", TypeAsset, "", false},
	{"1590", "Accumulated depreciation", "1000", TypeAsset, KeyAccumDepreciation, false},
	{"1600", "Inventory (stores)", "1000", TypeAsset, KeyInventory, false},
	{"2000", "Liabilities", "", TypeLiability, "", true},
	{"2100", "Salaries payable", "2000", TypeLiability, KeySalariesPayable, false},
	{"2200", "Income tax withheld", "2000", TypeLiability, KeyTaxPayable, false},
	{"2300", "Accounts payable", "2000", TypeLiability, KeyAccountsPayable, false},
	{"2400", "Fees received in advance", "2000", TypeLiability, KeyFeeAdvances, false},
	{"2500", "Security deposits held", "2000", TypeLiability, "", false},
	{"2600", "Payroll deductions payable", "2000", TypeLiability, KeyDeductionsPayable, false},
	{"2700", "Staff schemes payable", "2000", TypeLiability, KeySchemesPayable, false},
	{"2800", "Gratuity provision", "2000", TypeLiability, KeyGratuity, false},
	{"3000", "Equity", "", TypeEquity, "", true},
	{"3100", "Owner's capital", "3000", TypeEquity, "", false},
	{"3200", "Retained earnings", "3000", TypeEquity, KeyRetainedEarnings, false},
	{"4000", "Income", "", TypeIncome, "", true},
	{"4100", "Fee income", "4000", TypeIncome, KeyFeeIncome, false},
	{"4200", "Late fee fines", "4000", TypeIncome, KeyFineIncome, false},
	{"4300", "Other income", "4000", TypeIncome, KeyOtherIncome, false},
	{"4400", "School store sales", "4000", TypeIncome, KeyStoreSales, false},
	{"5000", "Expenses", "", TypeExpense, "", true},
	{"5100", "Salaries and wages", "5000", TypeExpense, KeySalariesExpense, false},
	{"5150", "Employer contributions", "5000", TypeExpense, KeyEmployerContrib, false},
	{"5160", "Staff reimbursements", "5000", TypeExpense, KeyReimbursements, false},
	{"5200", "Utilities", "5000", TypeExpense, "", false},
	{"5300", "Rent", "5000", TypeExpense, "", false},
	{"5400", "Repairs and maintenance", "5000", TypeExpense, "", false},
	{"5500", "Stationery and supplies", "5000", TypeExpense, "", false},
	{"5600", "Transport", "5000", TypeExpense, "", false},
	{"5700", "Fee discounts and write-offs", "5000", TypeExpense, KeyFeeDiscounts, false},
	{"5800", "Depreciation", "5000", TypeExpense, KeyDepreciation, false},
	{"5900", "Miscellaneous expenses", "5000", TypeExpense, "", false},
}

// LineIn is one debit or credit of a journal.
type LineIn struct {
	AccountID   uuid.UUID `json:"account_id"`
	DebitMinor  int64     `json:"debit_minor"`
	CreditMinor int64     `json:"credit_minor"`
	Memo        *string   `json:"memo"`
}

// CheckLines validates a journal's lines: at least two, each with one positive side, debits equal to credits.
// It returns the total and, on failure, the bad line index (-1 for the whole entry) and why.
func CheckLines(lines []LineIn) (total int64, bad int, msg string) {
	if len(lines) < 2 {
		return 0, -1, "A journal needs at least two lines."
	}
	var credit int64
	for i, l := range lines {
		if l.DebitMinor < 0 || l.CreditMinor < 0 || (l.DebitMinor > 0) == (l.CreditMinor > 0) {
			return 0, i, "Each line is either a debit or a credit, above zero."
		}
		total += l.DebitMinor
		credit += l.CreditMinor
	}
	if total != credit {
		return 0, -1, fmt.Sprintf("Debits (%d) and credits (%d) must be equal.", total, credit)
	}
	return total, -1, ""
}

// Reverse swaps every line's debit and credit.
func Reverse(lines []LineIn) []LineIn {
	out := make([]LineIn, len(lines))
	for i, l := range lines {
		out[i] = LineIn{AccountID: l.AccountID, DebitMinor: l.CreditMinor, CreditMinor: l.DebitMinor, Memo: l.Memo}
	}
	return out
}

// Node is an account in the chart with its depth and rolled-up totals.
type Node struct {
	ID          uuid.UUID
	ParentID    *uuid.UUID
	Code        string
	Type        string
	IsGroup     bool
	DebitMinor  int64
	CreditMinor int64
	Depth       int
}

// Rollup orders nodes depth-first by code (parents before children) and adds each account's totals to its
// ancestors. Orphans (a missing parent) are treated as roots.
func Rollup(nodes []Node) []Node {
	byID := make(map[uuid.UUID]int, len(nodes))
	for i, n := range nodes {
		byID[n.ID] = i
	}
	kids := map[uuid.UUID][]int{}
	var roots []int
	for i, n := range nodes {
		if n.ParentID != nil {
			if _, ok := byID[*n.ParentID]; ok {
				kids[*n.ParentID] = append(kids[*n.ParentID], i)
				continue
			}
		}
		roots = append(roots, i)
	}
	byCode := func(ix []int) {
		sort.Slice(ix, func(a, b int) bool { return nodes[ix[a]].Code < nodes[ix[b]].Code })
	}
	out := make([]Node, 0, len(nodes))
	seen := map[uuid.UUID]bool{}
	var walk func(i, depth int) (int64, int64)
	walk = func(i, depth int) (int64, int64) {
		n := nodes[i]
		if seen[n.ID] { // defensive: a cycle never recurses forever
			return 0, 0
		}
		seen[n.ID] = true
		pos := len(out)
		n.Depth = depth
		out = append(out, n)
		ch := kids[n.ID]
		byCode(ch)
		for _, c := range ch {
			d, cr := walk(c, depth+1)
			n.DebitMinor += d
			n.CreditMinor += cr
		}
		out[pos] = n
		return n.DebitMinor, n.CreditMinor
	}
	byCode(roots)
	for _, r := range roots {
		walk(r, 0)
	}
	return out
}

// FiscalYearFor is the year (start, end, name) containing day when years start in startMonth.
func FiscalYearFor(day time.Time, startMonth int) (time.Time, time.Time, string) {
	y := day.Year()
	if int(day.Month()) < startMonth {
		y--
	}
	start := time.Date(y, time.Month(startMonth), 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(1, 0, -1)
	name := fmt.Sprintf("FY %d", y)
	if end.Year() != start.Year() {
		name = fmt.Sprintf("FY %d–%02d", y, end.Year()%100)
	}
	return start, end, name
}

// monthEnd is the last day of t's month.
func monthEnd(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month()+1, 0, 0, 0, 0, 0, time.UTC)
}
