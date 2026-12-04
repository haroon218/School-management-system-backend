//go:build integration

package app

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
)

type discountTypeDTO struct {
	ID          uuid.UUID
	Kind        string
	Percent     *json.Number
	AmountMinor *int64 `json:"amount_minor"`
	Rule        string
	RuleConfig  map[string]any `json:"rule_config"`
}

type studentDiscountDTO struct {
	ID      uuid.UUID
	Status  string
	Percent *json.Number
}

func TestFeeDiscounts(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("disc-school", "owner@disc.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch := years[0].ID, years[0].BranchID
	var stu struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/students", tok, map[string]any{
		"branch_id": branch, "first_name": "Ali", "dob": "2018-01-01", "gender": "male"}, &stu), 201, "student")
	var heads []feeHeadDTO
	expect(t, a.do("POST", "/fee-heads/defaults", tok, nil, &heads), 200, "heads")

	// Types: percentage, fixed with head scope, sibling rule.
	var merit, transport, sibling discountTypeDTO
	expect(t, a.do("POST", "/discount-types", tok, map[string]any{
		"name": "Merit scholarship", "code": "merit", "kind": "percentage", "percent": 12.5}, &merit), 201, "merit")
	if merit.Percent == nil || merit.Percent.String() != "12.5" || merit.Rule != "manual" {
		t.Fatalf("merit: %+v", merit)
	}
	expect(t, a.do("POST", "/discount-types", tok, map[string]any{
		"name": "Transport waiver", "code": "TRW", "kind": "fixed", "amount_minor": 100000,
		"applies_to_fee_head_ids": []uuid.UUID{heads[0].ID}, "requires_approval": false}, &transport), 201, "fixed")
	expect(t, a.do("POST", "/discount-types", tok, map[string]any{
		"name": "Sibling", "code": "SIB", "kind": "percentage", "rule": "sibling", "rule_config": map[string]any{"2": 10, "3": 15}}, &sibling), 201, "sibling")
	if sibling.RuleConfig["2"] != float64(10) || sibling.Percent != nil {
		t.Fatalf("sibling: %+v", sibling)
	}
	expect(t, a.do("POST", "/discount-types", tok, map[string]any{"name": "Bad", "code": "BAD", "kind": "percentage", "percent": 100.5}, nil), 422, "percent > 100")
	expect(t, a.do("POST", "/discount-types", tok, map[string]any{"name": "Bad", "code": "BAD", "kind": "fixed"}, nil), 422, "fixed without amount")
	expect(t, a.do("POST", "/discount-types", tok, map[string]any{"name": "Bad", "code": "BAD", "kind": "percentage", "rule": "sibling"}, nil), 422, "sibling without config")
	expect(t, a.do("POST", "/discount-types", tok, map[string]any{"name": "Dup", "code": "MERIT", "kind": "percentage", "percent": 5}, nil), 409, "dup code")
	expect(t, a.do("PATCH", "/discount-types/"+merit.ID.String(), tok, map[string]any{"kind": "fixed", "amount_minor": 5000}, &merit), 200, "switch kind")
	if merit.Percent != nil || merit.AmountMinor == nil {
		t.Fatalf("switched: %+v", merit)
	}
	expect(t, a.do("PATCH", "/discount-types/"+merit.ID.String(), tok, map[string]any{"kind": "percentage", "percent": 20}, &merit), 200, "switch back")

	// Maker-checker: a clerk who can only grant creates a pending discount; an approver decides.
	var clerkRole struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/roles", tok, map[string]any{"name": "Fee clerk", "permissions": []string{
		"fees.discount.create", "fees.setup.view", "students.student.view"}}, &clerkRole), 201, "clerk role")
	clerkTok, _ := a.inviteAndAccept(tok, "clerk@disc.test", clerkRole.ID)

	grant := map[string]any{"student_id": stu.ID, "discount_type_id": merit.ID, "academic_year_id": year, "reason": "Top of class", "percent": 25}
	var sd studentDiscountDTO
	expect(t, a.do("POST", "/student-discounts", clerkTok, grant, &sd), 201, "request")
	if sd.Status != "pending" || sd.Percent == nil || sd.Percent.String() != "25" {
		t.Fatalf("pending: %+v", sd)
	}
	expect(t, a.do("POST", "/student-discounts", clerkTok, grant, nil), 409, "duplicate live discount")
	expect(t, a.do("POST", "/student-discounts/"+sd.ID.String()+"/approve", clerkTok, map[string]any{}, nil), 403, "clerk can't approve")
	expect(t, a.do("POST", "/student-discounts/"+sd.ID.String()+"/approve", tok, map[string]any{"note": "ok"}, &sd), 200, "approve")
	if sd.Status != "approved" {
		t.Fatalf("approved: %+v", sd)
	}
	expect(t, a.do("POST", "/student-discounts/"+sd.ID.String()+"/reject", tok, map[string]any{}, nil), 409, "already decided")

	// No approval needed → approved at once; overrides must match the kind; rule types aren't assignable.
	var tw studentDiscountDTO
	expect(t, a.do("POST", "/student-discounts", clerkTok, map[string]any{
		"student_id": stu.ID, "discount_type_id": transport.ID, "academic_year_id": year, "reason": "Lives nearby", "percent": 5}, nil), 422, "percent on fixed")
	expect(t, a.do("POST", "/student-discounts", clerkTok, map[string]any{
		"student_id": stu.ID, "discount_type_id": transport.ID, "academic_year_id": year, "reason": "Lives nearby"}, &tw), 201, "auto approved")
	if tw.Status != "approved" {
		t.Fatalf("auto: %+v", tw)
	}
	expect(t, a.do("POST", "/student-discounts", tok, map[string]any{
		"student_id": stu.ID, "discount_type_id": sibling.ID, "academic_year_id": year, "reason": "x x x"}, nil), 422, "rule type")

	// In use → can't delete type; revoke frees it.
	expect(t, a.do("DELETE", "/discount-types/"+transport.ID.String(), tok, nil, nil), 409, "type in use")
	expect(t, a.do("POST", "/student-discounts/"+tw.ID.String()+"/revoke", tok, map[string]any{"note": "moved"}, &tw), 200, "revoke")
	expect(t, a.do("DELETE", "/discount-types/"+transport.ID.String(), tok, nil, nil), 204, "delete type")

	var list []studentDiscountDTO
	expect(t, a.do("GET", "/student-discounts?student_id="+stu.ID.String()+"&status=approved", clerkTok, nil, &list), 200, "list")
	if len(list) != 1 || list[0].ID != sd.ID {
		t.Fatalf("list: %+v", list)
	}

	// Stacking settings exist.
	expect(t, a.do("PUT", "/settings/fees.discount_stacking", tok, map[string]any{"value": "best_only"}, nil), 200, "stacking setting")
}
