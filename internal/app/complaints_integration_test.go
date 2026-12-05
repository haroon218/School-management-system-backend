//go:build integration

package app

import (
	"testing"

	"github.com/google/uuid"
)

type complaintDTO struct {
	ID           uuid.UUID
	ComplaintNo  string `json:"complaint_no"`
	Source       string
	RaisedByName string `json:"raised_by_name"`
	StudentName  string `json:"student_name"`
	Priority     string
	Status       string
	AssignedName string `json:"assigned_name"`
	Resolution   string
	Updates      []struct {
		AuthorName string `json:"author_name"`
		ByFamily   bool   `json:"by_family"`
		FromStatus string `json:"from_status"`
		ToStatus   string `json:"to_status"`
		Note       string
		Internal   bool
	}
}

func TestComplaints(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("cmp-school", "owner@cmp.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch := years[0].ID, years[0].BranchID
	roles := a.roles(tok)
	deskTok, _ := a.inviteAndAccept(tok, "desk@cmp.test", roles["receptionist"].ID)
	teacherTok, _ := a.inviteAndAccept(tok, "t@cmp.test", roles["teacher"].ID)

	var cls struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 4", "code": "G4"}, &cls), 201, "class")
	admit := func(name, guardian, email string) studentDTO {
		var s studentDTO
		expect(t, a.do("POST", "/students", tok, map[string]any{
			"branch_id": branch, "first_name": name, "dob": "2017-01-01", "gender": "male", "admission_date": "2024-01-01",
			"enrollment": map[string]any{"academic_year_id": year, "class_id": cls.ID},
			"guardians": []map[string]any{{"relationship": "father",
				"guardian": map[string]any{"full_name": guardian, "phone": "+923001111111", "email": email}}},
		}, &s), 201, "admit "+name)
		return s
	}
	ali, sara := admit("Ali", "Raza", "raza@cmp.test"), admit("Sara", "Khan", "khan@cmp.test")

	var desigs []struct{ ID uuid.UUID }
	expect(t, a.do("GET", "/designations", tok, nil, &desigs), 200, "designations")
	var e employeeDTO
	expect(t, a.do("POST", "/employees", tok, map[string]any{"branch_id": branch, "first_name": "Saima",
		"designation_id": desigs[0].ID, "joining_date": "2024-08-01"}, &e), 201, "employee")

	// The desk logs a phone complaint; a teacher can't, and the desk can't assign.
	body := map[string]any{"branch_id": branch, "source": "phone", "raised_by_name": "Mrs. Tahira", "student_id": sara.ID,
		"category": "transport", "subject": "Bus  late", "description": "The van came 40 minutes late.", "priority": "high"}
	expect(t, a.do("POST", "/front-office/complaints", teacherTok, body, nil), 403, "teacher logs")
	withAssignee := map[string]any{}
	for k, v := range body {
		withAssignee[k] = v
	}
	withAssignee["assigned_to"] = e.ID
	expect(t, a.do("POST", "/front-office/complaints", deskTok, withAssignee, nil), 403, "desk assigns")
	var c complaintDTO
	expect(t, a.do("POST", "/front-office/complaints", deskTok, body, &c), 201, "log")
	if c.ComplaintNo != "CMP-00001" || c.Status != "open" || c.StudentName != "Sara" || c.Priority != "high" {
		t.Fatalf("logged: %+v", c)
	}
	expect(t, a.do("PUT", "/front-office/complaints/"+c.ID.String(), deskTok,
		map[string]any{"category": "transport", "priority": "urgent"}, nil), 403, "desk triages")

	// The principal (owner here) assigns it and works it through.
	expect(t, a.do("PUT", "/front-office/complaints/"+c.ID.String(), tok,
		map[string]any{"category": "transport", "priority": "urgent", "assigned_to": e.ID}, &c), 200, "triage")
	if c.AssignedName != "Saima" || c.Priority != "urgent" || len(c.Updates) != 1 || !c.Updates[0].Internal {
		t.Fatalf("triaged: %+v", c)
	}
	status := func(to, note string, want int) {
		t.Helper()
		expect(t, a.do("POST", "/front-office/complaints/"+c.ID.String()+"/status", tok,
			map[string]any{"status": to, "note": note}, &c), want, to)
	}
	status("resolved", "", 422)
	status("in_progress", "Spoke to the driver", 200)
	status("in_progress", "", 422)
	status("resolved", "Route timing changed", 200)
	if c.Resolution != "Route timing changed" || c.Status != "resolved" {
		t.Fatalf("resolved: %+v", c)
	}
	status("closed", "", 200)
	status("in_progress", "", 422)
	expect(t, a.do("POST", "/front-office/complaints/"+c.ID.String()+"/comments", tok, map[string]any{"note": "x"}, nil), 422, "comment on closed")

	var list []complaintDTO
	expect(t, a.do("GET", "/front-office/complaints?status=active", deskTok, nil, &list), 200, "active")
	if len(list) != 0 {
		t.Fatalf("active: %+v", list)
	}
	expect(t, a.do("GET", "/front-office/complaints?q=bus", deskTok, nil, &list), 200, "search")
	if len(list) != 1 {
		t.Fatalf("search: %+v", list)
	}
	expect(t, a.do("GET", "/front-office/complaints?status=bogus", deskTok, nil, nil), 400, "bad status")

	// A parent raises one from the portal, about their own child only.
	expect(t, a.do("POST", "/guardians/"+ali.Guardians[0].GuardianID.String()+"/portal-invite", tok, nil, nil), 200, "portal invite")
	var sess struct {
		AccessToken string `json:"access_token"`
	}
	expect(t, a.do("POST", "/auth/accept-invite", "", map[string]string{"token": a.mail.lastToken(t, "raza@cmp.test"),
		"password": "parent-pass-1"}, &sess), 200, "accept")
	parent := sess.AccessToken
	mine := map[string]any{"student_id": ali.ID, "category": "academic", "subject": "Homework load",
		"description": "Too much homework on weekends."}
	expect(t, a.do("POST", "/my/complaints", parent, map[string]any{"student_id": sara.ID, "category": "academic",
		"subject": "x", "description": "y"}, nil), 404, "not my child")
	var pc complaintDTO
	expect(t, a.do("POST", "/my/complaints", parent, mine, &pc), 201, "raise")
	if pc.Source != "portal" || pc.RaisedByName != "Raza" || pc.ComplaintNo != "CMP-00002" {
		t.Fatalf("raised: %+v", pc)
	}

	// Staff reply (one note internal), resolve; the parent sees only what is meant for them.
	path := "/front-office/complaints/" + pc.ID.String()
	expect(t, a.do("POST", path+"/comments", tok, map[string]any{"note": "Check with the class teacher", "internal": true}, nil), 201, "internal")
	expect(t, a.do("POST", path+"/comments", tok, map[string]any{"note": "We are looking into it."}, nil), 201, "reply")
	expect(t, a.do("POST", path+"/status", tok, map[string]any{"status": "resolved", "note": "Weekend homework capped."}, nil), 200, "resolve")
	expect(t, a.do("GET", "/my/complaints/"+pc.ID.String(), parent, nil, &pc), 200, "my complaint")
	if pc.Status != "resolved" || len(pc.Updates) != 2 || pc.AssignedName != "" {
		t.Fatalf("family view: %+v", pc)
	}
	for _, u := range pc.Updates {
		if u.Internal {
			t.Fatalf("internal note leaked: %+v", pc.Updates)
		}
	}

	// Replying to a resolved complaint reopens it.
	expect(t, a.do("POST", "/my/complaints/"+pc.ID.String()+"/replies", parent, map[string]any{"note": "Still too much."}, &pc), 201, "family reply")
	if pc.Status != "in_progress" || !pc.Updates[len(pc.Updates)-1].ByFamily || pc.Updates[len(pc.Updates)-1].ToStatus != "in_progress" {
		t.Fatalf("reopened: %+v", pc)
	}
	var myList []complaintDTO
	expect(t, a.do("GET", "/my/complaints", parent, nil, &myList), 200, "my list")
	if len(myList) != 1 {
		t.Fatalf("my list: %+v", myList)
	}
	expect(t, a.do("GET", "/my/complaints/"+c.ID.String(), parent, nil, nil), 404, "someone else's")
	expect(t, a.do("GET", "/front-office/complaints", parent, nil, nil), 403, "parent in staff register")

	var sum struct {
		Open       int
		InProgress int `json:"in_progress"`
		Unassigned int
	}
	expect(t, a.do("GET", "/front-office/complaints/summary", tok, nil, &sum), 200, "summary")
	if sum.Open != 0 || sum.InProgress != 1 || sum.Unassigned != 1 {
		t.Fatalf("summary: %+v", sum)
	}
}
