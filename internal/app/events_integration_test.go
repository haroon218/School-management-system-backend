//go:build integration

package app

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

type eventDTO struct {
	ID              uuid.UUID
	Title           string
	Status          string
	OrganiserName   string `json:"organiser_name"`
	BudgetMinor     *int64 `json:"budget_minor"`
	SpentMinor      int64  `json:"spent_minor"`
	OverBudget      bool   `json:"over_budget"`
	RequiresConsent bool   `json:"requires_consent"`
	StudentCount    int    `json:"student_count"`
	StaffCount      int    `json:"staff_count"`
	PhotoCount      int    `json:"photo_count"`
	CanManage       bool   `json:"can_manage"`
	Consent         struct{ Given, Declined, Pending int }
}

type participantDTO struct {
	ID            uuid.UUID
	Kind          string
	Name          string
	Role          string
	ConsentStatus *string `json:"consent_status"`
}

func TestEvents(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("events-school", "owner@events.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch := years[0].ID, years[0].BranchID
	roles := a.roles(tok)
	orgTok, mem := a.inviteAndAccept(tok, "org@events.test", roles["teacher"].ID)
	otherTok, _ := a.inviteAndAccept(tok, "other@events.test", roles["teacher"].ID)
	var org employeeDTO
	expect(t, a.do("POST", "/employees", tok, map[string]any{"branch_id": branch, "first_name": "Sana", "last_name": "Org",
		"joining_date": "2024-08-01", "user_id": mem.UserID}, &org), 201, "organiser")

	var cls, sec struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 8", "code": "G8"}, &cls), 201, "class")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": cls.ID, "academic_year_id": year, "name": "A"}, &sec), 201, "section")
	admit := func(name, email string) studentDTO {
		var s studentDTO
		expect(t, a.do("POST", "/students", tok, map[string]any{
			"branch_id": branch, "first_name": name, "dob": "2012-01-01", "gender": "female", "admission_date": "2024-01-01",
			"enrollment": map[string]any{"academic_year_id": year, "class_id": cls.ID, "section_id": sec.ID},
			"guardians": []map[string]any{{"relationship": "mother",
				"guardian": map[string]any{"full_name": name + " Mum", "phone": "+92302" + name[:1] + "333333", "email": email}}},
		}, &s), 201, "admit "+name)
		return s
	}
	amna, sara := admit("Amna", "amna.mum@events.test"), admit("Sara", "sara.mum@events.test")

	// Plan a trip that needs consent, with a budget, organised by a teacher.
	start := time.Now().Add(14 * 24 * time.Hour).UTC().Truncate(time.Hour)
	trip := map[string]any{"academic_year_id": year, "title": "Museum trip", "type": "trip", "venue": "Lahore Museum",
		"starts_at": start, "ends_at": start.Add(6 * time.Hour), "organiser_employee_id": org.ID, "budget_minor": 1000000,
		"requires_consent": true, "consent_note": "Packed lunch needed.", "consent_due": start.Add(-72 * time.Hour).Format(time.DateOnly)}
	expect(t, a.do("POST", "/events", orgTok, trip, nil), 403, "teacher creates")
	trip["ends_at"] = start.Add(-time.Hour)
	expect(t, a.do("POST", "/events", tok, trip, nil), 422, "ends before start")
	trip["ends_at"] = start.Add(6 * time.Hour)
	var ev eventDTO
	expect(t, a.do("POST", "/events", tok, trip, &ev), 201, "create")
	if ev.OrganiserName == "" || !ev.RequiresConsent || ev.Status != "planned" {
		t.Fatalf("event: %+v", ev)
	}
	id := ev.ID.String()

	// The organiser adds the section and themselves; another teacher only looks.
	expect(t, a.do("GET", "/events/"+id, otherTok, nil, &ev), 200, "other sees")
	if ev.CanManage {
		t.Fatalf("other can manage: %+v", ev)
	}
	expect(t, a.do("POST", "/events/"+id+"/participants", otherTok, map[string]any{"student_ids": []uuid.UUID{amna.ID}}, nil), 403, "not organiser")
	expect(t, a.do("POST", "/events/"+id+"/participants", orgTok, map[string]any{}, nil), 422, "nobody")
	var added struct{ Added, Skipped int }
	expect(t, a.do("POST", "/events/"+id+"/participants", orgTok, map[string]any{"section_ids": []uuid.UUID{sec.ID},
		"employee_ids": []uuid.UUID{org.ID}}, &added), 201, "add section + staff")
	if added.Added != 3 {
		t.Fatalf("added: %+v", added)
	}
	expect(t, a.do("POST", "/events/"+id+"/participants", orgTok, map[string]any{"student_ids": []uuid.UUID{amna.ID}}, nil), 409, "again")
	var ps []participantDTO
	expect(t, a.do("GET", "/events/"+id+"/participants", orgTok, nil, &ps), 200, "participants")
	if len(ps) != 3 || ps[0].Kind != "student" || ps[2].Kind != "staff" || ps[0].ConsentStatus == nil || *ps[0].ConsentStatus != "pending" ||
		ps[2].ConsentStatus != nil {
		t.Fatalf("participants: %+v", ps)
	}
	var saraP participantDTO
	for _, p := range ps {
		if p.Name == "Sara" {
			saraP = p
		}
	}
	expect(t, a.do("PUT", "/events/participants/"+ps[2].ID.String(), orgTok, map[string]any{"role": "Lead teacher"}, nil), 204, "role")

	// Ask for consent: guardians with a portal login get it in their inbox and answer there.
	expect(t, a.do("POST", "/guardians/"+amna.Guardians[0].GuardianID.String()+"/portal-invite", tok, nil, nil), 200, "invite")
	var sess struct {
		AccessToken string `json:"access_token"`
	}
	expect(t, a.do("POST", "/auth/accept-invite", "", map[string]string{"token": a.mail.lastToken(t, "amna.mum@events.test"),
		"password": "parent-pass-1"}, &sess), 200, "accept")
	mum := sess.AccessToken
	var req struct{ Requested int }
	expect(t, a.do("POST", "/events/"+id+"/consent/request", orgTok, nil, &req), 200, "request consent")
	if req.Requested != 2 {
		t.Fatalf("requested: %+v", req)
	}
	var inbox []struct {
		EventKey string `json:"event_key"`
		Title    string
		Link     string
	}
	expect(t, a.do("GET", "/my/notifications", mum, nil, &inbox), 200, "inbox")
	if len(inbox) != 1 || inbox[0].EventKey != "activities.consent" || inbox[0].Link != "/events/my" ||
		!strings.Contains(inbox[0].Title, "Museum trip") {
		t.Fatalf("inbox: %+v", inbox)
	}
	var mine []struct {
		Title         string
		ConsentStatus *string `json:"consent_status"`
		CanAnswer     bool    `json:"can_answer"`
	}
	expect(t, a.do("GET", "/my/events?student_id="+amna.ID.String(), mum, nil, &mine), 200, "my events")
	if len(mine) != 1 || !mine[0].CanAnswer || *mine[0].ConsentStatus != "pending" {
		t.Fatalf("my events: %+v", mine)
	}
	expect(t, a.do("GET", "/my/events?student_id="+sara.ID.String(), mum, nil, nil), 404, "not my child")
	expect(t, a.do("POST", "/my/events/"+id+"/consent", mum, map[string]any{"student_id": amna.ID, "decision": "given",
		"note": "She has asthma; inhaler packed."}, nil), 204, "give consent")
	expect(t, a.do("POST", "/my/events/"+id+"/consent", mum, map[string]any{"student_id": sara.ID, "decision": "given"}, nil), 404, "other child")
	// Sara's mother answers on paper; the office records it.
	expect(t, a.do("POST", "/events/participants/"+saraP.ID.String()+"/consent", orgTok, map[string]any{"status": "declined",
		"note": "Signed slip"}, nil), 204, "record paper")
	expect(t, a.do("GET", "/events/"+id, tok, nil, &ev), 200, "counts")
	if ev.Consent.Given != 1 || ev.Consent.Declined != 1 || ev.Consent.Pending != 0 || ev.StudentCount != 2 || ev.StaffCount != 1 {
		t.Fatalf("counts: %+v", ev)
	}
	expect(t, a.do("POST", "/events/"+id+"/consent/request", orgTok, nil, nil), 422, "nobody pending")

	// Budget: spending lines add up; going over is flagged.
	expect(t, a.do("POST", "/events/"+id+"/expenses", orgTok, map[string]any{"description": "Bus hire", "amount_minor": 800000,
		"spent_on": time.Now().Format(time.DateOnly)}, &ev), 201, "expense")
	expect(t, a.do("POST", "/events/"+id+"/expenses", orgTok, map[string]any{"description": "Tickets", "amount_minor": 300000,
		"spent_on": time.Now().Format(time.DateOnly)}, &ev), 201, "expense 2")
	if ev.SpentMinor != 1100000 || !ev.OverBudget {
		t.Fatalf("budget: %+v", ev)
	}
	var xs []struct{ ID uuid.UUID }
	expect(t, a.do("GET", "/events/"+id+"/expenses", otherTok, nil, &xs), 200, "expenses")
	expect(t, a.do("DELETE", "/events/expenses/"+xs[1].ID.String(), orgTok, nil, nil), 204, "delete expense")

	// Gallery: an uploaded photo is shared with families of children who took part; a private one isn't.
	var up struct {
		FileID uuid.UUID `json:"file_id"`
		URL    string
	}
	expect(t, a.do("POST", "/events/"+id+"/photos/upload", orgTok, map[string]any{"file_name": "group.jpg", "mime": "image/jpeg",
		"size_bytes": 500}, &up), 201, "photo upload")
	expect(t, a.do("POST", "/events/"+id+"/photos/upload", orgTok, map[string]any{"file_name": "x.pdf", "mime": "application/pdf",
		"size_bytes": 500}, nil), 422, "not an image")
	a.store.Put(strings.TrimPrefix(up.URL, "memory://put/"), 500)
	var ph struct {
		ID  uuid.UUID
		URL string
	}
	expect(t, a.do("POST", "/events/"+id+"/photos", orgTok, map[string]any{"file_id": up.FileID, "caption": "At the gate"}, &ph), 201, "add photo")
	if ph.URL == "" {
		t.Fatalf("photo: %+v", ph)
	}
	expect(t, a.do("POST", "/events/"+id+"/photos", orgTok, map[string]any{"file_id": up.FileID}, nil), 409, "same photo")
	expect(t, a.do("DELETE", "/files/"+up.FileID.String(), tok, nil, nil), 409, "file in use")
	expect(t, a.do("POST", "/events/"+id+"/photos/upload", orgTok, map[string]any{"file_name": "staff.jpg", "mime": "image/png",
		"size_bytes": 400}, &up), 201, "photo 2")
	a.store.Put(strings.TrimPrefix(up.URL, "memory://put/"), 400)
	var priv struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/events/"+id+"/photos", orgTok, map[string]any{"file_id": up.FileID, "shared": false}, &priv), 201, "private photo")
	var photos []struct {
		Caption string
		URL     string
	}
	expect(t, a.do("GET", "/events/"+id+"/photos", otherTok, nil, &photos), 200, "gallery")
	if len(photos) != 2 {
		t.Fatalf("gallery: %+v", photos)
	}
	expect(t, a.do("GET", "/my/events/"+id+"/photos?student_id="+amna.ID.String(), mum, nil, &photos), 200, "family gallery")
	if len(photos) != 1 || photos[0].Caption != "At the gate" || photos[0].URL == "" {
		t.Fatalf("family gallery: %+v", photos)
	}
	expect(t, a.do("PUT", "/events/photos/"+priv.ID.String(), orgTok, map[string]any{"shared": true}, nil), 204, "share")
	expect(t, a.do("GET", "/my/events/"+id+"/photos?student_id="+amna.ID.String(), mum, nil, &photos), 200, "family gallery 2")
	if len(photos) != 2 {
		t.Fatalf("shared: %+v", photos)
	}

	// Turning consent off forgets the answers; an event with records is cancelled, not deleted.
	trip["requires_consent"] = false
	expect(t, a.do("PUT", "/events/"+id, orgTok, trip, &ev), 200, "consent off")
	if ev.Consent.Given != 0 || ev.Consent.Declined != 0 {
		t.Fatalf("consent off: %+v", ev)
	}
	expect(t, a.do("POST", "/my/events/"+id+"/consent", mum, map[string]any{"student_id": amna.ID, "decision": "given"}, nil), 422, "no consent")
	expect(t, a.do("DELETE", "/events/"+id, tok, nil, nil), 422, "delete with records")
	expect(t, a.do("POST", "/events/"+id+"/status", orgTok, map[string]any{"status": "cancelled"}, &ev), 200, "cancel")
	expect(t, a.do("POST", "/events/"+id+"/participants", orgTok, map[string]any{"student_ids": []uuid.UUID{amna.ID}}, nil), 422, "cancelled")
	expect(t, a.do("GET", "/my/events?student_id="+amna.ID.String(), mum, nil, &mine), 200, "my events after cancel")
	if len(mine) != 0 {
		t.Fatalf("cancelled shown: %+v", mine)
	}
	var list []eventDTO
	expect(t, a.do("GET", "/events?status=cancelled&mine=true", orgTok, nil, &list), 200, "mine cancelled")
	if len(list) != 1 {
		t.Fatalf("list: %+v", list)
	}

	var day eventDTO
	expect(t, a.do("POST", "/events", tok, map[string]any{"academic_year_id": year, "title": "Sports day", "type": "sports_day",
		"starts_at": start, "ends_at": start.Add(4 * time.Hour)}, &day), 201, "sports day")
	expect(t, a.do("DELETE", "/events/"+day.ID.String(), tok, nil, nil), 204, "delete empty")
}
