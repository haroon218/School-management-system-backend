package rbac

import (
	"strings"
	"testing"
)

func TestRoleTemplates(t *testing.T) {
	seen := map[string]bool{}
	for _, tpl := range RoleTemplates() {
		if seen[tpl.Code] {
			t.Fatalf("duplicate role code %q", tpl.Code)
		}
		seen[tpl.Code] = true
		perms := map[Permission]bool{}
		for _, p := range tpl.Permissions {
			if _, ok := Index(p); !ok {
				t.Errorf("%s: unknown permission %q", tpl.Code, p)
			}
			if strings.HasPrefix(string(p), "platform.") {
				t.Errorf("%s: tenant role must not hold platform permission %q", tpl.Code, p)
			}
			if perms[p] {
				t.Errorf("%s: duplicate permission %q", tpl.Code, p)
			}
			perms[p] = true
		}
	}
	for _, code := range []string{RoleOwner, RolePrincipal, RoleTeacher, RoleParent, RoleStudent} {
		if !seen[code] {
			t.Errorf("missing system role %q", code)
		}
	}
}

func TestOwnerHasEveryTenantPermission(t *testing.T) {
	var owner, principal RoleTemplate
	for _, tpl := range RoleTemplates() {
		switch tpl.Code {
		case RoleOwner:
			owner = tpl
		case RolePrincipal:
			principal = tpl
		}
	}
	set := NewSet(owner.Permissions...)
	for _, d := range Catalog {
		if d.Module != "platform" && !d.Deprecated && !set.Has(d.Code) {
			t.Errorf("owner is missing %q", d.Code)
		}
	}
	if NewSet(principal.Permissions...).Has("school.subscription.manage") {
		t.Error("principal must not manage the subscription")
	}
}

func TestSetCodes(t *testing.T) {
	s := NewSet("iam.user.view", "fees.invoice.view")
	got := s.Codes()
	if len(got) != 2 || !s.Has(got[0]) || !s.Has(got[1]) {
		t.Fatalf("Codes() = %v", got)
	}
}
