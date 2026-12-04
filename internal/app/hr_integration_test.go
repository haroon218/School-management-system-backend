//go:build integration

package app

import (
	"testing"

	"github.com/google/uuid"
)

type employeeDTO struct {
	ID           uuid.UUID
	EmployeeCode string `json:"employee_code"`
	FullName     string `json:"full_name"`
	IsTeaching   bool   `json:"is_teaching"`
	Status       string
	ExitDate     *string `json:"exit_date"`
	Gender       *string `json:"gender"`
}

func TestEmployeesAndTeacherAssignments(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("hr-school", "owner@hr.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch := years[0].ID, years[0].BranchID

	var desigs []struct {
		ID   uuid.UUID
		Code string
	}
	expect(t, a.do("GET", "/designations", tok, nil, &desigs), 200, "designations")
	desig := map[string]uuid.UUID{}
	for _, d := range desigs {
		desig[d.Code] = d.ID
	}

	// Codes come from the branch's employee sequence; is_teaching follows the designation.
	var t1, t2, clerk employeeDTO
	expect(t, a.do("POST", "/employees", tok, map[string]any{
		"branch_id": branch, "first_name": "Ayesha", "last_name": "Khan", "designation_id": desig["TEACHER"],
		"joining_date": "2024-08-01", "gender": "female", "qualifications": []map[string]any{{"degree": "MSc"}},
	}, &t1), 201, "teacher 1")
	if t1.EmployeeCode != "EMP-00001" || !t1.IsTeaching || t1.FullName != "Ayesha Khan" {
		t.Fatalf("t1: %+v", t1)
	}
	expect(t, a.do("POST", "/employees", tok, map[string]any{
		"branch_id": branch, "first_name": "Bilal", "designation_id": desig["SR_TEACHER"], "joining_date": "2023-01-10",
	}, &t2), 201, "teacher 2")
	expect(t, a.do("POST", "/employees", tok, map[string]any{
		"branch_id": branch, "first_name": "Clerk", "designation_id": desig["CLERK"], "joining_date": "2023-01-10", "employee_code": "x-9",
	}, &clerk), 201, "clerk")
	if t2.EmployeeCode != "EMP-00002" || clerk.EmployeeCode != "X-9" || clerk.IsTeaching {
		t.Fatalf("codes: %s %s %v", t2.EmployeeCode, clerk.EmployeeCode, clerk.IsTeaching)
	}
	expect(t, a.do("POST", "/employees", tok, map[string]any{
		"branch_id": branch, "first_name": "Dup", "joining_date": "2023-01-10", "employee_code": "X-9"}, nil), 409, "dup code")
	expect(t, a.do("POST", "/employees", tok, map[string]any{
		"branch_id": branch, "first_name": "Bad", "joining_date": "2023-01-10", "qualifications": map[string]any{}}, nil), 422, "quals must be array")
	expect(t, a.do("POST", "/employees", tok, map[string]any{
		"branch_id": branch, "first_name": "Bad", "joining_date": "2023-01-10", "user_id": uuid.New()}, nil), 422, "unknown user")

	// Directory: search + filters + pagination.
	var list []employeeDTO
	expect(t, a.do("GET", "/employees?q=khan", tok, nil, &list), 200, "search")
	if len(list) != 1 || list[0].ID != t1.ID {
		t.Fatalf("search: %+v", list)
	}
	expect(t, a.do("GET", "/employees?is_teaching=true", tok, nil, &list), 200, "teaching filter")
	if len(list) != 2 {
		t.Fatalf("teaching: %d", len(list))
	}
	rec := a.do("GET", "/employees?limit=2", tok, nil, &list)
	expect(t, rec, 200, "page 1")
	if len(list) != 2 {
		t.Fatalf("page size %d", len(list))
	}

	// Patch: switching to a non-teaching designation re-derives is_teaching.
	expect(t, a.do("PATCH", "/employees/"+t2.ID.String(), tok, map[string]any{"designation_id": desig["ACCOUNTANT"]}, &t2), 200, "patch")
	if t2.IsTeaching {
		t.Fatal("is_teaching should follow the new designation")
	}
	expect(t, a.do("PATCH", "/employees/"+t2.ID.String(), tok, map[string]any{"is_teaching": true}, &t2), 200, "explicit teaching")
	expect(t, a.do("PATCH", "/employees/"+t2.ID.String(), tok, map[string]any{"gender": "female"}, &t2), 200, "set gender")
	expect(t, a.do("PATCH", "/employees/"+t2.ID.String(), tok, map[string]any{"gender": ""}, &t2), 200, "clear gender")
	if t2.Gender != nil {
		t.Fatalf("gender should be cleared, got %q", *t2.Gender)
	}
	expect(t, a.do("PATCH", "/employees/"+t2.ID.String(), tok, map[string]any{"gender": "x"}, nil), 422, "bad gender")

	// Status: leaving needs an exit date.
	expect(t, a.do("POST", "/employees/"+clerk.ID.String()+"/status", tok, map[string]any{"status": "resigned"}, nil), 422, "no exit date")
	expect(t, a.do("POST", "/employees/"+clerk.ID.String()+"/status", tok, map[string]any{"status": "resigned", "exit_date": "2020-01-01"}, nil), 422, "exit before joining")
	expect(t, a.do("POST", "/employees/"+clerk.ID.String()+"/status", tok, map[string]any{"status": "resigned", "exit_date": "2025-06-30"}, &clerk), 200, "resign")
	if clerk.Status != "resigned" || clerk.ExitDate == nil || *clerk.ExitDate != "2025-06-30" {
		t.Fatalf("resigned: %+v", clerk)
	}

	// Teacher assignments.
	var cls, sec, sub struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 1", "code": "G1"}, &cls), 201, "class")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": cls.ID, "academic_year_id": year, "name": "A"}, &sec), 201, "section")
	expect(t, a.do("POST", "/subjects", tok, map[string]any{"name": "Maths", "code": "MATH"}, &sub), 201, "subject")
	assign := map[string]any{"section_id": sec.ID, "subject_id": sub.ID, "employee_id": t1.ID}
	expect(t, a.do("POST", "/teacher-assignments", tok, assign, nil), 422, "subject not in curriculum")
	expect(t, a.do("PUT", "/classes/"+cls.ID.String()+"/curriculum", tok, map[string]any{
		"academic_year_id": year, "subjects": []map[string]any{{"subject_id": sub.ID}}}, nil), 200, "curriculum")
	var as struct {
		ID           uuid.UUID
		EmployeeName string `json:"employee_name"`
		Role         string
	}
	expect(t, a.do("POST", "/teacher-assignments", tok, assign, &as), 201, "assign")
	if as.EmployeeName != "Ayesha Khan" || as.Role != "primary" {
		t.Fatalf("assignment: %+v", as)
	}
	expect(t, a.do("POST", "/teacher-assignments", tok, map[string]any{
		"section_id": sec.ID, "subject_id": sub.ID, "employee_id": t2.ID}, nil), 409, "second primary")
	expect(t, a.do("POST", "/teacher-assignments", tok, map[string]any{
		"section_id": sec.ID, "subject_id": sub.ID, "employee_id": t2.ID, "role": "assistant"}, nil), 201, "assistant")
	expect(t, a.do("POST", "/teacher-assignments", tok, map[string]any{
		"section_id": sec.ID, "subject_id": sub.ID, "employee_id": clerk.ID, "role": "assistant"}, nil), 422, "non-teaching/left staff")
	var mine []any
	expect(t, a.do("GET", "/teacher-assignments?employee_id="+t1.ID.String(), tok, nil, &mine), 200, "by teacher")
	if len(mine) != 1 {
		t.Fatalf("t1 assignments: %d", len(mine))
	}
	var section struct {
		ClassTeacherID *uuid.UUID `json:"class_teacher_id"`
	}
	expect(t, a.do("PUT", "/sections/"+sec.ID.String()+"/class-teacher", tok, map[string]any{"employee_id": t1.ID}, &section), 200, "class teacher")
	if section.ClassTeacherID == nil || *section.ClassTeacherID != t1.ID {
		t.Fatalf("class teacher: %+v", section)
	}
	expect(t, a.do("PUT", "/sections/"+sec.ID.String()+"/class-teacher", tok, map[string]any{"employee_id": nil}, &section), 200, "clear class teacher")
	if section.ClassTeacherID != nil {
		t.Fatal("class teacher not cleared")
	}
	expect(t, a.do("DELETE", "/teacher-assignments/"+as.ID.String(), tok, nil, nil), 204, "unassign")

	// Permissions: HR manager manages staff; teachers can't see the staff directory.
	roles := a.roles(tok)
	hrTok, _ := a.inviteAndAccept(tok, "hr@hr.test", roles["hr_manager"].ID)
	expect(t, a.do("GET", "/employees", hrTok, nil, nil), 200, "hr views")
	teacherTok, _ := a.inviteAndAccept(tok, "teacher@hr.test", roles["teacher"].ID)
	expect(t, a.do("GET", "/employees", teacherTok, nil, nil), 403, "teacher can't list staff")
}
