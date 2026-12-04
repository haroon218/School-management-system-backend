package academics

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

type assignmentRequest struct {
	SectionID  string `json:"section_id" validate:"required,uuid"`
	SubjectID  string `json:"subject_id" validate:"required,uuid"`
	EmployeeID string `json:"employee_id" validate:"required,uuid"`
	Role       string `json:"role" validate:"omitempty,oneof=primary assistant"`
}

type classTeacherRequest struct {
	EmployeeID *string `json:"employee_id" validate:"omitempty,uuid"` // null clears
}

// AssignmentResponse is one teacher → section subject link.
type AssignmentResponse struct {
	ID             uuid.UUID `json:"id"`
	AcademicYearID uuid.UUID `json:"academic_year_id"`
	SectionID      uuid.UUID `json:"section_id"`
	SectionName    string    `json:"section_name"`
	ClassID        uuid.UUID `json:"class_id"`
	ClassName      string    `json:"class_name"`
	SubjectID      uuid.UUID `json:"subject_id"`
	SubjectName    string    `json:"subject_name"`
	EmployeeID     uuid.UUID `json:"employee_id"`
	EmployeeName   string    `json:"employee_name"`
	Role           string    `json:"role"`
}

// AssignmentFilter narrows ListAssignments.
type AssignmentFilter struct {
	AcademicYearID, SectionID, EmployeeID *uuid.UUID
}

// ListAssignments returns teacher assignments in visible branches.
func (s *Service) ListAssignments(ctx context.Context, p *auth.Principal, f AssignmentFilter) ([]AssignmentResponse, error) {
	out := []AssignmentResponse{}
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := sqlc.New(tx).ListTeacherAssignments(ctx, sqlc.ListTeacherAssignmentsParams{
			TenantID: p.TenantID, AcademicYearID: f.AcademicYearID, SectionID: f.SectionID, EmployeeID: f.EmployeeID, BranchIds: scopeIDs(p),
		})
		for _, r := range rows {
			out = append(out, AssignmentResponse(r))
		}
		return err
	})
	return out, err
}

// teacherFor checks that an employee can teach in the branch.
func teacherFor(ctx context.Context, q *sqlc.Queries, tenantID, employeeID, branchID uuid.UUID) error {
	e, err := q.AcademicsEmployee(ctx, sqlc.AcademicsEmployeeParams{TenantID: tenantID, ID: employeeID})
	if database.IsNoRows(err) {
		return apperr.Validation([]apperr.FieldError{{Field: "employee_id", Code: "exists", Message: "Employee not found."}})
	} else if err != nil {
		return err
	}
	switch {
	case e.BranchID != branchID:
		return apperr.Rule("employee_branch_mismatch", "This employee works at another branch.")
	case !e.IsTeaching:
		return apperr.Rule("not_teaching_staff", e.FullName+" isn't marked as teaching staff.")
	case e.Status != "active" && e.Status != "on_leave":
		return apperr.Rule("employee_inactive", e.FullName+" no longer works here.")
	}
	return nil
}

// Assign links a teacher to a subject of a section. The subject must be in the class's curriculum for the
// section's year; a section subject has at most one primary teacher.
func (s *Service) Assign(ctx context.Context, p *auth.Principal, in assignmentRequest, m audit.Meta) (AssignmentResponse, error) {
	sectionID, _ := uuid.Parse(in.SectionID)
	subjectID, _ := uuid.Parse(in.SubjectID)
	employeeID, _ := uuid.Parse(in.EmployeeID)
	role := in.Role
	if role == "" {
		role = "primary"
	}
	var out AssignmentResponse
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		sec, err := loadSection(ctx, q, p, sectionID)
		if err != nil {
			return err
		}
		if _, err := openYear(ctx, q, p, sec.AcademicYearID); err != nil {
			return err
		}
		if ok, err := q.ClassSubjectExists(ctx, sqlc.ClassSubjectExistsParams{
			TenantID: p.TenantID, ClassID: sec.ClassID, AcademicYearID: sec.AcademicYearID, SubjectID: subjectID,
		}); err != nil {
			return err
		} else if !ok {
			return apperr.Rule("subject_not_in_class", "Add this subject to the class curriculum first.")
		}
		if err := teacherFor(ctx, q, p.TenantID, employeeID, sec.BranchID); err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.InsertTeacherAssignment(ctx, sqlc.InsertTeacherAssignmentParams{
			ID: id, TenantID: p.TenantID, AcademicYearID: sec.AcademicYearID, SectionID: sectionID, SubjectID: subjectID,
			EmployeeID: employeeID, Role: role, CreatedBy: &p.UserID,
		}); err != nil {
			if c, ok := database.IsUniqueViolation(err); ok {
				if c == "ux_teacher_assignments__primary" {
					return apperr.Conflict("primary_exists", "This subject already has a primary teacher in the section.")
				}
				return apperr.Conflict("already_assigned", "This teacher is already assigned to the subject.")
			}
			return err
		}
		rows, err := q.ListTeacherAssignments(ctx, sqlc.ListTeacherAssignmentsParams{TenantID: p.TenantID, SectionID: &sectionID})
		if err != nil {
			return err
		}
		for _, r := range rows {
			if r.ID == id {
				out = AssignmentResponse(r)
			}
		}
		return s.audit(ctx, tx, p, "academics.assignment.create", "teacher_assignment", id, &sec.BranchID, nil, out, m)
	})
	return out, err
}

// Unassign removes a teacher assignment of an open year.
func (s *Service) Unassign(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		a, err := q.GetTeacherAssignment(ctx, sqlc.GetTeacherAssignmentParams{TenantID: p.TenantID, ID: id})
		if err != nil || !p.CanAccessBranch(a.BranchID) {
			return apperr.NotFound("Teacher assignment")
		}
		if _, err := openYear(ctx, q, p, a.AcademicYearID); err != nil {
			return err
		}
		if err := q.DeleteTeacherAssignment(ctx, sqlc.DeleteTeacherAssignmentParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "academics.assignment.delete", "teacher_assignment", id, &a.BranchID, map[string]any{"section_id": a.SectionID}, nil, m)
	})
}

// SetClassTeacher sets or clears a section's class teacher.
func (s *Service) SetClassTeacher(ctx context.Context, p *auth.Principal, sectionID uuid.UUID, in classTeacherRequest, m audit.Meta) (SectionResponse, error) {
	employeeID, err := parseOptUUID("employee_id", in.EmployeeID)
	if err != nil {
		return SectionResponse{}, err
	}
	var out SectionResponse
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		before, err := loadSection(ctx, q, p, sectionID)
		if err != nil {
			return err
		}
		if _, err := openYear(ctx, q, p, before.AcademicYearID); err != nil {
			return err
		}
		if employeeID != nil {
			if err := teacherFor(ctx, q, p.TenantID, *employeeID, before.BranchID); err != nil {
				return err
			}
		}
		if err := q.SetSectionClassTeacher(ctx, sqlc.SetSectionClassTeacherParams{
			ClassTeacherID: employeeID, UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: sectionID,
		}); err != nil {
			return err
		}
		if out, err = loadSection(ctx, q, p, sectionID); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "academics.section.class_teacher", "section", sectionID, &before.BranchID,
			map[string]any{"class_teacher_id": before.ClassTeacherID}, map[string]any{"class_teacher_id": out.ClassTeacherID}, m)
	})
	return out, err
}
