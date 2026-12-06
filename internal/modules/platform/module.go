package platform

import (
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/core/jobs"
)

// Module wires the platform module.
type Module struct{ h *handler }

// New builds the module. identity (IAM) and setup (School) are adapted in internal/app.
func New(d deps.Deps, identity Identity, setup Setup) *Module {
	svc := &Service{db: d.DB, identity: identity, setup: setup, clock: d.Clock, tokens: d.Tokens}
	jobs.Register(d.Jobs, &expireTrialsWorker{svc: svc})
	jobs.Every(d.Jobs, expireEvery, expireTrialsArgs{})
	return &Module{h: &handler{svc: svc, clock: d.Clock, secureCookie: d.Cfg.CookieSecure}}
}

// PublicRoutes mounts sign-up (rate-limited per IP).
func (m *Module) PublicRoutes(r chi.Router) {
	r.With(httpx.RateLimit(5, time.Minute)).Post("/public/signup", m.h.signup)
	r.With(httpx.RateLimit(60, time.Minute)).Get("/public/slug-available", m.h.slugAvailable)
	// The console's new tab trades a one-time code for a read-only session (5.10, D086).
	r.With(httpx.RateLimit(10, time.Minute)).Post("/impersonation/redeem", m.h.redeem)
}

// Routes mounts the platform console (5.5), behind platform.* permissions — only platform-admin sessions hold them.
func (m *Module) Routes(r chi.Router) {
	view := auth.Require(httpx.Error, "platform.tenant.view")
	r.With(view).Get("/platform/analytics", m.h.analytics)
	r.With(view).Get("/platform/plans", m.h.plans)
	r.With(view).Get("/platform/tenants", m.h.listTenants)
	r.With(view).Get("/platform/tenants/{id}", m.h.tenant)
	r.With(auth.Require(httpx.Error, "platform.tenant.manage")).Post("/platform/tenants/{id}/status", m.h.changeStatus)
	r.With(auth.Require(httpx.Error, "platform.plan.manage")).Put("/platform/tenants/{id}/plan", m.h.changePlan)
	r.With(auth.Require(httpx.Error, "platform.plan.manage")).Put("/platform/tenants/{id}/modules/{code}", m.h.setModule)
	ann := auth.Require(httpx.Error, "platform.announcement.manage")
	r.With(ann).Get("/platform/announcements", m.h.announcements)
	r.With(ann).Post("/platform/announcements", m.h.createAnnouncement)
	r.With(ann).Put("/platform/announcements/{id}", m.h.updateAnnouncement)
	r.With(ann).Post("/platform/announcements/{id}/archive", m.h.archiveAnnouncement)
	// School side: any signed-in session; the audience decides who sees what (families see none).
	r.Get("/platform-announcements", m.h.notices)
	r.Post("/platform-announcements/{id}/dismiss", m.h.dismissNotice)
	imp := auth.Require(httpx.Error, "platform.impersonate")
	r.With(imp).Get("/platform/tenants/{id}/members", m.h.members)
	r.With(imp).Post("/platform/tenants/{id}/impersonate", m.h.impersonate)
	// Any impersonation session may end itself (the only write it can make).
	r.Post("/impersonation/end", m.h.endImpersonation)
	// Support tickets (5.11, D087): schools raise them, the console triages and replies.
	sup := auth.Require(httpx.Error, "school.support.contact")
	r.With(sup).Get("/support/tickets", m.h.schoolTickets)
	r.With(sup).Post("/support/tickets", m.h.openTicket)
	r.With(sup).Get("/support/tickets/{id}", m.h.schoolTicket)
	r.With(sup).Post("/support/tickets/{id}/messages", m.h.schoolReply)
	r.With(sup).Post("/support/tickets/{id}/resolve", m.h.resolveTicket)
	desk := auth.Require(httpx.Error, "platform.support.manage")
	r.With(desk).Get("/platform/support/tickets", m.h.supportInbox)
	r.With(desk).Get("/platform/support/tickets/{id}", m.h.supportTicket)
	r.With(desk).Post("/platform/support/tickets/{id}/messages", m.h.supportReply)
	r.With(desk).Put("/platform/support/tickets/{id}", m.h.triageTicket)
}
