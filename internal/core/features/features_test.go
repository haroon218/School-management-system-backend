package features

import (
	"slices"
	"testing"

	"github.com/haroon218/school-management-system-backend/internal/core/rbac"
)

func TestEveryCatalogModuleMapsToAProductModule(t *testing.T) {
	for _, d := range rbac.Catalog {
		if permModule[d.Code] == "" {
			t.Errorf("%s (module %q) has no product module", d.Code, d.Module)
		}
	}
}

func TestEffective(t *testing.T) {
	starter := []string{"M00", "M07", "M08"}
	s := Effective(starter, nil)
	for _, c := range []string{"M00", "M01", "M02", "M03", "M04", "M23", "M07", "M08"} {
		if !s[c] {
			t.Errorf("%s should be on", c)
		}
	}
	if s["M16"] || s["M13"] {
		t.Fatal("library/payroll should be off on starter")
	}
	s = Effective(starter, map[string]bool{"M16": true, "M08": false, "M01": false})
	if !s["M16"] || s["M08"] || !s["M01"] {
		t.Fatalf("overrides: %v", s.Codes())
	}
	if got := Effective([]string{All}, nil).Codes(); len(got) != len(Modules) {
		t.Fatalf("all: %v", got)
	}
}

func TestFilter(t *testing.T) {
	s := Effective([]string{"M07"}, nil)
	got := s.Filter([]rbac.Permission{"fees.invoice.view", "library.catalog.view", "students.student.view", "not.in.catalog"})
	want := []rbac.Permission{"fees.invoice.view", "students.student.view", "not.in.catalog"}
	if !slices.Equal(got, want) {
		t.Fatalf("filter: %v", got)
	}
	if _, ok := ByCode("M16"); !ok {
		t.Fatal("bycode")
	}
}
