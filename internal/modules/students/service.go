package students

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/clock"
	"github.com/haroon218/school-management-system-backend/internal/core/customfields"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/core/jobs"
	"github.com/haroon218/school-management-system-backend/internal/core/validate"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Service implements M04.
type Service struct {
	db      *pgxpool.Pool
	clock   clock.Clock
	numbers Numbers
	jobs    *jobs.Queue
	portal  PortalInviter
}

var (
	errBranchScope  = apperr.ForbiddenCode("branch_scope", "You can only manage students of your own branches.")
	errAdmissionNo  = apperr.Conflict("admission_no_taken", "Another student already has this admission number.")
	errStudentFound = apperr.NotFound("Student")
)

func (s *Service) audit(ctx context.Context, tx pgx.Tx, p *auth.Principal, action, entity string, id uuid.UUID,
	branchID *uuid.UUID, before, after any, m audit.Meta) error {
	return audit.Write(ctx, tx, audit.Entry{
		TenantID: p.TenantID, ActorID: &p.UserID, Action: action, EntityType: entity, EntityID: &id,
		BranchID: branchID, Before: before, After: after,
	}, m)
}

// StudentFilter narrows the student list.
type StudentFilter struct {
	Q                                            string
	Status                                       string
	BranchID, AcademicYearID, ClassID, SectionID *uuid.UUID
	// Custom: custom-field filters, field key → value (query `cf.<key>=`).
	Custom map[string]string
}

// ListStudents returns students (newest first, keyset-paginated) with their enrollment in the given year
// (or their latest one).
func (s *Service) ListStudents(ctx context.Context, p *auth.Principal, f StudentFilter, page httpx.PageParams) ([]StudentSummary, httpx.ListMeta, error) {
	arg := sqlc.ListStudentsParams{
		TenantID: p.TenantID, BranchID: f.BranchID, AcademicYearID: f.AcademicYearID, ClassID: f.ClassID,
		SectionID: f.SectionID, Lim: int32(page.Limit + 1), //nolint:gosec // limit ≤ 100
	}
	if len(p.BranchIDs) > 0 {
		arg.BranchIds = p.BranchIDs
	}
	if q := escapeLike(f.Q); q != "" {
		arg.Q = &q
	}
	if f.Status != "" {
		arg.Status = &f.Status
	}
	if page.Cursor != nil {
		arg.CursorTs, arg.CursorID = &page.Cursor.T, &page.Cursor.ID
	}
	out := []StudentSummary{}
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		if len(f.Custom) > 0 {
			defs, err := customfields.Load(ctx, sqlc.New(tx), p.TenantID, "student")
			if err != nil {
				return err
			}
			filter, errs := customfields.Filter(defs, f.Custom)
			if len(errs) > 0 {
				return apperr.Validation(errs)
			}
			arg.Custom = filter
		}
		rows, err := sqlc.New(tx).ListStudents(ctx, arg)
		for _, r := range rows {
			st := StudentSummary{
				ID: r.ID, BranchID: r.BranchID, AdmissionNo: r.AdmissionNo, FullName: r.FullName, FirstName: r.FirstName,
				LastName: r.LastName, Gender: r.Gender, DOB: fromPG(r.Dob), Status: r.Status, PhotoFileID: r.PhotoFileID,
				CreatedAt: r.CreatedAt, CustomFields: r.CustomFields,
			}
			if r.EnrollmentID != nil {
				st.Enrollment = &EnrollmentRef{
					ID: *r.EnrollmentID, AcademicYearID: *r.AcademicYearID, ClassID: *r.ClassID, ClassName: r.ClassName,
					SectionID: r.SectionID, SectionName: r.SectionName, RollNo: r.RollNo, Status: *r.EnrollmentStatus,
				}
			}
			out = append(out, st)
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

// GetStudent returns the 360° view.
func (s *Service) GetStudent(ctx context.Context, p *auth.Principal, id uuid.UUID) (StudentResponse, error) {
	var out StudentResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		out, err = load(ctx, sqlc.New(tx), p, id)
		return err
	})
	return out, err
}

func loadProfile(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.GetStudentRow, error) {
	r, err := q.GetStudent(ctx, sqlc.GetStudentParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(r.BranchID)) {
		return r, errStudentFound
	}
	return r, err
}

func load(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (StudentResponse, error) {
	r, err := loadProfile(ctx, q, p, id)
	if err != nil {
		return StudentResponse{}, err
	}
	out := StudentResponse{
		ID: r.ID, BranchID: r.BranchID, AdmissionNo: r.AdmissionNo, FirstName: r.FirstName, LastName: r.LastName,
		FullName: r.FullName, DOB: fromPG(r.Dob), Gender: r.Gender, BloodGroup: r.BloodGroup, NationalID: r.NationalID,
		Religion: r.Religion, Nationality: r.Nationality, PhotoFileID: r.PhotoFileID, Address: r.Address,
		PreviousSchool: r.PreviousSchool, MedicalNotes: r.MedicalNotes, AdmissionDate: fromPG(r.AdmissionDate),
		Category: r.Category, HouseID: r.HouseID, Status: r.Status, CustomFields: r.CustomFields,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		Guardians: []GuardianLink{}, Enrollments: []EnrollmentResponse{}, Siblings: []Sibling{},
	}
	gs, err := q.ListStudentGuardians(ctx, sqlc.ListStudentGuardiansParams{TenantID: p.TenantID, StudentID: id})
	if err != nil {
		return out, err
	}
	for _, g := range gs {
		out.Guardians = append(out.Guardians, GuardianLink(g))
	}
	es, err := q.ListStudentEnrollments(ctx, sqlc.ListStudentEnrollmentsParams{TenantID: p.TenantID, StudentID: id})
	if err != nil {
		return out, err
	}
	for _, e := range es {
		out.Enrollments = append(out.Enrollments, EnrollmentResponse{
			ID: e.ID, AcademicYearID: e.AcademicYearID, AcademicYearName: e.AcademicYearName, ClassID: e.ClassID,
			ClassName: e.ClassName, SectionID: e.SectionID, SectionName: e.SectionName, RollNo: e.RollNo, Status: e.Status,
			EnrolledOn: fromPG(e.EnrolledOn), LeftOn: fromPG(e.LeftOn), LeaveReason: e.LeaveReason,
		})
	}
	sibs, err := q.ListSiblings(ctx, sqlc.ListSiblingsParams{TenantID: p.TenantID, StudentID: id})
	if err != nil {
		return out, err
	}
	for _, sb := range sibs {
		if p.CanAccessBranch(sb.BranchID) {
			out.Siblings = append(out.Siblings, Sibling(sb))
		}
	}
	return out, nil
}

// profile holds validated student fields.
type profile struct {
	first, last                    string
	dob, admission                 time.Time
	gender                         string
	blood, nationalID, religion    *string
	nationality, prevSchool, notes *string
	category                       *string
	houseID                        *uuid.UUID
	address, custom                []byte
}

func (pr *profile) check(now time.Time) error {
	if pr.first == "" {
		return fieldErr("first_name", "required", "First name is required.")
	}
	if !pr.dob.Before(now) {
		return fieldErr("dob", "past", "Date of birth must be in the past.")
	}
	if pr.admission.Before(pr.dob) {
		return fieldErr("admission_date", "after", "Admission date can't be before the date of birth.")
	}
	if pr.nationality != nil {
		up := strings.ToUpper(*pr.nationality)
		pr.nationality = &up
	}
	return nil
}

func checkHouse(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, houseID *uuid.UUID, branchID uuid.UUID) error {
	if houseID == nil {
		return nil
	}
	b, err := q.StudentsHouseBranch(ctx, sqlc.StudentsHouseBranchParams{TenantID: tenantID, ID: *houseID})
	if database.IsNoRows(err) || (err == nil && b != branchID) {
		return fieldErr("house_id", "exists", "House not found in this branch.")
	}
	return err
}

// CreateStudent admits a student: profile, optional guardians and an optional first enrollment, in one
// transaction. The admission number comes from the branch's `admission` sequence unless given.
func (s *Service) CreateStudent(ctx context.Context, p *auth.Principal, in studentRequest, m audit.Meta) (StudentResponse, error) {
	var out StudentResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		id, err := s.admit(ctx, tx, q, p, in)
		if err != nil {
			return err
		}
		if out, err = load(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "students.student.create", "student", id, &out.BranchID, nil, out, m)
	})
	return out, err
}

// localToday is today's date in the school's time zone.
func (s *Service) localToday(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) time.Time {
	tz, _ := q.StuTenantTimezone(ctx, tenantID)
	return clock.DateIn(s.clock.Now(), tz)
}

// admit validates and inserts one student (with guardians and enrollment) inside tx. Used by CreateStudent
// and the CSV import, so both apply exactly the same rules.
func (s *Service) admit(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, in studentRequest) (uuid.UUID, error) {
	branchID, err := uuid.Parse(in.BranchID)
	if err != nil {
		return uuid.Nil, fieldErr("branch_id", "uuid", "Must be a UUID.")
	}
	if !p.CanAccessBranch(branchID) {
		return uuid.Nil, errBranchScope
	}
	now := s.localToday(ctx, q, p.TenantID)
	pr := profile{
		first: strings.TrimSpace(in.FirstName), last: strings.TrimSpace(in.LastName), gender: in.Gender,
		blood: in.BloodGroup, nationalID: trimPtr(in.NationalID), religion: trimPtr(in.Religion),
		nationality: trimPtr(in.Nationality), prevSchool: trimPtr(in.PreviousSchool), notes: trimPtr(in.MedicalNotes),
		category: trimPtr(in.Category), admission: now,
	}
	if pr.dob, err = parseDate("dob", in.DOB); err != nil {
		return uuid.Nil, err
	}
	if in.AdmissionDate != nil {
		if pr.admission, err = parseDate("admission_date", *in.AdmissionDate); err != nil {
			return uuid.Nil, err
		}
	}
	if pr.houseID, err = optUUID("house_id", in.HouseID); err != nil {
		return uuid.Nil, err
	}
	if pr.address, err = object("address", in.Address, "{}"); err != nil {
		return uuid.Nil, err
	}
	if pr.custom, err = customValues(ctx, q, p.TenantID, "student", nil, in.CustomFields); err != nil {
		return uuid.Nil, err
	}
	if err := pr.check(now); err != nil {
		return uuid.Nil, err
	}
	links, err := prepareLinks(in.Guardians)
	if err != nil {
		return uuid.Nil, err
	}
	docs := make([]uuid.UUID, len(in.Documents))
	for i, d := range in.Documents {
		if docs[i], err = checkDocument(d.Type, d.FileID); err != nil {
			return uuid.Nil, err
		}
	}
	var enr *placement
	if in.Enrollment != nil {
		if enr, err = preparePlacement(*in.Enrollment, pr.admission); err != nil {
			return uuid.Nil, err
		}
	}
	if ok, err := q.StudentsBranchExists(ctx, sqlc.StudentsBranchExistsParams{TenantID: p.TenantID, ID: branchID}); err != nil {
		return uuid.Nil, err
	} else if !ok {
		return uuid.Nil, fieldErr("branch_id", "exists", "Branch not found.")
	}
	if err := checkHouse(ctx, q, p.TenantID, pr.houseID, branchID); err != nil {
		return uuid.Nil, err
	}
	// The plan caps active students (M00: 402 plan_limit_reached). Counted inside tx, so an import sees the
	// rows it has added so far.
	if cap, err := q.StudentsCapacity(ctx, p.TenantID); err != nil {
		return uuid.Nil, err
	} else if cap.MaxStudents >= 0 && cap.Active >= cap.MaxStudents {
		return uuid.Nil, apperr.PlanLimit("students")
	}
	admNo := ""
	if in.AdmissionNo != nil && strings.TrimSpace(*in.AdmissionNo) != "" {
		admNo = strings.ToUpper(strings.TrimSpace(*in.AdmissionNo))
	} else if admNo, err = s.numbers.NextNumber(ctx, tx, p.TenantID, "admission", &branchID); err != nil {
		return uuid.Nil, err
	}
	id := uuid.Must(uuid.NewV7())
	if err := q.InsertStudent(ctx, sqlc.InsertStudentParams{
		ID: id, TenantID: p.TenantID, BranchID: branchID, AdmissionNo: admNo, FirstName: pr.first, LastName: pr.last,
		Dob: pgDate(pr.dob), Gender: pr.gender, BloodGroup: pr.blood, NationalID: pr.nationalID, Religion: pr.religion,
		Nationality: pr.nationality, Address: pr.address, PreviousSchool: pr.prevSchool, MedicalNotes: pr.notes,
		AdmissionDate: pgDate(pr.admission), Category: pr.category, HouseID: pr.houseID, CustomFields: pr.custom,
		CreatedBy: &p.UserID,
	}); err != nil {
		if _, ok := database.IsUniqueViolation(err); ok {
			return uuid.Nil, errAdmissionNo
		}
		return uuid.Nil, err
	}
	for _, l := range links {
		if err := s.link(ctx, q, p, id, l); err != nil {
			return uuid.Nil, err
		}
	}
	if enr != nil {
		if err := s.enroll(ctx, q, p, id, branchID, *enr); err != nil {
			return uuid.Nil, err
		}
	}
	for i, d := range in.Documents {
		if _, err := attachDocument(ctx, q, p, id, d.Type, docs[i]); err != nil {
			return uuid.Nil, err
		}
	}
	return id, nil
}

// UpdateStudent patches the profile. (Branch moves go through transfers; status through promotion/leaving.)
func (s *Service) UpdateStudent(ctx context.Context, p *auth.Principal, id uuid.UUID, in studentPatch, m audit.Meta) (StudentResponse, error) {
	var out StudentResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		cur, err := loadProfile(ctx, q, p, id)
		if err != nil {
			return err
		}
		before, err := load(ctx, q, p, id)
		if err != nil {
			return err
		}
		pr := profile{
			first: cur.FirstName, last: cur.LastName, dob: cur.Dob.Time, admission: cur.AdmissionDate.Time, gender: cur.Gender,
			blood: cur.BloodGroup, nationalID: cur.NationalID, religion: cur.Religion, nationality: cur.Nationality,
			prevSchool: cur.PreviousSchool, notes: cur.MedicalNotes, category: cur.Category, houseID: cur.HouseID,
			address: cur.Address, custom: cur.CustomFields,
		}
		if err := applyPatch(&pr, in); err != nil {
			return err
		}
		if in.CustomFields != nil {
			if pr.custom, err = customValues(ctx, q, p.TenantID, "student", cur.CustomFields, in.CustomFields); err != nil {
				return err
			}
		}
		if err := pr.check(s.clock.Now()); err != nil {
			return err
		}
		if err := checkHouse(ctx, q, p.TenantID, pr.houseID, cur.BranchID); err != nil {
			return err
		}
		if err := q.UpdateStudent(ctx, sqlc.UpdateStudentParams{
			FirstName: pr.first, LastName: pr.last, Dob: pgDate(pr.dob), Gender: pr.gender, BloodGroup: pr.blood,
			NationalID: pr.nationalID, Religion: pr.religion, Nationality: pr.nationality, Address: pr.address,
			PreviousSchool: pr.prevSchool, MedicalNotes: pr.notes, AdmissionDate: pgDate(pr.admission),
			Category: pr.category, HouseID: pr.houseID, CustomFields: pr.custom, UpdatedBy: &p.UserID,
			TenantID: p.TenantID, ID: id,
		}); err != nil {
			return err
		}
		if out, err = load(ctx, q, p, id); err != nil {
			return err
		}
		before.Guardians, before.Enrollments, before.Siblings = nil, nil, nil
		after := out
		after.Guardians, after.Enrollments, after.Siblings = nil, nil, nil
		return s.audit(ctx, tx, p, "students.student.update", "student", id, &cur.BranchID, before, after, m)
	})
	return out, err
}

func applyPatch(pr *profile, in studentPatch) error {
	var err error
	str := func(dst **string, v *string) {
		if v != nil {
			*dst = trimPtr(v)
		}
	}
	if in.FirstName != nil {
		pr.first = strings.TrimSpace(*in.FirstName)
	}
	if in.LastName != nil {
		pr.last = strings.TrimSpace(*in.LastName)
	}
	if in.DOB != nil {
		if pr.dob, err = parseDate("dob", *in.DOB); err != nil {
			return err
		}
	}
	if in.AdmissionDate != nil {
		if pr.admission, err = parseDate("admission_date", *in.AdmissionDate); err != nil {
			return err
		}
	}
	if in.Gender != nil {
		pr.gender = *in.Gender
	}
	str(&pr.blood, in.BloodGroup)
	str(&pr.nationalID, in.NationalID)
	str(&pr.religion, in.Religion)
	str(&pr.nationality, in.Nationality)
	str(&pr.prevSchool, in.PreviousSchool)
	str(&pr.notes, in.MedicalNotes)
	str(&pr.category, in.Category)
	if in.HouseID != nil {
		if pr.houseID, err = optUUID("house_id", in.HouseID); err != nil {
			return err
		}
	}
	if in.Address != nil {
		if pr.address, err = object("address", in.Address, "{}"); err != nil {
			return err
		}
	}
	return nil
}

// ArchiveStudent soft-deletes a student (hidden from lists; history and ledgers are kept).
func (s *Service) ArchiveStudent(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		cur, err := loadProfile(ctx, q, p, id)
		if err != nil {
			return err
		}
		if err := q.ArchiveStudent(ctx, sqlc.ArchiveStudentParams{UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "students.student.archive", "student", id, &cur.BranchID,
			map[string]any{"admission_no": cur.AdmissionNo, "full_name": cur.FullName}, nil, m)
	})
}

// AdmitInTx admits a student from a body shaped like POST /students, inside the caller's transaction, with the
// same rules as CreateStudent (used by Admissions to enrol an accepted applicant). It returns the student id
// and admission number.
func (s *Service) AdmitInTx(ctx context.Context, tx pgx.Tx, p *auth.Principal, body []byte) (uuid.UUID, string, error) {
	var in studentRequest
	if err := json.Unmarshal(body, &in); err != nil {
		return uuid.Nil, "", apperr.Internal(err)
	}
	if err := validate.Struct(in); err != nil {
		return uuid.Nil, "", err
	}
	q := sqlc.New(tx)
	id, err := s.admit(ctx, tx, q, p, in)
	if err != nil {
		return uuid.Nil, "", err
	}
	st, err := loadProfile(ctx, q, p, id)
	if err != nil {
		return uuid.Nil, "", err
	}
	return id, st.AdmissionNo, nil
}

// ListColumns returns the student custom fields shown in lists and exports (active, "show in list").
func (s *Service) ListColumns(ctx context.Context, p *auth.Principal) ([]customfields.Def, error) {
	var out []customfields.Def
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		defs, err := customfields.Load(ctx, sqlc.New(tx), p.TenantID, "student")
		for _, d := range defs {
			if d.Active && d.InList {
				out = append(out, d)
			}
		}
		return err
	})
	return out, err
}
