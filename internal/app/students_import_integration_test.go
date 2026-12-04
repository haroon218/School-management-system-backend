//go:build integration

package app

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

type importDTO struct {
	ID             uuid.UUID
	Status         string
	TotalRows      int      `json:"total_rows"`
	ErrorRows      int      `json:"error_rows"`
	CommittedRows  int      `json:"committed_rows"`
	IgnoredColumns []string `json:"ignored_columns"`
	Errors         []struct {
		Row   int
		Field string
		Code  string
	}
	Preview []map[string]string
	Failure *string
}

// waitImport polls until the import leaves validating/committing.
func (a *testAPI) waitImport(tok string, id uuid.UUID) importDTO {
	a.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		var imp importDTO
		expect(a.t, a.do("GET", "/students/imports/"+id.String(), tok, nil, &imp), 200, "poll import")
		if imp.Status != "validating" && imp.Status != "committing" {
			return imp
		}
		if time.Now().After(deadline) {
			a.t.Fatalf("import stuck in %s", imp.Status)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestStudentCSVImport(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("imp-school", "owner@imp.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch := years[0].ID, years[0].BranchID
	var cls, sec struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 1", "code": "G1"}, &cls), 201, "class")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": cls.ID, "academic_year_id": year, "name": "A"}, &sec), 201, "section")
	var existing struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/guardians", tok, map[string]any{"full_name": "Existing Mum", "phone": "0300-1111111"}, &existing), 201, "guardian")

	csv := strings.Join([]string{
		"Admission No,Student Name,Date of Birth,Sex,Class,Section,Roll,Father,Father Phone,Mother Phone,Notes",
		",Ali Raza,04/03/2018,M,Grade 1,A,1,Raza Ahmed,0300-2222222,0300-1111111,x", // row 2: ok (links existing mother)
		",Sara Raza,2019-05-06,F,g1,a,2,Raza Ahmed,0300-2222222,,",                  // row 3: ok, sibling (same father)
		",Bad Date,31/31/2018,M,Grade 1,,,,,,",                                      // row 4: bad dob
		",No Class,2018-01-01,M,Grade 9,,,,,,",                                      // row 5: unknown class
		",Dup Roll,2018-01-01,F,Grade 1,A,1,,,,",                                    // row 6: roll 1 taken by row 2
		"",
		"ADM-77,Fixed No,2018-02-02,male,,,,,,,", // row 8: explicit admission number, not enrolled
	}, "\n")
	expect(t, a.do("POST", "/students/imports", tok, map[string]any{"branch_id": branch, "csv": csv}, nil), 422, "year required with class column")
	expect(t, a.do("POST", "/students/imports", tok, map[string]any{"branch_id": branch, "csv": "foo,bar\n1,2"}, nil), 422, "missing headers")

	var imp importDTO
	expect(t, a.do("POST", "/students/imports", tok, map[string]any{
		"branch_id": branch, "academic_year_id": year, "csv": csv, "file_name": "students.csv"}, &imp), 202, "upload")
	if imp.TotalRows != 6 || len(imp.IgnoredColumns) != 1 || imp.IgnoredColumns[0] != "Notes" || len(imp.Preview) != 6 {
		t.Fatalf("upload: %+v", imp)
	}
	imp = a.waitImport(tok, imp.ID)
	if imp.Status != "validated" || imp.ErrorRows != 3 {
		t.Fatalf("validated: %+v", imp)
	}
	bad := map[int]string{}
	for _, e := range imp.Errors {
		bad[e.Row] = e.Code
	}
	if bad[4] == "" || bad[5] != "exists" || bad[6] != "roll_no_taken" {
		t.Fatalf("row errors: %+v", imp.Errors)
	}
	// Dry run left nothing behind.
	var list []studentDTO
	expect(t, a.do("GET", "/students", tok, nil, &list), 200, "list")
	if len(list) != 0 {
		t.Fatalf("dry run leaked %d students", len(list))
	}

	expect(t, a.do("POST", "/students/imports/"+imp.ID.String()+"/commit", tok, map[string]any{}, nil), 422, "has errors")
	expect(t, a.do("POST", "/students/imports/"+imp.ID.String()+"/commit", tok, map[string]any{"skip_invalid": true}, nil), 202, "commit")
	expect(t, a.do("POST", "/students/imports/"+imp.ID.String()+"/commit", tok, map[string]any{"skip_invalid": true}, nil), 409, "double commit")
	imp = a.waitImport(tok, imp.ID)
	if imp.Status != "done" || imp.CommittedRows != 3 {
		t.Fatalf("done: %+v", imp)
	}

	expect(t, a.do("GET", "/students?q=raza", tok, nil, &list), 200, "imported")
	if len(list) != 2 {
		t.Fatalf("imported raza: %d", len(list))
	}
	var ali studentDTO
	for _, s := range list {
		if s.FullName == "Ali Raza" {
			expect(t, a.do("GET", "/students/"+s.ID.String(), tok, nil, &ali), 200, "ali")
		}
	}
	if len(ali.Guardians) != 2 || len(ali.Siblings) != 1 || len(ali.Enrollments) != 1 || *ali.Enrollments[0].RollNo != "1" {
		t.Fatalf("ali: %+v", ali)
	}
	linked := false
	for _, g := range ali.Guardians {
		linked = linked || g.GuardianID == existing.ID
	}
	if !linked {
		t.Fatal("existing guardian should be linked by phone")
	}
	expect(t, a.do("GET", "/students?q=ADM-77", tok, nil, &list), 200, "explicit no")
	if len(list) != 1 {
		t.Fatal("ADM-77 missing")
	}

	// Re-importing the same file now fails validation on every duplicate admission/roll.
	var again importDTO
	expect(t, a.do("POST", "/students/imports", tok, map[string]any{
		"branch_id": branch, "academic_year_id": year, "csv": csv}, &again), 202, "re-upload")
	again = a.waitImport(tok, again.ID)
	if again.Status != "validated" || again.ErrorRows < 4 {
		t.Fatalf("re-upload: %+v", again)
	}
	var imps []importDTO
	expect(t, a.do("GET", "/students/imports", tok, nil, &imps), 200, "list imports")
	if len(imps) != 2 {
		t.Fatalf("imports: %d", len(imps))
	}

	// Teachers can't import.
	roles := a.roles(tok)
	teacherTok, _ := a.inviteAndAccept(tok, "t@imp.test", roles["teacher"].ID)
	expect(t, a.do("GET", "/students/imports", teacherTok, nil, nil), 403, "teacher")
}
