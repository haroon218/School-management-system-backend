//go:build integration

package app

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

type docTemplateDTO struct {
	ID           uuid.UUID
	Name         string
	Type         string
	IsActive     bool     `json:"is_active"`
	CustomFields []string `json:"custom_fields"`
}

type issuedDTO struct {
	ID               uuid.UUID
	Title            string
	SerialNo         string  `json:"serial_no"`
	StudentName      string  `json:"student_name"`
	AdmissionNo      string  `json:"admission_no"`
	VerificationCode string  `json:"verification_code"`
	RevokedAt        *string `json:"revoked_at"`
	VerifyURL        string  `json:"verify_url"`
	HTML             string
	Values           map[string]string
}

func TestDocuments(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("doc-school", "owner@doc.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch := years[0].ID, years[0].BranchID
	var cls, sec struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 5", "code": "G5"}, &cls), 201, "class")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": cls.ID, "academic_year_id": year, "name": "Blue"}, &sec), 201, "section")
	student := func(name, gender string) uuid.UUID {
		var s studentDTO
		expect(t, a.do("POST", "/students", tok, map[string]any{
			"branch_id": branch, "first_name": name, "last_name": "Khan", "dob": "2015-03-14", "gender": gender,
			"enrollment": map[string]any{"academic_year_id": year, "class_id": cls.ID, "section_id": sec.ID},
			"guardians": []map[string]any{{"relationship": "father", "is_primary_contact": true,
				"guardian": map[string]any{"full_name": "Imran " + name, "phone": "+92300" + strings.Repeat("1", 7)}}},
		}, &s), 201, name)
		return s.ID
	}
	ayesha, bilal := student("Ayesha", "female"), student("Bilal", "male")
	recTok, _ := a.inviteAndAccept(tok, "front@doc.test", a.roles(tok)["receptionist"].ID)

	// Templates: validation, starters, custom fields.
	expect(t, a.do("POST", "/documents/templates", tok, map[string]any{"type": "custom", "name": "Bad", "title": "T", "body": "{{student.nam}}"}, nil), 422, "unknown placeholder")
	expect(t, a.do("POST", "/documents/templates", recTok, map[string]any{"type": "custom", "name": "X", "title": "T", "body": "x"}, nil), 403, "receptionist can't design")
	var tpls struct{ Items []docTemplateDTO }
	expect(t, a.do("POST", "/documents/templates/starters", tok, nil, &tpls), 200, "starters")
	expect(t, a.do("POST", "/documents/templates/starters", tok, nil, &tpls), 200, "starters twice")
	if len(tpls.Items) != 3 {
		t.Fatalf("starters: %+v", tpls.Items)
	}
	var bona docTemplateDTO
	for _, x := range tpls.Items {
		if x.Type == "bonafide" {
			bona = x
		}
	}
	if len(bona.CustomFields) != 1 || bona.CustomFields[0] != "purpose" {
		t.Fatalf("bonafide: %+v", bona)
	}
	var mine docTemplateDTO
	expect(t, a.do("POST", "/documents/templates", tok, map[string]any{"type": "custom", "name": "Sports", "title": "Sports Award",
		"body": "Awarded to {{student.name}} of {{class.name}}-{{section.name}}, {{student.son_daughter}} of {{guardian.name}}."}, &mine), 201, "custom template")
	expect(t, a.do("POST", "/documents/templates", tok, map[string]any{"type": "custom", "name": "sports", "title": "T", "body": "x"}, nil), 409, "name taken")

	var prev struct{ HTML string }
	expect(t, a.do("POST", "/documents/preview", recTok, map[string]any{"template_id": bona.ID, "branch_id": branch, "student_id": ayesha}, &prev), 200, "preview")
	if !strings.Contains(prev.HTML, "Ayesha Khan, daughter of Imran Ayesha") || !strings.Contains(prev.HTML, "[purpose]") {
		t.Fatalf("preview: %s", prev.HTML)
	}

	// Issue: custom values required; one serial each.
	issue := map[string]any{"template_id": bona.ID, "branch_id": branch, "student_ids": []uuid.UUID{ayesha, bilal, ayesha}}
	expect(t, a.do("POST", "/documents/issue", recTok, issue, nil), 422, "purpose missing")
	issue["custom"] = map[string]string{"purpose": "a passport application"}
	var out struct{ Items []issuedDTO }
	expect(t, a.do("POST", "/documents/issue", recTok, issue, &out), 201, "issue")
	if len(out.Items) != 2 || out.Items[0].SerialNo != "CRT-00001" || out.Items[1].SerialNo != "CRT-00002" ||
		out.Items[0].StudentName != "Ayesha Khan" || len(out.Items[0].VerificationCode) != 10 {
		t.Fatalf("issued: %+v", out.Items)
	}
	first := out.Items[0]
	var det issuedDTO
	expect(t, a.do("GET", "/documents/issued/"+first.ID.String(), recTok, nil, &det), 200, "detail")
	if !strings.Contains(det.HTML, "a passport application") || !strings.Contains(det.HTML, "Grade 5 (section BLUE)") ||
		!strings.HasSuffix(det.VerifyURL, "/verify/doc-school/"+first.VerificationCode) || det.Values["student.he_she"] != "she" {
		t.Fatalf("detail: %+v %s", det.Values, det.HTML[len(det.HTML)-3000:])
	}

	// Template edits never change an issued certificate.
	expect(t, a.do("PUT", "/documents/templates/"+bona.ID.String(), tok, map[string]any{"type": "bonafide", "name": "Bonafide certificate",
		"title": "Changed", "body": "Changed body", "is_active": false}, nil), 200, "edit template")
	expect(t, a.do("GET", "/documents/issued/"+first.ID.String(), recTok, nil, &det), 200, "detail again")
	if !strings.Contains(det.HTML, "a passport application") {
		t.Fatal("snapshot changed")
	}
	expect(t, a.do("POST", "/documents/issue", recTok, issue, nil), 409, "inactive template")

	var list []issuedDTO
	expect(t, a.do("GET", "/documents/issued?branch_id="+branch.String()+"&q=bilal", recTok, nil, &list), 200, "register")
	if len(list) != 1 || list[0].SerialNo != "CRT-00002" {
		t.Fatalf("register: %+v", list)
	}

	// PDFs.
	rec := a.do("GET", "/documents/issued/"+first.ID.String()+"/pdf", recTok, nil, nil)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/pdf" {
		t.Fatalf("pdf: %d %s", rec.Code, rec.Body)
	}
	rec = a.do("POST", "/documents/issued/pdf", recTok, map[string]any{"ids": []uuid.UUID{out.Items[0].ID, out.Items[1].ID}}, nil)
	if rec.Code != 200 || strings.Count(rec.Body.String(), `class="cert"`) != 2 && !strings.HasPrefix(rec.Body.String(), "%PDF") {
		t.Fatalf("bulk pdf: %d", rec.Code)
	}

	// Public verification, then revoke.
	var v struct {
		Status      string
		SchoolName  string `json:"school_name"`
		StudentName string `json:"student_name"`
		SerialNo    string `json:"serial_no"`
	}
	expect(t, a.do("GET", "/public/verify/doc-school/"+strings.ToLower(first.VerificationCode), "", nil, &v), 200, "verify")
	expect(t, a.do("GET", "/public/verify/doc-school/ABCDEFGHJK", "", nil, nil), 404, "unknown code")
	expect(t, a.do("GET", "/public/verify/nope/"+first.VerificationCode, "", nil, nil), 404, "unknown school")
	expect(t, a.do("POST", "/documents/issued/"+first.ID.String()+"/revoke", recTok, map[string]any{"reason": "x"}, nil), 403, "receptionist can't revoke")
	expect(t, a.do("POST", "/documents/issued/"+first.ID.String()+"/revoke", tok, map[string]any{"reason": " "}, nil), 422, "reason")
	expect(t, a.do("POST", "/documents/issued/"+first.ID.String()+"/revoke", tok, map[string]any{"reason": "Issued in error"}, nil), 200, "revoke")
	expect(t, a.do("POST", "/documents/issued/"+first.ID.String()+"/revoke", tok, map[string]any{"reason": "again"}, nil), 409, "revoke twice")
	var v2 struct{ Status string }
	expect(t, a.do("GET", "/public/verify/doc-school/"+first.VerificationCode, "", nil, &v2), 200, "verify revoked")
	if v2.Status != "revoked" {
		t.Fatalf("verify revoked: %+v", v2)
	}
	expect(t, a.do("GET", "/documents/issued/"+first.ID.String(), tok, nil, &det), 200, "detail revoked")
	if !strings.Contains(det.HTML, "REVOKED") {
		t.Fatal("no stamp")
	}
	expect(t, a.do("GET", "/documents/issued?state=revoked", tok, nil, &list), 200, "revoked list")
	if len(list) != 1 {
		t.Fatalf("revoked list: %+v", list)
	}

	// The custom template; deleting it keeps the register.
	expect(t, a.do("POST", "/documents/issue", tok, map[string]any{"template_id": mine.ID, "branch_id": branch, "student_ids": []uuid.UUID{bilal}}, &out), 201, "issue custom")
	expect(t, a.do("GET", "/documents/issued/"+out.Items[0].ID.String(), tok, nil, &det), 200, "custom detail")
	if !strings.Contains(det.HTML, "Awarded to Bilal Khan of Grade 5-BLUE, son of Imran Bilal.") || out.Items[0].SerialNo != "CRT-00003" {
		t.Fatalf("custom: %s", out.Items[0].SerialNo)
	}
	expect(t, a.do("DELETE", "/documents/templates/"+mine.ID.String(), tok, nil, nil), 204, "delete template")
	expect(t, a.do("GET", "/documents/issued/"+out.Items[0].ID.String(), tok, nil, nil), 200, "kept after delete")
	if v.Status != "valid" || v.SchoolName == "" || v.StudentName != "Ayesha Khan" || v.SerialNo != "CRT-00001" {
		t.Fatalf("verify: %+v", v)
	}
}
