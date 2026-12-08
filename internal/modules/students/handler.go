package students

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/customfields"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

type handler struct{ svc *Service }

var studentStatuses = []string{"active", "alumni", "left", "transferred", "suspended"}

func param(r *http.Request, key, what string) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, key))
	if err != nil {
		return uuid.Nil, apperr.NotFound(what)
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

// respond runs fn with the principal and audit meta and writes the result (or error).
func respond[T any](w http.ResponseWriter, r *http.Request, status int, fn func(context.Context, *auth.Principal, audit.Meta) (T, error)) {
	out, err := fn(r.Context(), auth.MustPrincipal(r.Context()), audit.MetaFrom(r))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, status, out)
}

// withBody decodes and validates the body, then responds.
func withBody[Req, T any](w http.ResponseWriter, r *http.Request, status int, fn func(context.Context, *auth.Principal, Req, audit.Meta) (T, error)) {
	var req Req
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	respond(w, r, status, func(ctx context.Context, p *auth.Principal, m audit.Meta) (T, error) { return fn(ctx, p, req, m) })
}

func (h *handler) list(w http.ResponseWriter, r *http.Request) {
	page, err := httpx.ParsePage(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	f, err := studentFilter(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	items, meta, err := h.svc.ListStudents(r.Context(), auth.MustPrincipal(r.Context()), f, page)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.List(w, items, meta)
}

// export sends the students list (same filters) as CSV.
func (h *handler) export(w http.ResponseWriter, r *http.Request) {
	f, err := studentFilter(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	p := auth.MustPrincipal(r.Context())
	extra, err := h.svc.ListColumns(r.Context(), p)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	cols := slices.Clone(studentColumns)
	for _, d := range extra {
		cols = append(cols, httpx.Column[StudentSummary]{Header: d.Label, Value: func(s StudentSummary) string {
			var m map[string]any
			_ = json.Unmarshal(s.CustomFields, &m)
			return customfields.TextOf(d, m[d.Key])
		}})
	}
	httpx.ExportCSV(w, r, httpx.ExportName("students"), cols,
		func(ctx context.Context, page httpx.PageParams) ([]StudentSummary, httpx.ListMeta, error) {
			return h.svc.ListStudents(ctx, p, f, page)
		})
}

func enrolled(s StudentSummary, v func(*EnrollmentRef) string) string {
	if s.Enrollment == nil {
		return ""
	}
	return v(s.Enrollment)
}

var studentColumns = []httpx.Column[StudentSummary]{
	{Header: "Admission no", Value: func(s StudentSummary) string { return s.AdmissionNo }},
	{Header: "Name", Value: func(s StudentSummary) string { return s.FullName }},
	{Header: "Gender", Value: func(s StudentSummary) string { return s.Gender }},
	{Header: "Date of birth", Value: func(s StudentSummary) string { return s.DOB.Format(time.DateOnly) }},
	{Header: "Class", Value: func(s StudentSummary) string {
		return enrolled(s, func(e *EnrollmentRef) string { return e.ClassName })
	}},
	{Header: "Section", Value: func(s StudentSummary) string {
		return enrolled(s, func(e *EnrollmentRef) string { return e.SectionName })
	}},
	{Header: "Roll no", Value: func(s StudentSummary) string {
		return enrolled(s, func(e *EnrollmentRef) string { return httpx.CSVText(e.RollNo) })
	}},
	{Header: "Status", Value: func(s StudentSummary) string { return s.Status }},
}

// studentFilter reads the list filters from the query.
func studentFilter(r *http.Request) (StudentFilter, error) {
	q := r.URL.Query()
	f := StudentFilter{Q: q.Get("q"), Status: q.Get("status")}
	if f.Status != "" && !slices.Contains(studentStatuses, f.Status) {
		return f, apperr.BadRequest("invalid_status", "status must be one of active, alumni, left, transferred, suspended.")
	}
	for k, v := range q {
		if key, ok := strings.CutPrefix(k, "cf."); ok && len(v) > 0 && strings.TrimSpace(v[0]) != "" {
			if f.Custom == nil {
				f.Custom = map[string]string{}
			}
			f.Custom[key] = strings.TrimSpace(v[0])
		}
	}
	var err error
	for key, dst := range map[string]**uuid.UUID{
		"branch_id": &f.BranchID, "academic_year_id": &f.AcademicYearID, "class_id": &f.ClassID, "section_id": &f.SectionID,
	} {
		if *dst, err = queryUUID(r, key); err != nil {
			return f, err
		}
	}
	return f, nil
}

func (h *handler) get(w http.ResponseWriter, r *http.Request) {
	respond(w, r, http.StatusOK, func(ctx context.Context, p *auth.Principal, _ audit.Meta) (StudentResponse, error) {
		id, err := param(r, "id", "Student")
		if err != nil {
			return StudentResponse{}, err
		}
		return h.svc.GetStudent(ctx, p, id)
	})
}

func (h *handler) create(w http.ResponseWriter, r *http.Request) {
	withBody(w, r, http.StatusCreated, h.svc.CreateStudent)
}

func (h *handler) update(w http.ResponseWriter, r *http.Request) {
	id, err := param(r, "id", "Student")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	withBody(w, r, http.StatusOK, func(ctx context.Context, p *auth.Principal, in studentPatch, m audit.Meta) (StudentResponse, error) {
		return h.svc.UpdateStudent(ctx, p, id, in, m)
	})
}

func (h *handler) archive(w http.ResponseWriter, r *http.Request) {
	id, err := param(r, "id", "Student")
	if err == nil {
		err = h.svc.ArchiveStudent(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (h *handler) enroll(w http.ResponseWriter, r *http.Request) {
	id, err := param(r, "id", "Student")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	withBody(w, r, http.StatusCreated, func(ctx context.Context, p *auth.Principal, in enrollmentRequest, m audit.Meta) (StudentResponse, error) {
		return h.svc.Enroll(ctx, p, id, in, m)
	})
}

func (h *handler) placement(w http.ResponseWriter, r *http.Request) {
	id, err := param(r, "id", "Enrollment")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	withBody(w, r, http.StatusOK, func(ctx context.Context, p *auth.Principal, in placementRequest, m audit.Meta) (StudentResponse, error) {
		return h.svc.UpdatePlacement(ctx, p, id, in, m)
	})
}

func (h *handler) linkGuardian(w http.ResponseWriter, r *http.Request) {
	sid, err := param(r, "id", "Student")
	var gid uuid.UUID
	if err == nil {
		gid, err = param(r, "guardianId", "Guardian")
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	withBody(w, r, http.StatusOK, func(ctx context.Context, p *auth.Principal, in linkFlags, m audit.Meta) (StudentResponse, error) {
		return h.svc.LinkGuardian(ctx, p, sid, gid, in, m)
	})
}

func (h *handler) unlinkGuardian(w http.ResponseWriter, r *http.Request) {
	sid, err := param(r, "id", "Student")
	var gid uuid.UUID
	if err == nil {
		gid, err = param(r, "guardianId", "Guardian")
	}
	if err == nil {
		err = h.svc.UnlinkGuardian(r.Context(), auth.MustPrincipal(r.Context()), sid, gid, audit.MetaFrom(r))
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (h *handler) searchGuardians(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.SearchGuardians(r.Context(), auth.MustPrincipal(r.Context()), r.URL.Query().Get("q"))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.List(w, out, httpx.ListMeta{Limit: 20})
}

func (h *handler) getGuardian(w http.ResponseWriter, r *http.Request) {
	respond(w, r, http.StatusOK, func(ctx context.Context, p *auth.Principal, _ audit.Meta) (GuardianResponse, error) {
		id, err := param(r, "id", "Guardian")
		if err != nil {
			return GuardianResponse{}, err
		}
		return h.svc.GetGuardian(ctx, p, id)
	})
}

func (h *handler) inviteGuardianPortal(w http.ResponseWriter, r *http.Request) {
	respond(w, r, http.StatusOK, func(ctx context.Context, p *auth.Principal, m audit.Meta) (GuardianResponse, error) {
		id, err := param(r, "id", "Guardian")
		if err != nil {
			return GuardianResponse{}, err
		}
		return h.svc.InviteGuardianPortal(ctx, p, id, m)
	})
}

func (h *handler) createGuardian(w http.ResponseWriter, r *http.Request) {
	withBody(w, r, http.StatusCreated, h.svc.CreateGuardian)
}

func (h *handler) updateGuardian(w http.ResponseWriter, r *http.Request) {
	id, err := param(r, "id", "Guardian")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	withBody(w, r, http.StatusOK, func(ctx context.Context, p *auth.Principal, in guardianPatch, m audit.Meta) (GuardianResponse, error) {
		return h.svc.UpdateGuardian(ctx, p, id, in, m)
	})
}

func (h *handler) createImport(w http.ResponseWriter, r *http.Request) {
	withBody(w, r, http.StatusAccepted, h.svc.CreateImport)
}

func (h *handler) listImports(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.ListImports(r.Context(), auth.MustPrincipal(r.Context()))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.List(w, out, httpx.ListMeta{Limit: 50})
}

func (h *handler) getImport(w http.ResponseWriter, r *http.Request) {
	respond(w, r, http.StatusOK, func(ctx context.Context, p *auth.Principal, _ audit.Meta) (ImportResponse, error) {
		id, err := param(r, "id", "Import")
		if err != nil {
			return ImportResponse{}, err
		}
		return h.svc.GetImport(ctx, p, id)
	})
}

func (h *handler) commitImport(w http.ResponseWriter, r *http.Request) {
	id, err := param(r, "id", "Import")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	withBody(w, r, http.StatusAccepted, func(ctx context.Context, p *auth.Principal, in commitRequest, m audit.Meta) (ImportResponse, error) {
		return h.svc.CommitImport(ctx, p, id, in, m)
	})
}

// ── Year-end promotion ──

func requiredUUID(r *http.Request, key string) (uuid.UUID, error) {
	id, err := uuid.Parse(r.URL.Query().Get(key))
	if err != nil {
		return uuid.Nil, apperr.BadRequest("invalid_"+key, key+" is required and must be a UUID.")
	}
	return id, nil
}

func (h *handler) promotionOverview(w http.ResponseWriter, r *http.Request) {
	from, err := requiredUUID(r, "from_year_id")
	var to uuid.UUID
	if err == nil {
		to, err = requiredUUID(r, "to_year_id")
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.PromotionOverview(r.Context(), auth.MustPrincipal(r.Context()), from, to)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *handler) promotionRoster(w http.ResponseWriter, r *http.Request) {
	ids := make([]uuid.UUID, 3)
	for i, k := range []string{"from_year_id", "to_year_id", "class_id"} {
		id, err := requiredUUID(r, k)
		if err != nil {
			httpx.Error(w, r, err)
			return
		}
		ids[i] = id
	}
	out, err := h.svc.PromotionRoster(r.Context(), auth.MustPrincipal(r.Context()), ids[0], ids[1], ids[2])
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": out})
}

func (h *handler) applyPromotion(w http.ResponseWriter, r *http.Request) {
	withBody(w, r, http.StatusOK, func(ctx context.Context, p *auth.Principal, in promotionRequest, m audit.Meta) (PromotionResult, error) {
		return h.svc.ApplyPromotion(ctx, p, in, m)
	})
}

func (h *handler) listDocuments(w http.ResponseWriter, r *http.Request) {
	respond(w, r, http.StatusOK, func(ctx context.Context, p *auth.Principal, _ audit.Meta) ([]Document, error) {
		id, err := param(r, "id", "Student")
		if err != nil {
			return nil, err
		}
		return h.svc.ListDocuments(ctx, p, id)
	})
}

func (h *handler) addDocument(w http.ResponseWriter, r *http.Request) {
	sid, err := param(r, "id", "Student")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	withBody(w, r, http.StatusCreated, func(ctx context.Context, p *auth.Principal, in documentRequest, m audit.Meta) (Document, error) {
		return h.svc.AddDocument(ctx, p, sid, in, m)
	})
}

func docParams(r *http.Request) (uuid.UUID, uuid.UUID, error) {
	sid, err := param(r, "id", "Student")
	if err != nil {
		return sid, uuid.Nil, err
	}
	did, err := param(r, "docId", "Document")
	return sid, did, err
}

func (h *handler) verifyDocument(w http.ResponseWriter, r *http.Request) {
	respond(w, r, http.StatusOK, func(ctx context.Context, p *auth.Principal, m audit.Meta) (Document, error) {
		sid, did, err := docParams(r)
		if err != nil {
			return Document{}, err
		}
		return h.svc.VerifyDocument(ctx, p, sid, did, m)
	})
}

func (h *handler) removeDocument(w http.ResponseWriter, r *http.Request) {
	sid, did, err := docParams(r)
	if err == nil {
		err = h.svc.RemoveDocument(r.Context(), auth.MustPrincipal(r.Context()), sid, did, audit.MetaFrom(r))
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}
