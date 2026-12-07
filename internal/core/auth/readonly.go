package auth

import (
	"net/http"
	"strings"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
)

// ErrReadOnly is returned for writes by a read-only (suspended school) session.
var ErrReadOnly = apperr.ForbiddenCode("tenant_read_only",
	"This school's account is suspended, so it is read-only. Contact EDVORA support to restore it.")

// ErrImpersonationReadOnly is returned for writes from an impersonation session (D086).
var ErrImpersonationReadOnly = apperr.ForbiddenCode("impersonation_read_only",
	"You're viewing this school as one of its users, which is read-only.")

// ImpersonationEndPath is the one write an impersonation session may make.
const ImpersonationEndPath = "/api/v1/impersonation/end"

// ReadOnlyGuard refuses writes (anything but GET, HEAD and OPTIONS) from read-only sessions, except on
// paths starting with one of allow (signing out, switching school, marking notifications read). Impersonation
// sessions may only end themselves: the allow list doesn't apply to them. Mount after Authenticate.
func ReadOnlyGuard(onErr func(http.ResponseWriter, *http.Request, error), allow ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p := PrincipalFrom(r.Context())
			switch {
			case p == nil || safeMethod(r.Method):
			case p.Impersonator != nil:
				if r.URL.Path != ImpersonationEndPath {
					onErr(w, r, ErrImpersonationReadOnly)
					return
				}
			case p.ReadOnly && !allowed(r.URL.Path, allow):
				onErr(w, r, ErrReadOnly)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func safeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

func allowed(path string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}
