//go:build integration

package app

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestFeatureFlags(t *testing.T) {
	a := newTestAPI(t)
	tok, tenant := a.signup("flags-school", "owner@flags.test")
	login := func() string {
		var res struct {
			AccessToken string `json:"access_token"`
		}
		expect(t, a.do("POST", "/auth/login", "", map[string]string{"login": "owner@flags.test", "password": "correct-horse-1"}, &res), 200, "login")
		return res.AccessToken
	}
	type me struct {
		Tenant      struct{ Modules []string }
		Permissions []string
	}
	var m me
	// A trial opens every module.
	expect(t, a.do("GET", "/me", tok, nil, &m), 200, "me")
	if len(m.Tenant.Modules) != 25 || !slices.Contains(m.Permissions, "library.catalog.view") {
		t.Fatalf("trial modules: %v", m.Tenant.Modules)
	}
	expect(t, a.do("GET", "/library/books", tok, nil, nil), 200, "library on")

	admin := a.platformAdmin("pat@platform.test")
	path := "/platform/tenants/" + tenant.String()
	var d struct {
		Modules []struct {
			Code          string
			Core, Enabled bool
			InPlan        bool `json:"in_plan"`
			Override      *struct {
				Enabled bool
				Reason  *string
				By      *string `json:"set_by"`
			}
		}
	}
	// Core modules can't be switched off; unknown modules are 404.
	rec := a.do("PUT", path+"/modules/M04", admin, map[string]any{"enabled": false}, nil)
	expect(t, rec, http.StatusUnprocessableEntity, "core")
	if !strings.Contains(rec.Body.String(), "core_module") {
		t.Fatalf("core: %s", rec.Body)
	}
	expect(t, a.do("PUT", path+"/modules/M99", admin, map[string]any{"enabled": false}, nil), 404, "unknown")
	// A school can't hold the console route.
	expect(t, a.do("PUT", path+"/modules/M16", tok, map[string]any{"enabled": false}, nil), 403, "school owner")

	expect(t, a.do("PUT", path+"/modules/M16", admin, map[string]any{"enabled": false, "reason": "Not in contract"}, &d), 200, "off")
	lib := d.Modules[16]
	if lib.Code != "M16" || lib.Enabled || !lib.InPlan || lib.Override == nil || lib.Override.Enabled ||
		*lib.Override.Reason != "Not in contract" || *lib.Override.By != "Pat Platform" {
		t.Fatalf("library off: %+v", lib)
	}

	// New sessions lose the module's permissions and routes.
	tok = login()
	expect(t, a.do("GET", "/me", tok, nil, &m), 200, "me after")
	if slices.Contains(m.Tenant.Modules, "M16") || slices.ContainsFunc(m.Permissions, func(p string) bool { return strings.HasPrefix(p, "library.") }) {
		t.Fatalf("library still on: %v", m.Tenant.Modules)
	}
	expect(t, a.do("GET", "/library/books", tok, nil, nil), 403, "library off")

	// Handing it back to the plan restores it.
	expect(t, a.do("PUT", path+"/modules/M16", admin, map[string]any{"enabled": nil}, &d), 200, "reset")
	if !d.Modules[16].Enabled || d.Modules[16].Override != nil {
		t.Fatalf("reset: %+v", d.Modules[16])
	}
	expect(t, a.do("GET", "/library/books", login(), nil, nil), 200, "library back")

	// On Starter (no library), an override switches it on.
	expect(t, a.do("PUT", path+"/plan", admin, map[string]any{"plan_code": "starter", "billing_cycle": "monthly"}, &d), 200, "starter")
	if d.Modules[16].InPlan || d.Modules[16].Enabled || !d.Modules[7].Enabled {
		t.Fatalf("starter modules: %+v %+v", d.Modules[16], d.Modules[7])
	}
	expect(t, a.do("GET", "/library/books", login(), nil, nil), 403, "starter library")
	expect(t, a.do("PUT", path+"/modules/M16", admin, map[string]any{"enabled": true}, &d), 200, "on")
	expect(t, a.do("GET", "/library/books", login(), nil, nil), 200, "library add-on")
}
