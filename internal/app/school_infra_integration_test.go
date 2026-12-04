//go:build integration

package app

import (
	"testing"

	"github.com/google/uuid"
)

func TestCalendarAndInfrastructure(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("infra-school", "owner@infra.test")
	var branches []branchDTO
	expect(t, a.do("GET", "/branches", tok, nil, &branches), 200, "branches")
	main := branches[0].ID.String()

	// Seeded lookups.
	var depts []struct {
		ID   uuid.UUID
		Code string
	}
	expect(t, a.do("GET", "/departments", tok, nil, &depts), 200, "departments")
	var desigs []struct {
		ID         uuid.UUID
		Code       string
		IsTeaching bool `json:"is_teaching"`
	}
	expect(t, a.do("GET", "/designations", tok, nil, &desigs), 200, "designations")
	if len(depts) != 4 || len(desigs) != 9 {
		t.Fatalf("seed: %d departments, %d designations", len(depts), len(desigs))
	}
	expect(t, a.do("POST", "/departments", tok, map[string]any{"name": "Science", "code": "sci"}, nil), 201, "create dept")
	expect(t, a.do("POST", "/departments", tok, map[string]any{"name": "Science 2", "code": "SCI"}, nil), 409, "dup dept code")
	expect(t, a.do("POST", "/designations", tok, map[string]any{"name": "Lab Assistant", "code": "lab asst"}, nil), 201, "create desig")
	expect(t, a.do("DELETE", "/departments/"+depts[0].ID.String(), tok, nil, nil), 204, "delete dept")
	expect(t, a.do("GET", "/departments", tok, nil, &depts), 200, "departments again")
	if len(depts) != 4 {
		t.Fatalf("after create+delete: %d", len(depts))
	}

	// Buildings & rooms.
	var bld struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/buildings", tok, map[string]any{"branch_id": main, "name": "Block A", "floors": 3}, &bld), 201, "building")
	expect(t, a.do("POST", "/buildings", tok, map[string]any{"branch_id": main, "name": "block a"}, nil), 409, "dup building name")
	var room struct {
		ID           uuid.UUID
		Code         string
		BuildingName string `json:"building_name"`
		Type         string
	}
	expect(t, a.do("POST", "/rooms", tok, map[string]any{"branch_id": main, "building_id": bld.ID, "name": "Room 1", "code": "a-101", "capacity": 40}, &room), 201, "room")
	if room.Code != "A_101" || room.BuildingName != "Block A" || room.Type != "classroom" {
		t.Fatalf("room: %+v", room)
	}
	expect(t, a.do("POST", "/rooms", tok, map[string]any{"branch_id": main, "name": "Dup", "code": "A_101"}, nil), 409, "dup room code")
	expect(t, a.do("DELETE", "/buildings/"+bld.ID.String(), tok, nil, nil), 409, "building has rooms")
	roomID := room.ID
	room.BuildingName = ""
	expect(t, a.do("PATCH", "/rooms/"+roomID.String(), tok, map[string]any{"building_id": "", "type": "lab"}, &room), 200, "detach room")
	if room.BuildingName != "" || room.Type != "lab" {
		t.Fatalf("patched room: %+v", room)
	}
	expect(t, a.do("DELETE", "/buildings/"+bld.ID.String(), tok, nil, nil), 204, "delete empty building")
	var rooms []any
	expect(t, a.do("GET", "/rooms?type=lab", tok, nil, &rooms), 200, "rooms")
	if len(rooms) != 1 {
		t.Fatalf("rooms: %d", len(rooms))
	}

	// Calendar: Sunday off by default, holidays close days, normal events don't.
	var offs []struct{ Weekdays []int }
	expect(t, a.do("GET", "/calendar/weekly-offs?branch_id="+main, tok, nil, &offs), 200, "weekly offs")
	if len(offs) != 1 || len(offs[0].Weekdays) != 1 || offs[0].Weekdays[0] != 0 {
		t.Fatalf("offs: %+v", offs)
	}
	expect(t, a.do("PUT", "/branches/"+main+"/weekly-offs", tok, map[string]any{"weekdays": []int{0, 6}}, nil), 200, "set offs")
	expect(t, a.do("POST", "/calendar/events", tok, map[string]any{
		"type": "holiday", "title": "Winter break", "start_date": "2040-12-24", "end_date": "2040-12-26"}, nil), 201, "holiday")
	var ev struct {
		ID           uuid.UUID
		IsWorkingDay bool `json:"is_working_day"`
	}
	expect(t, a.do("POST", "/calendar/events", tok, map[string]any{
		"branch_id": main, "type": "ptm", "title": "Parent meeting", "start_date": "2040-12-20", "end_date": "2040-12-20"}, &ev), 201, "ptm")
	if !ev.IsWorkingDay {
		t.Fatal("ptm should be a working day")
	}
	expect(t, a.do("POST", "/calendar/events", tok, map[string]any{
		"type": "event", "title": "Bad", "start_date": "2040-12-20", "end_date": "2040-12-19"}, nil), 422, "bad dates")
	var events []any
	expect(t, a.do("GET", "/calendar/events?from=2040-12-01&to=2040-12-31&branch_id="+main, tok, nil, &events), 200, "events")
	if len(events) != 2 {
		t.Fatalf("events: %d", len(events))
	}
	// Dec 2040: 31 days; Sat+Sun = 10 (1,2,8,9,15,16,22,23,29,30); holiday 24–26 are Mon–Wed → 3 more.
	var wd struct {
		WorkingDays int `json:"working_days"`
		Closed      []struct{ Date, Reason string }
	}
	expect(t, a.do("GET", "/calendar/working-days?from=2040-12-01&to=2040-12-31&branch_id="+main, tok, nil, &wd), 200, "working days")
	if wd.WorkingDays != 18 || len(wd.Closed) != 13 {
		t.Fatalf("working days: %d, closed %d: %+v", wd.WorkingDays, len(wd.Closed), wd.Closed)
	}
	expect(t, a.do("DELETE", "/calendar/events/"+ev.ID.String(), tok, nil, nil), 204, "delete event")
	expect(t, a.do("GET", "/calendar/working-days?from=2040-01-01&to=2042-01-01&branch_id="+main, tok, nil, nil), 400, "range too long")
}
