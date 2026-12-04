package admissions

import (
	"context"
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

// Enquiry is one prospective family in the pipeline.
type Enquiry struct {
	ID             uuid.UUID  `json:"id"`
	BranchID       uuid.UUID  `json:"branch_id"`
	BranchName     string     `json:"branch_name"`
	AcademicYearID *uuid.UUID `json:"academic_year_id"`
	ClassID        *uuid.UUID `json:"class_id"`
	ClassName      string     `json:"class_name"`
	StudentName    string     `json:"student_name"`
	DOB            *string    `json:"dob"`
	Gender         *string    `json:"gender"`
	GuardianName   string     `json:"guardian_name"`
	Phone          string     `json:"phone"`
	Email          *string    `json:"email"`
	Source         string     `json:"source"`
	Status         string     `json:"status"`
	LostReason     *string    `json:"lost_reason"`
	AssignedTo     *uuid.UUID `json:"assigned_to"`
	AssignedName   string     `json:"assigned_name"`
	NextFollowUp   *string    `json:"next_follow_up"`
	LastContactAt  *time.Time `json:"last_contact_at"`
	Notes          *string    `json:"notes"`
	ApplicationID  *uuid.UUID `json:"application_id"`
	ApplicationNo  string     `json:"application_no"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	Followups      []Followup `json:"followups"`
}

// EnquirySummary is a row of the enquiry list.
type EnquirySummary struct {
	ID            uuid.UUID  `json:"id"`
	BranchID      uuid.UUID  `json:"branch_id"`
	ClassID       *uuid.UUID `json:"class_id"`
	ClassName     string     `json:"class_name"`
	StudentName   string     `json:"student_name"`
	GuardianName  string     `json:"guardian_name"`
	Phone         string     `json:"phone"`
	Source        string     `json:"source"`
	Status        string     `json:"status"`
	AssignedTo    *uuid.UUID `json:"assigned_to"`
	AssignedName  string     `json:"assigned_name"`
	NextFollowUp  *string    `json:"next_follow_up"`
	LastContactAt *time.Time `json:"last_contact_at"`
	ApplicationID *uuid.UUID `json:"application_id"`
	CreatedAt     time.Time  `json:"created_at"`
}

// Followup is one logged contact with the family.
type Followup struct {
	ID     uuid.UUID `json:"id"`
	At     time.Time `json:"at"`
	Mode   string    `json:"mode"`
	Note   string    `json:"note"`
	ByName string    `json:"by_name"`
}

type enquiryRequest struct {
	BranchID       string  `json:"branch_id" validate:"omitempty,uuid"`
	AcademicYearID *string `json:"academic_year_id" validate:"omitempty,uuid"`
	ClassID        *string `json:"class_id" validate:"omitempty,uuid"`
	StudentName    string  `json:"student_name" validate:"required,max=120"`
	DOB            *string `json:"dob" validate:"omitempty,datetime=2006-01-02"`
	Gender         *string `json:"gender" validate:"omitempty,oneof=male female other"`
	GuardianName   string  `json:"guardian_name" validate:"required,max=120"`
	Phone          string  `json:"phone" validate:"required,min=5,max=30"`
	Email          *string `json:"email" validate:"omitempty,email,max=254"`
	Source         string  `json:"source" validate:"omitempty,oneof=walk_in phone website referral social ad other"`
	AssignedTo     *string `json:"assigned_to" validate:"omitempty,uuid"`
	NextFollowUp   *string `json:"next_follow_up" validate:"omitempty,datetime=2006-01-02"`
	Notes          *string `json:"notes" validate:"omitempty,max=4000"`
}

type enquiryStatusRequest struct {
	Status     string  `json:"status" validate:"required,oneof=new contacted visited lost"`
	LostReason *string `json:"lost_reason" validate:"omitempty,max=500"`
}

type followupRequest struct {
	At           *time.Time `json:"at"`
	Mode         string     `json:"mode" validate:"required,oneof=call visit sms email whatsapp other"`
	Note         string     `json:"note" validate:"required,max=2000"`
	NextFollowUp *string    `json:"next_follow_up" validate:"omitempty,datetime=2006-01-02"`
}

// EnquiryFilter narrows the enquiry list.
type EnquiryFilter struct {
	BranchID, ClassID, AssignedTo *uuid.UUID
	Status, Source, Q             *string
	Due                           bool // follow-up due today or overdue
}

func enquiryRow(r sqlc.AdmGetEnquiryRow) Enquiry {
	return Enquiry{
		ID: r.ID, BranchID: r.BranchID, BranchName: r.BranchName, AcademicYearID: r.AcademicYearID, ClassID: r.ClassID,
		ClassName: r.ClassName, StudentName: r.StudentName, DOB: datePtr(r.Dob), Gender: r.Gender,
		GuardianName: r.GuardianName, Phone: r.Phone, Email: r.Email, Source: r.Source, Status: r.Status,
		LostReason: r.LostReason, AssignedTo: r.AssignedTo, AssignedName: r.AssignedName,
		NextFollowUp: datePtr(r.NextFollowUp), LastContactAt: r.LastContactAt, Notes: r.Notes,
		ApplicationID: r.ApplicationID, ApplicationNo: r.ApplicationNo, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		Followups: []Followup{},
	}
}

func (s *Service) getEnquiry(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Enquiry, error) {
	r, err := q.AdmGetEnquiry(ctx, sqlc.AdmGetEnquiryParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(r.BranchID) {
		return Enquiry{}, errEnquiry
	} else if err != nil {
		return Enquiry{}, err
	}
	e := enquiryRow(r)
	fs, err := q.AdmFollowups(ctx, sqlc.AdmFollowupsParams{TenantID: p.TenantID, EnquiryID: id})
	for _, f := range fs {
		e.Followups = append(e.Followups, Followup(f))
	}
	return e, err
}

// enquiryParams checks the request against the branch and returns the cleaned values.
type enquiryValues struct {
	branchID           uuid.UUID
	yearID, classID    *uuid.UUID
	assignedTo         *uuid.UUID
	dob, nextFollowUp  *time.Time
	email, notes       *string
	source             string
	studentName, guard string
}

func (s *Service) enquiryValues(ctx context.Context, q *sqlc.Queries, p *auth.Principal, in enquiryRequest) (enquiryValues, error) {
	v := enquiryValues{branchID: uuid.MustParse(in.BranchID), source: in.Source,
		studentName: strings.TrimSpace(in.StudentName), guard: strings.TrimSpace(in.GuardianName),
		email: trimPtr(in.Email), notes: trimPtr(in.Notes)}
	if !p.CanAccessBranch(v.branchID) {
		return v, errBranchScope
	}
	if _, err := q.AdmBranch(ctx, sqlc.AdmBranchParams{TenantID: p.TenantID, ID: v.branchID}); database.IsNoRows(err) {
		return v, fieldErr("branch_id", "exists", "That branch doesn't exist.")
	} else if err != nil {
		return v, err
	}
	if v.source == "" {
		v.source = "walk_in"
	}
	if v.studentName == "" {
		return v, fieldErr("student_name", "required", "Enter the child's name.")
	}
	if v.guard == "" {
		return v, fieldErr("guardian_name", "required", "Enter the parent's or guardian's name.")
	}
	var err error
	if v.yearID, err = optUUID("academic_year_id", in.AcademicYearID); err != nil {
		return v, err
	}
	if v.yearID != nil {
		y, err := q.AdmYear(ctx, sqlc.AdmYearParams{TenantID: p.TenantID, ID: *v.yearID})
		if database.IsNoRows(err) || err == nil && y.BranchID != v.branchID {
			return v, fieldErr("academic_year_id", "exists", "That academic year isn't in this branch.")
		} else if err != nil {
			return v, err
		}
	}
	if v.classID, err = optUUID("class_id", in.ClassID); err != nil {
		return v, err
	}
	if v.classID != nil {
		if _, err := classIn(ctx, q, p.TenantID, v.branchID, *v.classID); err != nil {
			return v, err
		}
	}
	if v.assignedTo, err = optUUID("assigned_to", in.AssignedTo); err != nil {
		return v, err
	}
	if v.assignedTo != nil {
		staff, err := q.AdmStaffUsers(ctx, p.TenantID)
		if err != nil {
			return v, err
		}
		if !slices.ContainsFunc(staff, func(u sqlc.AdmStaffUsersRow) bool { return u.ID == *v.assignedTo }) {
			return v, fieldErr("assigned_to", "exists", "Assign the enquiry to an active staff member.")
		}
	}
	if v.dob, err = parseDate("dob", in.DOB); err != nil {
		return v, err
	}
	if v.nextFollowUp, err = parseDate("next_follow_up", in.NextFollowUp); err != nil {
		return v, err
	}
	return v, nil
}

// CreateEnquiry logs a new enquiry.
func (s *Service) CreateEnquiry(ctx context.Context, p *auth.Principal, in enquiryRequest, m audit.Meta) (Enquiry, error) {
	var out Enquiry
	if in.BranchID == "" {
		return out, fieldErr("branch_id", "required", "Pick the branch.")
	}
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		v, err := s.enquiryValues(ctx, q, p, in)
		if err != nil {
			return err
		}
		id := newID()
		if err := q.AdmInsertEnquiry(ctx, sqlc.AdmInsertEnquiryParams{
			ID: id, TenantID: p.TenantID, BranchID: v.branchID, AcademicYearID: v.yearID, ClassID: v.classID,
			StudentName: v.studentName, Dob: pgDate(v.dob), Gender: in.Gender, GuardianName: v.guard,
			Phone: strings.TrimSpace(in.Phone), Email: v.email, Source: v.source, AssignedTo: v.assignedTo,
			NextFollowUp: pgDate(v.nextFollowUp), Notes: v.notes, CreatedBy: userPtr(p),
		}); err != nil {
			return err
		}
		if out, err = s.getEnquiry(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "admissions.enquiry.create", "admission_enquiry", id, v.branchID, nil, out, m)
	})
	return out, err
}

// UpdateEnquiry edits an enquiry; the branch cannot change.
func (s *Service) UpdateEnquiry(ctx context.Context, p *auth.Principal, id uuid.UUID, in enquiryRequest, m audit.Meta) (Enquiry, error) {
	var out Enquiry
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.getEnquiry(ctx, q, p, id)
		if err != nil {
			return err
		}
		in.BranchID = before.BranchID.String()
		v, err := s.enquiryValues(ctx, q, p, in)
		if err != nil {
			return err
		}
		next := v.nextFollowUp
		if before.Status == "applied" || before.Status == "lost" {
			next = nil
		}
		if err := q.AdmUpdateEnquiry(ctx, sqlc.AdmUpdateEnquiryParams{
			AcademicYearID: v.yearID, ClassID: v.classID, StudentName: v.studentName, Dob: pgDate(v.dob),
			Gender: in.Gender, GuardianName: v.guard, Phone: strings.TrimSpace(in.Phone), Email: v.email,
			Source: v.source, AssignedTo: v.assignedTo, NextFollowUp: pgDate(next), Notes: v.notes,
			TenantID: p.TenantID, ID: id,
		}); err != nil {
			return err
		}
		if out, err = s.getEnquiry(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "admissions.enquiry.update", "admission_enquiry", id, before.BranchID, before, out, m)
	})
	return out, err
}

// SetEnquiryStatus moves an enquiry along the pipeline or marks it lost. "applied" is set by creating an application.
func (s *Service) SetEnquiryStatus(ctx context.Context, p *auth.Principal, id uuid.UUID, in enquiryStatusRequest, m audit.Meta) (Enquiry, error) {
	var out Enquiry
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.getEnquiry(ctx, q, p, id)
		if err != nil {
			return err
		}
		if before.ApplicationID != nil {
			return errHasApplication
		}
		reason := trimPtr(in.LostReason)
		if in.Status == "lost" && reason == nil {
			return fieldErr("lost_reason", "required", "Say why the family didn't go ahead.")
		}
		if in.Status != "lost" {
			reason = nil
		}
		if err := q.AdmSetEnquiryStatus(ctx, sqlc.AdmSetEnquiryStatusParams{
			Status: in.Status, LostReason: reason, TenantID: p.TenantID, ID: id,
		}); err != nil {
			return err
		}
		if out, err = s.getEnquiry(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "admissions.enquiry.status", "admission_enquiry", id, before.BranchID,
			map[string]any{"status": before.Status}, map[string]any{"status": out.Status, "lost_reason": out.LostReason}, m)
	})
	return out, err
}

// DeleteEnquiry removes an enquiry that has no application.
func (s *Service) DeleteEnquiry(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.getEnquiry(ctx, q, p, id)
		if err != nil {
			return err
		}
		n, err := q.AdmDeleteEnquiry(ctx, sqlc.AdmDeleteEnquiryParams{TenantID: p.TenantID, ID: id})
		if err != nil {
			return err
		}
		if n == 0 {
			return errHasApplication
		}
		return s.audit(ctx, tx, p, "admissions.enquiry.delete", "admission_enquiry", id, before.BranchID, before, nil, m)
	})
}

// AddFollowup logs a contact; a new enquiry becomes contacted and the next follow-up date is replaced.
func (s *Service) AddFollowup(ctx context.Context, p *auth.Principal, id uuid.UUID, in followupRequest, m audit.Meta) (Enquiry, error) {
	var out Enquiry
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.getEnquiry(ctx, q, p, id)
		if err != nil {
			return err
		}
		note := strings.TrimSpace(in.Note)
		if note == "" {
			return fieldErr("note", "required", "Write what was discussed.")
		}
		now := s.clock.Now()
		at := now
		if in.At != nil {
			if in.At.After(now.Add(5 * time.Minute)) {
				return fieldErr("at", "future", "A follow-up can't be logged in the future.")
			}
			at = *in.At
		}
		next, err := parseDate("next_follow_up", in.NextFollowUp)
		if err != nil {
			return err
		}
		if before.Status == "applied" || before.Status == "lost" {
			next = nil
		}
		fid := newID()
		if err := q.AdmInsertFollowup(ctx, sqlc.AdmInsertFollowupParams{
			ID: fid, TenantID: p.TenantID, EnquiryID: id, At: at, Mode: in.Mode, Note: note, ByUserID: userPtr(p),
		}); err != nil {
			return err
		}
		if err := q.AdmTouchEnquiry(ctx, sqlc.AdmTouchEnquiryParams{
			At: &at, NextFollowUp: pgDate(next), TenantID: p.TenantID, ID: id,
		}); err != nil {
			return err
		}
		if out, err = s.getEnquiry(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "admissions.enquiry.followup", "admission_enquiry", id, before.BranchID, nil,
			map[string]any{"followup_id": fid, "mode": in.Mode, "next_follow_up": out.NextFollowUp}, m)
	})
	return out, err
}

// GetEnquiry returns an enquiry with its follow-ups.
func (s *Service) GetEnquiry(ctx context.Context, p *auth.Principal, id uuid.UUID) (Enquiry, error) {
	var out Enquiry
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) (err error) {
		out, err = s.getEnquiry(ctx, q, p, id)
		return err
	})
	return out, err
}

// ListEnquiries pages the pipeline, newest first.
func (s *Service) ListEnquiries(ctx context.Context, p *auth.Principal, f EnquiryFilter, page httpx.PageParams) ([]EnquirySummary, httpx.ListMeta, error) {
	out := []EnquirySummary{}
	meta := httpx.ListMeta{Limit: page.Limit}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		arg := sqlc.AdmListEnquiriesParams{TenantID: p.TenantID, BranchID: f.BranchID, BranchIds: branchFilter(p),
			Status: f.Status, Source: f.Source, ClassID: f.ClassID, AssignedTo: f.AssignedTo, Q: f.Q,
			Lim: int32(page.Limit + 1)}
		if f.Due {
			t := s.today(ctx, q, p.TenantID)
			arg.DueBy = pgDate(&t)
		}
		if page.Cursor != nil {
			arg.CursorTs, arg.CursorID = &page.Cursor.T, &page.Cursor.ID
		}
		rows, err := q.AdmListEnquiries(ctx, arg)
		if err != nil {
			return err
		}
		if len(rows) > page.Limit {
			rows = rows[:page.Limit]
			last := rows[len(rows)-1]
			meta.HasMore, meta.NextCursor = true, httpx.Cursor{T: last.CreatedAt, ID: last.ID}.Encode()
		}
		for _, r := range rows {
			out = append(out, EnquirySummary{
				ID: r.ID, BranchID: r.BranchID, ClassID: r.ClassID, ClassName: r.ClassName, StudentName: r.StudentName,
				GuardianName: r.GuardianName, Phone: r.Phone, Source: r.Source, Status: r.Status,
				AssignedTo: r.AssignedTo, AssignedName: r.AssignedName, NextFollowUp: datePtr(r.NextFollowUp),
				LastContactAt: r.LastContactAt, ApplicationID: r.ApplicationID, CreatedAt: r.CreatedAt,
			})
		}
		return nil
	})
	return out, meta, err
}
