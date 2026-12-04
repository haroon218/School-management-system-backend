package fees

import (
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

type handler struct{ svc *Service }

type ctxFn[T any] func(context.Context, *auth.Principal, audit.Meta) (T, error)

func respond[T any](w http.ResponseWriter, r *http.Request, status int, fn ctxFn[T]) {
	out, err := fn(r.Context(), auth.MustPrincipal(r.Context()), audit.MetaFrom(r))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	if status == http.StatusNoContent {
		httpx.NoContent(w)
		return
	}
	httpx.JSON(w, status, out)
}

// body decodes + validates Req, then responds with fn(req).
func body[Req, T any](w http.ResponseWriter, r *http.Request, status int, fn func(context.Context, *auth.Principal, Req, audit.Meta) (T, error)) {
	var req Req
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	respond(w, r, status, func(ctx context.Context, p *auth.Principal, m audit.Meta) (T, error) { return fn(ctx, p, req, m) })
}

func pathID(r *http.Request, what string) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return uuid.Nil, apperr.NotFound(what)
	}
	return id, nil
}

// withID parses {id} and responds with fn(id).
func withID[T any](w http.ResponseWriter, r *http.Request, what string, status int, fn func(context.Context, *auth.Principal, uuid.UUID, audit.Meta) (T, error)) {
	id, err := pathID(r, what)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	respond(w, r, status, func(ctx context.Context, p *auth.Principal, m audit.Meta) (T, error) { return fn(ctx, p, id, m) })
}

// withIDBody parses {id} and the body and responds with fn(id, req).
func withIDBody[Req, T any](w http.ResponseWriter, r *http.Request, what string, status int, fn func(context.Context, *auth.Principal, uuid.UUID, Req, audit.Meta) (T, error)) {
	id, err := pathID(r, what)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	body(w, r, status, func(ctx context.Context, p *auth.Principal, req Req, m audit.Meta) (T, error) {
		return fn(ctx, p, id, req, m)
	})
}

func noValue(err error) (struct{}, error) { return struct{}{}, err }

func queryUUID(r *http.Request, key string) (*uuid.UUID, error) {
	s := r.URL.Query().Get(key)
	if s == "" {
		return nil, nil
	}
	id, err := uuid.Parse(s)
	if err != nil {
		return nil, apperr.BadRequest("invalid_"+key, key+" must be a UUID.")
	}
	return &id, nil
}

// ── Fee heads ────────────────────────────────────────────────────────────

func (h *handler) listHeads(w http.ResponseWriter, r *http.Request) {
	respond(w, r, http.StatusOK, func(ctx context.Context, p *auth.Principal, _ audit.Meta) ([]FeeHead, error) {
		return h.svc.ListHeads(ctx, p)
	})
}

func (h *handler) createHead(w http.ResponseWriter, r *http.Request) {
	body(w, r, http.StatusCreated, func(ctx context.Context, p *auth.Principal, in feeHeadRequest, m audit.Meta) (FeeHead, error) {
		return h.svc.SaveHead(ctx, p, nil, in, m)
	})
}

func (h *handler) seedHeads(w http.ResponseWriter, r *http.Request) {
	respond(w, r, http.StatusOK, func(ctx context.Context, p *auth.Principal, m audit.Meta) ([]FeeHead, error) {
		return h.svc.SeedDefaultHeads(ctx, p, m)
	})
}

func (h *handler) updateHead(w http.ResponseWriter, r *http.Request) {
	withIDBody(w, r, "Fee head", http.StatusOK, func(ctx context.Context, p *auth.Principal, id uuid.UUID, in feeHeadRequest, m audit.Meta) (FeeHead, error) {
		return h.svc.SaveHead(ctx, p, &id, in, m)
	})
}

func (h *handler) deleteHead(w http.ResponseWriter, r *http.Request) {
	withID(w, r, "Fee head", http.StatusNoContent, func(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (struct{}, error) {
		return noValue(h.svc.DeleteHead(ctx, p, id, m))
	})
}

// ── Structures ───────────────────────────────────────────────────────────

func (h *handler) listStructures(w http.ResponseWriter, r *http.Request) {
	var f StructureFilter
	var err error
	for key, dst := range map[string]**uuid.UUID{"branch_id": &f.BranchID, "academic_year_id": &f.AcademicYearID, "class_id": &f.ClassID} {
		if *dst, err = queryUUID(r, key); err != nil {
			httpx.Error(w, r, err)
			return
		}
	}
	respond(w, r, http.StatusOK, func(ctx context.Context, p *auth.Principal, _ audit.Meta) ([]StructureSummary, error) {
		return h.svc.ListStructures(ctx, p, f)
	})
}

func (h *handler) createStructure(w http.ResponseWriter, r *http.Request) {
	body(w, r, http.StatusCreated, h.svc.CreateStructure)
}

func (h *handler) getStructure(w http.ResponseWriter, r *http.Request) {
	withID(w, r, "Fee structure", http.StatusOK, func(ctx context.Context, p *auth.Principal, id uuid.UUID, _ audit.Meta) (Structure, error) {
		return h.svc.GetStructure(ctx, p, id)
	})
}

func (h *handler) updateStructure(w http.ResponseWriter, r *http.Request) {
	withIDBody(w, r, "Fee structure", http.StatusOK, h.svc.UpdateStructure)
}

func (h *handler) replaceLines(w http.ResponseWriter, r *http.Request) {
	withIDBody(w, r, "Fee structure", http.StatusOK, h.svc.ReplaceLines)
}

func (h *handler) deleteStructure(w http.ResponseWriter, r *http.Request) {
	withID(w, r, "Fee structure", http.StatusNoContent, func(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (struct{}, error) {
		return noValue(h.svc.DeleteStructure(ctx, p, id, m))
	})
}

// ── Installment plans ────────────────────────────────────────────────────

func (h *handler) createPlan(w http.ResponseWriter, r *http.Request) {
	withIDBody(w, r, "Fee structure", http.StatusCreated, func(ctx context.Context, p *auth.Principal, id uuid.UUID, in planRequest, m audit.Meta) (Plan, error) {
		return h.svc.SavePlan(ctx, p, &id, nil, in, m)
	})
}

func (h *handler) updatePlan(w http.ResponseWriter, r *http.Request) {
	withIDBody(w, r, "Installment plan", http.StatusOK, func(ctx context.Context, p *auth.Principal, id uuid.UUID, in planRequest, m audit.Meta) (Plan, error) {
		return h.svc.SavePlan(ctx, p, nil, &id, in, m)
	})
}

func (h *handler) deletePlan(w http.ResponseWriter, r *http.Request) {
	withID(w, r, "Installment plan", http.StatusNoContent, func(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (struct{}, error) {
		return noValue(h.svc.DeletePlan(ctx, p, id, m))
	})
}
