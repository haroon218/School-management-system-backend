//go:build integration

package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPlanLimitsAndSubscription(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("limits-school", "owner@limits.test")
	// A tiny trial plan for the test: two students, unlimited SMS.
	if _, err := a.db.Pool.Exec(t.Context(),
		`UPDATE plans SET limits = '{"students":2,"branches":1,"storage_mb":1024}' WHERE code = 'trial'`); err != nil {
		t.Fatal(err)
	}
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	branch := years[0].BranchID
	admit := func(name string) *httptest.ResponseRecorder {
		return a.do("POST", "/students", tok, map[string]any{
			"branch_id": branch, "first_name": name, "dob": "2018-03-04", "gender": "female",
		}, nil)
	}
	expect(t, admit("Amna"), http.StatusCreated, "first")
	expect(t, admit("Bushra"), http.StatusCreated, "second")
	rec := admit("Chand")
	expect(t, rec, http.StatusPaymentRequired, "over the plan")
	if !strings.Contains(rec.Body.String(), "plan_limit_reached") {
		t.Fatalf("code: %s", rec.Body)
	}

	var sub struct {
		Status string
		Plan   struct {
			Code   string
			Limits map[string]int64
		}
		BillingCycle string `json:"billing_cycle"`
		Usage        []struct {
			Key         string
			Used, Limit int64
		}
		Plans   []struct{ Code string }
		Modules []struct {
			Code    string
			InPlan  bool `json:"in_plan"`
			Enabled bool
		}
	}
	expect(t, a.do("GET", "/school/subscription", tok, nil, &sub), http.StatusOK, "subscription")
	if sub.Status != "trial" || sub.Plan.Code != "trial" || sub.BillingCycle != "monthly" || len(sub.Usage) != 4 {
		t.Fatalf("subscription: %+v", sub)
	}
	if u := sub.Usage[0]; u.Key != "students" || u.Used != 2 || u.Limit != 2 {
		t.Fatalf("students meter: %+v", u)
	}
	if u := sub.Usage[3]; u.Key != "sms_credits" || u.Limit != -1 {
		t.Fatalf("sms meter: %+v", u)
	}
	if len(sub.Modules) != 25 || !sub.Modules[16].InPlan || !sub.Modules[16].Enabled {
		t.Fatalf("modules: %+v", sub.Modules)
	}
	if len(sub.Plans) != 3 || sub.Plans[0].Code != "starter" {
		t.Fatalf("public plans: %+v", sub.Plans)
	}
}
