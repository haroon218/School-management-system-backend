package students

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

var (
	errRollTaken  = apperr.Conflict("roll_no_taken", "Another student in this section already has this roll number.")
	errEnrolled   = apperr.Conflict("already_enrolled", "The student is already enrolled in this academic year.")
	errSectionFul = apperr.Rule("section_full", "The section has reached its capacity.")
	errEnrollment = apperr.NotFound("Enrollment")
)

// placement is a validated enrollment request.
type placement struct {
	yearID, classID uuid.UUID
	sectionID       *uuid.UUID
	rollNo          *string
	on              time.Time
}

func preparePlacement(in enrollmentRequest, def time.Time) (*placement, error) {
	pl := &placement{on: def, rollNo: trimPtr(in.RollNo)}
	pl.yearID, _ = uuid.Parse(in.AcademicYearID)
	pl.classID, _ = uuid.Parse(in.ClassID)
	var err error
	if pl.sectionID, err = optUUID("section_id", in.SectionID); err != nil {
		return nil, err
	}
	if in.EnrolledOn != nil {
		if pl.on, err = parseDate("enrolled_on", *in.EnrolledOn); err != nil {
			return nil, err
		}
	}
	if pl.rollNo != nil && pl.sectionID == nil {
		return nil, fieldErr("roll_no", "section", "A roll number needs a section.")
	}
	return pl, nil
}

// checkSection verifies the section belongs to the class and year and has room. Pass the enrollment being
// moved (if any) so it isn't counted against capacity twice.
func checkSection(ctx context.Context, q *sqlc.Queries, tenantID, sectionID, classID, yearID uuid.UUID, alreadyIn bool) error {
	sc, err := q.StudentsSection(ctx, sqlc.StudentsSectionParams{TenantID: tenantID, ID: sectionID})
	if database.IsNoRows(err) || (err == nil && (sc.ClassID != classID || sc.AcademicYearID != yearID)) {
		return fieldErr("section_id", "exists", "Section not found in this class and year.")
	}
	if err != nil {
		return err
	}
	if !alreadyIn && sc.Capacity != nil && sc.ActiveCount >= *sc.Capacity {
		return errSectionFul
	}
	return nil
}

func (s *Service) enroll(ctx context.Context, q *sqlc.Queries, p *auth.Principal, studentID, branchID uuid.UUID, pl placement) error {
	y, err := q.StudentsYear(ctx, sqlc.StudentsYearParams{TenantID: p.TenantID, ID: pl.yearID})
	if database.IsNoRows(err) || (err == nil && y.BranchID != branchID) {
		return fieldErr("academic_year_id", "exists", "Academic year not found in the student's branch.")
	}
	if err != nil {
		return err
	}
	if y.Status == "closed" {
		return apperr.Rule("year_closed", "This academic year is closed.")
	}
	cb, err := q.StudentsClassBranch(ctx, sqlc.StudentsClassBranchParams{TenantID: p.TenantID, ID: pl.classID})
	if database.IsNoRows(err) || (err == nil && cb != branchID) {
		return fieldErr("class_id", "exists", "Class not found in the student's branch.")
	}
	if err != nil {
		return err
	}
	if pl.sectionID != nil {
		if err := checkSection(ctx, q, p.TenantID, *pl.sectionID, pl.classID, pl.yearID, false); err != nil {
			return err
		}
	}
	err = q.InsertEnrollment(ctx, sqlc.InsertEnrollmentParams{
		ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID, StudentID: studentID, AcademicYearID: pl.yearID,
		ClassID: pl.classID, SectionID: pl.sectionID, RollNo: pl.rollNo, EnrolledOn: pgDate(pl.on), CreatedBy: &p.UserID,
	})
	return enrollmentErr(err)
}

func enrollmentErr(err error) error {
	if c, ok := database.IsUniqueViolation(err); ok {
		if strings.Contains(c, "section_roll") {
			return errRollTaken
		}
		return errEnrolled
	}
	return err
}

// Enroll places an existing student into a class (and optionally a section) for an academic year.
func (s *Service) Enroll(ctx context.Context, p *auth.Principal, studentID uuid.UUID, in enrollmentRequest, m audit.Meta) (StudentResponse, error) {
	var out StudentResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		st, err := loadProfile(ctx, q, p, studentID)
		if err != nil {
			return err
		}
		if st.Status != "active" {
			return apperr.Rule("student_inactive", "Only active students can be enrolled.")
		}
		pl, err := preparePlacement(in, s.clock.Now().UTC().Truncate(24*time.Hour))
		if err != nil {
			return err
		}
		if err := s.enroll(ctx, q, p, studentID, st.BranchID, *pl); err != nil {
			return err
		}
		if out, err = load(ctx, q, p, studentID); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "students.enrollment.create", "student", studentID, &st.BranchID, nil, in, m)
	})
	return out, err
}

// UpdatePlacement changes the section and/or roll number of an active enrollment (class changes are
// promotions, handled in 1.17).
func (s *Service) UpdatePlacement(ctx context.Context, p *auth.Principal, id uuid.UUID, in placementRequest, m audit.Meta) (StudentResponse, error) {
	var out StudentResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		e, err := q.GetEnrollment(ctx, sqlc.GetEnrollmentParams{TenantID: p.TenantID, ID: id})
		if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(e.BranchID)) {
			return errEnrollment
		}
		if err != nil {
			return err
		}
		if e.Status != "active" {
			return apperr.Rule("enrollment_closed", "Only active enrollments can be changed.")
		}
		section, roll := e.SectionID, e.RollNo
		if in.SectionID != nil {
			if section, err = optUUID("section_id", in.SectionID); err != nil {
				return err
			}
		}
		if in.RollNo != nil {
			roll = trimPtr(in.RollNo)
		}
		if roll != nil && section == nil {
			return fieldErr("roll_no", "section", "A roll number needs a section.")
		}
		if section != nil {
			same := e.SectionID != nil && *e.SectionID == *section
			if err := checkSection(ctx, q, p.TenantID, *section, e.ClassID, e.AcademicYearID, same); err != nil {
				return err
			}
		}
		if err := enrollmentErr(q.UpdateEnrollmentPlacement(ctx, sqlc.UpdateEnrollmentPlacementParams{
			SectionID: section, RollNo: roll, UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: id,
		})); err != nil {
			return err
		}
		if out, err = load(ctx, q, p, e.StudentID); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "students.enrollment.update", "enrollment", id, &e.BranchID,
			map[string]any{"section_id": e.SectionID, "roll_no": e.RollNo},
			map[string]any{"section_id": section, "roll_no": roll}, m)
	})
	return out, err
}
