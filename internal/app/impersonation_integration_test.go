//go:build integration

package app

import (
	"net/http"
	"strings"
	"testing"
)

func TestImpersonation(t *testing.T) {
	a := newTestAPI(t)
	owner, tenant := a.signup("imp-school", "owner@imp.test")
	admin := a.platformAdmin("pat@imp.test")
	path := "/platform/tenants/" + tenant.String()

	var members []struct {
		MembershipID string `json:"membership_id"`
		Name         string
		UserType     string `json:"user_type"`
	}
	expect(t, a.do("GET", path+"/members", admin, nil, &members), 200, "members")
	if len(members) != 1 || members[0].UserType != "owner" {
		t.Fatalf("members: %+v", members)
	}
	// Schools can't start one; a reason is required.
	expect(t, a.do("POST", path+"/impersonate", owner, map[string]any{"reason": "x"}, nil), 403, "school")
	expect(t, a.do("POST", path+"/impersonate", admin, map[string]any{"reason": " "}, nil), http.StatusUnprocessableEntity, "reason")

	var code struct {
		Code     string
		UserName string `json:"user_name"`
		Minutes  int
	}
	expect(t, a.do("POST", path+"/impersonate", admin, map[string]any{"reason": "Ticket 4411: fee report totals", "minutes": 15}, &code), http.StatusCreated, "start")
	if code.Code == "" || code.UserName != "Owner imp-school" || code.Minutes != 15 {
		t.Fatalf("code: %+v", code)
	}

	var tok struct {
		AccessToken string `json:"access_token"`
	}
	expect(t, a.do("POST", "/impersonation/redeem", "", map[string]string{"code": code.Code}, &tok), 200, "redeem")
	// Single use.
	rec := a.do("POST", "/impersonation/redeem", "", map[string]string{"code": code.Code}, nil)
	expect(t, rec, http.StatusUnauthorized, "reuse")
	if !strings.Contains(rec.Body.String(), "invalid_code") {
		t.Fatalf("reuse: %s", rec.Body)
	}

	// Reads work as the owner; writes don't, not even switching school or signing out.
	var me struct {
		FullName      string `json:"full_name"`
		Tenant        struct{ ID string }
		Impersonation *struct {
			By     string
			EndsAt string `json:"ends_at"`
		}
	}
	expect(t, a.do("GET", "/me", tok.AccessToken, nil, &me), 200, "me")
	if me.FullName != "Owner imp-school" || me.Tenant.ID != tenant.String() || me.Impersonation == nil || me.Impersonation.By != "Pat Platform" {
		t.Fatalf("me: %+v", me)
	}
	expect(t, a.do("GET", "/students", tok.AccessToken, nil, nil), 200, "read")
	rec = a.do("POST", "/students", tok.AccessToken, map[string]any{"first_name": "X"}, nil)
	expect(t, rec, http.StatusForbidden, "write")
	if !strings.Contains(rec.Body.String(), "impersonation_read_only") {
		t.Fatalf("write: %s", rec.Body)
	}
	expect(t, a.do("POST", "/auth/switch-tenant", tok.AccessToken, map[string]any{"tenant_id": tenant.String()}, nil), http.StatusForbidden, "switch")
	expect(t, a.do("POST", "/impersonation/end", owner, nil, nil), http.StatusUnprocessableEntity, "end without impersonating")
	expect(t, a.do("POST", "/impersonation/end", tok.AccessToken, nil, nil), http.StatusNoContent, "end")

	// The console's school page shows the session; the school's audit log has it.
	var d struct {
		Impersonations []struct {
			By, As, Reason string
			Minutes        int
			StartedAt      *string `json:"started_at"`
			EndedAt        *string `json:"ended_at"`
		}
	}
	expect(t, a.do("GET", path, admin, nil, &d), 200, "detail")
	if len(d.Impersonations) != 1 {
		t.Fatalf("history: %+v", d.Impersonations)
	}
	if e := d.Impersonations[0]; e.By != "Pat Platform" || e.As != "Owner imp-school" || e.Minutes != 15 || e.StartedAt == nil || e.EndedAt == nil {
		t.Fatalf("event: %+v", e)
	}
	var logs []struct{ Action string }
	expect(t, a.do("GET", "/audit-logs?action=platform.impersonate", owner, nil, &logs), 200, "audit")
	if len(logs) != 1 {
		t.Fatalf("audit: %+v", logs)
	}
}
