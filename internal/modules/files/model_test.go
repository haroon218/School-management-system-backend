package files

import (
	"strings"
	"testing"

	"github.com/haroon218/school-management-system-backend/internal/core/rbac"
)

func TestSafeName(t *testing.T) {
	for in, want := range map[string]string{
		"report.pdf":                      "report.pdf",
		`C:\Users\ali\birth cert.pdf`:     "birth cert.pdf",
		"../../etc/passwd":                "passwd",
		"a\"b<c>.png":                     "abc.png",
		"line\nbreak.jpg":                 "linebreak.jpg",
		"..":                              "file",
		"   ":                             "file",
		strings.Repeat("x", 200) + ".pdf": strings.Repeat("x", 116) + ".pdf",
	} {
		if got := safeName(in); got != want {
			t.Errorf("safeName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOwnerTypes(t *testing.T) {
	for name, ot := range ownerTypes {
		for _, p := range []rbac.Permission{ot.upload, ot.view} {
			if _, ok := rbac.Index(p); !ok {
				t.Errorf("%s: unknown permission %s", name, p)
			}
		}
		for _, m := range ot.mimes {
			if strings.Contains(m, "svg") || strings.Contains(m, "html") {
				t.Errorf("%s allows %s", name, m)
			}
		}
	}
	if len(permsOf(uploadPerm)) == 0 || len(permsOf(viewPerm, uploadPerm)) < len(permsOf(viewPerm)) {
		t.Fatal("route guards")
	}
}
