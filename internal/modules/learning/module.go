package learning

import (
	"github.com/go-chi/chi/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

// Module wires homework (M11).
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
}
