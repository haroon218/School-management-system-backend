package comms

import (
	"github.com/go-chi/chi/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/core/jobs"
)

// Module wires Communication (M12, 2.5).
type Module struct {
	Service *Service
	h       *handler
}

// New builds the module.
func New(d deps.Deps) *Module {
	svc := &Service{db: d.DB, clock: d.Clock, jobs: d.Jobs, mailer: d.Mailer, sms: d.SMS, store: d.Storage}
	jobs.Register(d.Jobs, &deliverWorker{svc: svc})
	jobs.Register(d.Jobs, &publishWorker{svc: svc})
	return &Module{Service: svc, h: &handler{svc: svc}}
}

// PublicRoutes: none.
func (m *Module) PublicRoutes(chi.Router) {}

// Routes mounts /announcements, /my/notices, /my/notifications, /my/threads, /notification-templates and
// /notification-deliveries. The /my routes need only a session: everyone sees what was sent to them.
func (m *Module) Routes(r chi.Router) {
	view := auth.Require(httpx.Error, permView, permManage)
	manage := auth.Require(httpx.Error, permManage)
	r.Route("/announcements", func(r chi.Router) {
		r.With(view).Get("/", m.h.list)
		r.With(manage).Post("/", m.h.create)
		r.With(manage).Get("/lookups", m.h.lookups)
		r.With(manage).Post("/audience-count", m.h.countAudience)
		r.With(view).Get("/{id}", m.h.get)
		r.With(manage).Put("/{id}", m.h.update)
		r.With(manage).Delete("/{id}", m.h.delete)
		r.With(manage).Post("/{id}/publish", m.h.publish)
		r.With(manage).Post("/{id}/archive", m.h.archive)
		r.With(view).Get("/{id}/receipts", m.h.receipts)
	})
	r.Route("/my", func(r chi.Router) {
		r.Get("/notices", m.h.feed)
		r.Get("/notices/{id}", m.h.feedItem)
		r.Post("/notices/{id}/acknowledge", m.h.acknowledge)
		r.Get("/notices/{id}/attachments/{fileId}", m.h.attachment)
		r.Get("/notifications", m.h.inbox)
		r.Get("/notifications/unread", m.h.unread)
		r.Post("/notifications/read-all", m.h.readAll)
		r.Post("/notifications/{id}/read", m.h.readNotification)
		r.Get("/threads", m.h.myThreads)
		r.Post("/threads", m.h.startThread)
		r.Get("/threads/recipients", m.h.threadRecipients)
		r.Get("/threads/{id}", m.h.getThread)
		r.Get("/threads/{id}/messages", m.h.olderMessages)
		r.Post("/threads/{id}/messages", m.h.reply)
	})
	tpl := auth.Require(httpx.Error, "comms.template.manage")
	r.With(tpl).Get("/notification-templates", m.h.templates)
	r.With(tpl).Put("/notification-templates", m.h.saveTemplate)
	r.With(tpl).Delete("/notification-templates", m.h.resetTemplate)
	logs := auth.Require(httpx.Error, "comms.delivery.view")
	r.With(logs).Get("/notification-deliveries", m.h.deliveries)
	r.With(logs).Get("/notification-deliveries/stats", m.h.deliveryStats)
}
