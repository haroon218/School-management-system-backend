//go:build integration

package app

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

type saleDTO struct {
	ID         uuid.UUID
	SaleNo     string `json:"sale_no"`
	BuyerName  string `json:"buyer_name"`
	Payment    string
	TotalMinor int64      `json:"total_minor"`
	InvoiceID  *uuid.UUID `json:"invoice_id"`
	InvoiceNo  string     `json:"invoice_no"`
	EntryNo    string     `json:"entry_no"`
	Lines      []struct {
		ItemName       string `json:"item_name"`
		Qty            float64
		UnitPriceMinor int64 `json:"unit_price_minor"`
		AmountMinor    int64 `json:"amount_minor"`
	}
}

func TestStoreSales(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("store-school", "owner@store.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch := years[0].ID, years[0].BranchID
	roles := a.roles(tok)
	accTok, _ := a.inviteAndAccept(tok, "acc@store.test", roles["accountant"].ID)
	teacherTok, _ := a.inviteAndAccept(tok, "t@store.test", roles["teacher"].ID)

	var cls struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 3", "code": "G3"}, &cls), 201, "class")
	var ali studentDTO
	expect(t, a.do("POST", "/students", tok, map[string]any{
		"branch_id": branch, "first_name": "Ali", "dob": "2017-01-01", "gender": "male", "admission_date": "2024-01-01",
		"enrollment": map[string]any{"academic_year_id": year, "class_id": cls.ID},
		"guardians": []map[string]any{{"relationship": "father",
			"guardian": map[string]any{"full_name": "Ali Sr", "phone": "+923011222333", "email": "ali.sr@store.test"}}},
	}, &ali), 201, "admit")

	var units []struct {
		ID   uuid.UUID
		Name string
	}
	expect(t, a.do("POST", "/inventory/units/defaults", tok, nil, &units), 200, "units")
	unit := map[string]uuid.UUID{}
	for _, u := range units {
		unit[u.Name] = u.ID
	}
	var tie, book, chalk struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/inventory/items", tok, map[string]any{"name": "School tie", "unit_id": unit["Piece"],
		"is_saleable": true, "sale_price_minor": 45000}, &tie), 201, "tie")
	expect(t, a.do("POST", "/inventory/items", tok, map[string]any{"name": "Maths book", "unit_id": unit["Piece"],
		"is_saleable": true, "sale_price_minor": 120000}, &book), 201, "book")
	expect(t, a.do("POST", "/inventory/items", tok, map[string]any{"name": "Chalk box", "unit_id": unit["Box"]}, &chalk), 201, "chalk")
	var store struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/inventory/stores", tok, map[string]any{"branch_id": branch, "name": "Uniform shop"}, &store), 201, "store")
	day := time.Now().UTC().Format(time.DateOnly)
	expect(t, a.do("POST", "/inventory/entries", tok, map[string]any{"type": "receive", "store_id": store.ID, "entry_date": day,
		"lines": []any{
			map[string]any{"item_id": tie.ID, "qty": 10, "unit_cost_minor": 30000},
			map[string]any{"item_id": book.ID, "qty": 5, "unit_cost_minor": 90000},
			map[string]any{"item_id": chalk.ID, "qty": 5, "unit_cost_minor": 15000},
		}}, nil), 201, "stock")

	sale := func(tk string, body map[string]any, want int) saleDTO {
		t.Helper()
		var s saleDTO
		base := map[string]any{"store_id": store.ID, "sale_date": day}
		for k, v := range body {
			base[k] = v
		}
		expect(t, a.do("POST", "/inventory/sales", tk, base, &s), want, "sale")
		return s
	}
	sl := func(id uuid.UUID, qty float64, price ...int64) map[string]any {
		l := map[string]any{"item_id": id, "qty": qty}
		if len(price) > 0 {
			l["unit_price_minor"] = price[0]
		}
		return l
	}

	// Rules: permission, buyer, saleable only, enough stock.
	sale(teacherTok, map[string]any{"student_id": ali.ID, "payment": "cash", "lines": []any{sl(tie.ID, 1)}}, 403)
	sale(accTok, map[string]any{"payment": "cash", "lines": []any{sl(tie.ID, 1)}}, 422)
	sale(accTok, map[string]any{"buyer_name": "Visitor", "payment": "fee_ledger", "lines": []any{sl(tie.ID, 1)}}, 422)
	sale(accTok, map[string]any{"student_id": ali.ID, "payment": "cash", "lines": []any{sl(chalk.ID, 1)}}, 422)
	sale(accTok, map[string]any{"student_id": ali.ID, "payment": "cash", "lines": []any{sl(tie.ID, 11)}}, 422)

	// On the fee account: one invoice for the whole sale; the stock leaves the store.
	onAcc := sale(accTok, map[string]any{"student_id": ali.ID, "payment": "fee_ledger",
		"lines": []any{sl(tie.ID, 2), sl(book.ID, 1, 100000)}}, 201)
	if !strings.HasPrefix(onAcc.SaleNo, "SAL-") || onAcc.TotalMinor != 90000+100000 || onAcc.InvoiceID == nil ||
		len(onAcc.Lines) != 2 || !strings.HasPrefix(onAcc.EntryNo, "STK-") {
		t.Fatalf("on account: %+v", onAcc)
	}
	var inv invoiceDTO
	expect(t, a.do("GET", "/invoices/"+onAcc.InvoiceID.String(), tok, nil, &inv), 200, "invoice")
	if inv.NetMinor != 190000 || inv.PeriodLabel != "Store "+onAcc.SaleNo {
		t.Fatalf("invoice: %+v", inv)
	}
	var bal []struct{ Qty float64 }
	expect(t, a.do("GET", "/inventory/stock?item_id="+tie.ID.String(), tok, nil, &bal), 200, "stock")
	if len(bal) != 1 || bal[0].Qty != 8 {
		t.Fatalf("stock: %+v", bal)
	}

	// Cash to a named visitor posts Dr Cash / Cr School store sales.
	cash := sale(accTok, map[string]any{"buyer_name": "Uncle Raza", "payment": "cash", "lines": []any{sl(tie.ID, 1)}}, 201)
	if cash.InvoiceID != nil || cash.TotalMinor != 45000 || cash.BuyerName != "Uncle Raza" {
		t.Fatalf("cash: %+v", cash)
	}
	rec := a.do("GET", "/accounts/journals?source_type=store_sale", accTok, nil, nil)
	expect(t, rec, 200, "journals")
	if !strings.Contains(rec.Body.String(), `"source_type":"store_sale"`) || !strings.Contains(rec.Body.String(), "45000") {
		t.Fatalf("journals: %s", rec.Body.String())
	}

	// Lists and detail.
	var list []saleDTO
	expect(t, a.do("GET", "/inventory/sales?student_id="+ali.ID.String(), tok, nil, &list), 200, "list")
	if len(list) != 1 || list[0].BuyerName != "Ali" {
		t.Fatalf("list: %+v", list)
	}
	expect(t, a.do("GET", "/inventory/sales?payment=cash", tok, nil, &list), 200, "cash list")
	if len(list) != 1 {
		t.Fatalf("cash list: %+v", list)
	}
	expect(t, a.do("GET", "/inventory/sales?payment=card", tok, nil, nil), 400, "bad payment")
	var one saleDTO
	expect(t, a.do("GET", "/inventory/sales/"+onAcc.ID.String(), teacherTok, nil, nil), 403, "teacher detail")
	expect(t, a.do("GET", "/inventory/sales/"+onAcc.ID.String(), tok, nil, &one), 200, "detail")
	if len(one.Lines) != 2 || one.InvoiceNo == "" {
		t.Fatalf("detail: %+v", one)
	}

	// The family sees what their child bought.
	expect(t, a.do("POST", "/guardians/"+ali.Guardians[0].GuardianID.String()+"/portal-invite", tok, nil, nil), 200, "invite")
	var sess struct {
		AccessToken string `json:"access_token"`
	}
	expect(t, a.do("POST", "/auth/accept-invite", "", map[string]string{"token": a.mail.lastToken(t, "ali.sr@store.test"),
		"password": "parent-pass-1"}, &sess), 200, "accept")
	var mine []struct {
		SaleNo     string `json:"sale_no"`
		TotalMinor int64  `json:"total_minor"`
		InvoiceNo  string `json:"invoice_no"`
	}
	expect(t, a.do("GET", "/my/store-purchases", sess.AccessToken, nil, &mine), 200, "my purchases")
	if len(mine) != 1 || mine[0].SaleNo != onAcc.SaleNo || mine[0].InvoiceNo == "" {
		t.Fatalf("mine: %+v", mine)
	}
}
