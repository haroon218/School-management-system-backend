package admissions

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
	permEnquiry = "admissions.enquiry.manage"
	permView    = "admissions.application.view"
	permManage  = "admissions.application.manage"
	permDecide  = "admissions.application.decide"
	permSetup   = "admissions.setup.manage"
)

// Module wires Admissions (M05, 2.6).
type Module struct {
	Service *Service
	h       *handler
}

// New builds the module.
func New(d deps.Deps, numbers Numbers, students Students, notify Notifier, files Files) *Module {
	svc := &Service{db: d.DB, clock: d.Clock, numbers: numbers, students: students, notify: notify, files: files}
	return &Module{Service: svc, h: &handler{svc: svc}}
}

// PublicRoutes mounts the online application form: /public/admissions/{school}/{branch}.
func (m *Module) PublicRoutes(r chi.Router) {
	r.Route("/public/admissions/{school}/{branch}", func(r chi.Router) {
		r.With(httpx.RateLimit(60, time.Minute)).Get("/", m.h.publicForm)
		r.With(httpx.RateLimit(10, time.Minute)).Post("/applications", m.h.publicApply)
		r.With(httpx.RateLimit(20, time.Minute)).Post("/uploads", m.h.publicUpload)
	})
}

// Routes mounts /admissions.
func (m *Module) Routes(r chi.Router) {
	enquiry := auth.Require(httpx.Error, permEnquiry)
	view := auth.Require(httpx.Error, permView, permManage, permDecide)
	manage := auth.Require(httpx.Error, permManage)
	decide := auth.Require(httpx.Error, permDecide)
	anyAdm := auth.Require(httpx.Error, permEnquiry, permView, permManage, permDecide, permSetup)
	s := m.Service
	r.Route("/admissions", func(r chi.Router) {
		r.With(anyAdm).Get("/summary", m.h.summary)
		r.With(anyAdm).Get("/lookups", m.h.lookups)
		r.With(view).Get("/seats", m.h.seats)
		r.With(auth.Require(httpx.Error, permSetup)).Get("/form", m.h.getForm)
		r.With(auth.Require(httpx.Error, permSetup)).Put("/form", m.h.saveForm)

		r.With(enquiry).Get("/enquiries", m.h.listEnquiries)
		r.With(enquiry).Post("/enquiries", m.h.createEnquiry)
		r.With(enquiry).Get("/enquiries/{id}", m.h.getEnquiry)
		r.With(enquiry).Put("/enquiries/{id}", withID("Enquiry", func(r *http.Request, p *auth.Principal, id uuid.UUID, in enquiryRequest, a audit.Meta) (Enquiry, error) {
			return s.UpdateEnquiry(r.Context(), p, id, in, a)
		}))
		r.With(enquiry).Delete("/enquiries/{id}", m.h.deleteEnquiry)
		r.With(enquiry).Post("/enquiries/{id}/status", withID("Enquiry", func(r *http.Request, p *auth.Principal, id uuid.UUID, in enquiryStatusRequest, a audit.Meta) (Enquiry, error) {
			return s.SetEnquiryStatus(r.Context(), p, id, in, a)
		}))
		r.With(enquiry).Post("/enquiries/{id}/followups", m.h.addFollowup)

		r.With(view).Get("/applications", m.h.listApplications)
		r.With(manage).Post("/applications", m.h.createApplication)
		r.With(view).Get("/applications/{id}", m.h.getApplication)
		r.With(decide).Get("/applications/{id}/sections", m.h.sections)
		r.With(view).Get("/applications/{id}/documents", m.h.listDocuments)
		r.With(manage).Post("/applications/{id}/documents", m.h.addDocument)
		r.With(manage).Delete("/applications/{id}/documents/{docId}", m.h.removeDocument)
		r.With(manage).Put("/applications/{id}", withID("Application", func(r *http.Request, p *auth.Principal, id uuid.UUID, in applicationRequest, a audit.Meta) (Application, error) {
			return s.UpdateApplication(r.Context(), p, id, in, a)
		}))
		r.With(manage).Post("/applications/{id}/test", withID("Application", func(r *http.Request, p *auth.Principal, id uuid.UUID, in testRequest, a audit.Meta) (Application, error) {
			return s.ScheduleTest(r.Context(), p, id, in, a)
		}))
		r.With(manage).Post("/applications/{id}/score", withID("Application", func(r *http.Request, p *auth.Principal, id uuid.UUID, in scoreRequest, a audit.Meta) (Application, error) {
			return s.RecordScore(r.Context(), p, id, in, a)
		}))
		r.With(manage).Post("/applications/{id}/fee", withID("Application", func(r *http.Request, p *auth.Principal, id uuid.UUID, in feeRequest, a audit.Meta) (Application, error) {
			return s.RecordFee(r.Context(), p, id, in, a)
		}))
		r.With(manage).Post("/applications/{id}/withdraw", withID("Application", func(r *http.Request, p *auth.Principal, id uuid.UUID, in withdrawRequest, a audit.Meta) (Application, error) {
			return s.Withdraw(r.Context(), p, id, in, a)
		}))
		r.With(decide).Post("/applications/{id}/decision", withID("Application", func(r *http.Request, p *auth.Principal, id uuid.UUID, in decisionRequest, a audit.Meta) (Application, error) {
			return s.Decide(r.Context(), p, id, in, a)
		}))
		r.With(decide).Post("/applications/{id}/enrol", withID("Application", func(r *http.Request, p *auth.Principal, id uuid.UUID, in enrolRequest, a audit.Meta) (Application, error) {
			return s.Enrol(r.Context(), p, id, in, a)
		}))
	})
}
