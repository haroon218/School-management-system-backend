//go:build integration

package app

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

type gatePassDTO struct {
	ID               uuid.UUID
	PassNo           string `json:"pass_no"`
	StudentName      string `json:"student_name"`
	PickedByName     string `json:"picked_by_name"`
	PickedByRelation string `json:"picked_by_relation"`
	PickedByPhone    string `json:"picked_by_phone"`
	Authorised       bool
	OverrideReason   string     `json:"override_reason"`
	ReturnedAt       *time.Time `json:"returned_at"`
}

func TestFrontOffice(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("fo-school", "owner@fo.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch := years[0].ID, years[0].BranchID
	roles := a.roles(tok)
	deskTok, _ := a.inviteAndAccept(tok, "desk@fo.test", roles["receptionist"].ID)
	teacherTok, _ := a.inviteAndAccept(tok, "t@fo.test", roles["teacher"].ID)

	var cls struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 4", "code": "G4"}, &cls), 201, "class")
	var ali studentDTO
	expect(t, a.do("POST", "/students", tok, map[string]any{
		"branch_id": branch, "first_name": "Ali", "dob": "2017-01-01", "gender": "male", "admission_date": "2024-01-01",
		"enrollment": map[string]any{"academic_year_id": year, "class_id": cls.ID},
		"guardians": []map[string]any{
			{"relationship": "father", "guardian": map[string]any{"full_name": "Raza", "phone": "+923001111111", "national_id": "35202-1234567-1"}},
			{"relationship": "uncle", "can_pickup": false, "guardian": map[string]any{"full_name": "Tariq", "phone": "+923002222222"}},
		},
	}, &ali), 201, "admit")
	raza, tariq := ali.Guardians[0].GuardianID, ali.Guardians[1].GuardianID
	if ali.Guardians[0].FullName != "Raza" {
		raza, tariq = tariq, raza
	}

	// Visitors.
	var desigs []struct{ ID uuid.UUID }
	expect(t, a.do("GET", "/designations", tok, nil, &desigs), 200, "designations")
	var e employeeDTO
	expect(t, a.do("POST", "/employees", tok, map[string]any{"branch_id": branch, "first_name": "Saima",
		"designation_id": desigs[0].ID, "joining_date": "2024-08-01"}, &e), 201, "employee")
	type visitorDTO struct {
		ID           uuid.UUID
		Name         string
		EmployeeName string     `json:"employee_name"`
		People       int        `json:"people"`
		OutAt        *time.Time `json:"out_at"`
	}
	visitor := map[string]any{"branch_id": branch, "name": "  Imran   Khan ", "phone": "0300-5555555", "purpose": "meeting",
		"employee_id": e.ID, "people": 2}
	expect(t, a.do("POST", "/front-office/visitors", teacherTok, visitor, nil), 403, "teacher")
	var v visitorDTO
	expect(t, a.do("POST", "/front-office/visitors", deskTok, visitor, &v), 201, "check in")
	if v.Name != "Imran Khan" || v.EmployeeName != "Saima" || v.People != 2 || v.OutAt != nil {
		t.Fatalf("visitor: %+v", v)
	}
	future := time.Now().Add(time.Hour)
	expect(t, a.do("POST", "/front-office/visitors", deskTok, map[string]any{"branch_id": branch, "name": "Later",
		"purpose": "other", "in_at": future}, nil), 422, "future")
	var vendor visitorDTO
	expect(t, a.do("POST", "/front-office/visitors", deskTok, map[string]any{"branch_id": branch, "name": "Courier",
		"purpose": "delivery"}, &vendor), 201, "vendor")
	var inside []visitorDTO
	expect(t, a.do("GET", "/front-office/visitors?inside=true", deskTok, nil, &inside), 200, "inside")
	if len(inside) != 2 {
		t.Fatalf("inside: %+v", inside)
	}
	expect(t, a.do("POST", "/front-office/visitors/"+v.ID.String()+"/checkout", deskTok, map[string]any{}, &v), 200, "out")
	if v.OutAt == nil {
		t.Fatalf("out: %+v", v)
	}
	expect(t, a.do("POST", "/front-office/visitors/"+v.ID.String()+"/checkout", deskTok, map[string]any{}, nil), 409, "out twice")
	var today []visitorDTO
	expect(t, a.do("GET", "/front-office/visitors", deskTok, nil, &today), 200, "today")
	expect(t, a.do("GET", "/front-office/visitors?q=imran&from=2020-01-01&to=2020-01-31", deskTok, nil, &inside), 200, "old range")
	if len(today) != 2 || len(inside) != 0 {
		t.Fatalf("today: %d, old: %d", len(today), len(inside))
	}
	expect(t, a.do("GET", "/front-office/visitors?from=2026-01-01&to=2026-12-31", deskTok, nil, nil), 400, "span too long")
	expect(t, a.do("DELETE", "/front-office/visitors/"+vendor.ID.String(), deskTok, nil, nil), 204, "delete")

	// Gate passes: the father may pick up; the uncle may not without an override.
	var card struct {
		ClassName string `json:"class_name"`
		Pickups   []struct {
			Name      string
			CanPickup bool `json:"can_pickup"`
		}
		OpenPass *gatePassDTO `json:"open_pass"`
	}
	expect(t, a.do("GET", "/front-office/pickups/"+ali.ID.String(), deskTok, nil, &card), 200, "pickups")
	if card.ClassName != "Grade 4" || len(card.Pickups) != 2 || card.Pickups[0].Name != "Raza" || !card.Pickups[0].CanPickup ||
		card.Pickups[1].CanPickup || card.OpenPass != nil {
		t.Fatalf("card: %+v", card)
	}
	pass := func(extra map[string]any) map[string]any {
		m := map[string]any{"student_id": ali.ID, "reason": "Dentist appointment"}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	expect(t, a.do("POST", "/front-office/gate-passes", deskTok, pass(map[string]any{"guardian_id": tariq}), nil), 403, "uncle needs override")
	expect(t, a.do("POST", "/front-office/gate-passes", deskTok, pass(map[string]any{"picked_by_name": "Driver", "picked_by_relation": "family driver"}), nil), 403, "stranger")
	var gp gatePassDTO
	expect(t, a.do("POST", "/front-office/gate-passes", deskTok, pass(map[string]any{"guardian_id": raza}), &gp), 201, "father")
	if gp.PassNo != "GP-00001" || !gp.Authorised || gp.PickedByName != "Raza" || gp.PickedByRelation != "father" ||
		gp.PickedByPhone != "+923001111111" || gp.StudentName != "Ali" {
		t.Fatalf("pass: %+v", gp)
	}
	expect(t, a.do("POST", "/front-office/gate-passes", deskTok, pass(map[string]any{"guardian_id": raza}), nil), 409, "already out")
	expect(t, a.do("GET", "/front-office/pickups/"+ali.ID.String(), deskTok, nil, &card), 200, "pickups out")
	if card.OpenPass == nil || card.OpenPass.ID != gp.ID {
		t.Fatalf("open pass: %+v", card.OpenPass)
	}
	expect(t, a.do("POST", "/front-office/gate-passes/"+gp.ID.String()+"/return", deskTok, nil, &gp), 200, "back")
	if gp.ReturnedAt == nil {
		t.Fatalf("returned: %+v", gp)
	}
	expect(t, a.do("POST", "/front-office/gate-passes/"+gp.ID.String()+"/return", deskTok, nil, nil), 409, "back twice")

	// The owner may override, with a reason.
	expect(t, a.do("POST", "/front-office/gate-passes", tok, pass(map[string]any{"guardian_id": tariq}), nil), 422, "override needs reason")
	var over gatePassDTO
	expect(t, a.do("POST", "/front-office/gate-passes", tok, pass(map[string]any{"guardian_id": tariq,
		"override_reason": "Father called the principal"}), &over), 201, "override")
	if over.Authorised || over.PickedByName != "Tariq" || over.OverrideReason == "" || over.PassNo != "GP-00002" {
		t.Fatalf("override: %+v", over)
	}
	var passes []gatePassDTO
	expect(t, a.do("GET", "/front-office/gate-passes", deskTok, nil, &passes), 200, "passes")
	if len(passes) != 2 || passes[0].ID != over.ID {
		t.Fatalf("passes: %+v", passes)
	}
	expect(t, a.do("GET", "/front-office/gate-passes?student_id="+ali.ID.String(), teacherTok, nil, nil), 403, "teacher passes")

	// Post.
	type postDTO struct {
		ID           uuid.UUID
		Direction    string
		Kind         string
		HandedOverTo string     `json:"handed_over_to"`
		HandedOverAt *time.Time `json:"handed_over_at"`
	}
	day := time.Now().UTC().AddDate(0, 0, -1).Format(time.DateOnly) // yesterday: in the past in any school zone
	var in, out postDTO
	expect(t, a.do("POST", "/front-office/post", deskTok, map[string]any{"branch_id": branch, "direction": "in", "date": day,
		"party": "Board of Education", "subject": "Exam schedule", "internal_party": "Principal"}, &in), 201, "post in")
	expect(t, a.do("POST", "/front-office/post", deskTok, map[string]any{"branch_id": branch, "direction": "out", "date": day,
		"party": "WAPDA", "kind": "cheque", "courier": "TCS", "reference_no": "TCS-1"}, &out), 201, "post out")
	expect(t, a.do("POST", "/front-office/post", deskTok, map[string]any{"branch_id": branch, "direction": "in",
		"date": "2999-01-01", "party": "X"}, nil), 422, "future post")
	expect(t, a.do("POST", "/front-office/post/"+out.ID.String()+"/handover", deskTok, map[string]any{"handed_over_to": "x"}, nil), 422, "outgoing")
	var pending []postDTO
	expect(t, a.do("GET", "/front-office/post?pending=true", deskTok, nil, &pending), 200, "pending")
	if len(pending) != 1 || pending[0].ID != in.ID {
		t.Fatalf("pending: %+v", pending)
	}
	expect(t, a.do("POST", "/front-office/post/"+in.ID.String()+"/handover", deskTok, map[string]any{"handed_over_to": "Principal's PA"}, &in), 200, "handover")
	if in.HandedOverAt == nil || in.HandedOverTo != "Principal's PA" {
		t.Fatalf("handover: %+v", in)
	}
	expect(t, a.do("POST", "/front-office/post/"+in.ID.String()+"/handover", deskTok, map[string]any{"handed_over_to": "x"}, nil), 409, "twice")

	// Calls with follow-ups.
	type callDTO struct {
		ID          uuid.UUID
		FollowUpDue bool       `json:"follow_up_due"`
		FollowedAt  *time.Time `json:"followed_up_at"`
	}
	var call, plain callDTO
	expect(t, a.do("POST", "/front-office/calls", deskTok, map[string]any{"branch_id": branch, "direction": "in", "name": "Mrs Ahmed",
		"phone": "0301-1234567", "purpose": "enquiry", "notes": "Asked about Grade 1 seats", "follow_up_on": day}, &call), 201, "call")
	if !call.FollowUpDue {
		t.Fatalf("call: %+v", call)
	}
	expect(t, a.do("POST", "/front-office/calls", deskTok, map[string]any{"branch_id": branch, "direction": "out", "name": "Plumber",
		"purpose": "vendor", "duration_minutes": 3}, &plain), 201, "plain call")
	expect(t, a.do("POST", "/front-office/calls/"+plain.ID.String()+"/follow-up", deskTok, map[string]any{"done": true}, nil), 422, "no follow-up")
	var due []callDTO
	expect(t, a.do("GET", "/front-office/calls?due=true", deskTok, nil, &due), 200, "due")
	if len(due) != 1 || due[0].ID != call.ID {
		t.Fatalf("due: %+v", due)
	}
	var summary struct {
		VisitorsToday   int `json:"visitors_today"`
		InsideNow       int `json:"inside_now"`
		GatePassesToday int `json:"gate_passes_today"`
		PostPending     int `json:"post_pending"`
		PostToday       int `json:"post_today"`
		CallsToday      int `json:"calls_today"`
		FollowUpsDue    int `json:"follow_ups_due"`
	}
	expect(t, a.do("GET", "/front-office/summary", deskTok, nil, &summary), 200, "summary")
	if summary.VisitorsToday != 1 || summary.InsideNow != 0 || summary.GatePassesToday != 2 || summary.PostPending != 0 ||
		summary.CallsToday != 2 || summary.FollowUpsDue != 1 {
		t.Fatalf("summary: %+v", summary)
	}
	expect(t, a.do("POST", "/front-office/calls/"+call.ID.String()+"/follow-up", deskTok, map[string]any{"done": true}, &call), 200, "done")
	if call.FollowUpDue || call.FollowedAt == nil {
		t.Fatalf("done: %+v", call)
	}
}
