package learning

import (
	"github.com/go-chi/chi/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

// Module wires homework, study materials, quizzes, syllabi and lesson plans (M11).
type Module struct {
	Service *Service
	h       *handler
}

// New builds the module; files comes from Files (adapted in internal/app).
func New(d deps.Deps, files Files) *Module {
	svc := &Service{db: d.DB, clock: d.Clock, files: files}
	return &Module{Service: svc, h: &handler{svc: svc}}
}

// PublicRoutes: none.
func (m *Module) PublicRoutes(chi.Router) {}

// Routes mounts /homework and the family endpoints under /my/homework. Family endpoints need no permission: the
// service only shows the children the signed-in guardian is linked to.
func (m *Module) Routes(r chi.Router) {
	view := auth.Require(httpx.Error, permView, permAssign, permManage)
	edit := auth.Require(httpx.Error, permAssign, permManage)
	r.Route("/homework", func(r chi.Router) {
		r.With(view).Get("/", m.h.list)
		r.With(edit).Post("/", m.h.create)
		r.With(edit).Get("/lookups", m.h.targets)
		r.With(view).Get("/{id}", m.h.get)
		r.With(edit).Put("/{id}", m.h.update)
		r.With(edit).Delete("/{id}", m.h.remove)
		r.With(edit).Post("/{id}/publish", m.h.publish)
		r.With(view).Get("/{id}/submissions", m.h.roster)
		r.With(edit).Put("/{id}/submissions/{studentID}", m.h.review)
		r.With(view).Get("/{id}/files/{fileID}", m.h.file)
	})
	r.Get("/my/homework", m.h.myList)
	r.Get("/my/homework/children", m.h.children)
	r.Get("/my/homework/{id}", m.h.myGet)
	r.Post("/my/homework/{id}/uploads", m.h.myUpload)
	r.Post("/my/homework/{id}/submission", m.h.mySubmit)
	r.Get("/my/homework/{id}/files/{fileID}", m.h.myFile)

	// Study materials and quizzes (D057).
	cview := auth.Require(httpx.Error, permContentView, permContentAssign, permContentManage)
	cedit := auth.Require(httpx.Error, permContentAssign, permContentManage)
	r.With(cedit).Get("/learning/lookups", m.h.contentTargets)
	r.Route("/materials", func(r chi.Router) {
		r.With(cview).Get("/", m.h.materials)
		r.With(cedit).Post("/", m.h.createMaterial)
		r.With(cview).Get("/{id}", m.h.material)
		r.With(cedit).Put("/{id}", m.h.updateMaterial)
		r.With(cedit).Delete("/{id}", m.h.deleteMaterial)
		r.With(cview).Get("/{id}/file", m.h.materialFile)
	})
	r.Route("/quizzes", func(r chi.Router) {
		r.With(cview).Get("/", m.h.quizzes)
		r.With(cedit).Post("/", m.h.createQuiz)
		r.With(cview).Get("/{id}", m.h.quiz)
		r.With(cedit).Put("/{id}", m.h.updateQuiz)
		r.With(cedit).Delete("/{id}", m.h.deleteQuiz)
		r.With(cedit).Post("/{id}/publish", m.h.publishQuiz)
		r.With(cview).Get("/{id}/results", m.h.quizRoster)
		r.With(cview).Get("/{id}/results/{studentID}", m.h.studentAttempts)
	})
	r.Get("/my/materials", m.h.myMaterials)
	r.Get("/my/materials/{id}/file", m.h.myMaterialFile)
	r.Get("/my/quizzes", m.h.myQuizzes)
	r.Get("/my/quizzes/{id}", m.h.myQuiz)
	r.Post("/my/quizzes/{id}/attempts", m.h.startAttempt)
	r.Put("/my/quizzes/{id}/attempts/{attemptID}", m.h.saveAttempt)

	// Syllabus and lesson plans (D058).
	pview := auth.Require(httpx.Error, permPlanView, permPlanAssign, permPlanManage)
	pedit := auth.Require(httpx.Error, permPlanAssign, permPlanManage)
	r.Route("/syllabus", func(r chi.Router) {
		r.With(pview).Get("/", m.h.syllabus)
		r.With(pview).Get("/coverage", m.h.coverage)
		r.With(pedit).Post("/units", m.h.createUnit)
		r.With(pedit).Put("/units/{id}", m.h.updateUnit)
		r.With(pedit).Delete("/units/{id}", m.h.deleteUnit)
		r.With(pedit).Put("/order", m.h.orderUnits)
		r.With(pedit).Post("/copy", m.h.copySyllabus)
	})
	r.Route("/lesson-plans", func(r chi.Router) {
		r.With(pview).Get("/", m.h.plans)
		r.With(pedit).Post("/", m.h.createPlan)
		r.With(pedit).Get("/lookups", m.h.planTargets)
		r.With(pview).Get("/{id}", m.h.plan)
		r.With(pedit).Put("/{id}", m.h.updatePlan)
		r.With(pedit).Delete("/{id}", m.h.deletePlan)
		r.With(pedit).Put("/{id}/status", m.h.planStatus)
	})
}
