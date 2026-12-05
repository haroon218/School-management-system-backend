//go:build integration

package app

import (
	"testing"

	"github.com/google/uuid"
)

type activityDTO struct {
	ID               uuid.UUID
	Name             string
	InchargeName     string `json:"incharge_name"`
	MemberCount      int    `json:"member_count"`
	CanManageMembers bool   `json:"can_manage_members"`
	Status           string
	Schedule         []struct {
		Weekday    int
		Start, End string
	}
}

type activityMemberDTO struct {
	ID          uuid.UUID
	StudentName string `json:"student_name"`
	Role        string
	LeftOn      *string    `json:"left_on"`
	InvoiceID   *uuid.UUID `json:"invoice_id"`
}

func TestActivities(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("activities-school", "owner@activities.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch := years[0].ID, years[0].BranchID
	roles := a.roles(tok)
	coachTok, mem := a.inviteAndAccept(tok, "coach@activities.test", roles["teacher"].ID)
	otherTok, _ := a.inviteAndAccept(tok, "other@activities.test", roles["teacher"].ID)
	var coach employeeDTO
	expect(t, a.do("POST", "/employees", tok, map[string]any{"branch_id": branch, "first_name": "Bilal", "last_name": "Coach",
		"joining_date": "2024-08-01", "user_id": mem.UserID}, &coach), 201, "coach")

	var cls struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 7", "code": "G7"}, &cls), 201, "class")
	admit := func(name, email string) studentDTO {
		var s studentDTO
		expect(t, a.do("POST", "/students", tok, map[string]any{
			"branch_id": branch, "first_name": name, "dob": "2013-01-01", "gender": "male", "admission_date": "2024-01-01",
			"enrollment": map[string]any{"academic_year_id": year, "class_id": cls.ID},
			"guardians": []map[string]any{{"relationship": "father",
				"guardian": map[string]any{"full_name": name + " Sr", "phone": "+92301" + name[:1] + "222222", "email": email}}},
		}, &s), 201, "admit "+name)
		return s
	}
	ali, zain, hasan := admit("Ali", "ali.sr@activities.test"), admit("Zain", "zain.sr@activities.test"),
		admit("Hasan", "hasan.sr@activities.test")

	// Set up a football club with a coach, two weekly sessions, two places and a fee.
	club := map[string]any{"academic_year_id": year, "name": "Football", "type": "sport", "incharge_employee_id": coach.ID,
		"venue": "Main ground", "capacity": 2, "fee_minor": 150000,
		"schedule": []map[string]any{{"weekday": 4, "start": "15:00", "end": "16:30"}, {"weekday": 2, "start": "15:00", "end": "16:30"}}}
	expect(t, a.do("POST", "/activities", coachTok, club, nil), 403, "teacher creates")
	bad := map[string]any{"academic_year_id": year, "name": "Chess", "type": "club",
		"schedule": []map[string]any{{"weekday": 1, "start": "16:00", "end": "15:00"}}}
	expect(t, a.do("POST", "/activities", tok, bad, nil), 422, "end before start")
	var fc activityDTO
	expect(t, a.do("POST", "/activities", tok, club, &fc), 201, "create")
	if fc.InchargeName == "" || len(fc.Schedule) != 2 || fc.Schedule[0].Weekday != 2 {
		t.Fatalf("activity: %+v", fc)
	}
	expect(t, a.do("POST", "/activities", tok, club, nil), 409, "same name")
	id := fc.ID.String()

	// The coach manages members; another teacher can only look.
	var list []activityDTO
	expect(t, a.do("GET", "/activities", otherTok, nil, &list), 200, "other teacher list")
	if len(list) != 1 || list[0].CanManageMembers {
		t.Fatalf("other teacher: %+v", list)
	}
	expect(t, a.do("POST", "/activities/"+id+"/members", otherTok, map[string]any{"student_ids": []uuid.UUID{ali.ID}}, nil), 403, "not in charge")
	expect(t, a.do("POST", "/activities/"+id+"/members", coachTok, map[string]any{"student_ids": []uuid.UUID{ali.ID},
		"waive_fee": true}, nil), 403, "coach waives")
	var res struct{ Added, Billed int }
	expect(t, a.do("POST", "/activities/"+id+"/members", coachTok, map[string]any{"student_ids": []uuid.UUID{ali.ID, zain.ID},
		"role": "Player"}, &res), 201, "join")
	if res.Added != 2 || res.Billed != 2 {
		t.Fatalf("join: %+v", res)
	}
	expect(t, a.do("POST", "/activities/"+id+"/members", coachTok, map[string]any{"student_ids": []uuid.UUID{hasan.ID}}, nil), 422, "full")
	var members []activityMemberDTO
	expect(t, a.do("GET", "/activities/"+id+"/members", coachTok, nil, &members), 200, "members")
	if len(members) != 2 || members[0].InvoiceID == nil || members[0].Role != "Player" {
		t.Fatalf("members: %+v", members)
	}
	var inv invoiceDTO
	expect(t, a.do("GET", "/invoices/"+members[0].InvoiceID.String(), tok, nil, &inv), 200, "fee invoice")
	if inv.NetMinor != 150000 || inv.PeriodLabel != "Activity: Football" {
		t.Fatalf("invoice: %+v", inv)
	}

	// Captain; a billed member leaves (can't be deleted), rejoins without a second bill.
	var aliMember activityMemberDTO
	for _, m := range members {
		if m.StudentName == "Ali" {
			aliMember = m
		}
	}
	expect(t, a.do("PUT", "/activities/members/"+aliMember.ID.String(), coachTok, map[string]any{"role": "Captain"}, nil), 204, "captain")
	expect(t, a.do("DELETE", "/activities/members/"+aliMember.ID.String(), coachTok, nil, nil), 422, "delete billed")
	expect(t, a.do("POST", "/activities/members/"+aliMember.ID.String()+"/leave", coachTok, nil, nil), 204, "leave")
	expect(t, a.do("POST", "/activities/members/"+aliMember.ID.String()+"/leave", coachTok, nil, nil), 422, "leave twice")
	expect(t, a.do("POST", "/activities/"+id+"/members", coachTok, map[string]any{"student_ids": []uuid.UUID{ali.ID}}, &res), 201, "rejoin")
	if res.Billed != 0 {
		t.Fatalf("rebilled: %+v", res)
	}
	expect(t, a.do("GET", "/activities/"+id+"/members?include_former=true", coachTok, nil, &members), 200, "with former")
	if len(members) != 3 || members[2].LeftOn == nil {
		t.Fatalf("former: %+v", members)
	}

	// The capacity can't drop below the members; a club with members is archived, not deleted.
	club["capacity"] = 1
	expect(t, a.do("PUT", "/activities/"+id, tok, club, nil), 422, "capacity below members")
	expect(t, a.do("DELETE", "/activities/"+id, tok, nil, nil), 422, "delete with members")

	// The student profile and the family see the club.
	var mine []struct {
		Name     string
		Role     string
		Schedule []struct{ Weekday int }
	}
	expect(t, a.do("GET", "/activities/students/"+zain.ID.String(), otherTok, nil, &mine), 200, "student activities")
	if len(mine) != 1 || mine[0].Role != "Player" || len(mine[0].Schedule) != 2 {
		t.Fatalf("student activities: %+v", mine)
	}
	expect(t, a.do("POST", "/guardians/"+zain.Guardians[0].GuardianID.String()+"/portal-invite", tok, nil, nil), 200, "invite")
	var sess struct {
		AccessToken string `json:"access_token"`
	}
	expect(t, a.do("POST", "/auth/accept-invite", "", map[string]string{"token": a.mail.lastToken(t, "zain.sr@activities.test"),
		"password": "parent-pass-1"}, &sess), 200, "accept")
	expect(t, a.do("GET", "/my/activities?student_id="+zain.ID.String(), sess.AccessToken, nil, &mine), 200, "my activities")
	if len(mine) != 1 || mine[0].Name != "Football" {
		t.Fatalf("family: %+v", mine)
	}
	expect(t, a.do("GET", "/my/activities?student_id="+ali.ID.String(), sess.AccessToken, nil, nil), 404, "not my child")

	expect(t, a.do("POST", "/activities/"+id+"/archive", tok, nil, &fc), 200, "archive")
	expect(t, a.do("POST", "/activities/"+id+"/members", coachTok, map[string]any{"student_ids": []uuid.UUID{hasan.ID}}, nil), 422, "archived")
	expect(t, a.do("GET", "/activities", tok, nil, &list), 200, "active list")
	if len(list) != 0 {
		t.Fatalf("archived listed: %+v", list)
	}
	var chess activityDTO
	expect(t, a.do("POST", "/activities", tok, map[string]any{"academic_year_id": year, "name": "Chess", "type": "club"}, &chess), 201, "chess")
	expect(t, a.do("DELETE", "/activities/"+chess.ID.String(), tok, nil, nil), 204, "delete empty")
}
