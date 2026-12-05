//go:build integration

package app

import (
	"testing"

	"github.com/google/uuid"
)

type payComponentDTO struct {
	ID      uuid.UUID
	Code    string
	Calc    string
	IsBasic bool `json:"is_basic"`
}

type payStructureDTO struct {
	ID        uuid.UUID
	Name      string
	Employees int
	Lines     []struct {
		ComponentID uuid.UUID `json:"component_id"`
		AmountMinor *int64    `json:"amount_minor"`
	}
}

type payRevisionDTO struct {
	ID            uuid.UUID
	EffectiveFrom string  `json:"effective_from"`
	EffectiveTo   *string `json:"effective_to"`
	GrossMinor    int64   `json:"gross_minor"`
	Deductions    int64   `json:"deductions_minor"`
	NetMinor      int64   `json:"net_minor"`
	IsCurrent     bool    `json:"is_current"`
	Lines         []struct {
		Code        string
		AmountMinor int64 `json:"amount_minor"`
	}
}

type paySalaryDTO struct {
	Current *payRevisionDTO
	History []payRevisionDTO
}

func TestPayrollSetup(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("pay-school", "owner@pay.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	branch := years[0].BranchID
	roles := a.roles(tok)
	hrTok, _ := a.inviteAndAccept(tok, "hr@pay.test", roles["hr_manager"].ID)
	acctTok, _ := a.inviteAndAccept(tok, "acct@pay.test", roles["accountant"].ID)
	teacherTok, _ := a.inviteAndAccept(tok, "teacher@pay.test", roles["teacher"].ID)

	// Defaults are seeded on first use.
	var comps []payComponentDTO
	expect(t, a.do("GET", "/payroll/components", acctTok, nil, &comps), 200, "components")
	code := map[string]uuid.UUID{}
	for _, c := range comps {
		code[c.Code] = c.ID
	}
	if len(comps) != 6 || !comps[0].IsBasic || code["HRA"] == uuid.Nil || code["EOBI"] == uuid.Nil {
		t.Fatalf("defaults: %+v", comps)
	}
	var structs []payStructureDTO
	expect(t, a.do("GET", "/payroll/structures", tok, nil, &structs), 200, "structures")
	if len(structs) != 1 || structs[0].Name != "Standard" || len(structs[0].Lines) != 5 {
		t.Fatalf("standard: %+v", structs)
	}
	standard := structs[0].ID
	expect(t, a.do("GET", "/payroll/components", teacherTok, nil, nil), 403, "teacher")
	expect(t, a.do("POST", "/payroll/components", hrTok, map[string]any{"name": "Bonus", "kind": "earning", "calc": "fixed"}, nil), 403, "hr can't set up")

	// Components: add, duplicate code, can't change calc while used, basic stays fixed.
	var bonus payComponentDTO
	expect(t, a.do("POST", "/payroll/components", acctTok, map[string]any{"name": "Teaching allowance", "code": "TA",
		"kind": "earning", "calc": "fixed"}, &bonus), 201, "add component")
	rec := a.do("POST", "/payroll/components", acctTok, map[string]any{"name": "Travel", "code": "TA", "kind": "earning", "calc": "fixed"}, nil)
	expect(t, rec, 409, "dup code")
	wantCode(t, rec.Body.String(), "component_code_taken")
	rec = a.do("PUT", "/payroll/components/"+code["HRA"].String(), acctTok, map[string]any{"name": "House rent", "code": "HRA",
		"kind": "earning", "calc": "fixed"}, nil)
	expect(t, rec, 409, "hra in use")
	wantCode(t, rec.Body.String(), "component_in_use")
	rec = a.do("PUT", "/payroll/components/"+code["BASIC"].String(), acctTok, map[string]any{"name": "Basic", "code": "BASIC",
		"kind": "earning", "calc": "percent_of_basic", "rate_bp": 100}, nil)
	expect(t, rec, 422, "basic fixed")
	expect(t, a.do("POST", "/payroll/components", acctTok, map[string]any{"name": "Pct", "kind": "earning", "calc": "percent_of_basic"}, nil), 422, "rate required")

	// Structures: must include basic; a teaching structure with the allowance.
	expect(t, a.do("POST", "/payroll/structures", acctTok, map[string]any{"name": "No basic",
		"lines": []map[string]any{{"component_id": code["HRA"]}}}, nil), 422, "no basic")
	var teaching payStructureDTO
	expect(t, a.do("POST", "/payroll/structures", acctTok, map[string]any{"name": "Teaching", "lines": []map[string]any{
		{"component_id": code["BASIC"]}, {"component_id": code["HRA"], "rate_bp": 5000}, {"component_id": bonus.ID},
		{"component_id": code["EOBI"], "amount_minor": 37000}}}, &teaching), 201, "teaching structure")
	expect(t, a.do("POST", "/payroll/structures", acctTok, map[string]any{"name": "Teaching", "lines": []map[string]any{
		{"component_id": code["BASIC"]}}}, nil), 409, "dup structure")

	// Preview prices without saving.
	basic := map[string]int64{code["BASIC"].String(): 10000000}
	var bd struct {
		GrossMinor int64 `json:"gross_minor"`
		NetMinor   int64 `json:"net_minor"`
	}
	expect(t, a.do("POST", "/payroll/salaries/preview", hrTok, map[string]any{"structure_id": standard, "amounts": basic}, &bd), 200, "preview")
	// 100,000 + 45% + 10% + 3,000 conveyance; less 370 EOBI.
	if bd.GrossMinor != 15800000 || bd.NetMinor != 15763000 {
		t.Fatalf("preview: %+v", bd)
	}
	rec = a.do("POST", "/payroll/salaries/preview", hrTok, map[string]any{"structure_id": teaching.ID, "amounts": basic}, nil)
	expect(t, rec, 422, "allowance needs amount")
	wantCode(t, rec.Body.String(), "amount_required")

	// Employee salaries.
	var emp employeeDTO
	expect(t, a.do("POST", "/employees", tok, map[string]any{"branch_id": branch, "first_name": "Nadia",
		"joining_date": "2022-01-01", "employment_type": "permanent"}, &emp), 201, "employee")
	base := "/payroll/employees/" + emp.ID.String() + "/salary"
	var reg struct {
		Rows []struct {
			HasSalary bool `json:"has_salary"`
		}
		Totals struct {
			Employees int
			Missing   int
			NetMinor  int64 `json:"net_minor"`
		}
	}
	expect(t, a.do("GET", "/payroll/salaries?missing=true", acctTok, nil, &reg), 200, "register missing")
	if reg.Totals.Missing != 1 || len(reg.Rows) != 1 {
		t.Fatalf("missing: %+v", reg)
	}
	expect(t, a.do("POST", base, hrTok, map[string]any{"structure_id": standard, "effective_from": "2021-12-01", "amounts": basic}, nil), 422, "before joining")
	var sal paySalaryDTO
	expect(t, a.do("POST", base, hrTok, map[string]any{"structure_id": standard, "effective_from": "2022-01-01", "amounts": basic}, &sal), 201, "first salary")
	if sal.Current == nil || sal.Current.NetMinor != 15763000 || len(sal.Current.Lines) != 5 {
		t.Fatalf("first: %+v", sal)
	}
	first := sal.Current.ID
	rec = a.do("POST", base, hrTok, map[string]any{"structure_id": teaching.ID, "effective_from": "2022-01-01",
		"amounts": map[string]int64{code["BASIC"].String(): 12000000, bonus.ID.String(): 500000}}, nil)
	expect(t, rec, 409, "same date")
	wantCode(t, rec.Body.String(), "revision_order")
	expect(t, a.do("POST", base, hrTok, map[string]any{"structure_id": teaching.ID, "effective_from": "2024-07-01",
		"amounts": map[string]int64{code["BASIC"].String(): 12000000, bonus.ID.String(): 500000}, "reason": "Annual increment"}, &sal), 201, "increment")
	// 120,000 + 50% + 5,000; less 370.
	if len(sal.History) != 2 || sal.Current == nil || sal.Current.GrossMinor != 18500000 || sal.Current.NetMinor != 18463000 ||
		sal.History[1].EffectiveTo == nil || *sal.History[1].EffectiveTo != "2024-06-30" {
		t.Fatalf("increment: %+v", sal)
	}
	expect(t, a.do("GET", "/payroll/structures", tok, nil, &structs), 200, "structures")
	for _, s := range structs {
		if s.ID == teaching.ID && s.Employees != 1 {
			t.Fatalf("teaching employees: %+v", s)
		}
	}
	expect(t, a.do("GET", "/payroll/salaries", acctTok, nil, &reg), 200, "register")
	if reg.Totals.Missing != 0 || reg.Totals.NetMinor != 18463000 {
		t.Fatalf("register: %+v", reg)
	}
	expect(t, a.do("GET", base, teacherTok, nil, nil), 403, "teacher view")

	// Only the latest revision can be deleted; the previous one reopens.
	rec = a.do("DELETE", base+"/"+first.String(), hrTok, nil, nil)
	expect(t, rec, 409, "not latest")
	wantCode(t, rec.Body.String(), "not_latest_revision")
	expect(t, a.do("DELETE", base+"/"+sal.History[0].ID.String(), hrTok, nil, &sal), 200, "delete latest")
	if len(sal.History) != 1 || sal.History[0].EffectiveTo != nil || sal.Current == nil || sal.Current.ID != first {
		t.Fatalf("after delete: %+v", sal)
	}
	expect(t, a.do("DELETE", base+"/"+uuid.NewString(), hrTok, nil, nil), 404, "unknown revision")
}
