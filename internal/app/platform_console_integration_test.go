//go:build integration

package app

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
)

type platformTenantDTO struct {
	ID     uuid.UUID
	Slug   string
	Status string
	Plan   struct{ Code string }
	Cycle  string `json:"billing_cycle"`
	Sub    string `json:"subscription_status"`
	MRR    struct {
		AmountMinor int64 `json:"amount_minor"`
		Currency    string
	}
	Usage        struct{ Students, Staff, Branches, Users int64 }
	LastActiveAt *string `json:"last_active_at"`
	History      []struct {
		From      *string `json:"from_status"`
		To        string  `json:"to_status"`
		Reason    *string
		ChangedBy *string `json:"changed_by"`
	}
	NextStatuses []string `json:"next_statuses"`
}

// platformAdmin creates a platform admin (no school membership) and signs in to the console.
func (a *testAPI) platformAdmin(email string) string {
	a.t.Helper()
	hash, err := auth.HashPassword("platform-pass-1")
	if err != nil {
		a.t.Fatal(err)
	}
	uid := uuid.Must(uuid.NewV7())
	ctx := a.t.Context()
	if _, err := a.db.Pool.Exec(ctx, `INSERT INTO users (id, email, password_hash, full_name) VALUES ($1, $2, $3, 'Pat Platform')`, uid, email, hash); err != nil {
		a.t.Fatal(err)
	}
	if _, err := a.db.Pool.Exec(ctx, `INSERT INTO platform_admins (id, user_id, role) VALUES ($1, $2, 'super_admin')`, uuid.Must(uuid.NewV7()), uid); err != nil {
		a.t.Fatal(err)
	}
	var res struct {
		AccessToken string `json:"access_token"`
	}
	rec := a.do("POST", "/auth/login", "", map[string]string{"login": email, "password": "platform-pass-1"}, &res)
	if rec.Code != http.StatusOK {
		a.t.Fatalf("platform login: %d %s", rec.Code, rec.Body)
	}
	return res.AccessToken
}

func TestPlatformConsole(t *testing.T) {
	api := newTestAPI(t)
	ownerA, idA := api.signup("console-a", "a@console.test")
	_, idB := api.signup("console-b", "b@console.test")
	admin := api.platformAdmin("pat@platform.test")

	// A school's own owner can't reach the console.
	expect(t, api.do("GET", "/platform/tenants", ownerA, nil, nil), http.StatusForbidden, "owner on console")

	// The tenant list sees every school with usage counted across RLS.
	var list []platformTenantDTO
	expect(t, api.do("GET", "/platform/tenants", admin, nil, &list), http.StatusOK, "list tenants")
	if len(list) != 2 {
		t.Fatalf("tenants: %+v", list)
	}
	byID := map[uuid.UUID]platformTenantDTO{}
	for _, x := range list {
		byID[x.ID] = x
	}
	a := byID[idA]
	if a.Status != "trial" || a.Plan.Code != "trial" || a.Sub != "trialing" || a.Usage.Branches != 1 || a.Usage.Users != 1 || a.LastActiveAt == nil || a.MRR.AmountMinor != 0 {
		t.Fatalf("school A: %+v", a)
	}
	expect(t, api.do("GET", "/platform/tenants?q=CONSOLE-B", admin, nil, &list), http.StatusOK, "search")
	if len(list) != 1 || list[0].ID != idB {
		t.Fatalf("search: %+v", list)
	}
	expect(t, api.do("GET", "/platform/tenants?status=active", admin, nil, &list), http.StatusOK, "filter")
	if len(list) != 0 {
		t.Fatalf("active filter: %+v", list)
	}

	// Sign-up recorded the first lifecycle event.
	var d platformTenantDTO
	expect(t, api.do("GET", "/platform/tenants/"+idA.String(), admin, nil, &d), http.StatusOK, "detail")
	if len(d.History) != 1 || d.History[0].To != "trial" || d.History[0].From != nil || len(d.NextStatuses) != 4 {
		t.Fatalf("detail: %+v", d)
	}

	// Plan change: school A on Growth, yearly; then it converts to active → MRR is the yearly price ÷ 12.
	expect(t, api.do("PUT", "/platform/tenants/"+idA.String()+"/plan", admin, map[string]string{"plan_code": "growth", "billing_cycle": "yearly"}, &d), http.StatusOK, "plan")
	expect(t, api.do("PUT", "/platform/tenants/"+idA.String()+"/plan", admin, map[string]string{"plan_code": "gold", "billing_cycle": "yearly"}, nil), http.StatusUnprocessableEntity, "unknown plan")
	expect(t, api.do("POST", "/platform/tenants/"+idA.String()+"/status", admin, map[string]string{"status": "active"}, &d), http.StatusOK, "activate")
	if d.Status != "active" || d.Sub != "active" || d.Plan.Code != "growth" || d.Cycle != "yearly" || d.MRR.AmountMinor != (149000+6)/12 || d.MRR.Currency != "USD" {
		t.Fatalf("after activate: %+v", d)
	}
	if len(d.History) != 2 || d.History[0].To != "active" || d.History[0].ChangedBy == nil || *d.History[0].ChangedBy != "Pat Platform" {
		t.Fatalf("history: %+v", d.History)
	}

	// Rules: same status, impossible moves, and suspensions need a reason.
	expect(t, api.do("POST", "/platform/tenants/"+idA.String()+"/status", admin, map[string]string{"status": "active"}, nil), http.StatusConflict, "no change")
	expect(t, api.do("POST", "/platform/tenants/"+idB.String()+"/status", admin, map[string]string{"status": "suspended"}, nil), http.StatusUnprocessableEntity, "no reason")
	expect(t, api.do("POST", "/platform/tenants/"+idB.String()+"/status", admin, map[string]string{"status": "suspended", "reason": "Abuse report"}, &d), http.StatusOK, "suspend")
	if d.Status != "suspended" || d.Sub != "trialing" || d.History[0].Reason == nil || *d.History[0].Reason != "Abuse report" {
		t.Fatalf("suspended: %+v", d)
	}
	expect(t, api.do("POST", "/platform/tenants/"+idB.String()+"/status", admin, map[string]string{"status": "past_due"}, nil), http.StatusUnprocessableEntity, "suspended → past_due")
	// A suspended school is read-only (D082): it signs in and reads, but writes are refused.
	var login struct {
		AccessToken string `json:"access_token"`
	}
	expect(t, api.do("POST", "/auth/login", "", map[string]string{"login": "b@console.test", "password": "correct-horse-1"}, &login), http.StatusOK, "suspended login")
	var me struct{ Tenant struct{ Status string } }
	expect(t, api.do("GET", "/me", login.AccessToken, nil, &me), http.StatusOK, "suspended reads")
	if me.Tenant.Status != "suspended" {
		t.Fatalf("me: %+v", me)
	}
	rec := api.do("POST", "/branches", login.AccessToken, map[string]any{"name": "Annex", "code": "ANX"}, nil)
	expect(t, rec, http.StatusForbidden, "suspended write")
	if !strings.Contains(rec.Body.String(), "tenant_read_only") {
		t.Fatalf("read-only code: %s", rec.Body)
	}
	// Cancelled schools can't sign in at all.
	expect(t, api.do("POST", "/platform/tenants/"+idB.String()+"/status", admin, map[string]string{"status": "cancelled", "reason": "Left"}, nil), http.StatusOK, "cancel B")
	expect(t, api.do("POST", "/auth/login", "", map[string]string{"login": "b@console.test", "password": "correct-horse-1"}, nil), http.StatusForbidden, "cancelled login")
	expect(t, api.do("POST", "/platform/tenants/"+idB.String()+"/status", admin, map[string]string{"status": "active"}, nil), http.StatusOK, "reactivate")
	expect(t, api.do("POST", "/auth/login", "", map[string]string{"login": "b@console.test", "password": "correct-horse-1"}, nil), http.StatusOK, "login after reactivation")
	expect(t, api.do("POST", "/platform/tenants/"+idB.String()+"/status", admin, map[string]string{"status": "suspended", "reason": "Abuse report"}, nil), http.StatusOK, "suspend again")
	expect(t, api.do("GET", "/platform/tenants/"+uuid.NewString(), admin, nil, nil), http.StatusNotFound, "unknown tenant")

	// Analytics.
	var an struct {
		Total, Live, Paying int
		ByStatus            map[string]int `json:"by_status"`
		ByPlan              []struct {
			Code    string
			Tenants int
		} `json:"by_plan"`
		MRR []struct {
			AmountMinor int64 `json:"amount_minor"`
			Currency    string
		}
		ARR []struct {
			AmountMinor int64 `json:"amount_minor"`
		}
		Signups []struct {
			Month string
			Count int
		}
		Churn struct {
			Conversions int
			Cancelled   int
		}
		TrialsEnding []struct{ ID uuid.UUID } `json:"trials_ending"`
	}
	expect(t, api.do("GET", "/platform/analytics", admin, nil, &an), http.StatusOK, "analytics")
	if an.Total != 2 || an.Live != 1 || an.Paying != 1 || an.ByStatus["active"] != 1 || an.ByStatus["suspended"] != 1 {
		t.Fatalf("analytics counts: %+v", an)
	}
	if len(an.MRR) != 1 || an.MRR[0].AmountMinor != (149000+6)/12 || an.ARR[0].AmountMinor != an.MRR[0].AmountMinor*12 {
		t.Fatalf("mrr: %+v", an)
	}
	if len(an.ByPlan) != 1 || an.ByPlan[0].Code != "growth" || len(an.Signups) != 12 || an.Signups[11].Count != 2 || an.Churn.Conversions != 1 {
		t.Fatalf("analytics: %+v", an)
	}
	if len(an.TrialsEnding) != 0 {
		t.Fatalf("no trial ends within 14 days of a 30-day trial: %+v", an.TrialsEnding)
	}

	// Cancelling a school that was paying is churn only if it was paying 30 days ago — not here.
	expect(t, api.do("POST", "/platform/tenants/"+idA.String()+"/status", admin, map[string]string{"status": "cancelled", "reason": "Closed down"}, &d), http.StatusOK, "cancel")
	expect(t, api.do("GET", "/platform/analytics", admin, nil, &an), http.StatusOK, "analytics after cancel")
	if an.Paying != 0 || len(an.MRR) != 0 || an.Churn.Cancelled != 0 {
		t.Fatalf("after cancel: %+v", an)
	}
}
