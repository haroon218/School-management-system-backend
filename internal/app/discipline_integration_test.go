//go:build integration

package app

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

type incidentDTO struct {
	ID                 uuid.UUID
	Status             string
	Severity           string
	Witnesses          string
	Resolution         string
	ReportedByName     string     `json:"reported_by_name"`
	GuardianNotifiedAt *time.Time `json:"guardian_notified_at"`
	ActionCount        int        `json:"action_count"`
	Actions            []struct {
		ID          uuid.UUID
		Action      string
		StartsOn    *string `json:"starts_on"`
		EndsOn      *string `json:"ends_on"`
		TakenByName string  `json:"taken_by_name"`
	}
}

type behaviourDTO struct {
	Totals struct{ Merits, Demerits, Net int }
	Points []struct {
		ID            uuid.UUID
		Points        int
		AwardedByName string `json:"awarded_by_name"`
		CanRemove     bool   `json:"can_remove"`
	}
	Incidents []incidentDTO
}

func TestDiscipline(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("discipline-school", "owner@discipline.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch := years[0].ID, years[0].BranchID
	roles := a.roles(tok)
	teacherTok, _ := a.inviteAndAccept(tok, "t@discipline.test", roles["teacher"].ID)
	otherTok, _ := a.inviteAndAccept(tok, "t2@discipline.test", roles["teacher"].ID)
	deskTok, _ := a.inviteAndAccept(tok, "desk@discipline.test", roles["receptionist"].ID)

	var cls struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 6", "code": "G6"}, &cls), 201, "class")
	admit := func(name, email string) studentDTO {
		var s studentDTO
		expect(t, a.do("POST", "/students", tok, map[string]any{
			"branch_id": branch, "first_name": name, "dob": "2015-01-01", "gender": "male", "admission_date": "2024-01-01",
			"enrollment": map[string]any{"academic_year_id": year, "class_id": cls.ID},
			"guardians": []map[string]any{{"relationship": "father",
				"guardian": map[string]any{"full_name": name + " Sr", "phone": "+92300" + name[:1] + "111111", "email": email}}},
		}, &s), 201, "admit "+name)
		return s
	}
	bilal, umar := admit("Bilal", "bilal.sr@discipline.test"), admit("Umar", "umar.sr@discipline.test")

	// The family has a portal login, so the notification reaches their inbox.
	expect(t, a.do("POST", "/guardians/"+bilal.Guardians[0].GuardianID.String()+"/portal-invite", tok, nil, nil), 200, "invite")
	var sess struct {
		AccessToken string `json:"access_token"`
	}
	expect(t, a.do("POST", "/auth/accept-invite", "", map[string]string{"token": a.mail.lastToken(t, "bilal.sr@discipline.test"),
		"password": "parent-pass-1"}, &sess), 200, "accept")
	parentTok := sess.AccessToken

	// A teacher reports; they can't tell the family themselves, and see only their own reports.
	report := map[string]any{"student_id": bilal.ID, "category": "fighting", "severity": "moderate", "location": "Playground",
		"description": "Pushed Umar during break.", "witnesses": "Ms. Sana"}
	expect(t, a.do("POST", "/welfare/incidents", deskTok, report, nil), 403, "desk reports")
	report["notify_guardian"] = true
	expect(t, a.do("POST", "/welfare/incidents", teacherTok, report, nil), 403, "teacher notifies")
	delete(report, "notify_guardian")
	var inc incidentDTO
	expect(t, a.do("POST", "/welfare/incidents", teacherTok, report, &inc), 201, "report")
	if inc.Status != "open" || inc.Witnesses != "Ms. Sana" || inc.GuardianNotifiedAt != nil {
		t.Fatalf("incident: %+v", inc)
	}
	id := inc.ID.String()
	var list []incidentDTO
	expect(t, a.do("GET", "/welfare/incidents", teacherTok, nil, &list), 200, "teacher's reports")
	if len(list) != 1 {
		t.Fatalf("teacher list: %+v", list)
	}
	expect(t, a.do("GET", "/welfare/incidents", otherTok, nil, &list), 200, "other teacher's reports")
	if len(list) != 0 {
		t.Fatalf("other teacher sees: %+v", list)
	}
	expect(t, a.do("GET", "/welfare/incidents/"+id, otherTok, nil, nil), 404, "other teacher opens")
	expect(t, a.do("POST", "/welfare/incidents/"+id+"/actions", teacherTok, map[string]any{"action": "warning"}, nil), 403, "teacher acts")

	// The office acts on it.
	expect(t, a.do("POST", "/welfare/incidents/"+id+"/actions", tok, map[string]any{"action": "suspension",
		"starts_on": "2026-03-02"}, nil), 422, "suspension needs an end")
	expect(t, a.do("POST", "/welfare/incidents/"+id+"/actions", tok, map[string]any{"action": "detention",
		"starts_on": "2026-03-05", "ends_on": "2026-03-02"}, nil), 422, "end before start")
	expect(t, a.do("POST", "/welfare/incidents/"+id+"/actions", tok, map[string]any{"action": "detention",
		"details": "Friday after school", "starts_on": "2026-03-06"}, &inc), 200, "detention")
	expect(t, a.do("POST", "/welfare/incidents/"+id+"/actions", tok, map[string]any{"action": "warning"}, &inc), 200, "warning")
	if len(inc.Actions) != 2 || inc.Actions[0].Action != "detention" || inc.ActionCount != 2 {
		t.Fatalf("actions: %+v", inc)
	}
	expect(t, a.do("DELETE", "/welfare/actions/"+inc.Actions[1].ID.String(), tok, nil, &inc), 200, "remove action")

	// Tell the family once; then it can't be deleted.
	expect(t, a.do("POST", "/welfare/incidents/"+id+"/notify", tok, nil, &inc), 200, "notify")
	if inc.GuardianNotifiedAt == nil {
		t.Fatalf("not stamped: %+v", inc)
	}
	expect(t, a.do("POST", "/welfare/incidents/"+id+"/notify", tok, nil, nil), 409, "notify twice")
	expect(t, a.do("DELETE", "/welfare/incidents/"+id, tok, nil, nil), 422, "delete notified")
	var inbox []struct {
		EventKey string `json:"event_key"`
		Link     string
	}
	expect(t, a.do("GET", "/my/notifications", parentTok, nil, &inbox), 200, "parent inbox")
	if len(inbox) != 1 || inbox[0].EventKey != "welfare.incident" || inbox[0].Link != "/behaviour/my" {
		t.Fatalf("parent inbox: %+v", inbox)
	}

	// Resolve (needs a note); a resolved incident is frozen until reopened.
	expect(t, a.do("POST", "/welfare/incidents/"+id+"/resolve", tok, map[string]any{"resolution": " "}, nil), 422, "blank resolution")
	expect(t, a.do("POST", "/welfare/incidents/"+id+"/resolve", tok, map[string]any{"resolution": "Apologised to Umar."}, &inc), 200, "resolve")
	if inc.Status != "resolved" || inc.Resolution != "Apologised to Umar." {
		t.Fatalf("resolved: %+v", inc)
	}
	expect(t, a.do("POST", "/welfare/incidents/"+id+"/actions", tok, map[string]any{"action": "warning"}, nil), 422, "act on resolved")
	expect(t, a.do("POST", "/welfare/incidents/"+id+"/resolve", tok, map[string]any{"resolution": "x"}, nil), 422, "resolve twice")

	// A second, unshared incident: hidden from the family, deletable.
	var minor incidentDTO
	expect(t, a.do("POST", "/welfare/incidents", tok, map[string]any{"student_id": bilal.ID, "category": "uniform",
		"severity": "minor", "description": "No tie."}, &minor), 201, "minor")
	expect(t, a.do("GET", "/welfare/incidents?severity=minor", tok, nil, &list), 200, "filter")
	if len(list) != 1 || list[0].ID != minor.ID {
		t.Fatalf("filter: %+v", list)
	}

	// Points: a teacher gives a group merits, a single demerit, and can take their own back.
	var res struct{ Students int }
	expect(t, a.do("POST", "/welfare/points", teacherTok, map[string]any{"student_ids": []uuid.UUID{bilal.ID, umar.ID, bilal.ID},
		"points": 3, "reason": "Great teamwork"}, &res), 201, "award group")
	if res.Students != 2 {
		t.Fatalf("award: %+v", res)
	}
	expect(t, a.do("POST", "/welfare/points", teacherTok, map[string]any{"student_ids": []uuid.UUID{bilal.ID},
		"points": 0, "reason": "x"}, nil), 422, "zero points")
	expect(t, a.do("POST", "/welfare/points", teacherTok, map[string]any{"student_ids": []uuid.UUID{bilal.ID},
		"points": -2, "reason": "Late homework"}, nil), 201, "demerit")
	expect(t, a.do("POST", "/welfare/points", deskTok, map[string]any{"student_ids": []uuid.UUID{bilal.ID},
		"points": 1, "reason": "x"}, nil), 403, "desk awards")
	var b behaviourDTO
	expect(t, a.do("GET", "/welfare/students/"+bilal.ID.String()+"/behaviour", teacherTok, nil, &b), 200, "behaviour")
	if b.Totals.Merits != 3 || b.Totals.Demerits != 2 || b.Totals.Net != 1 || len(b.Incidents) != 0 || !b.Points[0].CanRemove {
		t.Fatalf("teacher behaviour: %+v", b)
	}
	expect(t, a.do("DELETE", "/welfare/points/"+b.Points[0].ID.String(), otherTok, nil, nil), 403, "someone else's points")
	expect(t, a.do("DELETE", "/welfare/points/"+b.Points[0].ID.String(), teacherTok, nil, nil), 204, "take back")
	var board []struct {
		Name string
		Net  int
	}
	expect(t, a.do("GET", "/welfare/points/board?class_id="+cls.ID.String(), teacherTok, nil, &board), 200, "board")
	if len(board) != 2 || board[0].Name != "Bilal" || board[0].Net != 3 || board[1].Net != 3 {
		t.Fatalf("board: %+v", board)
	}
	expect(t, a.do("GET", "/welfare/points/board", teacherTok, nil, nil), 400, "board needs a class")

	// The family sees points and the incident they were told about, without witnesses or staff names.
	b = behaviourDTO{}
	expect(t, a.do("GET", "/my/behaviour?student_id="+bilal.ID.String(), parentTok, nil, &b), 200, "my behaviour")
	if len(b.Incidents) != 1 || b.Incidents[0].Witnesses != "" || b.Incidents[0].ReportedByName != "" ||
		len(b.Incidents[0].Actions) != 1 || b.Incidents[0].Actions[0].TakenByName != "" ||
		b.Totals.Net != 3 || b.Points[0].AwardedByName != "" || b.Points[0].CanRemove {
		t.Fatalf("family behaviour: %+v", b)
	}
	expect(t, a.do("GET", "/my/behaviour?student_id="+umar.ID.String(), parentTok, nil, nil), 404, "not my child")

	expect(t, a.do("DELETE", "/welfare/incidents/"+minor.ID.String(), tok, nil, nil), 204, "delete unshared")
}
