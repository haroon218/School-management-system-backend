package documents

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

const (
	permTemplate = "documents.template.manage"
	permView     = "documents.certificate.view"
	permIssue    = "documents.certificate.issue"
	permRevoke   = "documents.certificate.revoke"
)

// Module wires Documents & certificates (M22, 2.7).
type Module struct {
	Service *Service
	h       *handler
}

// New builds the module.
func New(d deps.Deps, numbers Numbers) *Module {
	svc := &Service{db: d.DB, clock: d.Clock, pdf: d.PDF, numbers: numbers, appURL: d.Cfg.AppBaseURL}
	return &Module{Service: svc, h: &handler{svc: svc}}
}

// PublicRoutes mounts certificate verification: /public/verify/{school}/{code}.
func (m *Module) PublicRoutes(r chi.Router) {
	r.With(httpx.RateLimit(30, time.Minute)).Get("/public/verify/{school}/{code}", m.h.verify)
}

// Routes mounts /documents.
func (m *Module) Routes(r chi.Router) {
	design := auth.Require(httpx.Error, permTemplate)
	useTpl := auth.Require(httpx.Error, permTemplate, permIssue)
	view := auth.Require(httpx.Error, permView, permIssue, permRevoke)
	issue := auth.Require(httpx.Error, permIssue)
	s := m.Service
	r.Route("/documents", func(r chi.Router) {
		r.With(useTpl).Get("/variables", m.h.variables)
		r.With(useTpl).Get("/templates", m.h.listTemplates)
		r.With(design).Post("/templates", body(http.StatusCreated, func(r *http.Request, p *auth.Principal, in templateRequest, a audit.Meta) (Template, error) {
			return s.CreateTemplate(r.Context(), p, in, a)
		}))
		r.With(design).Post("/templates/starters", m.h.starters)
		r.With(useTpl).Get("/templates/{id}", m.h.getTemplate)
		r.With(design).Put("/templates/{id}", withID("Template", func(r *http.Request, p *auth.Principal, id uuid.UUID, in templateRequest, a audit.Meta) (Template, error) {
			return s.UpdateTemplate(r.Context(), p, id, in, a)
		}))
		r.With(design).Delete("/templates/{id}", m.h.deleteTemplate)
		r.With(useTpl).Post("/preview", body(http.StatusOK, func(r *http.Request, p *auth.Principal, in previewRequest, _ audit.Meta) (Preview, error) {
			return s.Preview(r.Context(), p, in)
		}))

		r.With(issue).Post("/issue", body(http.StatusCreated, func(r *http.Request, p *auth.Principal, in issueRequest, a audit.Meta) (map[string]any, error) {
			items, err := s.Issue(r.Context(), p, in, a)
			return map[string]any{"items": items}, err
		}))
		r.With(view).Get("/issued", m.h.listIssued)
		r.With(view).Post("/issued/pdf", m.h.bulkPDF)
		r.With(view).Get("/issued/{id}", m.h.getIssued)
		r.With(view).Get("/issued/{id}/pdf", m.h.pdf)
		r.With(auth.Require(httpx.Error, permRevoke)).Post("/issued/{id}/revoke", withID("Certificate", func(r *http.Request, p *auth.Principal, id uuid.UUID, in revokeRequest, a audit.Meta) (Issued, error) {
			return s.Revoke(r.Context(), p, id, in, a)
		}))
	})
}
