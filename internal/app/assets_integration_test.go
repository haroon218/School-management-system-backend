//go:build integration

package app

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

type assetDTO struct {
	ID                 uuid.UUID
	AssetTag           string  `json:"asset_tag"`
	Status             string  `json:"status"`
	RoomName           string  `json:"room_name"`
	EmployeeName       string  `json:"employee_name"`
	MonthlyMinor       int64   `json:"monthly_minor"`
	DepreciatedMinor   int64   `json:"depreciated_minor"`
	BookValueMinor     int64   `json:"book_value_minor"`
	DepreciatedThrough *string `json:"depreciated_through"`
	DisposedOn         *string `json:"disposed_on"`
	Moves              []struct {
		Status   string
		RoomName string `json:"room_name"`
	}
	Schedule []struct {
		Month       string
		AmountMinor int64 `json:"amount_minor"`
		Posted      bool
	}
}

func TestFixedAssets(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("assets-school", "owner@assets.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	branch := years[0].BranchID
	roles := a.roles(tok)
	accTok, _ := a.inviteAndAccept(tok, "acc@assets.test", roles["accountant"].ID)
	teacherTok, _ := a.inviteAndAccept(tok, "t@assets.test", roles["teacher"].ID)

	var lab, office struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/rooms", tok, map[string]any{"branch_id": branch, "name": "Computer lab", "code": "LAB"}, &lab), 201, "lab")
	expect(t, a.do("POST", "/rooms", tok, map[string]any{"branch_id": branch, "name": "Office", "code": "OFF"}, &office), 201, "office")
	var emp employeeDTO
	expect(t, a.do("POST", "/employees", tok, map[string]any{"branch_id": branch, "first_name": "Sana", "last_name": "IT",
		"joining_date": "2024-08-01"}, &emp), 201, "employee")

	// Bought three months ago: charged from the month after, 30,000 a month for three months.
	now := time.Now().UTC()
	this := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	bought := this.AddDate(0, -3, 9).Format(time.DateOnly)
	body := map[string]any{"branch_id": branch, "name": "Projector", "category": "IT equipment", "serial_no": "PJ-778",
		"purchase_date": bought, "cost_minor": 100000, "salvage_minor": 10000, "depreciation_method": "straight_line",
		"useful_life_months": 3, "room_id": lab.ID}
	expect(t, a.do("POST", "/inventory/assets", teacherTok, body, nil), 403, "teacher")
	bad := map[string]any{}
	for k, v := range body {
		bad[k] = v
	}
	delete(bad, "useful_life_months")
	expect(t, a.do("POST", "/inventory/assets", accTok, bad, nil), 422, "no life")
	bad["useful_life_months"], bad["salvage_minor"] = 3, 200000
	expect(t, a.do("POST", "/inventory/assets", accTok, bad, nil), 422, "salvage above cost")
	var pj assetDTO
	expect(t, a.do("POST", "/inventory/assets", accTok, body, &pj), 201, "create")
	if !strings.HasPrefix(pj.AssetTag, "AST-") || pj.Status != "in_use" || pj.RoomName != "Computer lab" ||
		pj.MonthlyMinor != 30000 || pj.BookValueMinor != 100000 {
		t.Fatalf("created: %+v", pj)
	}
	var desk assetDTO
	expect(t, a.do("POST", "/inventory/assets", accTok, map[string]any{"branch_id": branch, "name": "Desk", "category": "Furniture",
		"purchase_date": bought, "cost_minor": 50000, "depreciation_method": "none"}, &desk), 201, "desk")

	// Move to the office with Sana; the history keeps both places.
	expect(t, a.do("POST", "/inventory/assets/"+pj.ID.String()+"/move", accTok, map[string]any{"moved_on": now.Format(time.DateOnly),
		"status": "in_use", "room_id": office.ID, "employee_id": emp.ID, "note": "For meetings"}, &pj), 200, "move")
	if pj.RoomName != "Office" || pj.EmployeeName == "" {
		t.Fatalf("moved: %+v", pj)
	}

	// Run through last month: two months charged and posted; running again posts nothing new.
	last := this.AddDate(0, -1, 0).Format("2006-01")
	var run struct {
		Assets      int
		Months      int
		AmountMinor int64 `json:"amount_minor"`
	}
	expect(t, a.do("POST", "/inventory/assets/depreciation", accTok, map[string]any{"month": this.AddDate(0, 1, 0).Format("2006-01")}, nil), 422, "future")
	expect(t, a.do("POST", "/inventory/assets/depreciation", accTok, map[string]any{"month": last}, &run), 201, "run")
	if run.Assets != 1 || run.Months != 2 || run.AmountMinor != 60000 {
		t.Fatalf("run: %+v", run)
	}
	expect(t, a.do("POST", "/inventory/assets/depreciation", accTok, map[string]any{"month": last}, &run), 201, "rerun")
	if run.Months != 0 {
		t.Fatalf("rerun: %+v", run)
	}
	rec := a.do("GET", "/accounts/journals?source_type=depreciation", accTok, nil, nil)
	expect(t, rec, 200, "journals")
	if n := strings.Count(rec.Body.String(), `"source_type":"depreciation"`); n != 2 {
		t.Fatalf("journals (%d): %s", n, rec.Body.String())
	}

	expect(t, a.do("GET", "/inventory/assets/"+pj.ID.String(), accTok, nil, &pj), 200, "detail")
	if pj.DepreciatedMinor != 60000 || pj.BookValueMinor != 40000 || len(pj.Moves) != 2 || len(pj.Schedule) != 3 ||
		!pj.Schedule[1].Posted || pj.Schedule[2].Posted || pj.Schedule[2].AmountMinor != 30000 {
		t.Fatalf("detail: %+v", pj)
	}

	// Cost is fixed once depreciation is posted; the name isn't.
	body["cost_minor"] = 120000
	expect(t, a.do("PUT", "/inventory/assets/"+pj.ID.String(), accTok, body, nil), 422, "cost fixed")
	body["cost_minor"], body["name"] = 100000, "Epson projector"
	expect(t, a.do("PUT", "/inventory/assets/"+pj.ID.String(), accTok, body, nil), 200, "rename")

	// Disposal can't fall in a posted month; this month it stops depreciation.
	expect(t, a.do("POST", "/inventory/assets/"+pj.ID.String()+"/dispose", accTok, map[string]any{
		"disposed_on": this.AddDate(0, -1, 0).Format(time.DateOnly)}, nil), 422, "dispose in posted month")
	expect(t, a.do("POST", "/inventory/assets/"+pj.ID.String()+"/dispose", accTok, map[string]any{
		"disposed_on": now.Format(time.DateOnly), "disposal_value_minor": 25000, "note": "Sold"}, &pj), 200, "dispose")
	if pj.Status != "disposed" || pj.DisposedOn == nil || pj.RoomName != "" {
		t.Fatalf("disposed: %+v", pj)
	}
	expect(t, a.do("POST", "/inventory/assets/"+pj.ID.String()+"/move", accTok, map[string]any{"moved_on": now.Format(time.DateOnly),
		"status": "in_store"}, nil), 409, "move disposed")
	expect(t, a.do("POST", "/inventory/assets/depreciation", accTok, map[string]any{"month": this.Format("2006-01")}, &run), 201, "after disposal")
	if run.Months != 0 {
		t.Fatalf("after disposal: %+v", run)
	}

	// Register filters.
	var list []assetDTO
	expect(t, a.do("GET", "/inventory/assets?status=active", accTok, nil, &list), 200, "active")
	if len(list) != 1 || list[0].ID != desk.ID {
		t.Fatalf("active: %+v", list)
	}
	expect(t, a.do("GET", "/inventory/assets?q=PJ-778", accTok, nil, &list), 200, "by serial")
	if len(list) != 1 || list[0].ID != pj.ID {
		t.Fatalf("by serial: %+v", list)
	}
	expect(t, a.do("GET", "/inventory/assets?status=lost", accTok, nil, nil), 400, "bad status")
	var cats []string
	expect(t, a.do("GET", "/inventory/assets/categories", accTok, nil, &cats), 200, "categories")
	if len(cats) != 2 {
		t.Fatalf("categories: %v", cats)
	}
	expect(t, a.do("GET", "/inventory/assets", teacherTok, nil, nil), 403, "teacher list")
}
