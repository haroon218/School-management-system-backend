//go:build integration

package app

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestCSVExports(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("csv-school", "owner@csv.test")
	loc, _ := time.LoadLocation("Asia/Karachi")
	today := time.Now().In(loc)
	todayStr := today.Format(time.DateOnly)

	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch := years[0].ID, years[0].BranchID
	expect(t, a.do("PUT", "/branches/"+branch.String()+"/weekly-offs", tok, map[string]any{"weekdays": []int{}}, nil), 200, "no weekly offs")
	var heads []feeHeadDTO
	expect(t, a.do("POST", "/fee-heads/defaults", tok, nil, &heads), 200, "heads")
	var tuition uuid.UUID
	for _, h := range heads {
		if h.Code == "TUITION" {
			tuition = h.ID
		}
	}
	var cls, sec struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 1", "code": "G1"}, &cls), 201, "class")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": cls.ID, "academic_year_id": year, "name": "A"}, &sec), 201, "section")
	expect(t, a.do("POST", "/fee-structures", tok, map[string]any{
		"branch_id": branch, "academic_year_id": year, "class_id": cls.ID, "name": "G1",
		"lines": []map[string]any{{"fee_head_id": tuition, "amount_minor": 500050}}}, nil), 201, "structure")
	var ali, eve studentDTO
	expect(t, a.do("POST", "/students", tok, map[string]any{"branch_id": branch, "first_name": "Ali", "last_name": "Khan",
		"dob": "2018-01-01", "gender": "male", "admission_date": todayStr,
		"enrollment": map[string]any{"academic_year_id": year, "class_id": cls.ID, "section_id": sec.ID}}, &ali), 201, "ali")
	// A name a spreadsheet would run as a formula.
	expect(t, a.do("POST", "/students", tok, map[string]any{"branch_id": branch, "first_name": "=HYPERLINK(1)",
		"dob": "2018-01-01", "gender": "female", "admission_date": todayStr,
		"enrollment": map[string]any{"academic_year_id": year, "class_id": cls.ID, "section_id": sec.ID}}, &eve), 201, "eve")
	a.runBatch(tok, map[string]any{"branch_id": branch, "academic_year_id": year, "kind": "monthly", "month": today.Format("2006-01"), "issue_date": todayStr})
	expect(t, a.do("POST", "/payments", tok, map[string]any{"student_id": ali.ID, "amount_minor": 300025, "mode": "cash"}, nil), 201, "pay")
	expect(t, a.do("PUT", "/attendance/sections/"+sec.ID.String(), tok, map[string]any{"date": todayStr, "records": []map[string]any{
		{"student_id": eve.ID, "status": "absent"}}}, nil), 200, "register")

	csv := func(path string) []string {
		t.Helper()
		w := a.do("GET", path, tok, nil, nil)
		expect(t, w, 200, path)
		if ct := w.Header().Get("Content-Type"); ct != "text/csv; charset=utf-8" {
			t.Fatalf("%s content type %q", path, ct)
		}
		if !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment; filename=") {
			t.Fatalf("%s disposition %q", path, w.Header().Get("Content-Disposition"))
		}
		body := strings.TrimPrefix(w.Body.String(), "\xef\xbb\xbf")
		return strings.Split(strings.TrimSuffix(body, "\r\n"), "\r\n")
	}

	students := csv("/students/export.csv?section_id=" + sec.ID.String())
	if len(students) != 3 || !strings.HasPrefix(students[0], "Admission no,Name,") {
		t.Fatalf("students: %q", students)
	}
	joined := strings.Join(students, "\n")
	if !strings.Contains(joined, "Ali Khan,male,2018-01-01,Grade 1,A,") || !strings.Contains(joined, "'=HYPERLINK(1)") {
		t.Fatalf("student rows: %q", students)
	}
	expect(t, a.do("GET", "/students/export.csv?status=nope", tok, nil, nil), 400, "bad filter")

	invoices := csv("/invoices/export.csv")
	if len(invoices) != 3 || !strings.Contains(strings.Join(invoices, "\n"), ",5000.50,") {
		t.Fatalf("invoices: %q", invoices)
	}
	payments := csv("/payments/export.csv")
	if len(payments) != 2 || !strings.Contains(payments[1], ",3000.25,cash,") {
		t.Fatalf("payments: %q", payments)
	}
	defaulters := csv("/fee-defaulters/export.csv")
	if len(defaulters) < 1 || !strings.HasPrefix(defaulters[0], "Admission no,Student,Class") {
		t.Fatalf("defaulters: %q", defaulters)
	}
	register := csv("/attendance/sections/" + sec.ID.String() + "/register.csv?month=" + today.Format("2006-01"))
	if len(register) != 3 || !strings.HasSuffix(register[0], "Excused,Attendance %") {
		t.Fatalf("register: %q", register)
	}
	day := today.Format("02")
	head := strings.Split(register[0], ",")
	col := -1
	for i, h := range head {
		if h == day {
			col = i
		}
	}
	marks := map[string]string{}
	for _, r := range register[1:] {
		cells := strings.Split(r, ",")
		marks[cells[2]] = cells[col]
	}
	if marks["Ali Khan"] != "P" || marks["'=HYPERLINK(1)"] != "A" {
		t.Fatalf("register marks: %v", marks)
	}

	// Exports keep the list's permissions: a teacher can't export students or fees.
	roles := a.roles(tok)
	teacherTok, _ := a.inviteAndAccept(tok, "t@csv.test", roles["teacher"].ID)
	expect(t, a.do("GET", "/students/export.csv", teacherTok, nil, nil), 403, "teacher students")
	expect(t, a.do("GET", "/invoices/export.csv", teacherTok, nil, nil), 403, "teacher invoices")
}
