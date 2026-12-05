//go:build integration

package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/database"
)

type hostelDTO struct {
	ID         uuid.UUID
	Name       string
	Type       string
	WardenName string `json:"warden_name"`
	Active     bool
	Rooms      int
	Beds       int
	Occupied   int
	RoomList   []struct {
		ID       uuid.UUID
		RoomNo   string `json:"room_no"`
		Occupied int
	} `json:"room_list"`
}

type stayDTO struct {
	ID         uuid.UUID
	HostelName string  `json:"hostel_name"`
	RoomNo     string  `json:"room_no"`
	BedNo      int     `json:"bed_no"`
	FromDate   string  `json:"from_date"`
	ToDate     *string `json:"to_date"`
	Active     bool
}

func TestHostel(t *testing.T) {
	a := newTestAPI(t)
	tok, tenantID := a.signup("hostel-school", "owner@hostel.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch := years[0].ID, years[0].BranchID
	roles := a.roles(tok)
	teacherTok, _ := a.inviteAndAccept(tok, "t@hostel.test", roles["teacher"].ID)

	var tz string
	if err := database.WithTenantTx(context.Background(), a.db.Pool, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, "SELECT timezone FROM tenants WHERE id = $1", tenantID).Scan(&tz)
	}); err != nil {
		t.Fatal(err)
	}
	loc, _ := time.LoadLocation(tz)
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	day := func(n int) string { return today.AddDate(0, 0, n).Format(time.DateOnly) }
	if err := database.WithTenantTx(context.Background(), a.db.Pool, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE academic_years SET start_date = $1, end_date = $2 WHERE id = $3", day(-200), day(160), year)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	var heads []feeHeadDTO
	expect(t, a.do("POST", "/fee-heads/defaults", tok, nil, &heads), 200, "heads")
	var g1 struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 9", "code": "G9"}, &g1), 201, "class")
	expect(t, a.do("POST", "/fee-structures", tok, map[string]any{
		"branch_id": branch, "academic_year_id": year, "class_id": g1.ID, "name": "G9",
		"lines": []map[string]any{{"fee_head_id": heads[0].ID, "amount_minor": 500000}},
	}, nil), 201, "structure")
	admit := func(first, gender string, guardians []map[string]any) studentDTO {
		var s studentDTO
		expect(t, a.do("POST", "/students", tok, map[string]any{
			"branch_id": branch, "first_name": first, "dob": "2010-01-01", "gender": gender, "admission_date": "2024-01-01",
			"enrollment": map[string]any{"academic_year_id": year, "class_id": g1.ID}, "guardians": guardians,
		}, &s), 201, "admit "+first)
		return s
	}
	ali := admit("Ali", "male", []map[string]any{{"relationship": "father", "guardian": map[string]any{"full_name": "Raza",
		"phone": "+923004444444", "email": "raza@hostel.test"}}})
	omar, bilal, sara := admit("Omar", "male", nil), admit("Bilal", "male", nil), admit("Sara", "female", nil)

	// A boys' hostel with a warden and two rooms.
	var desigs []struct{ ID uuid.UUID }
	expect(t, a.do("GET", "/designations", tok, nil, &desigs), 200, "designations")
	var warden employeeDTO
	expect(t, a.do("POST", "/employees", tok, map[string]any{"branch_id": branch, "first_name": "Khalid", "phone": "+923005555555",
		"designation_id": desigs[0].ID, "joining_date": "2024-08-01"}, &warden), 201, "warden")
	hostelIn := map[string]any{"branch_id": branch, "name": "Iqbal House", "type": "boys", "warden_employee_id": warden.ID}
	expect(t, a.do("POST", "/hostels", teacherTok, hostelIn, nil), 403, "teacher")
	var h hostelDTO
	expect(t, a.do("POST", "/hostels", tok, hostelIn, &h), 201, "hostel")
	expect(t, a.do("POST", "/hostels", tok, hostelIn, nil), 409, "duplicate")
	if h.WardenName != "Khalid" || !h.Active {
		t.Fatalf("hostel: %+v", h)
	}
	hp := "/hostels/" + h.ID.String()
	var r101, r102 struct{ ID uuid.UUID }
	expect(t, a.do("POST", hp+"/rooms", tok, map[string]any{"floor": "Ground", "room_no": "101", "capacity": 2, "fee_minor": 800000}, &r101), 201, "101")
	expect(t, a.do("POST", hp+"/rooms", tok, map[string]any{"floor": "Ground", "room_no": "101", "capacity": 2}, nil), 409, "dup room")
	expect(t, a.do("POST", hp+"/rooms", tok, map[string]any{"floor": "First", "room_no": "102", "capacity": 3, "fee_minor": 600000}, &r102), 201, "102")

	// Placing students: boys only, beds are picked or chosen, never shared.
	place := func(s studentDTO, room uuid.UUID, bed int, from string, want int) stayDTO {
		t.Helper()
		body := map[string]any{"student_id": s.ID, "academic_year_id": year, "room_id": room, "from_date": from}
		if bed > 0 {
			body["bed_no"] = bed
		}
		var out stayDTO
		expect(t, a.do("POST", "/hostels/allocations", tok, body, &out), want, "place "+s.FullName)
		return out
	}
	aliStay := place(ali, r101.ID, 0, day(-40), 201)
	if aliStay.BedNo != 1 || !aliStay.Active || aliStay.HostelName != "Iqbal House" {
		t.Fatalf("ali: %+v", aliStay)
	}
	place(sara, r101.ID, 0, day(0), 422)
	place(omar, r101.ID, 1, day(0), 409)
	place(omar, r101.ID, 5, day(0), 422)
	place(omar, r101.ID, 0, day(-10), 201)
	place(bilal, r101.ID, 0, day(0), 422) // room full
	place(ali, r102.ID, 0, day(0), 409)   // already has a bed
	place(bilal, r102.ID, 0, day(-200-1), 422)

	var beds []struct {
		BedNo       int    `json:"bed_no"`
		StudentName string `json:"student_name"`
	}
	expect(t, a.do("GET", "/hostels/rooms/"+r101.ID.String()+"/beds", teacherTok, nil, nil), 403, "teacher beds")
	expect(t, a.do("GET", "/hostels/rooms/"+r101.ID.String()+"/beds", tok, nil, &beds), 200, "beds")
	if len(beds) != 2 || beds[0].StudentName != "Ali" || beds[1].StudentName != "Omar" {
		t.Fatalf("beds: %+v", beds)
	}
	expect(t, a.do("GET", hp, tok, nil, &h), 200, "hostel detail")
	if h.Rooms != 2 || h.Beds != 5 || h.Occupied != 2 || len(h.RoomList) != 2 || h.RoomList[0].Occupied != 2 {
		t.Fatalf("detail: %+v", h)
	}

	// Rooms can't shrink below a bed in use; a hostel with students can't be archived or change type.
	expect(t, a.do("PUT", "/hostels/rooms/"+r101.ID.String(), tok, map[string]any{"floor": "Ground", "room_no": "101", "capacity": 1}, nil), 422, "shrink")
	hostelIn["type"] = "girls"
	expect(t, a.do("PUT", hp, tok, hostelIn, nil), 422, "type clash")
	hostelIn["type"], hostelIn["active"] = "boys", false
	expect(t, a.do("PUT", hp, tok, hostelIn, nil), 422, "archive occupied")
	hostelIn["active"] = true

	// Move Ali to 102 from tomorrow; the old stay ends today.
	var moved stayDTO
	expect(t, a.do("POST", "/hostels/allocations/"+aliStay.ID.String()+"/move", tok, map[string]any{"room_id": r102.ID,
		"bed_no": 3, "from_date": day(1)}, &moved), 201, "move")
	if moved.RoomNo != "102" || moved.BedNo != 3 || moved.FromDate != day(1) {
		t.Fatalf("moved: %+v", moved)
	}
	var stays []stayDTO
	expect(t, a.do("GET", "/hostels/allocations?student_id="+ali.ID.String(), tok, nil, &stays), 200, "ali stays")
	if len(stays) != 2 || stays[0].ToDate == nil || *stays[0].ToDate != day(0) {
		t.Fatalf("stays: %+v", stays)
	}
	// Bilal can now take bed 1 in 101 from tomorrow.
	bilalStay := place(bilal, r101.ID, 0, day(1), 201)
	if bilalStay.BedNo != 1 {
		t.Fatalf("bilal: %+v", bilalStay)
	}
	expect(t, a.do("DELETE", "/hostels/allocations/"+bilalStay.ID.String(), tok, nil, nil), 204, "undo future")
	expect(t, a.do("DELETE", "/hostels/allocations/"+stays[0].ID.String(), tok, nil, nil), 422, "started")
	expect(t, a.do("DELETE", "/hostels/rooms/"+r101.ID.String(), tok, nil, nil), 409, "room used")
	expect(t, a.do("DELETE", hp, tok, nil, nil), 409, "hostel used")

	// The family sees where their child stays and who the warden is.
	expect(t, a.do("POST", "/guardians/"+ali.Guardians[0].GuardianID.String()+"/portal-invite", tok, nil, nil), 200, "invite")
	var sess struct {
		AccessToken string `json:"access_token"`
	}
	expect(t, a.do("POST", "/auth/accept-invite", "", map[string]string{"token": a.mail.lastToken(t, "raza@hostel.test"),
		"password": "parent-pass-1"}, &sess), 200, "accept")
	var mine []struct {
		RoomNo      string `json:"room_no"`
		WardenPhone string `json:"warden_phone"`
	}
	expect(t, a.do("GET", "/my/hostel?student_id="+ali.ID.String(), sess.AccessToken, nil, &mine), 200, "family")
	if len(mine) != 2 || mine[1].RoomNo != "102" || mine[0].WardenPhone == "" {
		t.Fatalf("family: %+v", mine)
	}
	expect(t, a.do("GET", "/my/hostel?student_id="+omar.ID.String(), sess.AccessToken, nil, nil), 404, "not theirs")

	// Invoices: last month carries Ali's hostel fee for room 101.
	var pv struct {
		Lines []struct {
			Description string
			GrossMinor  int64 `json:"gross_minor"`
		}
	}
	expect(t, a.do("POST", "/invoices/preview", tok, map[string]any{"student_id": ali.ID, "academic_year_id": year,
		"kind": "monthly", "month": today.AddDate(0, 0, -35).Format("2006-01"), "issue_date": day(0)}, &pv), 200, "preview")
	found := false
	for _, l := range pv.Lines {
		if strings.HasPrefix(l.Description, "Hostel (Iqbal House, Room 101)") && l.GrossMinor == 800000 {
			found = true
		}
	}
	if !found {
		t.Fatalf("hostel line: %+v", pv)
	}

	// End Omar's stay; an ended stay can't be ended again.
	expect(t, a.do("POST", "/hostels/allocations/"+uuid.Nil.String()+"/end", tok, map[string]any{"to_date": day(0)}, nil), 404, "missing")
	var list []stayDTO
	expect(t, a.do("GET", "/hostels/allocations?academic_year_id="+year.String()+"&active_on="+day(0)+"&q=omar", tok, nil, &list), 200, "omar")
	if len(list) != 1 {
		t.Fatalf("omar list: %+v", list)
	}
	expect(t, a.do("POST", "/hostels/allocations/"+list[0].ID.String()+"/end", tok, map[string]any{"to_date": day(-1)}, nil), 200, "end")
	expect(t, a.do("POST", "/hostels/allocations/"+list[0].ID.String()+"/end", tok, map[string]any{"to_date": day(0)}, nil), 422, "ended")

	// ── Hostel life (4.11b) ──
	// The weekly mess menu: one entry per day and meal; families see their child's hostel menu.
	menu := []map[string]any{{"weekday": 1, "meal": "breakfast", "items": "Paratha,  omelette, tea"},
		{"weekday": 1, "meal": "dinner", "items": "Daal chawal"}}
	expect(t, a.do("PUT", hp+"/menu", teacherTok, map[string]any{"items": menu}, nil), 403, "teacher menu")
	expect(t, a.do("PUT", hp+"/menu", tok, map[string]any{"items": append(menu, menu[0])}, nil), 422, "duplicate meal")
	var items []struct {
		Weekday     int
		Meal, Items string
	}
	expect(t, a.do("PUT", hp+"/menu", tok, map[string]any{"items": menu}, &items), 200, "menu")
	if len(items) != 2 || items[0].Items != "Paratha, omelette, tea" || items[1].Meal != "dinner" {
		t.Fatalf("menu: %+v", items)
	}
	var myMenu struct {
		HostelName string `json:"hostel_name"`
		Items      []struct{ Meal string }
	}
	expect(t, a.do("GET", "/my/hostel/menu?student_id="+ali.ID.String(), sess.AccessToken, nil, &myMenu), 200, "family menu")
	if myMenu.HostelName != "Iqbal House" || len(myMenu.Items) != 2 {
		t.Fatalf("family menu: %+v", myMenu)
	}

	// The visitor log: a visitor for a resident comes in and goes out.
	visit := map[string]any{"hostel_id": h.ID, "student_id": sara.ID, "visitor_name": "Raza", "relation": "Father"}
	expect(t, a.do("POST", "/hostels/visitors", tok, visit, nil), 422, "not a resident")
	visit["student_id"] = ali.ID
	expect(t, a.do("POST", "/hostels/visitors", teacherTok, visit, nil), 403, "teacher visitor")
	var v struct {
		ID          uuid.UUID
		StudentName string     `json:"student_name"`
		OutAt       *time.Time `json:"out_at"`
	}
	expect(t, a.do("POST", "/hostels/visitors", tok, visit, &v), 201, "visitor in")
	if v.StudentName != "Ali" || v.OutAt != nil {
		t.Fatalf("visitor: %+v", v)
	}
	var inside []struct{ ID uuid.UUID }
	expect(t, a.do("GET", "/hostels/visitors?inside=true&hostel_id="+h.ID.String(), tok, nil, &inside), 200, "inside")
	if len(inside) != 1 {
		t.Fatalf("inside: %+v", inside)
	}
	expect(t, a.do("POST", "/hostels/visitors/"+v.ID.String()+"/out", tok, nil, &v), 200, "visitor out")
	expect(t, a.do("POST", "/hostels/visitors/"+v.ID.String()+"/out", tok, nil, nil), 422, "out twice")
	expect(t, a.do("GET", "/hostels/visitors?inside=true", tok, nil, &inside), 200, "inside after")
	expect(t, a.do("GET", "/hostels/visitors?date="+day(0), tok, nil, &inside), 200, "today")
	if v.OutAt == nil || len(inside) != 1 {
		t.Fatalf("visitor out: %+v %d", v, len(inside))
	}

	// Out-passes: staff issue an approved one; the student leaves and comes back; families are told.
	type passDTO struct {
		ID       uuid.UUID
		Status   string
		ByFamily bool `json:"by_family"`
		Overdue  bool
	}
	at := func(h int) string { return time.Now().Add(time.Duration(h) * time.Hour).UTC().Format(time.RFC3339) }
	passIn := map[string]any{"student_id": ali.ID, "reason": "Dentist", "out_at": at(-3), "expected_in_at": at(-1)}
	var pass passDTO
	expect(t, a.do("POST", "/hostels/outpasses", teacherTok, passIn, nil), 403, "teacher pass")
	expect(t, a.do("POST", "/hostels/outpasses", tok, map[string]any{"student_id": omar.ID, "reason": "Home",
		"out_at": at(1), "expected_in_at": at(2)}, nil), 422, "omar left the hostel")
	expect(t, a.do("POST", "/hostels/outpasses", tok, map[string]any{"student_id": ali.ID, "reason": "x",
		"out_at": at(2), "expected_in_at": at(1)}, nil), 422, "backwards")
	expect(t, a.do("POST", "/hostels/outpasses", tok, passIn, &pass), 201, "issue")
	if pass.Status != "approved" || pass.ByFamily {
		t.Fatalf("pass: %+v", pass)
	}
	expect(t, a.do("POST", "/hostels/outpasses", tok, passIn, nil), 409, "overlap")
	pp := "/hostels/outpasses/" + pass.ID.String()
	expect(t, a.do("POST", pp+"/in", tok, nil, nil), 422, "in before out")
	expect(t, a.do("POST", pp+"/out", tok, nil, &pass), 200, "out")
	if pass.Status != "out" || !pass.Overdue {
		t.Fatalf("out: %+v", pass)
	}
	var open []passDTO
	expect(t, a.do("GET", "/hostels/outpasses?status=open", tok, nil, &open), 200, "open")
	expect(t, a.do("POST", pp+"/cancel", tok, map[string]any{}, nil), 422, "cancel while out")
	expect(t, a.do("POST", pp+"/in", tok, nil, &pass), 200, "in")
	if len(open) != 1 || pass.Status != "returned" || pass.Overdue {
		t.Fatalf("returned: %+v %+v", pass, open)
	}

	// A family asks for one (for the weekend, from room 102); staff approve it; the family can't ask twice.
	var req passDTO
	famIn := map[string]any{"student_id": ali.ID, "reason": "Cousin's wedding", "out_at": at(30), "expected_in_at": at(54),
		"escort_name": "Raza"}
	expect(t, a.do("POST", "/my/hostel/outpasses", sess.AccessToken, map[string]any{"student_id": omar.ID, "reason": "x",
		"out_at": at(30), "expected_in_at": at(54)}, nil), 404, "not their child")
	expect(t, a.do("POST", "/my/hostel/outpasses", sess.AccessToken, famIn, &req), 201, "family asks")
	if req.Status != "requested" || !req.ByFamily {
		t.Fatalf("request: %+v", req)
	}
	expect(t, a.do("POST", "/my/hostel/outpasses", sess.AccessToken, famIn, nil), 409, "asks twice")
	expect(t, a.do("POST", "/hostels/outpasses/"+req.ID.String()+"/out", tok, nil, nil), 422, "out before approval")
	expect(t, a.do("POST", "/hostels/outpasses/"+req.ID.String()+"/decide", tok, map[string]any{"approve": true,
		"note": "Back by Sunday 6 pm"}, &req), 200, "approve")
	if req.Status != "approved" {
		t.Fatalf("approved: %+v", req)
	}
	expect(t, a.do("POST", "/my/hostel/outpasses/"+req.ID.String()+"/cancel", sess.AccessToken, map[string]any{"note": "Postponed"},
		&req), 200, "family cancels")
	var famPasses []passDTO
	expect(t, a.do("GET", "/my/hostel/outpasses?student_id="+ali.ID.String(), sess.AccessToken, nil, &famPasses), 200, "family list")
	if req.Status != "cancelled" || len(famPasses) != 2 {
		t.Fatalf("family passes: %+v %+v", req, famPasses)
	}
	var inbox []struct {
		EventKey string `json:"event_key"`
		Link     string
	}
	expect(t, a.do("GET", "/my/notifications", sess.AccessToken, nil, &inbox), 200, "inbox")
	n := 0
	for _, i := range inbox {
		if i.EventKey == "hostel.outpass" && i.Link == "/hostel/my" {
			n++
		}
	}
	if n != 4 { // issued, left, returned, approved
		t.Fatalf("outpass notifications: %d %+v", n, inbox)
	}
}
