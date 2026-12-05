//go:build integration

package app

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

type moneyDTO struct {
	ID           uuid.UUID
	Code         string
	Name         string
	Kind         string
	BankName     *string `json:"bank_name"`
	BuiltIn      bool    `json:"built_in"`
	BalanceMinor int64   `json:"balance_minor"`
}

type vendorDTO struct {
	ID               uuid.UUID
	Name             string
	OutstandingMinor int64 `json:"outstanding_minor"`
}

type billDTO struct {
	ID            uuid.UUID
	Number        string
	Status        string
	TotalMinor    int64   `json:"total_minor"`
	PaidMinor     int64   `json:"paid_minor"`
	DueMinor      int64   `json:"due_minor"`
	JournalNumber *string `json:"journal_number"`
	RejectReason  *string `json:"reject_reason"`
	Lines         []struct {
		AmountMinor int64 `json:"amount_minor"`
	}
	Payments []struct {
		ID     uuid.UUID
		Status string
	}
}

type incomeDTO struct {
	ID            uuid.UUID
	Number        string
	Status        string
	AmountMinor   int64   `json:"amount_minor"`
	JournalNumber *string `json:"journal_number"`
}

func TestExpensesAndIncome(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("exp-school", "owner@exp.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	branch := years[0].BranchID
	roles := a.roles(tok)
	acctTok, _ := a.inviteAndAccept(tok, "acct@exp.test", roles["accountant"].ID)
	teacherTok, _ := a.inviteAndAccept(tok, "teacher@exp.test", roles["teacher"].ID)
	expect(t, a.do("GET", "/accounts/bills", teacherTok, nil, nil), 403, "teacher bills")

	var chart []acctDTO
	expect(t, a.do("GET", "/accounts/chart", acctTok, nil, &chart), 200, "chart")
	byKey, byCode := map[string]acctDTO{}, map[string]acctDTO{}
	for _, c := range chart {
		byCode[c.Code] = c
		if c.SystemKey != nil {
			byKey[*c.SystemKey] = c
		}
	}
	var expense, otherIncome = acctDTO{}, byKey["other_income"]
	for _, c := range chart {
		if c.Type == "expense" && !c.IsGroup && c.SystemKey == nil {
			expense = c
			break
		}
	}
	if expense.ID == uuid.Nil {
		t.Fatal("no plain expense account in the default chart")
	}

	// Money accounts: cash and bank seeded; owner adds a second bank.
	var money []moneyDTO
	expect(t, a.do("GET", "/accounts/money-accounts", acctTok, nil, &money), 200, "money")
	if len(money) != 2 || !money[0].BuiltIn {
		t.Fatalf("money: %+v", money)
	}
	cash, bank := money[0], money[1]
	if cash.Kind != "cash" {
		cash, bank = bank, cash
	}
	expect(t, a.do("POST", "/accounts/money-accounts", teacherTok, map[string]any{"name": "HBL", "kind": "bank"}, nil), 403, "teacher setup")
	var hbl moneyDTO
	expect(t, a.do("POST", "/accounts/money-accounts", tok, map[string]any{"name": "HBL current", "kind": "bank",
		"bank_name": "HBL", "account_number": "0123"}, &hbl), 201, "add bank")
	if hbl.Kind != "bank" || hbl.BuiltIn || hbl.Code == "" || *hbl.BankName != "HBL" {
		t.Fatalf("hbl: %+v", hbl)
	}
	expect(t, a.do("PUT", "/accounts/money-accounts/"+cash.ID.String(), tok, map[string]any{"name": "Cash", "kind": "cash",
		"is_active": false}, nil), 409, "deactivate built-in")

	// Vendors.
	var v vendorDTO
	expect(t, a.do("POST", "/accounts/vendors", acctTok, map[string]any{"name": "Stationers Ltd", "phone": "0300"}, &v), 201, "vendor")
	rec := a.do("POST", "/accounts/vendors", acctTok, map[string]any{"name": "stationers ltd"}, nil)
	expect(t, rec, 409, "dup vendor")
	wantCode(t, rec.Body.String(), "vendor_exists")

	var fys []fyDTO
	expect(t, a.do("GET", "/accounts/fiscal-years", acctTok, nil, &fys), 200, "fys")
	day := fys[0].StartDate
	billBody := func(amounts ...int64) map[string]any {
		lines := []map[string]any{}
		for _, n := range amounts {
			lines = append(lines, map[string]any{"account_id": expense.ID, "amount_minor": n, "description": "Paper"})
		}
		return map[string]any{"branch_id": branch, "vendor_id": v.ID, "bill_date": day, "lines": lines}
	}

	// Bad lines: income account, money account.
	bad := billBody(100)
	bad["lines"] = []map[string]any{{"account_id": otherIncome.ID, "amount_minor": 100}}
	expect(t, a.do("POST", "/accounts/bills", acctTok, bad, nil), 422, "income line")
	bad["lines"] = []map[string]any{{"account_id": cash.ID, "amount_minor": 100}}
	expect(t, a.do("POST", "/accounts/bills", acctTok, bad, nil), 422, "money line")

	// Draft → edit → submit → reject → resubmit → approve.
	var b billDTO
	expect(t, a.do("POST", "/accounts/bills", acctTok, billBody(3000, 2000), &b), 201, "bill")
	if b.Status != "draft" || b.TotalMinor != 5000 || !strings.HasPrefix(b.Number, "BIL-") || len(b.Lines) != 2 {
		t.Fatalf("bill: %+v", b)
	}
	expect(t, a.do("PUT", "/accounts/bills/"+b.ID.String(), acctTok, billBody(6000, 4000), &b), 200, "edit")
	expect(t, a.do("POST", "/accounts/bills/"+b.ID.String()+"/submit", acctTok, nil, &b), 200, "submit")
	expect(t, a.do("POST", "/accounts/bills/"+b.ID.String()+"/approve", acctTok, nil, nil), 403, "accountant approve")
	expect(t, a.do("POST", "/accounts/bills/"+b.ID.String()+"/reject", tok, map[string]any{"reason": "Wrong amount"}, &b), 200, "reject")
	if b.Status != "rejected" || b.RejectReason == nil {
		t.Fatalf("rejected: %+v", b)
	}
	expect(t, a.do("POST", "/accounts/bills/"+b.ID.String()+"/payments", acctTok, map[string]any{"money_account_id": cash.ID,
		"paid_on": day, "amount_minor": 1}, nil), 409, "pay unapproved")
	body := billBody(6000, 4000)
	body["submit"] = true
	expect(t, a.do("PUT", "/accounts/bills/"+b.ID.String(), acctTok, body, &b), 200, "resubmit")
	expect(t, a.do("POST", "/accounts/bills/"+b.ID.String()+"/approve", tok, nil, &b), 200, "approve")
	if b.Status != "approved" || b.JournalNumber == nil || b.DueMinor != 10000 {
		t.Fatalf("approved: %+v", b)
	}
	expect(t, a.do("PUT", "/accounts/bills/"+b.ID.String(), acctTok, billBody(1), nil), 409, "edit approved")
	var vs []vendorDTO
	expect(t, a.do("GET", "/accounts/vendors", acctTok, nil, &vs), 200, "vendors")
	if len(vs) != 1 || vs[0].OutstandingMinor != 10000 {
		t.Fatalf("vendors: %+v", vs)
	}

	// Pay part from the bank, part from cash; overpaying is refused.
	pay := func(acct uuid.UUID, amt int64) map[string]any {
		return map[string]any{"money_account_id": acct, "paid_on": day, "amount_minor": amt, "reference": "CHQ-1"}
	}
	expect(t, a.do("POST", "/accounts/bills/"+b.ID.String()+"/payments", acctTok, pay(expense.ID, 100), nil), 422, "pay from expense")
	expect(t, a.do("POST", "/accounts/bills/"+b.ID.String()+"/payments", acctTok, pay(hbl.ID, 7000), &b), 201, "pay bank")
	expect(t, a.do("POST", "/accounts/bills/"+b.ID.String()+"/payments", acctTok, pay(cash.ID, 3001), nil), 422, "overpay")
	expect(t, a.do("POST", "/accounts/bills/"+b.ID.String()+"/payments", acctTok, pay(cash.ID, 3000), &b), 201, "pay cash")
	if b.PaidMinor != 10000 || b.DueMinor != 0 || len(b.Payments) != 2 {
		t.Fatalf("paid: %+v", b)
	}
	expect(t, a.do("POST", "/accounts/bills/"+b.ID.String()+"/void", tok, nil, nil), 409, "void paid bill")

	// Other income into cash.
	var inc incomeDTO
	expect(t, a.do("POST", "/accounts/income", acctTok, map[string]any{"branch_id": branch, "received_on": day,
		"income_account_id": expense.ID, "money_account_id": cash.ID, "amount_minor": 500}, nil), 422, "income to expense acct")
	expect(t, a.do("POST", "/accounts/income", acctTok, map[string]any{"branch_id": branch, "received_on": day,
		"income_account_id": otherIncome.ID, "money_account_id": cash.ID, "amount_minor": 2500, "received_from": "Hall hire"}, &inc), 201, "income")
	if !strings.HasPrefix(inc.Number, "INC-") || inc.JournalNumber == nil || inc.Status != "posted" {
		t.Fatalf("income: %+v", inc)
	}

	// Balances: bank −7000, cash −3000 + 2500, AP 0, expense 10000.
	balances := func() map[uuid.UUID]int64 {
		var ms []moneyDTO
		expect(t, a.do("GET", "/accounts/money-accounts", acctTok, nil, &ms), 200, "money")
		out := map[uuid.UUID]int64{}
		for _, m := range ms {
			out[m.ID] = m.BalanceMinor
		}
		return out
	}
	bal := balances()
	if bal[hbl.ID] != -7000 || bal[cash.ID] != -500 || bal[bank.ID] != 0 {
		t.Fatalf("balances: %+v", bal)
	}
	expect(t, a.do("GET", "/accounts/chart", acctTok, nil, &chart), 200, "chart")
	for _, c := range chart {
		if (c.ID == byKey["accounts_payable"].ID && c.BalanceMinor != 0) || (c.ID == expense.ID && c.BalanceMinor != 10000) {
			t.Fatalf("account %s balance %d", c.Code, c.BalanceMinor)
		}
	}

	// Void the cash payment, then the income; balances come back.
	var payID uuid.UUID
	for _, p := range b.Payments {
		payID = p.ID
	}
	expect(t, a.do("POST", "/accounts/bills/"+b.ID.String()+"/payments/"+payID.String()+"/void", acctTok, nil, nil), 403, "accountant void")
	expect(t, a.do("POST", "/accounts/bills/"+b.ID.String()+"/payments/"+payID.String()+"/void", tok, nil, &b), 200, "void payment")
	if b.PaidMinor != 7000 || b.DueMinor != 3000 {
		t.Fatalf("after void: %+v", b)
	}
	expect(t, a.do("POST", "/accounts/bills/"+b.ID.String()+"/payments/"+payID.String()+"/void", tok, nil, nil), 409, "void twice")
	expect(t, a.do("POST", "/accounts/income/"+inc.ID.String()+"/void", tok, nil, &inc), 200, "void income")
	if inc.Status != "void" {
		t.Fatalf("income void: %+v", inc)
	}
	bal = balances()
	if bal[cash.ID] != 0 || bal[hbl.ID] != -7000 {
		t.Fatalf("balances after voids: %+v", bal)
	}

	// A second bill, approved and voided unpaid; a draft deleted.
	var b2 billDTO
	body = billBody(900)
	body["submit"] = true
	expect(t, a.do("POST", "/accounts/bills", acctTok, body, &b2), 201, "bill 2")
	expect(t, a.do("POST", "/accounts/bills/"+b2.ID.String()+"/approve", tok, nil, &b2), 200, "approve 2")
	expect(t, a.do("POST", "/accounts/bills/"+b2.ID.String()+"/void", tok, nil, &b2), 200, "void 2")
	if b2.Status != "void" || b2.DueMinor != 0 {
		t.Fatalf("void bill: %+v", b2)
	}
	var b3 billDTO
	expect(t, a.do("POST", "/accounts/bills", acctTok, billBody(50), &b3), 201, "bill 3")
	expect(t, a.do("DELETE", "/accounts/bills/"+b3.ID.String(), acctTok, nil, nil), 204, "delete draft")

	// Lists and the journal trail.
	var list []billDTO
	expect(t, a.do("GET", "/accounts/bills?unpaid=true", acctTok, nil, &list), 200, "unpaid")
	if len(list) != 1 || list[0].ID != b.ID {
		t.Fatalf("unpaid: %+v", list)
	}
	expect(t, a.do("GET", "/accounts/bills?status=void", acctTok, nil, &list), 200, "void list")
	if len(list) != 1 {
		t.Fatalf("void list: %+v", list)
	}
	var incs []incomeDTO
	expect(t, a.do("GET", "/accounts/income", acctTok, nil, &incs), 200, "incomes")
	if len(incs) != 1 || incs[0].Status != "void" {
		t.Fatalf("incomes: %+v", incs)
	}
	var js []journalDTO
	expect(t, a.do("GET", "/accounts/journals?source_type=expense", acctTok, nil, &js), 200, "expense journals")
	// bill 1, 2 payments, payment void, bill 2, bill 2 void.
	if len(js) != 6 {
		t.Fatalf("expense journals: %d", len(js))
	}
	expect(t, a.do("GET", "/accounts/journals?source_type=income", acctTok, nil, &js), 200, "income journals")
	if len(js) != 2 {
		t.Fatalf("income journals: %d", len(js))
	}
	_ = byCode
}
