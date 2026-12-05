package activities

import (
	"github.com/go-chi/chi/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

// Module wires clubs and activities (M15).
type Module struct {
	Service *Service
	h       *handler
}

// New builds the module: fees bills activity fees, notify asks guardians for event consent and files stores event
// photos (all adapted in internal/app).
func New(d deps.Deps, fees Fees, notify Notifier, files Files) *Module {
	svc := &Service{db: d.DB, clock: d.Clock, fees: fees, notify: notify, files: files}
	return &Module{Service: svc, h: &handler{svc: svc}}
}

// PublicRoutes: none.
func (m *Module) PublicRoutes(chi.Router) {}

// Routes mounts /activities and the family /my/activities.
func (m *Module) Routes(r chi.Router) {
	view := auth.Require(httpx.Error, permView, permManage, permMembers, permEvents)
	manage := auth.Require(httpx.Error, permManage)
	// The service checks that a members.manage holder is in charge of the activity.
	members := auth.Require(httpx.Error, permManage, permMembers)
	student := auth.Require(httpx.Error, permView, permManage, permMembers, "students.student.view")
	r.Route("/activities", func(r chi.Router) {
		r.With(view).Get("/", m.h.list)
		r.With(manage).Post("/", m.h.create)
		r.With(student).Get("/students/{studentID}", m.h.studentActivities)
		r.With(members).Put("/members/{id}", m.h.setRole)
		r.With(members).Post("/members/{id}/leave", m.h.leave)
		r.With(members).Delete("/members/{id}", m.h.removeMember)
		r.With(view).Get("/{id}", m.h.get)
		r.With(manage).Put("/{id}", m.h.update)
		r.With(manage).Delete("/{id}", m.h.delete)
		r.With(manage).Post("/{id}/archive", m.h.setArchived(true))
		r.With(manage).Post("/{id}/restore", m.h.setArchived(false))
		r.With(view).Get("/{id}/members", m.h.members)
		r.With(members).Post("/{id}/members", m.h.join)
	})
	r.Get("/my/activities", m.h.myActivities)

	// Events (D068): anyone who sees activities sees events; the service checks organisers.
	events := auth.Require(httpx.Error, permEvents, permManage, permMembers)
	r.Route("/events", func(r chi.Router) {
		r.With(view).Get("/", m.h.events)
		r.With(auth.Require(httpx.Error, permEvents)).Post("/", m.h.createEvent)
		r.With(events).Put("/participants/{id}", m.h.setParticipantRole)
		r.With(events).Delete("/participants/{id}", m.h.removeParticipant)
		r.With(events).Post("/participants/{id}/consent", m.h.recordConsent)
		r.With(events).Delete("/expenses/{id}", m.h.deleteExpense)
		r.With(events).Put("/photos/{id}", m.h.updatePhoto)
		r.With(events).Delete("/photos/{id}", m.h.deletePhoto)
		r.With(view).Get("/{id}", m.h.event)
		r.With(events).Put("/{id}", m.h.updateEvent)
		r.With(events).Delete("/{id}", m.h.deleteEvent)
		r.With(events).Post("/{id}/status", m.h.setEventStatus)
		r.With(view).Get("/{id}/participants", m.h.participants)
		r.With(events).Post("/{id}/participants", m.h.addParticipants)
		r.With(events).Post("/{id}/consent/request", m.h.requestConsent)
		r.With(view).Get("/{id}/expenses", m.h.expenses)
		r.With(events).Post("/{id}/expenses", m.h.addExpense)
		r.With(view).Get("/{id}/photos", m.h.photos)
		r.With(events).Post("/{id}/photos/upload", m.h.photoUpload)
		r.With(events).Post("/{id}/photos", m.h.addPhoto)
	})
	// Achievements and house points (D069).
	seeHonours := auth.Require(httpx.Error, permView, permManage, permMembers, permEvents, permAchievements, permHouses,
		"students.student.view")
	achieve := auth.Require(httpx.Error, permAchievements)
	r.With(seeHonours).Get("/achievements", m.h.achievements)
	r.With(achieve).Post("/achievements", m.h.createAchievement)
	r.With(achieve).Put("/achievements/{id}", m.h.updateAchievement)
	r.With(achieve).Delete("/achievements/{id}", m.h.deleteAchievement)
	r.Get("/my/achievements", m.h.myAchievements)
	r.With(seeHonours).Get("/house-points/standings", m.h.standings)
	r.With(seeHonours).Get("/house-points", m.h.pointsLog)
	r.With(auth.Require(httpx.Error, permHouses)).Post("/house-points", m.h.awardPoints)
	r.With(auth.Require(httpx.Error, permHouses, permManage)).Delete("/house-points/{id}", m.h.removePoints)

	r.Get("/my/events", m.h.myEvents)
	r.Post("/my/events/{id}/consent", m.h.myConsent)
	r.Get("/my/events/{id}/photos", m.h.myPhotos)
}
