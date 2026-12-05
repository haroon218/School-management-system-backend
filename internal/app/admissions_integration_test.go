//go:build integration

package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

type enquiryDTO struct {
	ID            uuid.UUID
	Status        string
	NextFollowUp  *string    `json:"next_follow_up"`
	LastContactAt *string    `json:"last_contact_at"`
	ApplicationID *uuid.UUID `json:"application_id"`
	ApplicationNo string     `json:"application_no"`
	AssignedName  string     `json:"assigned_name"`
	Followups     []struct{ Mode, Note string }
}

type applicationDTO struct {
	ID            uuid.UUID
	ApplicationNo string `json:"application_no"`
	Source        string
	Status        string
	EnquiryID     *uuid.UUID      `json:"enquiry_id"`
	FeeMinor      int64           `json:"fee_minor"`
	FeePaidAt     *string         `json:"fee_paid_at"`
	TestScore     json.Number     `json:"test_score"`
	TestMax       json.Number     `json:"test_max"`
	Answers       json.RawMessage `json:"answers"`
	StudentID     *uuid.UUID      `json:"student_id"`
	AdmissionNo   string          `json:"admission_no"`
	OfferExpires  *string         `json:"offer_expires_on"`
}

func wantCode(t *testing.T, body, code string) {
	t.Helper()
	if !strings.Contains(body, `"`+code+`"`) {
		t.Fatalf("want %s in %s", code, body)
	}
}

func TestAdmissions(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("adm-school", "owner@adm.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch := years[0].ID, years[0].BranchID
	var g1, g2, sec struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 1", "code": "G1"}, &g1), 201, "class")
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 2", "code": "G2"}, &g2), 201, "class 2")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": g1.ID, "academic_year_id": year, "name": "A", "capacity": 1}, &sec), 201, "section")
	recTok, _ := a.inviteAndAccept(tok, "front@adm.test", a.roles(tok)["receptionist"].ID)

	// ── Enquiries ──
	var lookups struct {
		AcademicYear *struct{ ID uuid.UUID } `json:"academic_year"`
		Classes      []struct{ ID uuid.UUID }
		Staff        []struct {
			ID   uuid.UUID
			Name string
		}
	}
	expect(t, a.do("GET", "/admissions/lookups?branch_id="+branch.String(), recTok, nil, &lookups), 200, "lookups")
	if lookups.AcademicYear == nil || lookups.AcademicYear.ID != year || len(lookups.Classes) != 2 || len(lookups.Staff) != 2 {
		t.Fatalf("lookups: %+v", lookups)
	}
	expect(t, a.do("POST", "/admissions/enquiries", recTok, map[string]any{"branch_id": branch, "student_name": " ", "guardian_name": "X", "phone": "03001234567"}, nil), 422, "blank name")
	var enq enquiryDTO
	expect(t, a.do("POST", "/admissions/enquiries", recTok, map[string]any{
		"branch_id": branch, "class_id": g1.ID, "student_name": "Hamza Khan", "guardian_name": "Imran Khan",
		"phone": "03001234567", "source": "website", "assigned_to": lookups.Staff[0].ID, "next_follow_up": "2020-01-01",
	}, &enq), 201, "enquiry")
	if enq.Status != "new" || enq.AssignedName == "" {
		t.Fatalf("enquiry: %+v", enq)
	}
	var due []enquiryDTO
	expect(t, a.do("GET", "/admissions/enquiries?due=true", recTok, nil, &due), 200, "due")
	if len(due) != 1 {
		t.Fatalf("due: %d", len(due))
	}
	expect(t, a.do("POST", "/admissions/enquiries/"+enq.ID.String()+"/followups", recTok, map[string]any{
		"mode": "call", "note": "Wants a school tour", "next_follow_up": "2099-01-10"}, &enq), 201, "follow-up")
	if enq.Status != "contacted" || enq.LastContactAt == nil || *enq.NextFollowUp != "2099-01-10" || len(enq.Followups) != 1 {
		t.Fatalf("after follow-up: %+v", enq)
	}
	expect(t, a.do("POST", "/admissions/enquiries/"+enq.ID.String()+"/status", recTok, map[string]any{"status": "lost"}, nil), 422, "lost needs reason")
	expect(t, a.do("POST", "/admissions/enquiries/"+enq.ID.String()+"/status", recTok, map[string]any{"status": "visited"}, &enq), 200, "visited")
	var lost enquiryDTO
	expect(t, a.do("POST", "/admissions/enquiries", recTok, map[string]any{"branch_id": branch, "student_name": "Ayan", "guardian_name": "Bilal", "phone": "03111111111"}, &lost), 201, "enquiry 2")
	expect(t, a.do("DELETE", "/admissions/enquiries/"+lost.ID.String(), recTok, nil, nil), 204, "delete enquiry")

	// ── Office application from the enquiry; the receptionist can't decide ──
	app := map[string]any{
		"branch_id": branch, "class_id": g1.ID, "enquiry_id": enq.ID, "first_name": "Hamza", "last_name": "Khan",
		"dob": "2019-02-03", "gender": "male", "guardian_name": "Imran Khan", "guardian_phone": "03001234567",
		"guardian_email": "imran@adm.test", "fee_minor": 150000,
	}
	var hamza applicationDTO
	expect(t, a.do("POST", "/admissions/applications", recTok, app, &hamza), 201, "application")
	if hamza.ApplicationNo != "APP-00001" || hamza.Source != "office" || hamza.Status != "submitted" || hamza.FeeMinor != 150000 {
		t.Fatalf("application: %+v", hamza)
	}
	expect(t, a.do("GET", "/admissions/enquiries/"+enq.ID.String(), recTok, nil, &enq), 200, "enquiry after")
	if enq.Status != "applied" || enq.ApplicationNo != "APP-00001" || enq.NextFollowUp != nil {
		t.Fatalf("enquiry linked: %+v", enq)
	}
	rec := a.do("POST", "/admissions/applications", recTok, app, nil)
	expect(t, rec, 409, "enquiry already applied")
	delete(app, "enquiry_id")
	rec = a.do("POST", "/admissions/applications", recTok, app, nil)
	expect(t, rec, 409, "duplicate child")
	wantCode(t, rec.Body.String(), "duplicate_application")
	expect(t, a.do("DELETE", "/admissions/enquiries/"+enq.ID.String(), recTok, nil, nil), 409, "delete applied enquiry")

	id := "/admissions/applications/" + hamza.ID.String()
	expect(t, a.do("POST", id+"/test", recTok, map[string]any{"test_at": "2099-02-01T09:00:00Z", "venue": "Room 4"}, &hamza), 200, "test")
	if hamza.Status != "test_scheduled" {
		t.Fatalf("test: %+v", hamza)
	}
	expect(t, a.do("POST", id+"/score", recTok, map[string]any{"score": 80, "max": 75}, nil), 422, "score > max")
	expect(t, a.do("POST", id+"/score", recTok, map[string]any{"score": 72.5, "max": 100, "remarks": "Good reading"}, &hamza), 200, "score")
	if hamza.TestScore != "72.5" || hamza.TestMax != "100" {
		t.Fatalf("score: %s/%s", hamza.TestScore, hamza.TestMax)
	}
	expect(t, a.do("POST", id+"/fee", recTok, map[string]any{"paid": true, "reference": "RCPT-9"}, &hamza), 200, "fee")
	if hamza.FeePaidAt == nil {
		t.Fatal("fee not paid")
	}
	expect(t, a.do("POST", id+"/decision", recTok, map[string]any{"status": "accepted"}, nil), 403, "receptionist can't decide")

	// ── Decisions and seats: Grade 1 has one seat ──
	expect(t, a.do("POST", id+"/decision", tok, map[string]any{"status": "accepted", "offer_expires_on": "2099-03-01"}, &hamza), 200, "accept")
	if hamza.Status != "accepted" || hamza.OfferExpires == nil {
		t.Fatalf("accepted: %+v", hamza)
	}
	// The family was emailed at each step: received, test scheduled, offer (the same test time isn't re-sent).
	expect(t, a.do("POST", id+"/test", recTok, map[string]any{"test_at": "2099-02-01T09:00:00Z", "venue": "Room 4"}, nil), 409, "closed after accept")
	a.deliveries(tok, "&channel=email")
	// Deliveries go out in any order; look each one up by subject.
	byKind := map[string]string{}
	mails := a.mail.sentTo("imran@adm.test")
	for _, m := range mails {
		for _, k := range []string{"APP-00001 received", "entrance test for Hamza Khan", "admission offered to Hamza Khan"} {
			if strings.Contains(m.Subject, k) {
				byKind[k] = m.Text
			}
		}
	}
	if len(mails) != 3 || len(byKind) != 3 || !strings.Contains(byKind["admission offered to Hamza Khan"], "confirm by 1 Mar 2099") {
		t.Fatalf("applicant emails: %+v", mails)
	}
	var seats []struct {
		ClassID   uuid.UUID `json:"class_id"`
		Capacity  *int
		Accepted  int
		Available *int
	}
	expect(t, a.do("GET", "/admissions/seats?branch_id="+branch.String(), recTok, nil, &seats), 200, "seats")
	for _, s := range seats {
		if s.ClassID == g1.ID && (s.Capacity == nil || *s.Capacity != 1 || s.Accepted != 1 || *s.Available != 0) {
			t.Fatalf("g1 seats: %+v", s)
		}
		if s.ClassID == g2.ID && s.Capacity != nil {
			t.Fatalf("g2 has no sections, so unlimited: %+v", s)
		}
	}
	var sara applicationDTO
	expect(t, a.do("POST", "/admissions/applications", tok, map[string]any{
		"branch_id": branch, "class_id": g1.ID, "first_name": "Sara", "last_name": "Khan", "dob": "2019-08-09",
		"gender": "female", "guardian_name": "Imran Khan", "guardian_relationship": "father", "guardian_phone": "03001234567",
	}, &sara), 201, "sibling application")
	rec = a.do("POST", "/admissions/applications/"+sara.ID.String()+"/decision", tok, map[string]any{"status": "accepted"}, nil)
	expect(t, rec, 409, "class full")
	wantCode(t, rec.Body.String(), "class_full")
	expect(t, a.do("POST", "/admissions/applications/"+sara.ID.String()+"/decision", tok, map[string]any{"status": "waitlisted"}, &sara), 200, "waitlist")
	expect(t, a.do("POST", "/admissions/applications/"+sara.ID.String()+"/enrol", tok, map[string]any{}, nil), 409, "enrol waitlisted")

	// ── Enrol: a student with the application's details; the guardian is created once and reused ──
	var sections []struct{ ID uuid.UUID }
	expect(t, a.do("GET", id+"/sections", tok, nil, &sections), 200, "sections")
	if len(sections) != 1 {
		t.Fatalf("sections: %+v", sections)
	}
	// ── Documents: attached to the application, carried over to the student on enrolment ──
	birth := a.uploadReady(t, tok, "application_document", "birth.pdf")
	other := a.uploadReady(t, tok, "student_document", "wrong-purpose.pdf")
	expect(t, a.do("POST", id+"/documents", tok, map[string]any{"type": "passport", "file_id": birth}, nil), 422, "bad doc type")
	expect(t, a.do("POST", id+"/documents", tok, map[string]any{"type": "other", "file_id": other}, nil), 422, "wrong purpose")
	var doc struct {
		ID       uuid.UUID
		FileName string `json:"file_name"`
	}
	expect(t, a.do("POST", id+"/documents", tok, map[string]any{"type": "birth_certificate", "file_id": birth}, &doc), 201, "attach")
	expect(t, a.do("POST", id+"/documents", tok, map[string]any{"type": "other", "file_id": birth}, nil), 422, "attached twice")
	expect(t, a.do("DELETE", "/files/"+birth.String(), tok, nil, nil), 409, "file in use")
	spare := a.uploadReady(t, tok, "application_document", "spare.pdf")
	var spareDoc struct{ ID uuid.UUID }
	expect(t, a.do("POST", id+"/documents", tok, map[string]any{"type": "other", "file_id": spare}, &spareDoc), 201, "attach spare")
	expect(t, a.do("DELETE", id+"/documents/"+spareDoc.ID.String(), tok, nil, nil), 204, "remove spare")
	var docs []struct{ Type string }
	expect(t, a.do("GET", id+"/documents", tok, nil, &docs), 200, "list docs")
	if len(docs) != 1 || docs[0].Type != "birth_certificate" || doc.FileName != "birth.pdf" {
		t.Fatalf("docs: %+v %+v", docs, doc)
	}
	expect(t, a.do("POST", id+"/enrol", tok, map[string]any{"section_id": sec.ID, "roll_no": "1"}, &hamza), 200, "enrol")
	expect(t, a.do("POST", id+"/documents", tok, map[string]any{"type": "other", "file_id": spare}, nil), 409, "closed after enrol")
	var sdocs []struct {
		ID         uuid.UUID
		Type       string
		FileID     uuid.UUID  `json:"file_id"`
		VerifiedAt *time.Time `json:"verified_at"`
	}
	spath := "/students/" + hamza.StudentID.String() + "/documents"
	expect(t, a.do("GET", spath, tok, nil, &sdocs), 200, "student docs")
	if len(sdocs) != 1 || sdocs[0].FileID != birth || sdocs[0].Type != "birth_certificate" {
		t.Fatalf("student docs: %+v", sdocs)
	}
	var file struct {
		File struct {
			OwnerType string `json:"owner_type"`
		}
	}
	expect(t, a.do("GET", "/files/"+birth.String(), tok, nil, &file), 200, "download handed-over file")
	if file.File.OwnerType != "student_document" {
		t.Fatalf("retag: %+v", file)
	}
	var vd struct {
		VerifiedAt     *time.Time `json:"verified_at"`
		VerifiedByName string     `json:"verified_by_name"`
	}
	expect(t, a.do("POST", spath+"/"+sdocs[0].ID.String()+"/verify", tok, nil, &vd), 200, "verify")
	if vd.VerifiedAt == nil || vd.VerifiedByName == "" {
		t.Fatalf("verified: %+v", vd)
	}
	expect(t, a.do("POST", spath, tok, map[string]any{"type": "medical", "file_id": other}, nil), 201, "student doc")
	expect(t, a.do("POST", spath, tok, map[string]any{"type": "medical", "file_id": other}, nil), 422, "student doc twice")
	expect(t, a.do("DELETE", spath+"/"+sdocs[0].ID.String(), tok, nil, nil), 204, "remove student doc")
	expect(t, a.do("DELETE", spath+"/"+sdocs[0].ID.String(), tok, nil, nil), 404, "removed")
	if hamza.Status != "enrolled" || hamza.StudentID == nil || hamza.AdmissionNo != "ADM-00001" {
		t.Fatalf("enrolled: %+v", hamza)
	}
	var st studentDTO
	expect(t, a.do("GET", "/students/"+hamza.StudentID.String(), tok, nil, &st), 200, "student")
	if st.FullName != "Hamza Khan" || len(st.Guardians) != 1 || len(st.Enrollments) != 1 || st.Enrollments[0].SectionID == nil {
		t.Fatalf("student: %+v", st)
	}
	expect(t, a.do("POST", id+"/withdraw", tok, map[string]any{}, nil), 409, "withdraw enrolled")
	// Sara accepted anyway (override) into Grade 1, then enrolled without a section: same guardian.
	expect(t, a.do("POST", "/admissions/applications/"+sara.ID.String()+"/decision", tok, map[string]any{"status": "accepted", "override_capacity": true}, nil), 200, "override")
	expect(t, a.do("POST", "/admissions/applications/"+sara.ID.String()+"/enrol", tok, map[string]any{}, &sara), 200, "enrol sara")
	var saraSt studentDTO
	expect(t, a.do("GET", "/students/"+sara.StudentID.String(), tok, nil, &saraSt), 200, "sara student")
	if len(saraSt.Guardians) != 1 || saraSt.Guardians[0].GuardianID != st.Guardians[0].GuardianID || len(saraSt.Siblings) != 1 {
		t.Fatalf("sara guardian reuse: %+v", saraSt)
	}

	// ── Online form ──
	pub := "/public/admissions/adm-school/main"
	var pf struct {
		Open    bool
		Classes []struct{ ID uuid.UUID }
		School  struct{ Name string }
	}
	expect(t, a.do("GET", pub, "", nil, &pf), 200, "public closed")
	if pf.Open || pf.School.Name == "" {
		t.Fatalf("public closed: %+v", pf)
	}
	expect(t, a.do("POST", pub+"/applications", "", map[string]any{"class_id": g2.ID, "first_name": "Zoya", "dob": "2018-01-01", "gender": "female", "guardian_name": "Asma", "guardian_phone": "03221234567"}, nil), 409, "form closed")
	pdf := map[string]any{"file_name": "b-form.pdf", "mime": "application/pdf", "size_bytes": 300}
	expect(t, a.do("POST", pub+"/uploads", "", pdf, nil), 409, "upload while closed")
	expect(t, a.do("GET", "/admissions/form?branch_id="+branch.String(), recTok, nil, nil), 403, "receptionist can't set up")
	form := map[string]any{"is_open": true, "class_ids": []uuid.UUID{}, "application_fee_minor": 50000, "intro": "Welcome"}
	expect(t, a.do("PUT", "/admissions/form?branch_id="+branch.String(), tok, form, nil), 422, "open without classes")
	form["class_ids"] = []uuid.UUID{g2.ID}
	form["fields"] = []map[string]any{
		{"key": "religion", "label": "Religion", "type": "select", "required": true, "options": []string{"Islam", "Other"}},
		{"key": "consent", "label": "I confirm the details", "type": "checkbox", "required": true},
	}
	expect(t, a.do("PUT", "/admissions/form?branch_id="+branch.String(), tok, form, nil), 200, "save form")
	expect(t, a.do("GET", pub, "", nil, &pf), 200, "public open")
	if !pf.Open || len(pf.Classes) != 1 || pf.Classes[0].ID != g2.ID {
		t.Fatalf("public open: %+v", pf)
	}
	online := map[string]any{"class_id": g1.ID, "first_name": "Zoya", "last_name": "Ali", "dob": "2018-01-01", "gender": "female",
		"guardian_name": "Asma Ali", "guardian_phone": "03221234567", "answers": map[string]any{"religion": "Islam"}}
	expect(t, a.do("POST", pub+"/applications", "", online, nil), 422, "class not offered")
	online["class_id"] = g2.ID
	rec = a.do("POST", pub+"/applications", "", online, nil)
	expect(t, rec, 422, "missing consent")
	wantCode(t, rec.Body.String(), "required")
	online["answers"] = map[string]any{"religion": "Islam", "consent": true, "extra": "dropped"}
	// Documents: PUT to the signed URL, then send the file ids with the form.
	var pu struct {
		FileID uuid.UUID `json:"file_id"`
		URL    string
	}
	expect(t, a.do("POST", pub+"/uploads", "", map[string]any{"file_name": "x.svg", "mime": "image/svg+xml", "size_bytes": 300}, nil), 422, "svg upload")
	expect(t, a.do("POST", pub+"/uploads", "", pdf, &pu), 201, "public upload")
	online["documents"] = []map[string]any{{"type": "birth_certificate", "file_id": pu.FileID}}
	rec = a.do("POST", pub+"/applications", "", online, nil)
	expect(t, rec, 422, "not uploaded yet")
	wantCode(t, rec.Body.String(), "not_ready")
	staffFile := a.uploadReady(t, tok, "application_document", "staff.pdf")
	online["documents"] = []map[string]any{{"type": "other", "file_id": staffFile}}
	expect(t, a.do("POST", pub+"/applications", "", online, nil), 422, "someone else's file")
	a.store.Put(strings.TrimPrefix(pu.URL, "memory://put/"), 300)
	online["documents"] = []map[string]any{{"type": "birth_certificate", "file_id": pu.FileID}}
	var receipt struct {
		ApplicationNo string `json:"application_no"`
		Fee           int64  `json:"application_fee_minor"`
	}
	expect(t, a.do("POST", pub+"/applications", "", online, &receipt), 201, "apply online")
	if receipt.ApplicationNo != "APP-00003" || receipt.Fee != 50000 {
		t.Fatalf("receipt: %+v", receipt)
	}
	expect(t, a.do("POST", pub+"/applications", "", online, nil), 409, "online duplicate")
	expect(t, a.do("GET", "/public/admissions/nope/main", "", nil, nil), 404, "unknown school")

	var list []applicationDTO
	expect(t, a.do("GET", "/admissions/applications?source=online", recTok, nil, &list), 200, "online list")
	if len(list) != 1 {
		t.Fatalf("online list: %+v", list)
	}
	var zoya applicationDTO
	expect(t, a.do("GET", "/admissions/applications/"+list[0].ID.String(), recTok, nil, &zoya), 200, "zoya")
	if zoya.FeeMinor != 50000 || string(zoya.Answers) != `{"consent":true,"religion":"Islam"}` {
		t.Fatalf("zoya: %+v %s", zoya, zoya.Answers)
	}
	var zdocs []struct {
		FileName string `json:"file_name"`
	}
	expect(t, a.do("GET", "/admissions/applications/"+zoya.ID.String()+"/documents", recTok, nil, &zdocs), 200, "zoya docs")
	if len(zdocs) != 1 || zdocs[0].FileName != "b-form.pdf" {
		t.Fatalf("zoya docs: %+v", zdocs)
	}
	expect(t, a.do("POST", "/admissions/applications/"+zoya.ID.String()+"/withdraw", recTok, map[string]any{"reason": "Moved city"}, &zoya), 200, "withdraw")
	if zoya.Status != "withdrawn" {
		t.Fatalf("withdrawn: %+v", zoya)
	}
	expect(t, a.do("PUT", "/admissions/applications/"+zoya.ID.String(), recTok, online, nil), 409, "edit withdrawn")

	var sum struct {
		Enquiries    map[string]int
		Applications map[string]int
	}
	expect(t, a.do("GET", "/admissions/summary?branch_id="+branch.String(), recTok, nil, &sum), 200, "summary")
	var lk struct {
		Fields []struct{ Key string }
		Fee    int64 `json:"application_fee_minor"`
	}
	expect(t, a.do("GET", "/admissions/lookups?branch_id="+branch.String(), recTok, nil, &lk), 200, "lookups with form")
	if len(lk.Fields) != 2 || lk.Fee != 50000 {
		t.Fatalf("lookups form: %+v", lk)
	}
	if sum.Enquiries["applied"] != 1 || sum.Applications["enrolled"] != 2 || sum.Applications["withdrawn"] != 1 {
		t.Fatalf("summary: %+v", sum)
	}
}
