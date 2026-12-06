package reports

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

type handler struct{ svc *Service }

func serve[T any](w http.ResponseWriter, r *http.Request, fn func(context.Context, *auth.Principal, *uuid.UUID) (T, error)) {
	var branch *uuid.UUID
	if s := r.URL.Query().Get("branch_id"); s != "" {
		id, err := uuid.Parse(s)
		if err != nil {
			httpx.Error(w, r, apperr.BadRequest("invalid_branch_id", "branch_id must be a UUID."))
			return
		}
		branch = &id
	}
	out, err := fn(r.Context(), auth.MustPrincipal(r.Context()), branch)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *handler) admin(w http.ResponseWriter, r *http.Request)      { serve(w, r, h.svc.Admin) }
func (h *handler) accountant(w http.ResponseWriter, r *http.Request) { serve(w, r, h.svc.Accountant) }
func (h *handler) teacher(w http.ResponseWriter, r *http.Request)    { serve(w, r, h.svc.Teacher) }
