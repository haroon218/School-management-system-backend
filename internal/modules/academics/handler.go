package academics

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

type handler struct{ svc *Service }

func pathID(r *http.Request, entity string) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return uuid.Nil, apperr.NotFound(entity)
	}
	return id, nil
}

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

func respond(w http.ResponseWriter, r *http.Request, status int, v any, err error) {
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, status, v)
}

func noContent(w http.ResponseWriter, r *http.Request, err error) {
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}

// create decodes a request and calls fn, answering 201.
func create[Req, Res any](w http.ResponseWriter, r *http.Request, fn func(*auth.Principal, Req, audit.Meta) (Res, error)) {
	var req Req
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := fn(auth.MustPrincipal(r.Context()), req, audit.MetaFrom(r))
	respond(w, r, http.StatusCreated, out, err)
}

// update decodes a request for the {id} resource and calls fn, answering 200.
func update[Req, Res any](w http.ResponseWriter, r *http.Request, entity string, fn func(*auth.Principal, uuid.UUID, Req, audit.Meta) (Res, error)) {
	id, err := pathID(r, entity)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req Req
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := fn(auth.MustPrincipal(r.Context()), id, req, audit.MetaFrom(r))
	respond(w, r, http.StatusOK, out, err)
}

// remove deletes the {id} resource, answering 204.
func remove(w http.ResponseWriter, r *http.Request, entity string, fn func(*auth.Principal, uuid.UUID, audit.Meta) error) {
	id, err := pathID(r, entity)
	if err == nil {
		err = fn(auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	noContent(w, r, err)
}

func (h *handler) routes(r chi.Router, view, manage, assign func(http.Handler) http.Handler) {
	ctx := func(r *http.Request) *auth.Principal { return auth.MustPrincipal(r.Context()) }

	r.Route("/class-levels", func(r chi.Router) {
		r.With(view).Get("/", func(w http.ResponseWriter, r *http.Request) {
			out, err := h.svc.ListLevels(r.Context(), ctx(r))
			respond(w, r, http.StatusOK, out, err)
		})
		r.With(manage).Post("/", func(w http.ResponseWriter, r *http.Request) {
			create(w, r, func(p *auth.Principal, in levelRequest, m audit.Meta) (LevelResponse, error) {
				return h.svc.CreateLevel(r.Context(), p, in, m)
			})
		})
		r.With(manage).Put("/{id}", func(w http.ResponseWriter, r *http.Request) {
			update(w, r, "Class level", func(p *auth.Principal, id uuid.UUID, in levelRequest, m audit.Meta) (LevelResponse, error) {
				return h.svc.UpdateLevel(r.Context(), p, id, in, m)
			})
		})
		r.With(manage).Delete("/{id}", func(w http.ResponseWriter, r *http.Request) {
			remove(w, r, "Class level", func(p *auth.Principal, id uuid.UUID, m audit.Meta) error {
				return h.svc.DeleteLevel(r.Context(), p, id, m)
			})
		})
	})

	r.Route("/classes", func(r chi.Router) {
		r.With(view).Get("/", func(w http.ResponseWriter, r *http.Request) {
			branchID, err := queryUUID(r, "branch_id")
			var out []ClassResponse
			if err == nil {
				out, err = h.svc.ListClasses(r.Context(), ctx(r), branchID)
			}
			respond(w, r, http.StatusOK, out, err)
		})
		r.With(manage).Post("/", func(w http.ResponseWriter, r *http.Request) {
			create(w, r, func(p *auth.Principal, in classRequest, m audit.Meta) (ClassResponse, error) {
				return h.svc.CreateClass(r.Context(), p, in, m)
			})
		})
		r.With(view).Get("/{id}", func(w http.ResponseWriter, r *http.Request) {
			id, err := pathID(r, "Class")
			var out ClassResponse
			if err == nil {
				out, err = h.svc.GetClass(r.Context(), ctx(r), id)
			}
			respond(w, r, http.StatusOK, out, err)
		})
		r.With(manage).Patch("/{id}", func(w http.ResponseWriter, r *http.Request) {
			update(w, r, "Class", func(p *auth.Principal, id uuid.UUID, in classUpdateRequest, m audit.Meta) (ClassResponse, error) {
				return h.svc.UpdateClass(r.Context(), p, id, in, m)
			})
		})
		r.With(manage).Delete("/{id}", func(w http.ResponseWriter, r *http.Request) {
			remove(w, r, "Class", func(p *auth.Principal, id uuid.UUID, m audit.Meta) error {
				return h.svc.DeleteClass(r.Context(), p, id, m)
			})
		})
		r.With(view).Get("/{id}/curriculum", func(w http.ResponseWriter, r *http.Request) {
			id, err := pathID(r, "Class")
			var yearID *uuid.UUID
			if err == nil {
				yearID, err = queryUUID(r, "academic_year_id")
			}
			if err == nil && yearID == nil {
				err = apperr.BadRequest("invalid_academic_year_id", "academic_year_id is required.")
			}
			var out CurriculumResponse
			if err == nil {
				out, err = h.svc.GetCurriculum(r.Context(), ctx(r), id, *yearID)
			}
			respond(w, r, http.StatusOK, out, err)
		})
		r.With(manage).Put("/{id}/curriculum", func(w http.ResponseWriter, r *http.Request) {
			update(w, r, "Class", func(p *auth.Principal, id uuid.UUID, in curriculumRequest, m audit.Meta) (CurriculumResponse, error) {
				return h.svc.SetCurriculum(r.Context(), p, id, in, m)
			})
		})
	})

	r.Route("/sections", func(r chi.Router) {
		r.With(view).Get("/", func(w http.ResponseWriter, r *http.Request) {
			var f SectionFilter
			var err error
			if f.AcademicYearID, err = queryUUID(r, "academic_year_id"); err == nil {
				if f.ClassID, err = queryUUID(r, "class_id"); err == nil {
					f.BranchID, err = queryUUID(r, "branch_id")
				}
			}
			var out []SectionResponse
			if err == nil {
				out, err = h.svc.ListSections(r.Context(), ctx(r), f)
			}
			respond(w, r, http.StatusOK, out, err)
		})
		r.With(manage).Post("/", func(w http.ResponseWriter, r *http.Request) {
			create(w, r, func(p *auth.Principal, in sectionRequest, m audit.Meta) (SectionResponse, error) {
				return h.svc.CreateSection(r.Context(), p, in, m)
			})
		})
		r.With(view).Get("/{id}", func(w http.ResponseWriter, r *http.Request) {
			id, err := pathID(r, "Section")
			var out SectionResponse
			if err == nil {
				out, err = h.svc.GetSection(r.Context(), ctx(r), id)
			}
			respond(w, r, http.StatusOK, out, err)
		})
		r.With(manage).Patch("/{id}", func(w http.ResponseWriter, r *http.Request) {
			update(w, r, "Section", func(p *auth.Principal, id uuid.UUID, in sectionUpdateRequest, m audit.Meta) (SectionResponse, error) {
				return h.svc.UpdateSection(r.Context(), p, id, in, m)
			})
		})
		r.With(manage).Delete("/{id}", func(w http.ResponseWriter, r *http.Request) {
			remove(w, r, "Section", func(p *auth.Principal, id uuid.UUID, m audit.Meta) error {
				return h.svc.DeleteSection(r.Context(), p, id, m)
			})
		})
		r.With(assign).Put("/{id}/class-teacher", func(w http.ResponseWriter, r *http.Request) {
			update(w, r, "Section", func(p *auth.Principal, id uuid.UUID, in classTeacherRequest, m audit.Meta) (SectionResponse, error) {
				return h.svc.SetClassTeacher(r.Context(), p, id, in, m)
			})
		})
	})

	r.Route("/subjects", func(r chi.Router) {
		r.With(view).Get("/", func(w http.ResponseWriter, r *http.Request) {
			out, err := h.svc.ListSubjects(r.Context(), ctx(r))
			respond(w, r, http.StatusOK, out, err)
		})
		r.With(manage).Post("/", func(w http.ResponseWriter, r *http.Request) {
			create(w, r, func(p *auth.Principal, in subjectRequest, m audit.Meta) (SubjectResponse, error) {
				return h.svc.CreateSubject(r.Context(), p, in, m)
			})
		})
		r.With(manage).Patch("/{id}", func(w http.ResponseWriter, r *http.Request) {
			update(w, r, "Subject", func(p *auth.Principal, id uuid.UUID, in subjectUpdateRequest, m audit.Meta) (SubjectResponse, error) {
				return h.svc.UpdateSubject(r.Context(), p, id, in, m)
			})
		})
		r.With(manage).Delete("/{id}", func(w http.ResponseWriter, r *http.Request) {
			remove(w, r, "Subject", func(p *auth.Principal, id uuid.UUID, m audit.Meta) error {
				return h.svc.DeleteSubject(r.Context(), p, id, m)
			})
		})
	})

	r.With(manage).Post("/academics/clone-structure", func(w http.ResponseWriter, r *http.Request) {
		var req cloneRequest
		if !httpx.DecodeAndValidate(w, r, &req) {
			return
		}
		out, err := h.svc.CloneStructure(r.Context(), ctx(r), req, audit.MetaFrom(r))
		respond(w, r, http.StatusOK, out, err)
	})

	r.Route("/houses", func(r chi.Router) {
		r.With(view).Get("/", func(w http.ResponseWriter, r *http.Request) {
			branchID, err := queryUUID(r, "branch_id")
			var out []HouseResponse
			if err == nil {
				out, err = h.svc.ListHouses(r.Context(), ctx(r), branchID)
			}
			respond(w, r, http.StatusOK, out, err)
		})
		r.With(manage).Post("/", func(w http.ResponseWriter, r *http.Request) {
			create(w, r, func(p *auth.Principal, in houseRequest, m audit.Meta) (HouseResponse, error) {
				return h.svc.CreateHouse(r.Context(), p, in, m)
			})
		})
		r.With(manage).Patch("/{id}", func(w http.ResponseWriter, r *http.Request) {
			update(w, r, "House", func(p *auth.Principal, id uuid.UUID, in houseUpdateRequest, m audit.Meta) (HouseResponse, error) {
				return h.svc.UpdateHouse(r.Context(), p, id, in, m)
			})
		})
		r.With(manage).Delete("/{id}", func(w http.ResponseWriter, r *http.Request) {
			remove(w, r, "House", func(p *auth.Principal, id uuid.UUID, m audit.Meta) error {
				return h.svc.DeleteHouse(r.Context(), p, id, m)
			})
		})
	})

	r.Route("/teacher-assignments", func(r chi.Router) {
		r.With(view).Get("/", func(w http.ResponseWriter, r *http.Request) {
			var f AssignmentFilter
			var err error
			if f.AcademicYearID, err = queryUUID(r, "academic_year_id"); err == nil {
				if f.SectionID, err = queryUUID(r, "section_id"); err == nil {
					f.EmployeeID, err = queryUUID(r, "employee_id")
				}
			}
			var out []AssignmentResponse
			if err == nil {
				out, err = h.svc.ListAssignments(r.Context(), ctx(r), f)
			}
			respond(w, r, http.StatusOK, out, err)
		})
		r.With(assign).Post("/", func(w http.ResponseWriter, r *http.Request) {
			create(w, r, func(p *auth.Principal, in assignmentRequest, m audit.Meta) (AssignmentResponse, error) {
				return h.svc.Assign(r.Context(), p, in, m)
			})
		})
		r.With(assign).Delete("/{id}", func(w http.ResponseWriter, r *http.Request) {
			remove(w, r, "Teacher assignment", func(p *auth.Principal, id uuid.UUID, m audit.Meta) error {
				return h.svc.Unassign(r.Context(), p, id, m)
			})
		})
	})
}
