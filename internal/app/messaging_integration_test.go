//go:build integration

package app

import (
	"testing"

	"github.com/google/uuid"
)

type threadDTO struct {
	ID           uuid.UUID
	StudentName  string `json:"student_name"`
	Subject      string
	MyRole       string `json:"my_role"`
	Participants []struct {
		UserID uuid.UUID `json:"user_id"`
		Role   string
	}
	Messages []struct {
		ID         uuid.UUID
		Body       string
		SenderName string `json:"sender_name"`
		Mine       bool
	}
	OlderCursor string `json:"older_cursor"`
}

type threadSummaryDTO struct {
	ID          uuid.UUID
	With        string
	LastMessage string `json:"last_message"`
	Unread      int
}

func TestMessaging(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("msg-school", "owner@msg.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch := years[0].ID, years[0].BranchID
	var cls, sec struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 1", "code": "G1"}, &cls), 201, "class")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": cls.ID, "academic_year_id": year, "name": "A"}, &sec), 201, "section")
	var ali studentDTO
	expect(t, a.do("POST", "/students", tok, map[string]any{
		"branch_id": branch, "first_name": "Ali", "dob": "2018-01-01", "gender": "male",
		"enrollment": map[string]any{"academic_year_id": year, "class_id": cls.ID, "section_id": sec.ID},
		"guardians": []map[string]any{{"relationship": "father", "is_primary_contact": true,
			"guardian": map[string]any{"full_name": "Raza Ahmed", "phone": "+923001110000"}}},
	}, &ali), 201, "student")

	roles := a.roles(tok)
	teacherTok, teacher := a.inviteAndAccept(tok, "teacher@msg.test", roles["teacher"].ID)
	strangerTok, _ := a.inviteAndAccept(tok, "other@msg.test", roles["parent"].ID)

	// No guardian has a portal account yet.
	start := map[string]any{"student_id": ali.ID, "subject": "Homework", "body": "Ali missed his maths homework."}
	expect(t, a.do("POST", "/my/threads", teacherTok, start, nil), 422, "no portal guardians")

	// Portal invite: needs an email; links the guardian to the new account once they accept.
	gid := ali.Guardians[0].GuardianID
	gpath := "/guardians/" + gid.String()
	expect(t, a.do("POST", gpath+"/portal-invite", tok, nil, nil), 422, "no email yet")
	expect(t, a.do("PATCH", gpath, tok, map[string]any{"email": "raza@msg.test"}, nil), 200, "add email")
	expect(t, a.do("POST", gpath+"/portal-invite", teacherTok, nil, nil), 403, "teacher can't invite")
	var g struct {
		UserID       *uuid.UUID `json:"user_id"`
		PortalStatus string     `json:"portal_status"`
	}
	expect(t, a.do("POST", gpath+"/portal-invite", tok, nil, &g), 200, "invite")
	if g.UserID == nil || g.PortalStatus != "invited" {
		t.Fatalf("invited guardian: %+v", g)
	}
	expect(t, a.do("POST", gpath+"/portal-invite", tok, nil, &g), 200, "resend")
	expect(t, a.do("POST", "/my/threads", teacherTok, start, nil), 422, "invited isn't enough")
	token := a.mail.lastToken(t, "raza@msg.test")
	var sess struct {
		AccessToken string `json:"access_token"`
	}
	expect(t, a.do("POST", "/auth/accept-invite", "", map[string]string{"token": token, "password": "parent-pass-1"}, &sess), 200, "accept")
	parentTok := sess.AccessToken
	expect(t, a.do("GET", gpath, tok, nil, &g), 200, "guardian")
	if g.PortalStatus != "active" {
		t.Fatalf("after accept: %+v", g)
	}
	parent := struct{ UserID uuid.UUID }{*g.UserID}
	// A second guardian can't take over the same account.
	var other studentDTO
	expect(t, a.do("POST", "/students", tok, map[string]any{
		"branch_id": branch, "first_name": "Omar", "dob": "2018-01-01", "gender": "male",
		"guardians": []map[string]any{{"relationship": "father", "is_primary_contact": true,
			"guardian": map[string]any{"full_name": "Someone Else", "phone": "+923009990000", "email": "raza@msg.test"}}},
	}, &other), 201, "other student")
	expect(t, a.do("POST", "/guardians/"+other.Guardians[0].GuardianID.String()+"/portal-invite", tok, nil, nil), 409, "account linked elsewhere")
	expect(t, a.do("POST", "/my/threads", parentTok, start, nil), 422, "no class teacher")

	var rec struct {
		As string
		To []struct {
			UserID uuid.UUID `json:"user_id"`
		}
	}
	expect(t, a.do("GET", "/my/threads/recipients?student_id="+ali.ID.String(), teacherTok, nil, &rec), 200, "recipients")
	if rec.As != "staff" || len(rec.To) != 1 || rec.To[0].UserID != parent.UserID {
		t.Fatalf("recipients: %+v", rec)
	}
	expect(t, a.do("POST", "/my/threads", teacherTok, map[string]any{"student_id": ali.ID, "body": "  "}, nil), 422, "blank body")
	var th threadDTO
	expect(t, a.do("POST", "/my/threads", teacherTok, start, &th), 201, "start")
	if th.MyRole != "staff" || len(th.Participants) != 2 || len(th.Messages) != 1 || !th.Messages[0].Mine || th.StudentName != "Ali" {
		t.Fatalf("thread: %+v", th)
	}
	path := "/my/threads/" + th.ID.String()

	// The parent sees it unread, with an in-app notification; strangers can't see it.
	var unread struct{ Messages, Notifications int64 }
	expect(t, a.do("GET", "/my/notifications/unread", parentTok, nil, &unread), 200, "unread")
	if unread.Messages != 1 || unread.Notifications != 1 {
		t.Fatalf("parent unread: %+v", unread)
	}
	var list []threadSummaryDTO
	expect(t, a.do("GET", "/my/threads", parentTok, nil, &list), 200, "parent threads")
	if len(list) != 1 || list[0].Unread != 1 || list[0].LastMessage != "Ali missed his maths homework." {
		t.Fatalf("parent list: %+v", list)
	}
	expect(t, a.do("GET", path, strangerTok, nil, nil), 404, "stranger")
	expect(t, a.do("POST", path+"/messages", strangerTok, map[string]any{"body": "hi"}, nil), 404, "stranger reply")
	expect(t, a.do("GET", path, tok, nil, nil), 404, "owner isn't a participant")

	// Reading marks it read; replying notifies the teacher.
	var got threadDTO
	expect(t, a.do("GET", path, parentTok, nil, &got), 200, "parent opens")
	if got.MyRole != "guardian" || got.Messages[0].Mine {
		t.Fatalf("parent view: %+v", got)
	}
	expect(t, a.do("GET", "/my/notifications/unread", parentTok, nil, &unread), 200, "unread after read")
	if unread.Messages != 0 {
		t.Fatalf("still unread: %+v", unread)
	}
	expect(t, a.do("POST", path+"/messages", parentTok, map[string]any{"body": "Sorry, he was unwell."}, nil), 201, "reply")
	expect(t, a.do("GET", "/my/threads", teacherTok, nil, &list), 200, "teacher threads")
	if len(list) != 1 || list[0].Unread != 1 || list[0].With != "Raza Ahmed" {
		t.Fatalf("teacher list: %+v", list)
	}

	// Paging back through a long thread.
	for range 55 {
		expect(t, a.do("POST", path+"/messages", teacherTok, map[string]any{"body": "ping"}, nil), 201, "ping")
	}
	expect(t, a.do("GET", path, teacherTok, nil, &got), 200, "long thread")
	if len(got.Messages) != 50 || got.OlderCursor == "" {
		t.Fatalf("page: %d %q", len(got.Messages), got.OlderCursor)
	}
	var older []struct{ Body string }
	expect(t, a.do("GET", path+"/messages?limit=50&cursor="+got.OlderCursor, teacherTok, nil, &older), 200, "older")
	if len(older) != 7 || older[0].Body != "Ali missed his maths homework." || older[1].Body != "Sorry, he was unwell." {
		t.Fatalf("older: %+v", older)
	}

	// A guardian writes to the class teacher.
	var desigs []struct {
		ID   uuid.UUID
		Code string
	}
	expect(t, a.do("GET", "/designations", tok, nil, &desigs), 200, "designations")
	var desig uuid.UUID
	for _, d := range desigs {
		if d.Code == "TEACHER" {
			desig = d.ID
		}
	}
	var emp struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/employees", tok, map[string]any{"branch_id": branch, "first_name": "Ayesha", "designation_id": desig,
		"joining_date": "2024-08-01", "user_id": teacher.UserID}, &emp), 201, "employee")
	expect(t, a.do("PUT", "/sections/"+sec.ID.String()+"/class-teacher", tok, map[string]any{"employee_id": emp.ID}, nil), 200, "class teacher")
	var th2 threadDTO
	expect(t, a.do("POST", "/my/threads", parentTok, map[string]any{"student_id": ali.ID, "body": "Can we meet on Friday?"}, &th2), 201, "parent starts")
	if th2.MyRole != "guardian" || len(th2.Participants) != 2 {
		t.Fatalf("parent thread: %+v", th2)
	}
	expect(t, a.do("GET", "/my/threads?student_id="+ali.ID.String(), teacherTok, nil, &list), 200, "teacher threads by student")
	if len(list) != 2 || list[0].ID != th2.ID {
		t.Fatalf("by student: %+v", list)
	}
	expect(t, a.do("POST", "/my/threads", strangerTok, start, nil), 404, "stranger can't start")
}
