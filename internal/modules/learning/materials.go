package learning

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// ── Shared content rules (materials and quizzes) ──

func seesAllContent(p *auth.Principal) bool {
	return p.Can(permContentView) || p.Can(permContentManage)
}

func (s *Service) contentAudit(ctx context.Context, tx pgx.Tx, p *auth.Principal, entity, action string, id uuid.UUID,
	branchID *uuid.UUID, before, after any, m audit.Meta) error {
	return audit.Write(ctx, tx, audit.Entry{TenantID: p.TenantID, ActorID: &p.UserID, Action: action, EntityType: entity,
		EntityID: &id, BranchID: branchID, Before: before, After: after}, m)
}

// ContentTargets lists the section subjects of active years the caller may add materials and quizzes for.
func (s *Service) ContentTargets(ctx context.Context, p *auth.Principal) ([]Target, error) {
	arg := sqlc.LnContentTargetsParams{TenantID: p.TenantID, BranchIds: p.BranchIDs}
	if !p.Can(permContentManage) {
		arg.UserID = &p.UserID
	}
	out := []Target{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.LnContentTargets(ctx, arg)
		for _, r := range rows {
			out = append(out, Target(r))
		}
		return err
	})
	return out, err
}

// mayEditMaterial: managers edit any material; teachers those of a class subject they teach, or that they added.
func mayEditMaterial(ctx context.Context, q *sqlc.Queries, p *auth.Principal, classID, subjectID uuid.UUID, createdBy *uuid.UUID) (bool, error) {
	if p.Can(permContentManage) {
		return true, nil
	}
	if !p.Can(permContentAssign) {
		return false, nil
	}
	if createdBy != nil && *createdBy == p.UserID {
		return true, nil
	}
	return q.LnTeachesClass(ctx, sqlc.LnTeachesClassParams{TenantID: p.TenantID, ClassID: classID, SubjectID: subjectID, UserID: &p.UserID})
}

func fileOf(id *uuid.UUID, name, mime *string, size *int64) *Attachment {
	if id == nil || name == nil {
		return nil
	}
	a := Attachment{ID: *id, FileName: *name}
	if mime != nil {
		a.Mime = *mime
	}
	if size != nil {
		a.SizeBytes = *size
	}
	return &a
}

// ── Study materials ──

// MaterialFilter narrows the materials list.
type MaterialFilter struct{ ClassID, SubjectID *uuid.UUID }

// Materials lists materials, newest first. Teachers without view see their own class subjects' materials.
func (s *Service) Materials(ctx context.Context, p *auth.Principal, f MaterialFilter, page httpx.PageParams) ([]Material, httpx.ListMeta, error) {
	arg := sqlc.LnMaterialListParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, ClassID: f.ClassID, SubjectID: f.SubjectID,
		Lim: int32(page.Limit + 1)} //nolint:gosec // ≤ 101
	if !seesAllContent(p) {
		arg.TeacherID = &p.UserID
	}
	if page.Cursor != nil {
		arg.CursorAt, arg.CursorID = &page.Cursor.T, &page.Cursor.ID
	}
	out := []Material{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.LnMaterialList(ctx, arg)
		for _, r := range rows {
			out = append(out, Material{ID: r.ID, BranchID: r.BranchID, ClassID: r.ClassID, ClassName: r.ClassName,
				SubjectID: r.SubjectID, SubjectName: r.SubjectName, Title: r.Title, Description: r.Description, Kind: r.Kind,
				File: fileOf(r.FileID, r.FileName, r.Mime, r.SizeBytes), URL: r.Url, Published: r.Published,
				CreatedByName: r.CreatedByName, CreatedAt: r.CreatedAt})
		}
		return err
	})
	if err != nil {
		return nil, httpx.ListMeta{}, err
	}
	meta := httpx.ListMeta{Limit: page.Limit}
	if len(out) > page.Limit {
		out = out[:page.Limit]
		last := out[len(out)-1]
		meta.HasMore, meta.NextCursor = true, httpx.Cursor{T: last.CreatedAt, ID: last.ID}.Encode()
	}
	return out, meta, nil
}

func (s *Service) loadMaterial(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.LnMaterialRow, bool, error) {
	r, err := q.LnMaterial(ctx, sqlc.LnMaterialParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(r.BranchID) {
		return r, false, errMaterial
	}
	if err != nil {
		return r, false, err
	}
	edit, err := mayEditMaterial(ctx, q, p, r.ClassID, r.SubjectID, r.CreatedBy)
	if err != nil {
		return r, false, err
	}
	if !edit && !seesAllContent(p) {
		return r, false, errMaterial
	}
	return r, edit, nil
}

func material(r sqlc.LnMaterialRow, edit bool) Material {
	return Material{ID: r.ID, BranchID: r.BranchID, ClassID: r.ClassID, ClassName: r.ClassName, SubjectID: r.SubjectID,
		SubjectName: r.SubjectName, Title: r.Title, Description: r.Description, Kind: r.Kind,
		File: fileOf(r.FileID, r.FileName, r.Mime, r.SizeBytes), URL: r.Url, Body: r.Body, Published: r.Published,
		CreatedByName: r.CreatedByName, CreatedAt: r.CreatedAt, CanEdit: edit}
}

// Material returns one material.
func (s *Service) Material(ctx context.Context, p *auth.Principal, id uuid.UUID) (Material, error) {
	var out Material
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		r, edit, err := s.loadMaterial(ctx, q, p, id)
		out = material(r, edit)
		return err
	})
	return out, err
}

// classTarget checks the class teaches the subject this year and that the caller may add material for it.
func (s *Service) classTarget(ctx context.Context, q *sqlc.Queries, p *auth.Principal, classID, subjectID uuid.UUID, createdBy *uuid.UUID) (sqlc.LnClassTargetRow, error) {
	t, err := q.LnClassTarget(ctx, sqlc.LnClassTargetParams{TenantID: p.TenantID, ClassID: classID, SubjectID: subjectID})
	if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(t.BranchID) {
		return t, fieldErr("subject_id", "not_taught", "Choose a class and a subject taught in it this year.")
	}
	if err != nil {
		return t, err
	}
	ok, err := mayEditMaterial(ctx, q, p, classID, subjectID, createdBy)
	if err != nil {
		return t, err
	}
	if !ok {
		return t, errNotYourContent
	}
	return t, nil
}

func (s *Service) materialFile(ctx context.Context, tx pgx.Tx, p *auth.Principal, in materialRequest, existing *uuid.UUID) (*uuid.UUID, error) {
	if in.FileID == nil {
		return nil, nil
	}
	id := uuid.MustParse(*in.FileID)
	if existing != nil && *existing == id {
		return &id, nil
	}
	return &id, s.files.CompleteInTx(ctx, tx, p.TenantID, id, ownerMaterial, p.UserID)
}

// CreateMaterial adds a material to a class subject.
func (s *Service) CreateMaterial(ctx context.Context, p *auth.Principal, in materialRequest, m audit.Meta) (Material, error) {
	if err := checkMaterial(&in); err != nil {
		return Material{}, err
	}
	var out Material
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		classID, subjectID := uuid.MustParse(in.ClassID), uuid.MustParse(in.SubjectID)
		t, err := s.classTarget(ctx, q, p, classID, subjectID, nil)
		if err != nil {
			return err
		}
		fileID, err := s.materialFile(ctx, tx, p, in, nil)
		if err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.LnInsertMaterial(ctx, sqlc.LnInsertMaterialParams{ID: id, TenantID: p.TenantID, BranchID: t.BranchID,
			AcademicYearID: t.AcademicYearID, ClassID: classID, SubjectID: subjectID, Title: in.Title, Description: in.Description,
			Kind: in.Kind, FileID: fileID, Url: in.URL, Body: in.Body, Published: in.Published, CreatedBy: &p.UserID}); err != nil {
			return err
		}
		r, edit, err := s.loadMaterial(ctx, q, p, id)
		if err != nil {
			return err
		}
		out = material(r, edit)
		return s.contentAudit(ctx, tx, p, "study_material", "learning.material.create", id, &t.BranchID, nil, out, m)
	})
	return out, err
}

// UpdateMaterial edits a material (its class and subject stay).
func (s *Service) UpdateMaterial(ctx context.Context, p *auth.Principal, id uuid.UUID, in materialRequest, m audit.Meta) (Material, error) {
	if err := checkMaterial(&in); err != nil {
		return Material{}, err
	}
	var out Material
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, edit, err := s.loadMaterial(ctx, q, p, id)
		if err != nil {
			return err
		}
		if !edit {
			return errNotYourContent
		}
		if r.ClassID != uuid.MustParse(in.ClassID) || r.SubjectID != uuid.MustParse(in.SubjectID) {
			return fieldErr("class_id", "locked", "A material's class and subject can't change; add a new one instead.")
		}
		fileID, err := s.materialFile(ctx, tx, p, in, r.FileID)
		if err != nil {
			return err
		}
		if err := q.LnUpdateMaterial(ctx, sqlc.LnUpdateMaterialParams{TenantID: p.TenantID, ID: id, Title: in.Title,
			Description: in.Description, Kind: in.Kind, FileID: fileID, Url: in.URL, Body: in.Body, Published: in.Published}); err != nil {
			return err
		}
		before := material(r, edit)
		if r, edit, err = s.loadMaterial(ctx, q, p, id); err != nil {
			return err
		}
		out = material(r, edit)
		return s.contentAudit(ctx, tx, p, "study_material", "learning.material.update", id, &r.BranchID, before, out, m)
	})
	return out, err
}

// DeleteMaterial removes a material.
func (s *Service) DeleteMaterial(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, edit, err := s.loadMaterial(ctx, q, p, id)
		if err != nil {
			return err
		}
		if !edit {
			return errNotYourContent
		}
		if err := q.LnDeleteMaterial(ctx, sqlc.LnDeleteMaterialParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.contentAudit(ctx, tx, p, "study_material", "learning.material.delete", id, &r.BranchID, material(r, edit), nil, m)
	})
}

// MaterialFile signs a download of a material's file.
func (s *Service) MaterialFile(ctx context.Context, p *auth.Principal, id uuid.UUID) (Link, error) {
	var fileID *uuid.UUID
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		r, _, err := s.loadMaterial(ctx, q, p, id)
		fileID = r.FileID
		return err
	})
	if err != nil {
		return Link{}, err
	}
	if fileID == nil {
		return Link{}, errFile
	}
	return s.files.Link(ctx, p.TenantID, *fileID, ownerMaterial)
}

// ── Families ──

// childClass is the class of a guardian's child's current section.
func (s *Service) childClass(ctx context.Context, q *sqlc.Queries, p *auth.Principal, studentID uuid.UUID) (uuid.UUID, error) {
	c, err := s.child(ctx, q, p, studentID)
	if err != nil {
		return uuid.Nil, err
	}
	if c.SectionID == nil {
		return uuid.Nil, nil
	}
	return q.LnStudentClass(ctx, sqlc.LnStudentClassParams{TenantID: p.TenantID, SectionID: *c.SectionID})
}

// MyMaterials lists the published materials of a child's class, newest first.
func (s *Service) MyMaterials(ctx context.Context, p *auth.Principal, studentID uuid.UUID, subjectID *uuid.UUID, page httpx.PageParams) ([]MyMaterial, httpx.ListMeta, error) {
	out := []MyMaterial{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		classID, err := s.childClass(ctx, q, p, studentID)
		if err != nil || classID == uuid.Nil {
			return err
		}
		arg := sqlc.LnMyMaterialsParams{TenantID: p.TenantID, ClassID: classID, SubjectID: subjectID,
			Lim: int32(page.Limit + 1)} //nolint:gosec // ≤ 101
		if page.Cursor != nil {
			arg.CursorAt, arg.CursorID = &page.Cursor.T, &page.Cursor.ID
		}
		rows, err := q.LnMyMaterials(ctx, arg)
		for _, r := range rows {
			out = append(out, MyMaterial{ID: r.ID, SubjectID: r.SubjectID, SubjectName: r.SubjectName, Title: r.Title,
				Description: r.Description, Kind: r.Kind, File: fileOf(r.FileID, r.FileName, r.Mime, r.SizeBytes),
				URL: r.Url, Body: r.Body, CreatedAt: r.CreatedAt})
		}
		return err
	})
	if err != nil {
		return nil, httpx.ListMeta{}, err
	}
	meta := httpx.ListMeta{Limit: page.Limit}
	if len(out) > page.Limit {
		out = out[:page.Limit]
		last := out[len(out)-1]
		meta.HasMore, meta.NextCursor = true, httpx.Cursor{T: last.CreatedAt, ID: last.ID}.Encode()
	}
	return out, meta, nil
}

// MyMaterialFile signs a download of a published material of the child's class.
func (s *Service) MyMaterialFile(ctx context.Context, p *auth.Principal, id, studentID uuid.UUID) (Link, error) {
	var fileID *uuid.UUID
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		classID, err := s.childClass(ctx, q, p, studentID)
		if err != nil {
			return err
		}
		r, err := q.LnMaterial(ctx, sqlc.LnMaterialParams{TenantID: p.TenantID, ID: id})
		if database.IsNoRows(err) || err == nil && (!r.Published || r.ClassID != classID) {
			return errMaterial
		}
		fileID = r.FileID
		return err
	})
	if err != nil {
		return Link{}, err
	}
	if fileID == nil {
		return Link{}, errFile
	}
	return s.files.Link(ctx, p.TenantID, *fileID, ownerMaterial)
}
