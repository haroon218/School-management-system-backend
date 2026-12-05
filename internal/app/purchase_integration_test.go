//go:build integration

package app

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

type poDTO struct {
	ID            uuid.UUID
	PONo          string `json:"po_no"`
	Status        string
	TotalMinor    int64 `json:"total_minor"`
	ReceivedMinor int64 `json:"received_minor"`
	Lines         []struct {
		ItemID      uuid.UUID `json:"item_id"`
		Qty         float64
		ReceivedQty float64 `json:"received_qty"`
		PendingQty  float64 `json:"pending_qty"`
	}
	Receipts []struct {
		EntryNo    string     `json:"entry_no"`
		ValueMinor int64      `json:"value_minor"`
		BillID     *uuid.UUID `json:"bill_id"`
		BillNumber string     `json:"bill_number"`
		BillStatus string     `json:"bill_status"`
	}
}

func TestPurchaseOrders(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("purchase-school", "owner@purchase.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	branch := years[0].BranchID
	roles := a.roles(tok)
	accTok, _ := a.inviteAndAccept(tok, "acc@purchase.test", roles["accountant"].ID)
	teacherTok, _ := a.inviteAndAccept(tok, "t@purchase.test", roles["teacher"].ID)

	var units []struct {
		ID   uuid.UUID
		Name string
	}
	expect(t, a.do("POST", "/inventory/units/defaults", tok, nil, &units), 200, "units")
	unit := map[string]uuid.UUID{}
	for _, u := range units {
		unit[u.Name] = u.ID
	}
	var chalk, paper, rope struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/inventory/items", tok, map[string]any{"name": "Chalk box", "unit_id": unit["Box"]}, &chalk), 201, "chalk")
	expect(t, a.do("POST", "/inventory/items", tok, map[string]any{"name": "A4 paper", "unit_id": unit["Ream"]}, &paper), 201, "paper")
	expect(t, a.do("POST", "/inventory/items", tok, map[string]any{"name": "Rope", "unit_id": unit["Metre"]}, &rope), 201, "rope")
	var store struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/inventory/stores", tok, map[string]any{"branch_id": branch, "name": "Main store"}, &store), 201, "store")
	var vendor struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/accounts/vendors", accTok, map[string]any{"name": "Stationers Ltd"}, &vendor), 201, "vendor")
	var vs []struct{ Name string }
	expect(t, a.do("GET", "/inventory/vendors?q=station", accTok, nil, &vs), 200, "vendors")
	if len(vs) != 1 {
		t.Fatalf("vendors: %+v", vs)
	}
	expect(t, a.do("GET", "/inventory/vendors", teacherTok, nil, nil), 403, "teacher vendors")

	// Today (UTC is never ahead of the school's day), so the bill falls in the open fiscal year.
	day := time.Now().UTC().Format(time.DateOnly)
	dayBefore := time.Now().UTC().AddDate(0, 0, -1).Format(time.DateOnly)
	order := func(extra map[string]any, lines ...map[string]any) map[string]any {
		body := map[string]any{"vendor_id": vendor.ID, "store_id": store.ID, "order_date": day, "lines": lines}
		for k, v := range extra {
			body[k] = v
		}
		return body
	}
	ol := func(id uuid.UUID, qty float64, cost int64) map[string]any {
		return map[string]any{"item_id": id, "qty": qty, "unit_cost_minor": cost}
	}

	// A draft, edited, then placed; the accountant raises it.
	var po poDTO
	expect(t, a.do("POST", "/inventory/purchase-orders", teacherTok, order(nil, ol(chalk.ID, 10, 15000)), nil), 403, "teacher po")
	expect(t, a.do("POST", "/inventory/purchase-orders", accTok, order(nil, ol(chalk.ID, 1.5, 15000)), nil), 422, "whole units")
	expect(t, a.do("POST", "/inventory/purchase-orders", accTok, order(nil, ol(chalk.ID, 1, 1), ol(chalk.ID, 2, 1)), nil), 422, "dup line")
	expect(t, a.do("POST", "/inventory/purchase-orders", accTok,
		order(map[string]any{"expected_date": dayBefore}, ol(chalk.ID, 1, 1)), nil), 422, "expected before order")
	expect(t, a.do("POST", "/inventory/purchase-orders", accTok, order(nil, ol(chalk.ID, 10, 15000)), &po), 201, "po")
	if po.Status != "draft" || !strings.HasPrefix(po.PONo, "PO-") || po.TotalMinor != 150000 {
		t.Fatalf("po: %+v", po)
	}
	id := po.ID.String()
	expect(t, a.do("POST", "/inventory/purchase-orders/"+id+"/receive", tok, map[string]any{"received_on": day,
		"lines": []any{map[string]any{"item_id": chalk.ID, "qty": 1}}}, nil), 409, "receive draft")
	expect(t, a.do("PUT", "/inventory/purchase-orders/"+id, accTok,
		order(map[string]any{"place": true}, ol(chalk.ID, 10, 15000), ol(paper.ID, 20, 120000)), &po), 200, "edit + place")
	if po.Status != "ordered" || po.TotalMinor != 150000+2400000 || len(po.Lines) != 2 {
		t.Fatalf("placed: %+v", po)
	}

	// First delivery: 6 chalk at the order cost and all the paper at a better price.
	receive := func(tk string, body map[string]any, want int) {
		t.Helper()
		expect(t, a.do("POST", "/inventory/purchase-orders/"+id+"/receive", tk, body, &po), want, "receive")
	}
	rl := func(item uuid.UUID, qty float64, cost ...int64) map[string]any {
		l := map[string]any{"item_id": item, "qty": qty}
		if len(cost) > 0 {
			l["unit_cost_minor"] = cost[0]
		}
		return l
	}
	receive(accTok, map[string]any{"received_on": day, "lines": []any{rl(chalk.ID, 6)}}, 403) // receiving is stock work
	receive(tok, map[string]any{"received_on": dayBefore, "lines": []any{rl(chalk.ID, 6)}}, 422)
	receive(tok, map[string]any{"received_on": day, "lines": []any{rl(rope.ID, 1)}}, 422)
	receive(tok, map[string]any{"received_on": day, "lines": []any{rl(chalk.ID, 11)}}, 422)
	receive(tok, map[string]any{"received_on": day, "reference": "DN-77",
		"lines": []any{rl(chalk.ID, 6), rl(paper.ID, 20, 110000)}}, 200)
	if po.Status != "partial" || len(po.Receipts) != 1 || po.Receipts[0].ValueMinor != 90000+2200000 ||
		po.Receipts[0].BillID == nil || po.Receipts[0].BillStatus != "pending" {
		t.Fatalf("first receipt: %+v", po)
	}
	expect(t, a.do("PUT", "/inventory/purchase-orders/"+id, accTok, order(nil, ol(chalk.ID, 1, 1)), nil), 409, "edit partial")
	expect(t, a.do("POST", "/inventory/purchase-orders/"+id+"/cancel", accTok, nil, nil), 409, "cancel partial")

	// The stock is in, and the bill books to Inventory for the received value; approving it posts.
	var bal []struct {
		ItemID     uuid.UUID `json:"item_id"`
		Qty        float64
		ValueMinor int64 `json:"value_minor"`
	}
	expect(t, a.do("GET", "/inventory/stock?item_id="+paper.ID.String(), tok, nil, &bal), 200, "stock")
	if len(bal) != 1 || bal[0].Qty != 20 || bal[0].ValueMinor != 2200000 {
		t.Fatalf("stock: %+v", bal)
	}
	var bill struct {
		Number     string
		Status     string
		Reference  *string
		TotalMinor int64      `json:"total_minor"`
		VendorID   *uuid.UUID `json:"vendor_id"`
		Lines      []struct {
			AccountCode string `json:"account_code"`
			AmountMinor int64  `json:"amount_minor"`
		}
	}
	billID := po.Receipts[0].BillID.String()
	expect(t, a.do("GET", "/accounts/bills/"+billID, accTok, nil, &bill), 200, "bill")
	if bill.TotalMinor != 2290000 || len(bill.Lines) != 2 || bill.Lines[0].AccountCode != "1600" ||
		bill.VendorID == nil || *bill.VendorID != vendor.ID || bill.Reference == nil || *bill.Reference != "DN-77" {
		t.Fatalf("bill: %+v", bill)
	}
	expect(t, a.do("POST", "/accounts/bills/"+billID+"/approve", tok, nil, &bill), 200, "approve bill")

	// The rest of the chalk never comes: close the order short.
	expect(t, a.do("POST", "/inventory/purchase-orders/"+id+"/close", accTok, nil, &po), 200, "close")
	if po.Status != "closed" || po.Receipts[0].BillStatus != "approved" {
		t.Fatalf("closed: %+v", po)
	}
	receive(tok, map[string]any{"received_on": day, "lines": []any{rl(chalk.ID, 1)}}, 409)

	// A second order is received in full in one go, then can't be cancelled; a draft can be deleted.
	var po2 poDTO
	expect(t, a.do("POST", "/inventory/purchase-orders", accTok, order(map[string]any{"place": true}, ol(chalk.ID, 4, 16000)), &po2), 201, "po2")
	expect(t, a.do("POST", "/inventory/purchase-orders/"+po2.ID.String()+"/receive", tok, map[string]any{"received_on": day,
		"lines": []any{rl(chalk.ID, 4)}}, &po2), 200, "receive po2")
	if po2.Status != "received" || po2.ReceivedMinor != 64000 {
		t.Fatalf("po2: %+v", po2)
	}
	expect(t, a.do("POST", "/inventory/purchase-orders/"+po2.ID.String()+"/cancel", accTok, nil, nil), 409, "cancel received")
	var draft poDTO
	expect(t, a.do("POST", "/inventory/purchase-orders", accTok, order(nil, ol(paper.ID, 1, 1)), &draft), 201, "draft")
	expect(t, a.do("DELETE", "/inventory/purchase-orders/"+po2.ID.String(), accTok, nil, nil), 409, "delete received")
	expect(t, a.do("DELETE", "/inventory/purchase-orders/"+draft.ID.String(), accTok, nil, nil), 204, "delete draft")

	var open []poDTO
	expect(t, a.do("GET", "/inventory/purchase-orders?status=open", tok, nil, &open), 200, "open")
	if len(open) != 0 {
		t.Fatalf("open: %+v", open)
	}
	var all []poDTO
	expect(t, a.do("GET", "/inventory/purchase-orders?q=stationers", tok, nil, &all), 200, "all")
	if len(all) != 2 {
		t.Fatalf("all: %+v", all)
	}
	expect(t, a.do("GET", "/inventory/purchase-orders?status=bogus", tok, nil, nil), 400, "bad status")
}
