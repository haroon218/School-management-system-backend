//go:build integration

package app

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/mailer"
)

type noticeDTO struct {
	ID          uuid.UUID
	Title       string
	Status      string
	Recipients  int32
	Readers     int64
	ReadCount   int64 `json:"read_count"`
	AckCount    int64 `json:"ack_count"`
	RequiresAck bool  `json:"requires_ack"`
	Audience    struct {
		SectionIDs []uuid.UUID `json:"section_ids"`
	}
}

type deliveryDTO struct {
	EventKey  string `json:"event_key"`
	Channel   string
	Recipient string
	Subject   string
	Status    string
	CostUnits int32 `json:"cost_units"`
}

func (c *captureMailer) sentTo(to string) []mailer.Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []mailer.Message
	for _, m := range c.msgs {
		if m.To == to {
			out = append(out, m)
		}
	}
	return out
}

// deliveries waits until no delivery is queued and returns the log.
func (a *testAPI) deliveries(tok, query string) []deliveryDTO {
	a.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var list []deliveryDTO
		expect(a.t, a.do("GET", "/notification-deliveries?limit=100"+query, tok, nil, &list), 200, "deliveries")
		queued := false
		for _, d := range list {
			queued = queued || d.Status == "queued"
		}
		if !queued || time.Now().After(deadline) {
			return list
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestCommunication(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("comms-school", "owner@comms.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch := years[0].ID, years[0].BranchID
	expect(t, a.do("PUT", "/branches/"+branch.String()+"/weekly-offs", tok, map[string]any{"weekdays": []int{}}, nil), 200, "no weekly offs")

	var cls, secA, secB struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 1", "code": "G1"}, &cls), 201, "class")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": cls.ID, "academic_year_id": year, "name": "A"}, &secA), 201, "section A")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": cls.ID, "academic_year_id": year, "name": "B"}, &secB), 201, "section B")
	student := func(name string, section uuid.UUID, guardian map[string]any) uuid.UUID {
		var s studentDTO
		expect(t, a.do("POST", "/students", tok, map[string]any{
			"branch_id": branch, "first_name": name, "dob": "2018-01-01", "gender": "male",
			"enrollment": map[string]any{"academic_year_id": year, "class_id": cls.ID, "section_id": section},
			"guardians":  []map[string]any{{"relationship": "father", "is_primary_contact": true, "guardian": guardian}},
		}, &s), 201, name)
		return s.ID
	}
	ali := student("Ali", secA.ID, map[string]any{"full_name": "Raza Ahmed", "phone": "+923001110000", "email": "raza@parent.test"})
	sara := student("Sara", secB.ID, map[string]any{"full_name": "Nadia Khan", "phone": "+923002220000"})

	teacherTok, _ := a.inviteAndAccept(tok, "teacher@comms.test", a.roles(tok)["teacher"].ID)

	// ── Notices ──
	var up uploadDTO
	expect(t, a.do("POST", "/files/uploads", tok, map[string]any{"owner_type": "announcement", "file_name": "sports.pdf",
		"mime": "application/pdf", "size_bytes": 500}, &up), 201, "upload attachment")
	a.store.Put(strings.TrimPrefix(up.Upload.URL, "memory://put/"), 500)
	expect(t, a.do("POST", "/files/"+up.File.ID.String()+"/complete", tok, nil, nil), 200, "complete attachment")
	notice := map[string]any{"attachments": []uuid.UUID{up.File.ID},
		"branch_id": branch, "title": "Sports day", "body": "Sports day is on Friday.\nWear house colours.",
		"audience": map[string]any{"all_staff": true, "section_ids": []uuid.UUID{secA.ID}},
		"channels": []string{"email", "sms"}, "requires_ack": true,
	}
	expect(t, a.do("POST", "/announcements", tok, map[string]any{"title": " ", "body": "x", "audience": map[string]any{}}, nil), 422, "invalid notice")
	expect(t, a.do("POST", "/announcements", teacherTok, notice, nil), 403, "teacher can't create")
	var n noticeDTO
	expect(t, a.do("POST", "/announcements", tok, notice, &n), 201, "create notice")
	if n.Status != "draft" || len(n.Audience.SectionIDs) != 1 {
		t.Fatalf("draft: %+v", n)
	}
	path := "/announcements/" + n.ID.String()
	var lk struct {
		Roles      []struct{ Code string }
		Sections   []struct{ ID uuid.UUID }
		SMSEnabled bool `json:"sms_enabled"`
	}
	expect(t, a.do("GET", "/announcements/lookups?branch_id="+branch.String(), tok, nil, &lk), 200, "lookups")
	if len(lk.Sections) != 2 || !lk.SMSEnabled || len(lk.Roles) == 0 {
		t.Fatalf("lookups: %+v", lk)
	}
	for _, r := range lk.Roles {
		if r.Code == "parent" || r.Code == "student" {
			t.Fatalf("lookup roles: %+v", lk.Roles)
		}
	}
	var cnt struct {
		People, Email, SMS int
		InApp              int `json:"in_app"`
	}
	expect(t, a.do("POST", "/announcements/audience-count", tok, map[string]any{"branch_id": branch, "audience": notice["audience"]}, &cnt), 200, "count")
	if cnt.People != 3 || cnt.InApp != 2 || cnt.Email != 3 || cnt.SMS != 1 {
		t.Fatalf("count: %+v", cnt)
	}
	expect(t, a.do("POST", path+"/publish", tok, nil, &n), 200, "publish")
	// Owner + teacher + Ali's guardian (Sara's section isn't in the audience).
	if n.Status != "published" || n.Recipients != 3 || n.Readers != 2 {
		t.Fatalf("published: %+v", n)
	}
	expect(t, a.do("PUT", path, tok, notice, nil), 409, "edit published")
	expect(t, a.do("DELETE", path, tok, nil, nil), 409, "delete published")

	log := a.deliveries(tok, "&announcement_id="+n.ID.String())
	byAddr := map[string]deliveryDTO{}
	for _, d := range log {
		byAddr[d.Channel+":"+d.Recipient] = d
	}
	if len(log) != 4 || byAddr["email:raza@parent.test"].Status != "sent" || byAddr["sms:+923001110000"].CostUnits != 1 ||
		byAddr["email:teacher@comms.test"].Status != "sent" || byAddr["email:owner@comms.test"].Status != "sent" {
		t.Fatalf("notice deliveries: %+v", log)
	}
	if m := a.mail.sentTo("raza@parent.test"); len(m) != 1 || !strings.Contains(m[0].Subject, "Sports day") ||
		!strings.Contains(m[0].Text, "Dear Raza Ahmed") || !strings.Contains(m[0].Text, "Wear house colours.") {
		t.Fatalf("guardian email: %+v", m)
	}
	if sms := a.sms.Messages(); len(sms) != 1 || sms[0].To != "+923001110000" || !strings.Contains(sms[0].Text, "Sports day") {
		t.Fatalf("sms: %+v", sms)
	}

	// The teacher's feed and inbox.
	var unread struct{ Notifications, Notices int64 }
	expect(t, a.do("GET", "/my/notifications/unread", teacherTok, nil, &unread), 200, "unread")
	if unread.Notifications != 1 || unread.Notices != 1 {
		t.Fatalf("unread: %+v", unread)
	}
	var feed []struct {
		ID     uuid.UUID
		ReadAt *time.Time `json:"read_at"`
	}
	expect(t, a.do("GET", "/my/notices?unread=1", teacherTok, nil, &feed), 200, "feed")
	if len(feed) != 1 || feed[0].ID != n.ID || feed[0].ReadAt != nil {
		t.Fatalf("feed: %+v", feed)
	}
	expect(t, a.do("GET", "/my/notices/"+n.ID.String(), teacherTok, nil, nil), 200, "open notice")
	expect(t, a.do("POST", "/my/notices/"+n.ID.String()+"/acknowledge", teacherTok, nil, nil), 200, "acknowledge")
	expect(t, a.do("GET", "/my/notices/"+uuid.NewString(), teacherTok, nil, nil), 404, "someone else's notice")
	var link struct {
		URL      string
		FileName string `json:"file_name"`
	}
	att := "/my/notices/" + n.ID.String() + "/attachments/"
	expect(t, a.do("GET", att+up.File.ID.String(), teacherTok, nil, &link), 200, "download attachment")
	if !strings.HasPrefix(link.URL, "memory://get/") || link.FileName != "sports.pdf" {
		t.Fatalf("attachment link: %+v", link)
	}
	expect(t, a.do("GET", att+uuid.NewString(), teacherTok, nil, nil), 404, "not an attachment")
	expect(t, a.do("DELETE", "/files/"+up.File.ID.String(), tok, nil, nil), 409, "attached file can't be deleted")
	var inbox []struct {
		ID       uuid.UUID
		EventKey string `json:"event_key"`
		Title    string
		Link     string
	}
	expect(t, a.do("GET", "/my/notifications", teacherTok, nil, &inbox), 200, "inbox")
	if len(inbox) != 1 || inbox[0].EventKey != "announcement.published" || inbox[0].Title != "Sports day" || inbox[0].Link != "/notices/"+n.ID.String() {
		t.Fatalf("inbox: %+v", inbox)
	}
	expect(t, a.do("POST", "/my/notifications/"+inbox[0].ID.String()+"/read", teacherTok, nil, nil), 204, "read notification")
	expect(t, a.do("POST", "/my/notifications/"+inbox[0].ID.String()+"/read", tok, nil, nil), 404, "not the owner's notification")
	expect(t, a.do("GET", "/my/notifications/unread", teacherTok, nil, &unread), 200, "unread after")
	if unread.Notifications != 0 || unread.Notices != 0 {
		t.Fatalf("unread after: %+v", unread)
	}

	// Receipts: the teacher has read and acknowledged; the owner hasn't.
	expect(t, a.do("GET", path, tok, nil, &n), 200, "notice")
	if n.ReadCount != 1 || n.AckCount != 1 {
		t.Fatalf("counts: %+v", n)
	}
	var pending []struct {
		FullName string `json:"full_name"`
		UserType string `json:"user_type"`
	}
	expect(t, a.do("GET", path+"/receipts?pending=1", tok, nil, &pending), 200, "pending receipts")
	if len(pending) != 1 || pending[0].UserType != "owner" {
		t.Fatalf("pending: %+v", pending)
	}

	expect(t, a.do("POST", path+"/archive", tok, nil, &n), 200, "archive")
	expect(t, a.do("GET", "/my/notices", teacherTok, nil, &feed), 200, "feed after archive")
	if len(feed) != 0 || n.Status != "archived" {
		t.Fatalf("archived: %+v %+v", n, feed)
	}

	// Scheduled notices go back to draft when edited; nobody in the audience → 422.
	later := time.Now().Add(2 * time.Hour).UTC()
	sched := map[string]any{"title": "Holiday", "body": "School closed.", "audience": map[string]any{"all_guardians": true}, "publish_at": later}
	var s noticeDTO
	expect(t, a.do("POST", "/announcements", tok, sched, &s), 201, "create scheduled")
	expect(t, a.do("POST", "/announcements/"+s.ID.String()+"/publish", tok, nil, &s), 200, "schedule")
	if s.Status != "scheduled" {
		t.Fatalf("scheduled: %+v", s)
	}
	expect(t, a.do("PUT", "/announcements/"+s.ID.String(), tok, sched, &s), 200, "edit scheduled")
	if s.Status != "draft" {
		t.Fatalf("edit scheduled: %+v", s)
	}
	expect(t, a.do("DELETE", "/announcements/"+s.ID.String(), tok, nil, nil), 204, "delete draft")
	var nobody noticeDTO
	expect(t, a.do("POST", "/announcements", tok, map[string]any{"title": "x", "body": "y",
		"audience": map[string]any{"user_ids": []uuid.UUID{uuid.New()}}}, &nobody), 201, "create for nobody")
	expect(t, a.do("POST", "/announcements/"+nobody.ID.String()+"/publish", tok, nil, nil), 422, "no recipients")
	var list []noticeDTO
	expect(t, a.do("GET", "/announcements?status=archived", tok, nil, &list), 200, "list archived")
	if len(list) != 1 || list[0].ID != n.ID {
		t.Fatalf("list: %+v", list)
	}

	// ── Templates ──
	var tpls struct {
		Templates []struct {
			EventKey  string `json:"event_key"`
			Channel   string
			Subject   string
			IsDefault bool `json:"is_default"`
		}
		SMSEnabled bool `json:"sms_enabled"`
	}
	expect(t, a.do("GET", "/notification-templates", tok, nil, &tpls), 200, "templates")
	if len(tpls.Templates) != 34 || !tpls.SMSEnabled {
		t.Fatalf("templates: %+v", tpls)
	}
	expect(t, a.do("GET", "/notification-templates", teacherTok, nil, nil), 403, "teacher can't edit templates")
	bad := map[string]any{"event_key": "attendance.absent", "channel": "email", "subject": "{{student.nam}} absent", "body": "x", "is_active": true}
	expect(t, a.do("PUT", "/notification-templates", tok, bad, nil), 422, "unknown variable")
	good := map[string]any{"event_key": "attendance.absent", "channel": "email", "subject": "Absence: {{student.name}}",
		"body": "{{student.name}} missed school on {{date}}.", "is_active": true}
	expect(t, a.do("PUT", "/notification-templates", tok, good, &tpls), 200, "save template")
	for _, tp := range tpls.Templates {
		if tp.EventKey == "attendance.absent" && tp.Channel == "email" && (tp.IsDefault || tp.Subject != "Absence: {{student.name}}") {
			t.Fatalf("saved template: %+v", tp)
		}
	}

	// ── Absence alerts (today's daily register) ──
	var daily struct{ Date string }
	expect(t, a.do("GET", "/attendance/daily?branch_id="+branch.String(), tok, nil, &daily), 200, "daily")
	mark := func(sec uuid.UUID, id uuid.UUID, status string) {
		expect(t, a.do("PUT", "/attendance/sections/"+sec.String(), tok, map[string]any{"date": daily.Date, "records": []map[string]any{
			{"student_id": id, "status": status}}}, nil), 200, "mark "+status)
	}
	mark(secA.ID, ali, "absent")
	mark(secA.ID, ali, "present")
	mark(secA.ID, ali, "absent") // still one alert per day
	mark(secB.ID, sara, "absent")
	log = a.deliveries(tok, "&event_key=attendance.absent")
	count := map[string]int{}
	for _, d := range log {
		count[d.Channel+":"+d.Recipient]++
		if d.Status != "sent" {
			t.Fatalf("absence delivery: %+v", d)
		}
	}
	if len(log) != 3 || count["email:raza@parent.test"] != 1 || count["sms:+923001110000"] != 1 || count["sms:+923002220000"] != 1 {
		t.Fatalf("absence deliveries: %+v", log)
	}
	if m := a.mail.sentTo("raza@parent.test"); len(m) != 2 || m[1].Subject != "Absence: Ali" {
		t.Fatalf("absence email (custom template): %+v", m)
	}
	expect(t, a.do("DELETE", "/notification-templates?event_key=attendance.absent&channel=email", tok, nil, &tpls), 200, "reset template")

	// Delivery stats.
	var stats []struct {
		Channel, Status string
		Count           int64
	}
	expect(t, a.do("GET", "/notification-deliveries/stats", tok, nil, &stats), 200, "stats")
	total := int64(0)
	for _, st := range stats {
		total += st.Count
	}
	if total != 7 {
		t.Fatalf("stats: %+v", stats)
	}
	if rec := a.do("GET", "/notification-deliveries", teacherTok, nil, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("teacher delivery log: %d", rec.Code)
	}
}
