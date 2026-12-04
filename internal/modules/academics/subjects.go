package academics

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// ── Subjects (tenant-wide catalogue) ────────────────────────────────────

// ListSubjects returns the subject catalogue.
func (s *Service) ListSubjects(ctx context.Context, p *auth.Principal) ([]SubjectResponse, error) {
	out := []SubjectResponse{}
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := sqlc.New(tx).ListSubjects(ctx, p.TenantID)
		for _, r := range rows {
			out = append(out, SubjectResponse(r))
		}
		return err
	})
	return out, err
}

// CreateSubject adds a subject.
func (s *Service) CreateSubject(ctx context.Context, p *auth.Principal, in subjectRequest, m audit.Meta) (SubjectResponse, error) {
	if len(p.BranchIDs) > 0 {
		return SubjectResponse{}, errTenantWide
	}
	out := SubjectResponse{
		ID: uuid.Must(uuid.NewV7()), Name: strings.TrimSpace(in.Name), Code: normCode(in.Code),
		Type: in.Type, AssessmentMode: in.AssessmentMode, Color: trimPtr(in.Color),
	}
	if out.Type == "" {
		out.Type = "core"
	}
	if out.AssessmentMode == "" {
		out.AssessmentMode = "marks"
	}
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx) error {
		if err := sqlc.New(tx).InsertSubject(ctx, sqlc.InsertSubjectParams{
			ID: out.ID, TenantID: p.TenantID, Name: out.Name, Code: out.Code, Type: out.Type,
			AssessmentMode: out.AssessmentMode, Color: out.Color, CreatedBy: &p.UserID,
		}); err != nil {
			if _, ok := database.IsUniqueViolation(err); ok {
				return errSubjectCode
			}
			return err
		}
		return s.audit(ctx, tx, p, "academics.subject.create", "subject", out.ID, nil, nil, out, m)
	})
	return out, err
}

// UpdateSubject patches a subject.
func (s *Service) UpdateSubject(ctx context.Context, p *auth.Principal, id uuid.UUID, in subjectUpdateRequest, m audit.Meta) (SubjectResponse, error) {
	if len(p.BranchIDs) > 0 {
		return SubjectResponse{}, errTenantWide
	}
	var out SubjectResponse
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		r, err := q.GetSubject(ctx, sqlc.GetSubjectParams{TenantID: p.TenantID, ID: id})
		if err != nil {
			return notFound(err, "Subject")
		}
		before := SubjectResponse(r)
		out = before
		if in.Name != nil {
			out.Name = strings.TrimSpace(*in.Name)
		}
		if in.Code != nil {
			out.Code = normCode(*in.Code)
		}
		if in.Type != nil {
			out.Type = *in.Type
		}
		if in.AssessmentMode != nil {
			out.AssessmentMode = *in.AssessmentMode
		}
		if in.Color != nil {
			out.Color = trimPtr(in.Color)
		}
		if err := q.UpdateSubject(ctx, sqlc.UpdateSubjectParams{
			Name: out.Name, Code: out.Code, Type: out.Type, AssessmentMode: out.AssessmentMode, Color: out.Color,
			UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: id,
		}); err != nil {
			if _, ok := database.IsUniqueViolation(err); ok {
				return errSubjectCode
			}
			return err
		}
		return s.audit(ctx, tx, p, "academics.subject.update", "subject", id, nil, before, out, m)
	})
	return out, err
}

// DeleteSubject removes a subject no class uses.
func (s *Service) DeleteSubject(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	if len(p.BranchIDs) > 0 {
		return errTenantWide
	}
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		r, err := q.GetSubject(ctx, sqlc.GetSubjectParams{TenantID: p.TenantID, ID: id})
		if err != nil {
			return notFound(err, "Subject")
		}
		n, err := q.CountSubjectUses(ctx, sqlc.CountSubjectUsesParams{TenantID: p.TenantID, SubjectID: id})
		if err != nil {
			return err
		}
		if n > 0 {
			return apperr.Conflict("subject_in_use", "This subject is part of a class curriculum. Remove it there first.")
		}
		if err := q.SoftDeleteSubject(ctx, sqlc.SoftDeleteSubjectParams{UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "academics.subject.delete", "subject", id, nil, SubjectResponse(r), nil, m)
	})
}

// ── Curriculum ──────────────────────────────────────────────────────────

// GetCurriculum returns a class's subjects and elective groups for a year.
func (s *Service) GetCurriculum(ctx context.Context, p *auth.Principal, classID, yearID uuid.UUID) (CurriculumResponse, error) {
	var out CurriculumResponse
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		if _, err := loadClass(ctx, q, p, classID); err != nil {
			return err
		}
		var err error
		out, err = loadCurriculum(ctx, q, p.TenantID, classID, yearID)
		return err
	})
	return out, err
}

func loadCurriculum(ctx context.Context, q *sqlc.Queries, tenantID, classID, yearID uuid.UUID) (CurriculumResponse, error) {
	out := CurriculumResponse{ClassID: classID, AcademicYearID: yearID, ElectiveGroups: []ElectiveGroupResponse{}, Subjects: []ClassSubjectResponse{}}
	groups, err := q.ListElectiveGroups(ctx, sqlc.ListElectiveGroupsParams{TenantID: tenantID, ClassID: classID, AcademicYearID: yearID})
	if err != nil {
		return out, err
	}
	for _, g := range groups {
		out.ElectiveGroups = append(out.ElectiveGroups, ElectiveGroupResponse(g))
	}
	subs, err := q.ListClassSubjects(ctx, sqlc.ListClassSubjectsParams{TenantID: tenantID, ClassID: classID, AcademicYearID: yearID})
	if err != nil {
		return out, err
	}
	for _, r := range subs {
		out.Subjects = append(out.Subjects, ClassSubjectResponse{
			ID: r.ID, SubjectID: r.SubjectID, SubjectName: r.SubjectName, SubjectCode: r.SubjectCode, SubjectType: r.SubjectType,
			PeriodsPerWeek: r.PeriodsPerWeek, MaxMarks: marksOut(r.MaxMarks), PassMarks: marksOut(r.PassMarks),
			IsOptional: r.IsOptional, ElectiveGroupID: r.ElectiveGroupID, Sort: r.Sort,
		})
	}
	return out, nil
}

type subjectLine struct {
	subjectID uuid.UUID
	periods   *int16
	maxMarks  *string
	passMarks *string
	optional  bool
	group     string
}

// validateCurriculum checks the payload without touching the DB.
func validateCurriculum(in curriculumRequest) ([]subjectLine, error) {
	var fe []apperr.FieldError
	groups := map[string]bool{}
	for i, g := range in.ElectiveGroups {
		name := strings.TrimSpace(g.Name)
		if groups[strings.ToLower(name)] {
			fe = append(fe, apperr.FieldError{Field: fmt.Sprintf("elective_groups[%d].name", i), Code: "unique", Message: "Duplicate group name."})
		}
		groups[strings.ToLower(name)] = true
		if g.MinChoices > g.MaxChoices {
			fe = append(fe, apperr.FieldError{Field: fmt.Sprintf("elective_groups[%d].min_choices", i), Code: "lte", Message: "Must not exceed max_choices."})
		}
	}
	seen := map[uuid.UUID]bool{}
	lines := make([]subjectLine, 0, len(in.Subjects))
	for i, sreq := range in.Subjects {
		id, _ := uuid.Parse(sreq.SubjectID)
		if seen[id] {
			fe = append(fe, apperr.FieldError{Field: fmt.Sprintf("subjects[%d].subject_id", i), Code: "unique", Message: "Subject listed twice."})
		}
		seen[id] = true
		l := subjectLine{subjectID: id, periods: sreq.PeriodsPerWeek, optional: sreq.IsOptional}
		var maxH, passH int64
		var hasMax, hasPass bool
		if sreq.MaxMarks != nil {
			v, ok := parseMarks(*sreq.MaxMarks)
			if !ok || v == 0 {
				fe = append(fe, apperr.FieldError{Field: fmt.Sprintf("subjects[%d].max_marks", i), Code: "marks", Message: "Use a number above 0 with at most 2 decimals."})
			}
			s := string(*sreq.MaxMarks)
			l.maxMarks, maxH, hasMax = &s, v, ok
		}
		if sreq.PassMarks != nil {
			v, ok := parseMarks(*sreq.PassMarks)
			if !ok {
				fe = append(fe, apperr.FieldError{Field: fmt.Sprintf("subjects[%d].pass_marks", i), Code: "marks", Message: "Use a number with at most 2 decimals."})
			}
			s := string(*sreq.PassMarks)
			l.passMarks, passH, hasPass = &s, v, ok
		}
		if hasMax && hasPass && passH > maxH {
			fe = append(fe, apperr.FieldError{Field: fmt.Sprintf("subjects[%d].pass_marks", i), Code: "lte", Message: "Pass marks can't exceed max marks."})
		}
		if sreq.ElectiveGroup != nil && strings.TrimSpace(*sreq.ElectiveGroup) != "" {
			l.group = strings.ToLower(strings.TrimSpace(*sreq.ElectiveGroup))
			if !groups[l.group] {
				fe = append(fe, apperr.FieldError{Field: fmt.Sprintf("subjects[%d].elective_group", i), Code: "exists", Message: "No elective group with this name in the request."})
			}
			l.optional = true // electives are chosen, so never compulsory
		}
		lines = append(lines, l)
	}
	if len(fe) > 0 {
		return nil, apperr.Validation(fe)
	}
	return lines, nil
}

// SetCurriculum replaces a class's subjects and elective groups for an open year. Existing rows are
// updated in place (keeping their IDs), so marks and timetables that reference them survive edits; removing
// a subject that already has records fails with 409.
func (s *Service) SetCurriculum(ctx context.Context, p *auth.Principal, classID uuid.UUID, in curriculumRequest, m audit.Meta) (CurriculumResponse, error) {
	yearID, _ := uuid.Parse(in.AcademicYearID)
	lines, err := validateCurriculum(in)
	if err != nil {
		return CurriculumResponse{}, err
	}
	var out CurriculumResponse
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		c, err := loadClass(ctx, q, p, classID)
		if err != nil {
			return err
		}
		y, err := openYear(ctx, q, p, yearID)
		if err != nil {
			return err
		}
		if y.BranchID != c.BranchID {
			return apperr.Rule("year_branch_mismatch", "The academic year belongs to another branch.")
		}
		ids := make([]uuid.UUID, len(lines))
		for i, l := range lines {
			ids[i] = l.subjectID
		}
		if n, err := q.CountSubjectsByIDs(ctx, sqlc.CountSubjectsByIDsParams{TenantID: p.TenantID, Ids: ids}); err != nil {
			return err
		} else if int(n) != len(ids) {
			return apperr.Validation([]apperr.FieldError{{Field: "subjects", Code: "exists", Message: "One or more subjects don't exist."}})
		}
		before, err := loadCurriculum(ctx, q, p.TenantID, classID, yearID)
		if err != nil {
			return err
		}

		// 1. Upsert groups (by name), 2. upsert subjects, 3. delete leftovers (subjects first: they reference groups).
		groupIDs := map[string]uuid.UUID{}
		keepGroups := []uuid.UUID{}
		for _, g := range in.ElectiveGroups {
			gid, err := q.UpsertElectiveGroup(ctx, sqlc.UpsertElectiveGroupParams{
				ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID, ClassID: classID, AcademicYearID: yearID,
				Name: strings.TrimSpace(g.Name), MinChoices: g.MinChoices, MaxChoices: g.MaxChoices,
			})
			if err != nil {
				return err
			}
			groupIDs[strings.ToLower(strings.TrimSpace(g.Name))] = gid
			keepGroups = append(keepGroups, gid)
		}
		for i, l := range lines {
			var gid *uuid.UUID
			if l.group != "" {
				v := groupIDs[l.group]
				gid = &v
			}
			if err := q.UpsertClassSubject(ctx, sqlc.UpsertClassSubjectParams{
				ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID, ClassID: classID, AcademicYearID: yearID, SubjectID: l.subjectID,
				PeriodsPerWeek: l.periods, MaxMarks: l.maxMarks, PassMarks: l.passMarks, IsOptional: l.optional,
				ElectiveGroupID: gid, Sort: int32(i), //nolint:gosec // ≤60 subjects
			}); err != nil {
				return err
			}
		}
		if err := q.DeleteClassSubjectsExcept(ctx, sqlc.DeleteClassSubjectsExceptParams{
			TenantID: p.TenantID, ClassID: classID, AcademicYearID: yearID, KeepSubjectIds: ids,
		}); err != nil {
			if database.IsForeignKeyViolation(err) {
				return apperr.Conflict("class_subject_in_use", "A removed subject already has marks, timetable or attendance records.")
			}
			return err
		}
		if err := q.DeleteElectiveGroupsExcept(ctx, sqlc.DeleteElectiveGroupsExceptParams{
			TenantID: p.TenantID, ClassID: classID, AcademicYearID: yearID, KeepIds: keepGroups,
		}); err != nil {
			if database.IsForeignKeyViolation(err) {
				return apperr.Conflict("elective_group_in_use", "A removed elective group already has student choices.")
			}
			return err
		}
		if out, err = loadCurriculum(ctx, q, p.TenantID, classID, yearID); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "academics.curriculum.update", "class", classID, &c.BranchID, before, out, m)
	})
	return out, err
}

// ── Clone from last year ────────────────────────────────────────────────

// CloneStructure copies sections, elective groups and class subjects from one year to another of the same
// branch. The target must be open and have no sections yet (so a second click can't duplicate anything).
func (s *Service) CloneStructure(ctx context.Context, p *auth.Principal, in cloneRequest, m audit.Meta) (CloneResult, error) {
	fromID, _ := uuid.Parse(in.FromAcademicYearID)
	toID, _ := uuid.Parse(in.ToAcademicYearID)
	if fromID == toID {
		return CloneResult{}, apperr.Rule("same_year", "Pick two different academic years.")
	}
	var res CloneResult
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		from, err := q.AcademicsYear(ctx, sqlc.AcademicsYearParams{TenantID: p.TenantID, ID: fromID})
		if err != nil || !p.CanAccessBranch(from.BranchID) {
			return apperr.NotFound("Academic year")
		}
		to, err := openYear(ctx, q, p, toID)
		if err != nil {
			return err
		}
		if from.BranchID != to.BranchID {
			return apperr.Rule("year_branch_mismatch", "Both years must belong to the same branch.")
		}
		if n, err := q.CountYearSections(ctx, sqlc.CountYearSectionsParams{TenantID: p.TenantID, AcademicYearID: toID}); err != nil {
			return err
		} else if n > 0 {
			return apperr.Conflict("target_not_empty", "The target year already has sections.")
		}

		secs, err := q.ListYearSections(ctx, sqlc.ListYearSectionsParams{TenantID: p.TenantID, AcademicYearID: fromID})
		if err != nil {
			return err
		}
		for _, sc := range secs {
			if err := q.InsertSection(ctx, sqlc.InsertSectionParams{
				ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID, ClassID: sc.ClassID, AcademicYearID: toID, Name: sc.Name,
				Capacity: sc.Capacity, ClassTeacherID: sc.ClassTeacherID, RoomID: sc.RoomID, CreatedBy: &p.UserID,
			}); err != nil {
				return err
			}
		}
		res.Sections = len(secs)

		groups, err := q.ListYearElectiveGroups(ctx, sqlc.ListYearElectiveGroupsParams{TenantID: p.TenantID, AcademicYearID: fromID})
		if err != nil {
			return err
		}
		newGroup := map[uuid.UUID]uuid.UUID{}
		for _, g := range groups {
			gid, err := q.UpsertElectiveGroup(ctx, sqlc.UpsertElectiveGroupParams{
				ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID, ClassID: g.ClassID, AcademicYearID: toID,
				Name: g.Name, MinChoices: g.MinChoices, MaxChoices: g.MaxChoices,
			})
			if err != nil {
				return err
			}
			newGroup[g.ID] = gid
		}
		res.ElectiveGroups = len(groups)

		subs, err := q.ListYearClassSubjects(ctx, sqlc.ListYearClassSubjectsParams{TenantID: p.TenantID, AcademicYearID: fromID})
		if err != nil {
			return err
		}
		for _, cs := range subs {
			var gid *uuid.UUID
			if cs.ElectiveGroupID != nil {
				v := newGroup[*cs.ElectiveGroupID]
				gid = &v
			}
			if err := q.UpsertClassSubject(ctx, sqlc.UpsertClassSubjectParams{
				ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID, ClassID: cs.ClassID, AcademicYearID: toID, SubjectID: cs.SubjectID,
				PeriodsPerWeek: cs.PeriodsPerWeek, MaxMarks: nullable(cs.MaxMarks), PassMarks: nullable(cs.PassMarks),
				IsOptional: cs.IsOptional, ElectiveGroupID: gid, Sort: cs.Sort,
			}); err != nil {
				return err
			}
		}
		res.ClassSubjects = len(subs)
		return s.audit(ctx, tx, p, "academics.structure.clone", "academic_year", toID, &to.BranchID,
			map[string]any{"from_academic_year_id": fromID}, res, m)
	})
	return res, err
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
