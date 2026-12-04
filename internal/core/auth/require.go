package auth

import (
	"net/http"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/rbac"
)

// Require returns middleware that allows the request only if the principal holds ANY of perms.
// Use it on every non-public route: r.With(auth.Require(onErr, "fees.invoice.create")).Post(...)
func Require(onErr func(http.ResponseWriter, *http.Request, error), perms ...rbac.Permission) func(http.Handler) http.Handler {
	for _, p := range perms {
		if _, ok := rbac.Index(p); !ok {
			panic("auth.Require: unknown permission " + string(p)) // fail fast at startup
		}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p := PrincipalFrom(r.Context())
			if p == nil {
				onErr(w, r, apperr.Unauthenticated("unauthenticated", "Authentication required."))
				return
			}
			for _, perm := range perms {
				if p.Can(perm) {
					next.ServeHTTP(w, r)
					return
				}
			}
			onErr(w, r, apperr.Forbidden())
		})
	}
}
