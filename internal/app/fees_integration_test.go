//go:build integration

package app

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

type feeHeadDTO struct {
	ID        uuid.UUID
	Code      string
	Frequency string
}

type feeStructureDTO struct {
	ID               uuid.UUID
	Name             string
	StudentCategory  *string `json:"student_category"`
	AnnualTotalMinor int64   `json:"annual_total_minor"`
	Lines            []struct {
		ID          uuid.UUID
		FeeHeadID   uuid.UUID `json:"fee_head_id"`
		AnnualMinor int64     `json:"annual_minor"`
		Frequency   string
	}
	Plans []struct{ ID uuid.UUID } `json:"installment_plans"`
}

func TestFeeSetup(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("fee-school", "owner@fee.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch := years[0].ID, years[0].BranchID
	var cls struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 1", "code": "G1"}, &cls), 201, "class")

	// Fee heads: defaults are idempotent; codes are unique.
	var heads []feeHeadDTO
	expect(t, a.do("POST", "/fee-heads/defaults", tok, nil, &heads), 200, "seed")
	n := len(heads)
	expect(t, a.do("POST", "/fee-heads/defaults", tok, nil, &heads), 200, "seed again")
	if n < 5 || len(heads) != n {
		t.Fatalf("seed: %d then %d", n, len(heads))
	}
	code := map[string]uuid.UUID{}
	for _, h := range heads {
		code[h.Code] = h.ID
	}
	var hostel feeHeadDTO
	expect(t, a.do("POST", "/fee-heads", tok, map[string]any{"name": "Hostel", "code": "hostel fee", "frequency": "monthly"}, &hostel), 201, "head")
	if hostel.Code != "HOSTEL_FEE" {
		t.Fatalf("code: %s", hostel.Code)
	}
	expect(t, a.do("POST", "/fee-heads", tok, map[string]any{"name": "Dup", "code": "TUITION", "frequency": "monthly"}, nil), 409, "dup code")
	expect(t, a.do("POST", "/fee-heads", tok, map[string]any{"name": "No freq", "code": "X"}, nil), 422, "missing frequency")

	// Structure: tuition monthly for 10 months, annual yearly, exam per term (no terms → 1).
	var st feeStructureDTO
	expect(t, a.do("POST", "/fee-structures", tok, map[string]any{
		"branch_id": branch, "academic_year_id": year, "class_id": cls.ID, "name": "Grade 1 fees",
		"lines": []map[string]any{
			{"fee_head_id": code["TUITION"], "amount_minor": 500000, "applicable_months": []int{4, 5, 6, 7, 8, 9, 10, 11, 12, 1}, "due_day": 10},
			{"fee_head_id": code["ANNUAL"], "amount_minor": 1200000},
			{"fee_head_id": code["EXAM"], "amount_minor": 150000},
		},
	}, &st), 201, "structure")
	if len(st.Lines) != 3 || st.AnnualTotalMinor != 5000000+1200000+150000 {
		t.Fatalf("structure: %+v", st)
	}
	tuitionLine := st.Lines[0].ID
	expect(t, a.do("POST", "/fee-structures", tok, map[string]any{
		"branch_id": branch, "academic_year_id": year, "class_id": cls.ID, "name": "Again"}, nil), 409, "one default per class+year")
	var newAdm feeStructureDTO
	expect(t, a.do("POST", "/fee-structures", tok, map[string]any{
		"branch_id": branch, "academic_year_id": year, "class_id": cls.ID, "name": "New admissions", "student_category": "New Admission",
		"lines": []map[string]any{{"fee_head_id": code["ADMISSION"], "amount_minor": 2500000}}}, &newAdm), 201, "category override")
	if newAdm.StudentCategory == nil || *newAdm.StudentCategory != "new_admission" {
		t.Fatalf("category: %+v", newAdm.StudentCategory)
	}
	expect(t, a.do("PUT", "/fee-structures/"+st.ID.String()+"/lines", tok, map[string]any{"lines": []map[string]any{
		{"fee_head_id": code["ANNUAL"], "amount_minor": 1200000, "applicable_months": []int{1}}}}, nil), 422, "months on yearly")
	expect(t, a.do("PUT", "/fee-structures/"+st.ID.String()+"/lines", tok, map[string]any{"lines": []map[string]any{
		{"fee_head_id": code["TUITION"], "amount_minor": 600000, "applicable_months": []int{4, 5, 6, 7, 8, 9, 10, 11, 12, 1}},
		{"fee_head_id": code["ANNUAL"], "amount_minor": 1200000}}}, &st), 200, "replace lines")
	if len(st.Lines) != 2 || st.Lines[0].ID != tuitionLine || st.AnnualTotalMinor != 7200000 {
		t.Fatalf("replaced: %+v", st)
	}

	// Installment plans: percentages must add to 100; amounts add up to the annual total exactly.
	var plan struct {
		ID           uuid.UUID
		IsDefault    bool `json:"is_default"`
		Installments []struct {
			AmountMinor int64  `json:"amount_minor"`
			Percent     any    `json:"percent"`
			DueDate     string `json:"due_date"`
		}
	}
	start := years[0].StartDate
	inst := func(p1, p2, p3 any) []map[string]any {
		return []map[string]any{
			{"label": "I", "due_date": start, "percent": p1},
			{"label": "II", "due_date": addDays(t, start, 120), "percent": p2},
			{"label": "III", "due_date": addDays(t, start, 240), "percent": p3},
		}
	}
	expect(t, a.do("POST", "/fee-structures/"+st.ID.String()+"/installment-plans", tok, map[string]any{
		"name": "Thirds", "installments": inst(33.33, 33.33, 33.33)}, nil), 422, "sum 99.99")
	expect(t, a.do("POST", "/fee-structures/"+st.ID.String()+"/installment-plans", tok, map[string]any{
		"name": "Thirds", "is_default": true, "installments": inst(33.33, 33.33, 33.34)}, &plan), 201, "plan")
	var sum int64
	for _, i := range plan.Installments {
		sum += i.AmountMinor
	}
	if sum != 7200000 || !plan.IsDefault || plan.Installments[0].AmountMinor != 2399760 {
		t.Fatalf("plan: %+v", plan)
	}
	var plan2 struct {
		IsDefault bool `json:"is_default"`
	}
	expect(t, a.do("POST", "/fee-structures/"+st.ID.String()+"/installment-plans", tok, map[string]any{
		"name": "Halves", "is_default": true, "installments": []map[string]any{
			{"label": "H1", "due_date": start, "percent": 50}, {"label": "H2", "due_date": addDays(t, start, 180), "percent": 50}}}, &plan2), 201, "plan 2")
	expect(t, a.do("GET", "/fee-structures/"+st.ID.String(), tok, nil, &st), 200, "get")
	if len(st.Plans) != 2 {
		t.Fatalf("plans: %d", len(st.Plans))
	}
	expect(t, a.do("PATCH", "/installment-plans/"+plan.ID.String(), tok, map[string]any{"name": "Thirds v2"}, &plan), 200, "rename plan")
	if plan.IsDefault {
		t.Fatal("old default should have been cleared")
	}
	expect(t, a.do("DELETE", "/installment-plans/"+plan.ID.String(), tok, nil, nil), 204, "delete plan")

	// A head in use can't be deleted.
	expect(t, a.do("DELETE", "/fee-heads/"+code["TUITION"].String(), tok, nil, nil), 409, "head in use")
	expect(t, a.do("DELETE", "/fee-heads/"+hostel.ID.String(), tok, nil, nil), 204, "delete unused head")

	var list []struct {
		LineCount int `json:"line_count"`
	}
	expect(t, a.do("GET", "/fee-structures?academic_year_id="+year.String(), tok, nil, &list), 200, "list")
	if len(list) != 2 {
		t.Fatalf("list: %+v", list)
	}

	// Permissions: accountant manages fees; teacher can't see them.
	roles := a.roles(tok)
	accTok, _ := a.inviteAndAccept(tok, "acc@fee.test", roles["accountant"].ID)
	expect(t, a.do("PATCH", "/fee-structures/"+st.ID.String(), accTok, map[string]any{"is_active": false}, nil), 200, "accountant edits")
	teacherTok, _ := a.inviteAndAccept(tok, "t@fee.test", roles["teacher"].ID)
	expect(t, a.do("GET", "/fee-heads", teacherTok, nil, nil), 403, "teacher")
	expect(t, a.do("DELETE", "/fee-structures/"+newAdm.ID.String(), tok, nil, nil), 204, "delete structure")
}

func addDays(t *testing.T, date string, n int) string {
	t.Helper()
	d, err := time.Parse(time.DateOnly, date)
	if err != nil {
		t.Fatal(err)
	}
	return d.AddDate(0, 0, n).Format(time.DateOnly)
}
