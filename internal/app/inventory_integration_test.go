//go:build integration

package app

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

type ivItemDTO struct {
	ID         uuid.UUID
	Name       string
	Qty        float64
	ValueMinor int64 `json:"value_minor"`
	Low        bool
	Active     bool
}

type ivEntryDTO struct {
	ID         uuid.UUID
	EntryNo    string `json:"entry_no"`
	Type       string
	ValueMinor int64  `json:"value_minor"`
	IssuedTo   string `json:"issued_to"`
	Lines      []struct {
		ItemName      string `json:"item_name"`
		Qty           float64
		UnitCostMinor int64 `json:"unit_cost_minor"`
		ValueMinor    int64 `json:"value_minor"`
	}
}

func TestInventory(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("inventory-school", "owner@inventory.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	branch := years[0].BranchID
	roles := a.roles(tok)
	teacherTok, _ := a.inviteAndAccept(tok, "t@inventory.test", roles["teacher"].ID)
	accTok, _ := a.inviteAndAccept(tok, "acc@inventory.test", roles["accountant"].ID)

	// Masters: default units, a category, items.
	var units []struct {
		ID       uuid.UUID
		Name     string
		Decimals bool
	}
	expect(t, a.do("POST", "/inventory/units/defaults", teacherTok, nil, nil), 403, "teacher units")
	expect(t, a.do("POST", "/inventory/units/defaults", tok, nil, &units), 200, "default units")
	unit := map[string]uuid.UUID{}
	for _, u := range units {
		unit[u.Name] = u.ID
	}
	if len(units) != 9 || unit["Piece"] == uuid.Nil || unit["Kilogram"] == uuid.Nil {
		t.Fatalf("units: %+v", units)
	}
	expect(t, a.do("POST", "/inventory/units", tok, map[string]any{"name": "piece", "symbol": "p"}, nil), 409, "dup unit")
	var cat struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/inventory/categories", tok, map[string]any{"name": "Stationery"}, &cat), 201, "category")
	expect(t, a.do("POST", "/inventory/categories", tok, map[string]any{"name": "stationery"}, nil), 409, "dup category")

	newItem := func(name string, unitID uuid.UUID, extra map[string]any, want int) ivItemDTO {
		t.Helper()
		body := map[string]any{"name": name, "unit_id": unitID, "category_id": cat.ID}
		for k, v := range extra {
			body[k] = v
		}
		var it ivItemDTO
		expect(t, a.do("POST", "/inventory/items", tok, body, &it), want, "item "+name)
		return it
	}
	chalk := newItem("Chalk box", unit["Box"], map[string]any{"sku": "CHK-1", "reorder_level": 5}, 201)
	paint := newItem("Floor paint", unit["Litre"], nil, 201)
	newItem("Chalk  box", unit["Box"], nil, 409)
	newItem("Duster", unit["Piece"], map[string]any{"sku": "chk-1"}, 409)
	newItem("Tie", unit["Piece"], map[string]any{"is_saleable": true}, 422) // needs a price
	newItem("Rope", unit["Piece"], map[string]any{"reorder_level": 1.5}, 422)

	// Stores: a main store and a lab store.
	var main, lab struct {
		ID         uuid.UUID
		ValueMinor int64 `json:"value_minor"`
	}
	expect(t, a.do("POST", "/inventory/stores", tok, map[string]any{"branch_id": branch, "name": "Main store"}, &main), 201, "store")
	expect(t, a.do("POST", "/inventory/stores", tok, map[string]any{"branch_id": branch, "name": "main STORE"}, nil), 409, "dup store")
	expect(t, a.do("POST", "/inventory/stores", tok, map[string]any{"branch_id": branch, "name": "Science lab"}, &lab), 201, "lab")

	entry := func(tk string, body map[string]any, want int) ivEntryDTO {
		t.Helper()
		var e ivEntryDTO
		expect(t, a.do("POST", "/inventory/entries", tk, body, &e), want, "entry "+body["type"].(string))
		return e
	}
	line := func(id uuid.UUID, qty float64, cost ...int64) map[string]any {
		l := map[string]any{"item_id": id, "qty": qty}
		if len(cost) > 0 {
			l["unit_cost_minor"] = cost[0]
		}
		return l
	}
	today := "2026-01-01" // the past is always fine
	// Receive 10 chalk at 100 and 2.5 L paint at 400; then 10 more chalk at 200.
	recv := map[string]any{"type": "receive", "store_id": main.ID, "entry_date": today, "reference": "Opening",
		"lines": []any{line(chalk.ID, 10, 10000), line(paint.ID, 2.5, 40000)}}
	entry(teacherTok, recv, 403)
	entry(accTok, recv, 403)
	r1 := entry(tok, recv, 201)
	if !strings.HasPrefix(r1.EntryNo, "STK-") || r1.ValueMinor != 200000 || len(r1.Lines) != 2 {
		t.Fatalf("receive: %+v", r1)
	}
	entry(tok, map[string]any{"type": "receive", "store_id": main.ID, "entry_date": today,
		"lines": []any{line(chalk.ID, 10, 20000)}}, 201)
	entry(tok, map[string]any{"type": "receive", "store_id": main.ID, "entry_date": today,
		"lines": []any{line(chalk.ID, 1.5, 100)}}, 422) // boxes are whole
	entry(tok, map[string]any{"type": "receive", "store_id": main.ID, "entry_date": "2999-01-01",
		"lines": []any{line(chalk.ID, 1, 100)}}, 422)
	entry(tok, map[string]any{"type": "receive", "store_id": main.ID, "entry_date": today,
		"lines": []any{line(chalk.ID, 1, 100), line(chalk.ID, 2, 100)}}, 422)

	// Issue 3 chalk to a teacher (needs someone to issue to); 3 × average 150 = 450.
	issue := map[string]any{"type": "issue", "store_id": main.ID, "entry_date": today, "lines": []any{line(chalk.ID, 3)}}
	entry(tok, issue, 422)
	issue["issued_to"] = "Class 5 teacher"
	is := entry(tok, issue, 201)
	if is.Lines[0].Qty != -3 || is.Lines[0].UnitCostMinor != 15000 || is.Lines[0].ValueMinor != -45000 || is.IssuedTo != "Class 5 teacher" {
		t.Fatalf("issue: %+v", is)
	}
	entry(tok, map[string]any{"type": "issue", "store_id": main.ID, "entry_date": today, "issued_to": "x",
		"lines": []any{line(chalk.ID, 18)}}, 422) // only 17 left

	// Move 1.25 L of paint to the lab; value moves with it.
	tr := map[string]any{"type": "transfer", "store_id": main.ID, "entry_date": today, "lines": []any{line(paint.ID, 1.25)}}
	entry(tok, tr, 422)
	tr["to_store_id"] = main.ID
	entry(tok, tr, 422)
	tr["to_store_id"] = lab.ID
	entry(tok, tr, 201)

	// Adjust: a broken box (needs a reason).
	adj := map[string]any{"type": "adjust", "store_id": main.ID, "entry_date": today, "lines": []any{line(chalk.ID, -1)}}
	entry(tok, adj, 422)
	adj["notes"] = "Broken in the cupboard"
	entry(tok, adj, 201)

	// Balances: chalk 16 at 150 = 2400.00, low flags at the reorder level; paint split between stores.
	var stock []struct {
		StoreName    string `json:"store_name"`
		ItemName     string `json:"item_name"`
		Qty          float64
		ValueMinor   int64 `json:"value_minor"`
		AvgCostMinor int64 `json:"avg_cost_minor"`
	}
	expect(t, a.do("GET", "/inventory/stock", accTok, nil, &stock), 200, "stock")
	got := map[string]float64{}
	for _, b := range stock {
		got[b.StoreName+"/"+b.ItemName] = b.Qty
		if b.ItemName == "Chalk box" && (b.ValueMinor != 240000 || b.AvgCostMinor != 15000) {
			t.Fatalf("chalk value: %+v", b)
		}
	}
	if got["Main store/Chalk box"] != 16 || got["Main store/Floor paint"] != 1.25 || got["Science lab/Floor paint"] != 1.25 {
		t.Fatalf("stock: %+v", stock)
	}
	var items []ivItemDTO
	expect(t, a.do("GET", "/inventory/items?q=chalk", tok, nil, &items), 200, "items")
	if len(items) != 1 || items[0].Qty != 16 || items[0].Low {
		t.Fatalf("items: %+v", items)
	}
	entry(tok, map[string]any{"type": "issue", "store_id": main.ID, "entry_date": today, "issued_to": "Staff room",
		"lines": []any{line(chalk.ID, 11)}}, 201)
	expect(t, a.do("GET", "/inventory/items?low=true", tok, nil, &items), 200, "low")
	if len(items) != 1 || items[0].Name != "Chalk box" || !items[0].Low || items[0].ValueMinor != 75000 {
		t.Fatalf("low: %+v", items)
	}

	// A return comes back at the average; the stock card shows every movement with the running balance.
	entry(tok, map[string]any{"type": "return", "store_id": main.ID, "entry_date": today, "issued_to": "Staff room",
		"lines": []any{line(chalk.ID, 1)}}, 201)
	var card []struct {
		Type       string
		Qty        float64
		BalanceQty float64 `json:"balance_qty"`
	}
	expect(t, a.do("GET", "/inventory/items/"+chalk.ID.String()+"/ledger", tok, nil, &card), 200, "ledger")
	if len(card) != 6 || card[0].Type != "return" || card[0].BalanceQty != 6 || card[len(card)-1].BalanceQty != 10 {
		t.Fatalf("ledger: %+v", card)
	}
	var entries []ivEntryDTO
	expect(t, a.do("GET", "/inventory/entries?type=issue", tok, nil, &entries), 200, "entries")
	if len(entries) != 2 {
		t.Fatalf("entries: %+v", entries)
	}
	expect(t, a.do("GET", "/inventory/entries/"+entries[0].ID.String(), tok, nil, &is), 200, "entry detail")

	// Things with history are archived, not deleted; archiving needs the stock gone.
	expect(t, a.do("DELETE", "/inventory/items/"+chalk.ID.String(), tok, nil, nil), 409, "item used")
	expect(t, a.do("PUT", "/inventory/items/"+chalk.ID.String(), tok, map[string]any{"name": "Chalk box",
		"unit_id": unit["Box"], "active": false}, nil), 422, "archive stocked")
	expect(t, a.do("DELETE", "/inventory/stores/"+lab.ID.String(), tok, nil, nil), 409, "store used")
	expect(t, a.do("PUT", "/inventory/units/"+unit["Litre"].String(), tok, map[string]any{"name": "Litre", "symbol": "L",
		"decimals": false}, nil), 422, "fractions")
	expect(t, a.do("DELETE", "/inventory/units/"+unit["Box"].String(), tok, nil, nil), 409, "unit used")
	expect(t, a.do("DELETE", "/inventory/units/"+unit["Dozen"].String(), tok, nil, nil), 204, "unused unit")
	expect(t, a.do("DELETE", "/inventory/categories/"+cat.ID.String(), tok, nil, nil), 409, "category used")
}
