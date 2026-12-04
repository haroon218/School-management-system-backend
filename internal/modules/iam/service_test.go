package iam

import (
	"testing"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/rbac"
)

func TestBranchScope(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	tests := []struct {
		name   string
		scopes []*uuid.UUID
		want   int // number of branches; 0 = all branches
	}{
		{"no roles", nil, 0},
		{"tenant-wide role wins", []*uuid.UUID{&a, nil}, 0},
		{"single branch", []*uuid.UUID{&a}, 1},
		{"dedupes", []*uuid.UUID{&a, &b, &a}, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := branchScope(tt.scopes); len(got) != tt.want {
				t.Fatalf("branchScope() = %v, want %d branches", got, tt.want)
			}
		})
	}
}

func TestNormaliseLogin(t *testing.T) {
	if got := normaliseLogin("  Owner@Example.COM "); got != "owner@example.com" {
		t.Fatalf("email not normalised: %q", got)
	}
	if got := normaliseLogin(" +923001234567 "); got != "+923001234567" {
		t.Fatalf("phone not trimmed: %q", got)
	}
}

func TestOpaqueToken(t *testing.T) {
	tok, hash := newOpaqueToken()
	tok2, _ := newOpaqueToken()
	if len(tok) < 40 || tok == tok2 {
		t.Fatalf("weak or repeated token: %q", tok)
	}
	if string(hashToken(tok)) != string(hash) {
		t.Fatal("hash mismatch")
	}
}

func TestRoleCode(t *testing.T) {
	for in, want := range map[string]string{"Exam Officer": "custom_exam_officer", " Head-of Dept. ": "custom_head_of_dept", "!!": ""} {
		if got := roleCode(in); got != want {
			t.Errorf("roleCode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestEnsureSubset(t *testing.T) {
	actor := &auth.Principal{Perms: rbac.NewSet("students.student.view", "iam.user.view")}
	if err := ensureSubset(actor, []rbac.Permission{"students.student.view"}); err != nil {
		t.Fatalf("subset rejected: %v", err)
	}
	if err := ensureSubset(actor, []rbac.Permission{"students.student.view", "fees.invoice.view"}); err == nil {
		t.Fatal("escalation allowed")
	}
}

func TestEnsureBranches(t *testing.T) {
	b1, b2 := uuid.New(), uuid.New()
	scoped := &auth.Principal{BranchIDs: []uuid.UUID{b1}}
	if ensureBranches(scoped, []Assignment{{BranchID: &b1}}) != nil {
		t.Fatal("own branch rejected")
	}
	if ensureBranches(scoped, []Assignment{{BranchID: &b2}}) == nil || ensureBranches(scoped, []Assignment{{}}) == nil {
		t.Fatal("branch-scoped actor granted outside / tenant-wide")
	}
	if ensureBranches(&auth.Principal{}, []Assignment{{}}) != nil {
		t.Fatal("tenant-wide actor rejected")
	}
}

func TestPermissionCatalogExcludesPlatform(t *testing.T) {
	for _, g := range PermissionCatalog() {
		if g.Module == "platform" || len(g.Permissions) == 0 {
			t.Fatalf("bad group %+v", g)
		}
	}
	if _, err := validPermissions([]string{"platform.tenant.view"}); err == nil {
		t.Fatal("platform permission accepted")
	}
	if p, err := validPermissions([]string{"iam.user.view", "iam.user.view"}); err != nil || len(p) != 1 {
		t.Fatalf("dedupe failed: %v %v", p, err)
	}
}
