package admissions

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Application is an admission application with its test, fee and decision.
type Application struct {
	ID                   uuid.UUID       `json:"id"`
	BranchID             uuid.UUID       `json:"branch_id"`
	BranchName           string          `json:"branch_name"`
	AcademicYearID       uuid.UUID       `json:"academic_year_id"`
	YearName             string          `json:"year_name"`
	ClassID              uuid.UUID       `json:"class_id"`
	ClassName            string          `json:"class_name"`
	EnquiryID            *uuid.UUID      `json:"enquiry_id"`
	ApplicationNo        string          `json:"application_no"`
	Source               string          `json:"source"`
	FirstName            string          `json:"first_name"`
	LastName             string          `json:"last_name"`
	DOB                  string          `json:"dob"`
	Gender               string          `json:"gender"`
	PreviousSchool       *string         `json:"previous_school"`
	GuardianName         string          `json:"guardian_name"`
	GuardianRelationship string          `json:"guardian_relationship"`
	GuardianPhone        string          `json:"guardian_phone"`
	GuardianEmail        *string         `json:"guardian_email"`
	Address              *string         `json:"address"`
	Answers              json.RawMessage `json:"answers"`
	Status               string          `json:"status"`
	TestAt               *time.Time      `json:"test_at"`
	TestVenue            *string         `json:"test_venue"`
	TestScore            *Score          `json:"test_score"`
	TestMax              *Score          `json:"test_max"`
	TestRemarks          *string         `json:"test_remarks"`
	FeeMinor             int64           `json:"fee_minor"`
	FeePaidAt            *time.Time      `json:"fee_paid_at"`
	FeeReference         *string         `json:"fee_reference"`
	DecisionNote         *string         `json:"decision_note"`
	DecidedAt            *time.Time      `json:"decided_at"`
	DecidedByName        string          `json:"decided_by_name"`
	OfferExpiresOn       *string         `json:"offer_expires_on"`
	StudentID            *uuid.UUID      `json:"student_id"`
	AdmissionNo          string          `json:"admission_no"`
	EnrolledAt           *time.Time      `json:"enrolled_at"`
	CreatedAt            time.Time       `json:"created_at"`
	UpdatedAt            time.Time       `json:"updated_at"`
}

// ApplicationSummary is a row of the application list.
type ApplicationSummary struct {
	ID             uuid.UUID  `json:"id"`
	BranchID       uuid.UUID  `json:"branch_id"`
	AcademicYearID uuid.UUID  `json:"academic_year_id"`
	ClassID        uuid.UUID  `json:"class_id"`
	ClassName      string     `json:"class_name"`
	ApplicationNo  string     `json:"application_no"`
	Source         string     `json:"source"`
	FirstName      string     `json:"first_name"`
	LastName       string     `json:"last_name"`
	DOB            string     `json:"dob"`
	Gender         string     `json:"gender"`
	GuardianName   string     `json:"guardian_name"`
	GuardianPhone  string     `json:"guardian_phone"`
	Status         string     `json:"status"`
	TestAt         *time.Time `json:"test_at"`
	TestScore      *Score     `json:"test_score"`
	TestMax        *Score     `json:"test_max"`
	FeeMinor       int64      `json:"fee_minor"`
	FeePaidAt      *time.Time `json:"fee_paid_at"`
	StudentID      *uuid.UUID `json:"student_id"`
	CreatedAt      time.Time  `json:"created_at"`
}

// applicationRequest is the office form (branch, year, enquiry and fee) and, without those, the online form.
type applicationRequest struct {
	BranchID             string            `json:"branch_id" validate:"omitempty,uuid"`
	AcademicYearID       *string           `json:"academic_year_id" validate:"omitempty,uuid"`
	EnquiryID            *string           `json:"enquiry_id" validate:"omitempty,uuid"`
	FeeMinor             *int64            `json:"fee_minor" validate:"omitempty,min=0"`
	ClassID              string            `json:"class_id" validate:"required,uuid"`
	FirstName            string            `json:"first_name" validate:"required,max=80"`
	LastName             string            `json:"last_name" validate:"max=80"`
	DOB                  string            `json:"dob" validate:"required,datetime=2006-01-02"`
	Gender               string            `json:"gender" validate:"required,oneof=male female other"`
	PreviousSchool       *string           `json:"previous_school" validate:"omitempty,max=160"`
	GuardianName         string            `json:"guardian_name" validate:"required,min=2,max=120"`
	GuardianRelationship string            `json:"guardian_relationship" validate:"omitempty,oneof=father mother guardian grandparent sibling uncle aunt other"`
	GuardianPhone        string            `json:"guardian_phone" validate:"required,min=5,max=30"`
	GuardianEmail        *string           `json:"guardian_email" validate:"omitempty,email,max=254"`
	Address              *string           `json:"address" validate:"omitempty,max=500"`
	Answers              json.RawMessage   `json:"answers"`
	Documents            []documentRequest `json:"documents" validate:"max=20,dive"` // on create only (D045/D046)
}

type testRequest struct {
	TestAt time.Time `json:"test_at" validate:"required"`
	Venue  *string   `json:"venue" validate:"omitempty,max=200"`
}

type scoreRequest struct {
	Score   *Score  `json:"score"`
	Max     *Score  `json:"max"`
	Remarks *string `json:"remarks" validate:"omitempty,max=1000"`
}

type feeRequest struct {
	Paid      bool    `json:"paid"`
	Reference *string `json:"reference" validate:"omitempty,max=100"`
}

type decisionRequest struct {
	Status           string  `json:"status" validate:"required,oneof=accepted waitlisted rejected"`
	Note             *string `json:"note" validate:"omitempty,max=2000"`
	OfferExpiresOn   *string `json:"offer_expires_on" validate:"omitempty,datetime=2006-01-02"`
	OverrideCapacity bool    `json:"override_capacity"`
}

type withdrawRequest struct {
	Reason *string `json:"reason" validate:"omitempty,max=2000"`
}

type enrolRequest struct {
	SectionID     *string `json:"section_id" validate:"omitempty,uuid"`
	RollNo        *string `json:"roll_no" validate:"omitempty,max=20"`
	AdmissionDate *string `json:"admission_date" validate:"omitempty,datetime=2006-01-02"`
}

// ApplicationFilter narrows the application list.
type ApplicationFilter struct {
	BranchID, AcademicYearID, ClassID *uuid.UUID
	Status, Source, Q                 *string
}

// openStatuses can still be edited, tested and decided.
var openStatuses = []string{"submitted", "test_scheduled", "waitlisted", "accepted"}

func applicationRow(r sqlc.AdmGetApplicationRow) Application {
	a := Application{
		ID: r.ID, BranchID: r.BranchID, BranchName: r.BranchName, AcademicYearID: r.AcademicYearID, YearName: r.YearName,
		ClassID: r.ClassID, ClassName: r.ClassName, EnquiryID: r.EnquiryID, ApplicationNo: r.ApplicationNo,
		Source: r.Source, FirstName: r.FirstName, LastName: r.LastName, Gender: r.Gender,
		PreviousSchool: r.PreviousSchool, GuardianName: r.GuardianName, GuardianRelationship: r.GuardianRelationship,
		GuardianPhone: r.GuardianPhone, GuardianEmail: r.GuardianEmail, Address: r.Address,
		Answers: rawOr(r.Answers, "{}"), Status: r.Status, TestAt: r.TestAt, TestVenue: r.TestVenue,
		TestScore: scorePtr(r.TestScore), TestMax: scorePtr(r.TestMax), TestRemarks: r.TestRemarks,
		FeeMinor: r.FeeMinor, FeePaidAt: r.FeePaidAt, FeeReference: r.FeeReference, DecisionNote: r.DecisionNote,
		DecidedAt: r.DecidedAt, DecidedByName: r.DecidedByName, OfferExpiresOn: datePtr(r.OfferExpiresOn),
		StudentID: r.StudentID, AdmissionNo: r.AdmissionNo, EnrolledAt: r.EnrolledAt, CreatedAt: r.CreatedAt,
		UpdatedAt: r.UpdatedAt,
	}
	if d := datePtr(r.Dob); d != nil {
		a.DOB = *d
	}
	return a
}

func (s *Service) getApplication(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Application, error) {
	r, err := q.AdmGetApplication(ctx, sqlc.AdmGetApplicationParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(r.BranchID) {
		return Application{}, errApplication
	} else if err != nil {
		return Application{}, err
	}
	return applicationRow(r), nil
}

// lock loads and row-locks an application for a state change.
func (s *Service) lock(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Application, error) {
	r, err := q.AdmLockApplication(ctx, sqlc.AdmLockApplicationParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(r.BranchID) {
		return Application{}, errApplication
	} else if err != nil {
		return Application{}, err
	}
	return s.getApplication(ctx, q, p, id)
}

// applicant holds the cleaned applicant fields.
type applicant struct {
	classID                                            uuid.UUID
	first, last, gender, guardian, relationship, phone string
	dob                                                time.Time
	previousSchool, email, address                     *string
	answers                                            []byte
	docs                                               []parsedDoc
}

func applicantValues(in applicationRequest) (applicant, error) {
	v := applicant{first: strings.TrimSpace(in.FirstName), last: strings.TrimSpace(in.LastName), gender: in.Gender,
		guardian: strings.TrimSpace(in.GuardianName), relationship: in.GuardianRelationship,
		phone: strings.TrimSpace(in.GuardianPhone), previousSchool: trimPtr(in.PreviousSchool),
		email: trimPtr(in.GuardianEmail), address: trimPtr(in.Address)}
	if v.first == "" {
		return v, fieldErr("first_name", "required", "Enter the child's first name.")
	}
	if len(v.guardian) < 2 {
		return v, fieldErr("guardian_name", "required", "Enter the parent's or guardian's name.")
	}
	if v.relationship == "" {
		v.relationship = "father"
	}
	dob, err := time.Parse(time.DateOnly, in.DOB)
	if err != nil {
		return v, fieldErr("dob", "date", "Use a date like 2019-04-01.")
	}
	v.dob = dob
	v.docs, err = parseDocs(in.Documents)
	return v, err
}

// checkDuplicate refuses a second open application for the same child in the same year.
func checkDuplicate(ctx context.Context, q *sqlc.Queries, tenantID, yearID, self uuid.UUID, v applicant) error {
	d, err := q.AdmDuplicate(ctx, sqlc.AdmDuplicateParams{TenantID: tenantID, AcademicYearID: yearID, ID: self,
		FirstName: v.first, LastName: v.last, Dob: pgDate(&v.dob)})
	if database.IsNoRows(err) {
		return nil
	} else if err != nil {
		return err
	}
	return duplicateErr(d.ApplicationNo)
}

func (s *Service) insertApplication(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, branchID,
	yearID uuid.UUID, enquiryID *uuid.UUID, source string, fee int64, v applicant, m audit.Meta) (uuid.UUID, string, error) {
	if dob := v.dob; dob.After(s.clock.Now()) {
		return uuid.Nil, "", fieldErr("dob", "past", "The date of birth can't be in the future.")
	}
	id := newID()
	if err := checkDuplicate(ctx, q, p.TenantID, yearID, id, v); err != nil {
		return uuid.Nil, "", err
	}
	no, err := s.numbers.NextNumber(ctx, tx, p.TenantID, "application", &branchID)
	if err != nil {
		return uuid.Nil, "", err
	}
	if err := q.AdmInsertApplication(ctx, sqlc.AdmInsertApplicationParams{
		ID: id, TenantID: p.TenantID, BranchID: branchID, AcademicYearID: yearID, ClassID: v.classID,
		EnquiryID: enquiryID, ApplicationNo: no, Source: source, FirstName: v.first, LastName: v.last,
		Dob: pgDate(&v.dob), Gender: v.gender, PreviousSchool: v.previousSchool, GuardianName: v.guardian,
		GuardianRelationship: v.relationship, GuardianPhone: v.phone, GuardianEmail: v.email, Address: v.address,
		Answers: v.answers, FeeMinor: fee, CreatedBy: userPtr(p),
	}); err != nil {
		return uuid.Nil, "", err
	}
	if enquiryID != nil {
		if err := q.AdmLinkEnquiry(ctx, sqlc.AdmLinkEnquiryParams{ApplicationID: &id, TenantID: p.TenantID, ID: *enquiryID}); err != nil {
			return uuid.Nil, "", err
		}
	}
	if err := s.attachAll(ctx, tx, q, p, id, source == "online", v.docs); err != nil {
		return uuid.Nil, "", err
	}
	a, err := s.getApplication(ctx, q, p, id)
	if err != nil {
		return uuid.Nil, "", err
	}
	if err := s.notifyApplicant(ctx, tx, q, p.TenantID, NoticeReceived, a, ""); err != nil {
		return uuid.Nil, "", err
	}
	return id, no, s.audit(ctx, tx, p, "admissions.application.create", "admission_application", id, branchID, nil, a, m)
}

// CreateApplication enters an application at the office, optionally from an enquiry.
func (s *Service) CreateApplication(ctx context.Context, p *auth.Principal, in applicationRequest, m audit.Meta) (Application, error) {
	var out Application
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		if in.BranchID == "" {
			return fieldErr("branch_id", "required", "Pick the branch.")
		}
		b, err := s.branch(ctx, q, p, uuid.MustParse(in.BranchID))
		if err != nil {
			return err
		}
		yearID, err := optUUID("academic_year_id", in.AcademicYearID)
		if err != nil {
			return err
		}
		if yearID == nil {
			y, err := q.AdmActiveYear(ctx, sqlc.AdmActiveYearParams{TenantID: p.TenantID, BranchID: b.ID})
			if database.IsNoRows(err) {
				return fieldErr("academic_year_id", "required", "Pick the academic year the child is applying for.")
			} else if err != nil {
				return err
			}
			yearID = &y.ID
		}
		y, err := q.AdmYear(ctx, sqlc.AdmYearParams{TenantID: p.TenantID, ID: *yearID})
		if database.IsNoRows(err) || err == nil && y.BranchID != b.ID {
			return fieldErr("academic_year_id", "exists", "That academic year isn't in this branch.")
		} else if err != nil {
			return err
		}
		if y.Status == "closed" {
			return errYearClosed
		}
		v, err := applicantValues(in)
		if err != nil {
			return err
		}
		v.classID = uuid.MustParse(in.ClassID)
		if _, err := classIn(ctx, q, p.TenantID, b.ID, v.classID); err != nil {
			return err
		}
		form, err := getForm(ctx, q, p.TenantID, b)
		if err != nil {
			return err
		}
		if v.answers, err = cleanAnswers(form.Fields, in.Answers, false); err != nil {
			return err
		}
		fee := form.ApplicationFeeMinor
		if in.FeeMinor != nil {
			fee = *in.FeeMinor
		}
		enquiryID, err := optUUID("enquiry_id", in.EnquiryID)
		if err != nil {
			return err
		}
		if enquiryID != nil {
			e, err := s.getEnquiry(ctx, q, p, *enquiryID)
			if err != nil {
				return err
			}
			if e.BranchID != b.ID {
				return fieldErr("enquiry_id", "branch", "That enquiry is for another branch.")
			}
			if e.ApplicationID != nil {
				return errHasApplication
			}
		}
		id, _, err := s.insertApplication(ctx, tx, q, p, b.ID, y.ID, enquiryID, "office", fee, v, m)
		if err != nil {
			return err
		}
		out, err = s.getApplication(ctx, q, p, id)
		return err
	})
	return out, err
}

// UpdateApplication edits the applicant's details while the application is open.
func (s *Service) UpdateApplication(ctx context.Context, p *auth.Principal, id uuid.UUID, in applicationRequest, m audit.Meta) (Application, error) {
	var out Application
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.lock(ctx, q, p, id)
		if err != nil {
			return err
		}
		if !slices.Contains(openStatuses, before.Status) {
			return errNotOpen
		}
		v, err := applicantValues(in)
		if err != nil {
			return err
		}
		v.classID = uuid.MustParse(in.ClassID)
		if _, err := classIn(ctx, q, p.TenantID, before.BranchID, v.classID); err != nil {
			return err
		}
		b, err := s.branch(ctx, q, p, before.BranchID)
		if err != nil {
			return err
		}
		form, err := getForm(ctx, q, p.TenantID, b)
		if err != nil {
			return err
		}
		if v.answers, err = cleanAnswers(form.Fields, in.Answers, false); err != nil {
			return err
		}
		if v.dob.After(s.clock.Now()) {
			return fieldErr("dob", "past", "The date of birth can't be in the future.")
		}
		if err := checkDuplicate(ctx, q, p.TenantID, before.AcademicYearID, id, v); err != nil {
			return err
		}
		if err := q.AdmUpdateApplication(ctx, sqlc.AdmUpdateApplicationParams{
			ClassID: v.classID, FirstName: v.first, LastName: v.last, Dob: pgDate(&v.dob), Gender: v.gender,
			PreviousSchool: v.previousSchool, GuardianName: v.guardian, GuardianRelationship: v.relationship,
			GuardianPhone: v.phone, GuardianEmail: v.email, Address: v.address, Answers: v.answers,
			UpdatedBy: userPtr(p), TenantID: p.TenantID, ID: id,
		}); err != nil {
			return err
		}
		if out, err = s.getApplication(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "admissions.application.update", "admission_application", id, before.BranchID, before, out, m)
	})
	return out, err
}

// change runs a state change on a locked, open application and audits it.
func (s *Service) change(ctx context.Context, p *auth.Principal, id uuid.UUID, action string, allowed []string, m audit.Meta,
	fn func(context.Context, *sqlc.Queries, Application) error) (Application, error) {
	var out Application
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.lock(ctx, q, p, id)
		if err != nil {
			return err
		}
		if !slices.Contains(allowed, before.Status) {
			return errNotOpen
		}
		if err := fn(ctx, q, before); err != nil {
			return err
		}
		if out, err = s.getApplication(ctx, q, p, id); err != nil {
			return err
		}
		if err := s.notifyChange(ctx, tx, q, p.TenantID, before, out); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, action, "admission_application", id, before.BranchID, before, out, m)
	})
	return out, err
}

// ScheduleTest sets the entrance test; a submitted application becomes test_scheduled.
func (s *Service) ScheduleTest(ctx context.Context, p *auth.Principal, id uuid.UUID, in testRequest, m audit.Meta) (Application, error) {
	return s.change(ctx, p, id, "admissions.application.test", []string{"submitted", "test_scheduled", "waitlisted"}, m,
		func(ctx context.Context, q *sqlc.Queries, _ Application) error {
			at := in.TestAt
			return q.AdmScheduleTest(ctx, sqlc.AdmScheduleTestParams{TestAt: &at, TestVenue: trimPtr(in.Venue),
				UpdatedBy: userPtr(p), TenantID: p.TenantID, ID: id})
		})
}

// RecordScore stores (or, with no score, clears) the test result.
func (s *Service) RecordScore(ctx context.Context, p *auth.Principal, id uuid.UUID, in scoreRequest, m audit.Meta) (Application, error) {
	return s.change(ctx, p, id, "admissions.application.score", openStatuses, m,
		func(ctx context.Context, q *sqlc.Queries, _ Application) error {
			arg := sqlc.AdmRecordScoreParams{TestRemarks: trimPtr(in.Remarks), UpdatedBy: userPtr(p), TenantID: p.TenantID, ID: id}
			if in.Score != nil {
				if in.Max == nil || *in.Max <= 0 {
					return fieldErr("max", "required", "Enter the maximum marks.")
				}
				if *in.Score > *in.Max {
					return fieldErr("score", "max", "The score can't be more than the maximum.")
				}
				sc, mx := int32(*in.Score), int32(*in.Max)
				arg.TestScore, arg.TestMax = &sc, &mx
			}
			return q.AdmRecordScore(ctx, arg)
		})
}

// RecordFee marks the application fee paid (with a receipt reference) or unpaid.
func (s *Service) RecordFee(ctx context.Context, p *auth.Principal, id uuid.UUID, in feeRequest, m audit.Meta) (Application, error) {
	return s.change(ctx, p, id, "admissions.application.fee", append(slices.Clone(openStatuses), "rejected", "enrolled"), m,
		func(ctx context.Context, q *sqlc.Queries, a Application) error {
			arg := sqlc.AdmRecordFeeParams{UpdatedBy: userPtr(p), TenantID: p.TenantID, ID: id}
			if in.Paid {
				if a.FeeMinor == 0 {
					return fieldErr("paid", "no_fee", "This application has no fee.")
				}
				now := s.clock.Now()
				arg.FeePaidAt, arg.FeeReference = &now, trimPtr(in.Reference)
			}
			return q.AdmRecordFee(ctx, arg)
		})
}

// Decide accepts, waitlists or rejects. Accepting checks seats unless override_capacity.
func (s *Service) Decide(ctx context.Context, p *auth.Principal, id uuid.UUID, in decisionRequest, m audit.Meta) (Application, error) {
	return s.change(ctx, p, id, "admissions.application.decide", openStatuses, m,
		func(ctx context.Context, q *sqlc.Queries, a Application) error {
			expires, err := parseDate("offer_expires_on", in.OfferExpiresOn)
			if err != nil {
				return err
			}
			if in.Status != "accepted" {
				expires = nil
			}
			if in.Status == "accepted" && a.Status != "accepted" && !in.OverrideCapacity {
				seats, err := q.AdmSeats(ctx, sqlc.AdmSeatsParams{AcademicYearID: a.AcademicYearID, TenantID: p.TenantID, BranchID: a.BranchID})
				if err != nil {
					return err
				}
				for _, r := range seats {
					if r.ClassID == a.ClassID && !r.Unlimited && r.Enrolled+r.Accepted >= r.Capacity {
						return errClassFull
					}
				}
			}
			now := s.clock.Now()
			return q.AdmDecide(ctx, sqlc.AdmDecideParams{Status: in.Status, DecisionNote: trimPtr(in.Note), Now: &now,
				DecidedBy: userPtr(p), OfferExpiresOn: pgDate(expires), TenantID: p.TenantID, ID: id})
		})
}

// Withdraw closes an open application at the family's request.
func (s *Service) Withdraw(ctx context.Context, p *auth.Principal, id uuid.UUID, in withdrawRequest, m audit.Meta) (Application, error) {
	return s.change(ctx, p, id, "admissions.application.withdraw", openStatuses, m,
		func(ctx context.Context, q *sqlc.Queries, _ Application) error {
			now := s.clock.Now()
			return q.AdmDecide(ctx, sqlc.AdmDecideParams{Status: "withdrawn", DecisionNote: trimPtr(in.Reason), Now: &now,
				DecidedBy: userPtr(p), TenantID: p.TenantID, ID: id})
		})
}

// Enrol admits an accepted applicant as a student (reusing a guardian with the same phone) and closes the application.
func (s *Service) Enrol(ctx context.Context, p *auth.Principal, id uuid.UUID, in enrolRequest, m audit.Meta) (Application, error) {
	var out Application
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		a, err := s.lock(ctx, q, p, id)
		if err != nil {
			return err
		}
		if a.Status != "accepted" {
			return errNotAccepted
		}
		y, err := q.AdmYear(ctx, sqlc.AdmYearParams{TenantID: p.TenantID, ID: a.AcademicYearID})
		if err != nil {
			return err
		}
		if y.Status == "closed" {
			return errYearClosed
		}
		admitted := s.today(ctx, q, p.TenantID).Format(time.DateOnly)
		if in.AdmissionDate != nil {
			admitted = *in.AdmissionDate
		}
		link := map[string]any{"relationship": a.GuardianRelationship, "is_primary_contact": true, "is_fee_payer": true}
		g, err := q.AdmGuardianByPhone(ctx, sqlc.AdmGuardianByPhoneParams{TenantID: p.TenantID, Phone: a.GuardianPhone})
		switch {
		case err == nil:
			link["guardian_id"] = g.String()
		case database.IsNoRows(err):
			link["guardian"] = map[string]any{"full_name": a.GuardianName, "phone": a.GuardianPhone, "email": a.GuardianEmail}
		default:
			return err
		}
		enrol := map[string]any{"academic_year_id": a.AcademicYearID, "class_id": a.ClassID, "enrolled_on": admitted}
		if in.SectionID != nil {
			enrol["section_id"] = *in.SectionID
		}
		if r := trimPtr(in.RollNo); r != nil {
			enrol["roll_no"] = *r
		}
		docs, err := s.handOver(ctx, tx, q, p.TenantID, id)
		if err != nil {
			return err
		}
		body, _ := json.Marshal(map[string]any{
			"branch_id": a.BranchID, "first_name": a.FirstName, "last_name": a.LastName, "dob": a.DOB, "gender": a.Gender,
			"previous_school": a.PreviousSchool, "admission_date": admitted, "enrollment": enrol,
			"guardians": []any{link}, "documents": docs,
		})
		studentID, _, err := s.students.AdmitInTx(ctx, tx, p, body)
		if err != nil {
			return err
		}
		now := s.clock.Now()
		if err := q.AdmEnrolled(ctx, sqlc.AdmEnrolledParams{StudentID: &studentID, Now: &now, UpdatedBy: userPtr(p),
			TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		if out, err = s.getApplication(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "admissions.application.enrol", "admission_application", id, a.BranchID,
			map[string]any{"status": a.Status}, map[string]any{"status": out.Status, "student_id": studentID}, m)
	})
	return out, err
}

// GetApplication returns one application.
func (s *Service) GetApplication(ctx context.Context, p *auth.Principal, id uuid.UUID) (Application, error) {
	var out Application
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) (err error) {
		out, err = s.getApplication(ctx, q, p, id)
		return err
	})
	return out, err
}

// ListApplications pages applications, newest first.
func (s *Service) ListApplications(ctx context.Context, p *auth.Principal, f ApplicationFilter, page httpx.PageParams) ([]ApplicationSummary, httpx.ListMeta, error) {
	out := []ApplicationSummary{}
	meta := httpx.ListMeta{Limit: page.Limit}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		arg := sqlc.AdmListApplicationsParams{TenantID: p.TenantID, BranchID: f.BranchID, BranchIds: branchFilter(p),
			AcademicYearID: f.AcademicYearID, ClassID: f.ClassID, Status: f.Status, Source: f.Source, Q: f.Q,
			Lim: int32(page.Limit + 1)}
		if page.Cursor != nil {
			arg.CursorTs, arg.CursorID = &page.Cursor.T, &page.Cursor.ID
		}
		rows, err := q.AdmListApplications(ctx, arg)
		if err != nil {
			return err
		}
		if len(rows) > page.Limit {
			rows = rows[:page.Limit]
			last := rows[len(rows)-1]
			meta.HasMore, meta.NextCursor = true, httpx.Cursor{T: last.CreatedAt, ID: last.ID}.Encode()
		}
		for _, r := range rows {
			a := ApplicationSummary{
				ID: r.ID, BranchID: r.BranchID, AcademicYearID: r.AcademicYearID, ClassID: r.ClassID, ClassName: r.ClassName,
				ApplicationNo: r.ApplicationNo, Source: r.Source, FirstName: r.FirstName, LastName: r.LastName,
				Gender: r.Gender, GuardianName: r.GuardianName, GuardianPhone: r.GuardianPhone, Status: r.Status,
				TestAt: r.TestAt, TestScore: scorePtr(r.TestScore), TestMax: scorePtr(r.TestMax), FeeMinor: r.FeeMinor,
				FeePaidAt: r.FeePaidAt, StudentID: r.StudentID, CreatedAt: r.CreatedAt,
			}
			if d := datePtr(r.Dob); d != nil {
				a.DOB = *d
			}
			out = append(out, a)
		}
		return nil
	})
	return out, meta, err
}

// ── Seats, summary and lookups ──

// Seat is a class's seat availability for a year.
type Seat struct {
	ClassID   uuid.UUID `json:"class_id"`
	ClassName string    `json:"class_name"`
	Capacity  *int32    `json:"capacity"` // null = unlimited
	Enrolled  int32     `json:"enrolled"`
	Accepted  int32     `json:"accepted"`
	Pending   int32     `json:"pending"`
	Available *int32    `json:"available"` // capacity - enrolled - accepted; null = unlimited
}

// Seats lists seat availability per class of a branch's year (default: its active year).
func (s *Service) Seats(ctx context.Context, p *auth.Principal, branchID uuid.UUID, yearID *uuid.UUID) ([]Seat, error) {
	out := []Seat{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		y, err := s.year(ctx, q, p, branchID, yearID)
		if err != nil || y == nil {
			return err
		}
		rows, err := q.AdmSeats(ctx, sqlc.AdmSeatsParams{AcademicYearID: *y, TenantID: p.TenantID, BranchID: branchID})
		for _, r := range rows {
			st := Seat{ClassID: r.ClassID, ClassName: r.ClassName, Enrolled: r.Enrolled, Accepted: r.Accepted, Pending: r.Pending}
			if !r.Unlimited {
				c, a := r.Capacity, max(r.Capacity-r.Enrolled-r.Accepted, 0)
				st.Capacity, st.Available = &c, &a
			}
			out = append(out, st)
		}
		return err
	})
	return out, err
}

// year resolves a branch's academic year: the given one (checked) or the active one (nil when none).
func (s *Service) year(ctx context.Context, q *sqlc.Queries, p *auth.Principal, branchID uuid.UUID, yearID *uuid.UUID) (*uuid.UUID, error) {
	if _, err := s.branch(ctx, q, p, branchID); err != nil {
		return nil, err
	}
	if yearID != nil {
		y, err := q.AdmYear(ctx, sqlc.AdmYearParams{TenantID: p.TenantID, ID: *yearID})
		if database.IsNoRows(err) || err == nil && y.BranchID != branchID {
			return nil, fieldErr("academic_year_id", "exists", "That academic year isn't in this branch.")
		}
		return yearID, err
	}
	y, err := q.AdmActiveYear(ctx, sqlc.AdmActiveYearParams{TenantID: p.TenantID, BranchID: branchID})
	if database.IsNoRows(err) {
		return nil, nil
	}
	return &y.ID, err
}

// Summary is the admissions dashboard of a branch.
type Summary struct {
	AcademicYearID *uuid.UUID       `json:"academic_year_id"`
	Enquiries      map[string]int64 `json:"enquiries"`
	FollowUpsDue   int64            `json:"follow_ups_due"`
	Applications   map[string]int64 `json:"applications"`
}

// Summary counts the enquiry pipeline and the year's applications by status.
func (s *Service) Summary(ctx context.Context, p *auth.Principal, branchID uuid.UUID, yearID *uuid.UUID) (Summary, error) {
	out := Summary{Enquiries: map[string]int64{}, Applications: map[string]int64{}}
	for _, st := range []string{"new", "contacted", "visited", "applied", "lost"} {
		out.Enquiries[st] = 0
	}
	for _, st := range []string{"submitted", "test_scheduled", "accepted", "waitlisted", "rejected", "enrolled", "withdrawn"} {
		out.Applications[st] = 0
	}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		y, err := s.year(ctx, q, p, branchID, yearID)
		if err != nil {
			return err
		}
		out.AcademicYearID = y
		today := s.today(ctx, q, p.TenantID)
		ec, err := q.AdmEnquiryCounts(ctx, sqlc.AdmEnquiryCountsParams{Today: pgDate(&today), TenantID: p.TenantID, BranchID: &branchID})
		if err != nil {
			return err
		}
		for _, r := range ec {
			out.Enquiries[r.Status] = r.N
			out.FollowUpsDue += r.Due
		}
		if y == nil {
			return nil
		}
		ac, err := q.AdmApplicationCounts(ctx, sqlc.AdmApplicationCountsParams{TenantID: p.TenantID, AcademicYearID: *y})
		for _, r := range ac {
			out.Applications[r.Status] = r.N
		}
		return err
	})
	return out, err
}

// Lookups are the pickers of the admissions screens, plus the online form's questions and fee for office entry.
type Lookups struct {
	AcademicYear        *Named      `json:"academic_year"`
	Classes             []Named     `json:"classes"`
	Staff               []Named     `json:"staff"`
	Fields              []FormField `json:"fields"`
	ApplicationFeeMinor int64       `json:"application_fee_minor"`
}

// Lookups returns a branch's active year, classes and the staff enquiries can be assigned to.
func (s *Service) Lookups(ctx context.Context, p *auth.Principal, branchID uuid.UUID) (Lookups, error) {
	out := Lookups{Classes: []Named{}, Staff: []Named{}, Fields: []FormField{}}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		b, err := s.branch(ctx, q, p, branchID)
		if err != nil {
			return err
		}
		form, err := getForm(ctx, q, p.TenantID, b)
		if err != nil {
			return err
		}
		out.Fields, out.ApplicationFeeMinor = form.Fields, form.ApplicationFeeMinor
		if y, err := q.AdmActiveYear(ctx, sqlc.AdmActiveYearParams{TenantID: p.TenantID, BranchID: branchID}); err == nil {
			out.AcademicYear = &Named{ID: y.ID, Name: y.Name}
		} else if !database.IsNoRows(err) {
			return err
		}
		cs, err := q.AdmClasses(ctx, sqlc.AdmClassesParams{TenantID: p.TenantID, BranchID: branchID})
		if err != nil {
			return err
		}
		for _, c := range cs {
			out.Classes = append(out.Classes, Named(c))
		}
		staff, err := q.AdmStaffUsers(ctx, p.TenantID)
		for _, u := range staff {
			out.Staff = append(out.Staff, Named{ID: u.ID, Name: u.FullName})
		}
		return err
	})
	return out, err
}

// SectionSeat is a section the applicant can be placed in at enrolment.
type SectionSeat struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	Capacity *int32    `json:"capacity"`
	Enrolled int32     `json:"enrolled"`
}

// Sections lists the sections of the application's class and year, for placing at enrolment.
func (s *Service) Sections(ctx context.Context, p *auth.Principal, id uuid.UUID) ([]SectionSeat, error) {
	out := []SectionSeat{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		a, err := s.getApplication(ctx, q, p, id)
		if err != nil {
			return err
		}
		rows, err := q.AdmSectionsOf(ctx, sqlc.AdmSectionsOfParams{TenantID: p.TenantID, ClassID: a.ClassID, AcademicYearID: a.AcademicYearID})
		for _, r := range rows {
			out = append(out, SectionSeat(r))
		}
		return err
	})
	return out, err
}
