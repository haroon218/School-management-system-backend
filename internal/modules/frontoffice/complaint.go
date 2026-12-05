package frontoffice

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Complaints and grievances (4.6, D064).

const (
	permComplaintView   = "frontoffice.complaint.view"
	permComplaintLog    = "frontoffice.complaint.log"
	permComplaintManage = "frontoffice.complaint.manage"

	statusOpen       = "open"
	statusInProgress = "in_progress"
	statusResolved   = "resolved"
	statusClosed     = "closed"
)

var (
	errComplaint       = apperr.NotFound("Complaint")
	errComplaintClosed = apperr.Rule("complaint_closed", "This complaint is closed.")
	errSameStatus      = apperr.Rule("same_status", "The complaint already has this status.")
	errBadTransition   = apperr.Rule("invalid_transition", "A complaint can't move to that status from where it is.")
	errAssignee        = apperr.Rule("invalid_assignee", "Choose a current staff member to assign.")
	errNotYourChild    = apperr.NotFound("Student")
)

// transitions: where each status may go (closed is final; resolved may be reopened).
var transitions = map[string][]string{
	statusOpen:       {statusInProgress, statusResolved, statusClosed},
	statusInProgress: {statusResolved, statusClosed},
	statusResolved:   {statusInProgress, statusClosed},
}

func canMove(from, to string) error {
	switch {
	case from == statusClosed:
		return errComplaintClosed
	case from == to:
		return errSameStatus
	case !slices.Contains(transitions[from], to):
		return errBadTransition
	}
	return nil
}

// Complaint is a grievance and where it stands.
type Complaint struct {
	ID            uuid.UUID         `json:"id"`
	BranchID      uuid.UUID         `json:"branch_id"`
	ComplaintNo   string            `json:"complaint_no"`
	Source        string            `json:"source"`
	RaisedByName  string            `json:"raised_by_name"`
	RaisedByPhone string            `json:"raised_by_phone,omitempty"`
	FromPortal    bool              `json:"from_portal"`
	StudentID     *uuid.UUID        `json:"student_id"`
	StudentName   string            `json:"student_name"`
	AdmissionNo   string            `json:"admission_no"`
	Category      string            `json:"category"`
	Subject       string            `json:"subject"`
	Description   string            `json:"description"`
	Priority      string            `json:"priority"`
	Status        string            `json:"status"`
	AssignedTo    *uuid.UUID        `json:"assigned_to,omitempty"`
	AssignedName  string            `json:"assigned_name,omitempty"`
	Resolution    string            `json:"resolution"`
	ResolvedAt    *time.Time        `json:"resolved_at"`
	ClosedAt      *time.Time        `json:"closed_at"`
	CreatedAt     time.Time         `json:"created_at"`
	UpdatedAt     time.Time         `json:"updated_at"`
	Updates       []ComplaintUpdate `json:"updates,omitempty"`
}

// ComplaintUpdate is one step on the trail: a status change, an assignment or a note.
type ComplaintUpdate struct {
	ID         uuid.UUID `json:"id"`
	AuthorName string    `json:"author_name"`
	ByFamily   bool      `json:"by_family"`
	FromStatus string    `json:"from_status,omitempty"`
	ToStatus   string    `json:"to_status,omitempty"`
	Note       string    `json:"note"`
	Internal   bool      `json:"internal"`
	CreatedAt  time.Time `json:"created_at"`
}

// ComplaintSummary counts the register for the dashboard row.
type ComplaintSummary struct {
	Open             int `json:"open"`
	InProgress       int `json:"in_progress"`
	HighPriority     int `json:"high_priority"`
	Unassigned       int `json:"unassigned"`
	ResolvedRecently int `json:"resolved_last_30_days"`
}

// ComplaintFilter narrows the register. Status "active" = open or in progress.
type ComplaintFilter struct {
	Status, Category, Priority, Q string
	AssignedTo, StudentID         *uuid.UUID
	Mine                          bool
}

type complaintRequest struct {
	BranchID      string  `json:"branch_id" validate:"required,uuid"`
	Source        string  `json:"source" validate:"required,oneof=walk_in phone email letter staff"`
	RaisedByName  string  `json:"raised_by_name" validate:"required,max=100"`
	RaisedByPhone *string `json:"raised_by_phone" validate:"omitempty,max=30"`
	StudentID     *string `json:"student_id" validate:"omitempty,uuid"`
	Category      string  `json:"category" validate:"required,oneof=academic fees transport facilities staff safety other"`
	Subject       string  `json:"subject" validate:"required,max=200"`
	Description   string  `json:"description" validate:"required,max=5000"`
	Priority      string  `json:"priority" validate:"omitempty,oneof=low normal high urgent"`
	AssignedTo    *string `json:"assigned_to" validate:"omitempty,uuid"`
}

type familyComplaintRequest struct {
	StudentID   string `json:"student_id" validate:"required,uuid"`
	Category    string `json:"category" validate:"required,oneof=academic fees transport facilities staff safety other"`
	Subject     string `json:"subject" validate:"required,max=200"`
	Description string `json:"description" validate:"required,max=5000"`
}

type triageRequest struct {
	Category   string  `json:"category" validate:"required,oneof=academic fees transport facilities staff safety other"`
	Priority   string  `json:"priority" validate:"required,oneof=low normal high urgent"`
	AssignedTo *string `json:"assigned_to" validate:"omitempty,uuid"`
}

type statusRequest struct {
	Status string `json:"status" validate:"required,oneof=in_progress resolved closed"`
	Note   string `json:"note" validate:"max=5000"`
}

type commentRequest struct {
	Note     string `json:"note" validate:"required,max=5000"`
	Internal bool   `json:"internal"`
}

func complaintOf(r sqlc.CmListRow) Complaint {
	return Complaint{ID: r.ID, BranchID: r.BranchID, ComplaintNo: r.ComplaintNo, Source: r.Source,
		RaisedByName: r.RaisedByName, RaisedByPhone: r.RaisedByPhone, FromPortal: r.Source == "portal",
		StudentID: r.StudentID, StudentName: r.StudentName, AdmissionNo: r.AdmissionNo, Category: r.Category,
		Subject: r.Subject, Description: r.Description, Priority: r.Priority, Status: r.Status, AssignedTo: r.AssignedTo,
		AssignedName: r.AssignedName, Resolution: r.Resolution, ResolvedAt: r.ResolvedAt, ClosedAt: r.ClosedAt,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
}

// forFamily hides who works the complaint inside the school.
func forFamily(c Complaint) Complaint {
	c.AssignedTo, c.AssignedName, c.RaisedByPhone = nil, "", ""
	return c
}

func (s *Service) complaint(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.CmListRow, error) {
	r, err := q.CmGet(ctx, sqlc.CmGetParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(r.BranchID) {
		return sqlc.CmListRow{}, errComplaint
	}
	return sqlc.CmListRow(r), err
}

// mine loads a complaint the user raised from the portal.
func (s *Service) mine(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.CmListRow, error) {
	r, err := q.CmGet(ctx, sqlc.CmGetParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || err == nil && (r.RaisedByUserID == nil || *r.RaisedByUserID != p.UserID) {
		return sqlc.CmListRow{}, errComplaint
	}
	return sqlc.CmListRow(r), err
}

func (s *Service) withUpdates(ctx context.Context, q *sqlc.Queries, p *auth.Principal, r sqlc.CmListRow, internal bool) (Complaint, error) {
	out := complaintOf(r)
	out.Updates = []ComplaintUpdate{}
	rows, err := q.CmUpdates(ctx, sqlc.CmUpdatesParams{TenantID: p.TenantID, ComplaintID: r.ID, WithInternal: internal})
	for _, u := range rows {
		out.Updates = append(out.Updates, ComplaintUpdate{ID: u.ID, AuthorName: u.AuthorName,
			ByFamily:   u.AuthorUserID != nil && r.RaisedByUserID != nil && *u.AuthorUserID == *r.RaisedByUserID,
			FromStatus: u.FromStatus, ToStatus: u.ToStatus, Note: u.Note, Internal: u.Internal, CreatedAt: u.CreatedAt})
	}
	return out, err
}

func (s *Service) note(ctx context.Context, q *sqlc.Queries, p *auth.Principal, complaintID uuid.UUID, author string,
	from, to, note *string, internal bool) error {
	return q.CmInsertUpdate(ctx, sqlc.CmInsertUpdateParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID,
		ComplaintID: complaintID, AuthorUserID: &p.UserID, AuthorName: author, FromStatus: from, ToStatus: to,
		Note: note, Internal: internal, CreatedAt: s.clock.Now()})
}

func (s *Service) userName(ctx context.Context, q *sqlc.Queries, p *auth.Principal) string {
	if n, err := q.CmUserName(ctx, p.UserID); err == nil && n != "" {
		return n
	}
	return "Staff"
}

func (s *Service) assignee(ctx context.Context, q *sqlc.Queries, p *auth.Principal, raw *string) (*uuid.UUID, string, error) {
	if raw == nil || *raw == "" {
		return nil, "", nil
	}
	id := uuid.MustParse(*raw)
	e, err := q.FoEmployee(ctx, sqlc.FoEmployeeParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) {
		return nil, "", errAssignee
	}
	return &id, e.FullName, err
}

// squeezeLines trims a free-text block but keeps its line breaks.
func squeezeLines(s string) string { return strings.TrimSpace(s) }

func ptr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// ComplaintSummary counts open work for the staff register.
func (s *Service) ComplaintSummary(ctx context.Context, p *auth.Principal) (ComplaintSummary, error) {
	var out ComplaintSummary
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		since := s.clock.Now().AddDate(0, 0, -30)
		r, err := q.CmSummary(ctx, sqlc.CmSummaryParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, Since: &since})
		out = ComplaintSummary{Open: int(r.Open), InProgress: int(r.InProgress), HighPriority: int(r.HighPriority),
			Unassigned: int(r.Unassigned), ResolvedRecently: int(r.ResolvedRecently)}
		return err
	})
	return out, err
}

// Complaints lists the register; "mine" = assigned to the caller's staff record.
func (s *Service) Complaints(ctx context.Context, p *auth.Principal, f ComplaintFilter) ([]Complaint, error) {
	out := []Complaint{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		arg := sqlc.CmListParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, AssignedTo: f.AssignedTo,
			StudentID: f.StudentID, Status: f.Status, Category: f.Category, Priority: f.Priority, Q: f.Q}
		if f.Mine {
			emp, err := q.CmEmployeeOfUser(ctx, sqlc.CmEmployeeOfUserParams{TenantID: p.TenantID, UserID: &p.UserID})
			if database.IsNoRows(err) {
				return nil // not on the staff list: nothing is assigned to them
			}
			if err != nil {
				return err
			}
			arg.AssignedTo = &emp
		}
		rows, err := q.CmList(ctx, arg)
		for _, r := range rows {
			out = append(out, complaintOf(r))
		}
		return err
	})
	return out, err
}

// Complaint is one complaint with its whole trail (internal notes included).
func (s *Service) Complaint(ctx context.Context, p *auth.Principal, id uuid.UUID) (Complaint, error) {
	var out Complaint
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		r, err := s.complaint(ctx, q, p, id)
		if err != nil {
			return err
		}
		out, err = s.withUpdates(ctx, q, p, r, true)
		return err
	})
	return out, err
}

// LogComplaint records a complaint made at the desk, by phone or in writing.
func (s *Service) LogComplaint(ctx context.Context, p *auth.Principal, in complaintRequest, m audit.Meta) (Complaint, error) {
	var out Complaint
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		branchID, err := s.branch(ctx, q, p, in.BranchID)
		if err != nil {
			return err
		}
		var student *uuid.UUID
		if in.StudentID != nil && *in.StudentID != "" {
			st, err := q.FoStudent(ctx, sqlc.FoStudentParams{TenantID: p.TenantID, ID: uuid.MustParse(*in.StudentID)})
			if database.IsNoRows(err) || err == nil && st.BranchID != branchID {
				return errStudent
			}
			if err != nil {
				return err
			}
			student = &st.ID
		}
		var assigned *uuid.UUID
		if in.AssignedTo != nil && *in.AssignedTo != "" {
			if !p.Can(permComplaintManage) {
				return apperr.ForbiddenCode("forbidden", "Only someone who manages complaints can assign them.")
			}
			if assigned, _, err = s.assignee(ctx, q, p, in.AssignedTo); err != nil {
				return err
			}
		}
		priority := in.Priority
		if priority == "" {
			priority = "normal"
		}
		subject, desc := squeeze(in.Subject), squeezeLines(in.Description)
		if subject == "" {
			return fieldErr("subject", "required", "Enter what the complaint is about.")
		}
		if desc == "" {
			return fieldErr("description", "required", "Describe the complaint.")
		}
		id := uuid.Must(uuid.NewV7())
		arg := sqlc.CmInsertParams{ID: id, TenantID: p.TenantID, BranchID: branchID, Source: in.Source,
			RaisedByName: squeeze(in.RaisedByName), RaisedByPhone: trimPtr(in.RaisedByPhone), StudentID: student,
			Category: in.Category, Subject: subject, Description: desc, Priority: priority, AssignedTo: assigned,
			CreatedBy: &p.UserID, CreatedAt: s.clock.Now()}
		if arg.RaisedByName == "" {
			return fieldErr("raised_by_name", "required", "Enter who made the complaint.")
		}
		if arg.ComplaintNo, err = s.numbers.NextNumber(ctx, tx, p.TenantID, "complaint", &branchID); err != nil {
			return err
		}
		if err := q.CmInsert(ctx, arg); err != nil {
			return err
		}
		r, err := s.complaint(ctx, q, p, id)
		if err != nil {
			return err
		}
		if out, err = s.withUpdates(ctx, q, p, r, true); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "complaint", "frontoffice.complaint.log", id, &branchID, nil, out, m)
	})
	return out, err
}

// TriageComplaint sets the category, priority and who works on it.
func (s *Service) TriageComplaint(ctx context.Context, p *auth.Principal, id uuid.UUID, in triageRequest, m audit.Meta) (Complaint, error) {
	var out Complaint
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.complaint(ctx, q, p, id)
		if err != nil {
			return err
		}
		if before.Status == statusClosed {
			return errComplaintClosed
		}
		assigned, name, err := s.assignee(ctx, q, p, in.AssignedTo)
		if err != nil {
			return err
		}
		if err := q.CmTriage(ctx, sqlc.CmTriageParams{TenantID: p.TenantID, ID: id, Category: in.Category,
			Priority: in.Priority, AssignedTo: assigned}); err != nil {
			return err
		}
		if !sameID(before.AssignedTo, assigned) {
			msg := "Unassigned"
			if assigned != nil {
				msg = "Assigned to " + name
			}
			if err := s.note(ctx, q, p, id, s.userName(ctx, q, p), nil, nil, &msg, true); err != nil {
				return err
			}
		}
		r, err := s.complaint(ctx, q, p, id)
		if err != nil {
			return err
		}
		if out, err = s.withUpdates(ctx, q, p, r, true); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "complaint", "frontoffice.complaint.triage", id, &before.BranchID,
			map[string]any{"category": before.Category, "priority": before.Priority, "assigned_to": before.AssignedTo},
			map[string]any{"category": in.Category, "priority": in.Priority, "assigned_to": assigned}, m)
	})
	return out, err
}

func sameID(a, b *uuid.UUID) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

// statusFields works out the stored columns for a move to `to` (the caller sets TenantID).
func statusFields(r sqlc.CmListRow, to, note string, now time.Time) sqlc.CmSetStatusParams {
	arg := sqlc.CmSetStatusParams{ID: r.ID, Status: to, Resolution: ptr(r.Resolution),
		ResolvedAt: r.ResolvedAt, ClosedAt: r.ClosedAt}
	switch to {
	case statusResolved:
		arg.Resolution, arg.ResolvedAt = &note, &now
	case statusClosed:
		arg.ClosedAt = &now
	case statusInProgress:
		arg.ResolvedAt = nil // reopened
	}
	return arg
}

// SetComplaintStatus moves a complaint along (D064): resolving needs the resolution, closed is final.
func (s *Service) SetComplaintStatus(ctx context.Context, p *auth.Principal, id uuid.UUID, in statusRequest, m audit.Meta) (Complaint, error) {
	var out Complaint
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.complaint(ctx, q, p, id)
		if err != nil {
			return err
		}
		if err := canMove(before.Status, in.Status); err != nil {
			return err
		}
		note := squeezeLines(in.Note)
		if in.Status == statusResolved && note == "" {
			return fieldErr("note", "required", "Say how the complaint was resolved.")
		}
		arg := statusFields(before, in.Status, note, s.clock.Now())
		arg.TenantID = p.TenantID
		if err := q.CmSetStatus(ctx, arg); err != nil {
			return err
		}
		if err := s.note(ctx, q, p, id, s.userName(ctx, q, p), &before.Status, &in.Status, ptr(note), false); err != nil {
			return err
		}
		r, err := s.complaint(ctx, q, p, id)
		if err != nil {
			return err
		}
		if out, err = s.withUpdates(ctx, q, p, r, true); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "complaint", "frontoffice.complaint.status", id, &before.BranchID,
			map[string]any{"status": before.Status}, map[string]any{"status": in.Status, "note": note}, m)
	})
	return out, err
}

// CommentOnComplaint adds a staff note; internal notes never reach the family.
func (s *Service) CommentOnComplaint(ctx context.Context, p *auth.Principal, id uuid.UUID, in commentRequest, m audit.Meta) (Complaint, error) {
	var out Complaint
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, err := s.complaint(ctx, q, p, id)
		if err != nil {
			return err
		}
		if r.Status == statusClosed {
			return errComplaintClosed
		}
		note := squeezeLines(in.Note)
		if note == "" {
			return fieldErr("note", "required", "Write a note.")
		}
		if err := s.note(ctx, q, p, id, s.userName(ctx, q, p), nil, nil, &note, in.Internal); err != nil {
			return err
		}
		out, err = s.withUpdates(ctx, q, p, r, true)
		return err
	})
	return out, err
}

// ── Family portal ──

// MyComplaints lists what the signed-in guardian raised.
func (s *Service) MyComplaints(ctx context.Context, p *auth.Principal) ([]Complaint, error) {
	out := []Complaint{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.CmList(ctx, sqlc.CmListParams{TenantID: p.TenantID, RaisedBy: &p.UserID})
		for _, r := range rows {
			out = append(out, forFamily(complaintOf(r)))
		}
		return err
	})
	return out, err
}

// MyComplaint is one of the guardian's complaints with the replies meant for them.
func (s *Service) MyComplaint(ctx context.Context, p *auth.Principal, id uuid.UUID) (Complaint, error) {
	var out Complaint
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		r, err := s.mine(ctx, q, p, id)
		if err != nil {
			return err
		}
		out, err = s.withUpdates(ctx, q, p, r, false)
		out = forFamily(out)
		return err
	})
	return out, err
}

// RaiseComplaint lets a guardian complain about something concerning their child.
func (s *Service) RaiseComplaint(ctx context.Context, p *auth.Principal, in familyComplaintRequest, m audit.Meta) (Complaint, error) {
	var out Complaint
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		studentID := uuid.MustParse(in.StudentID)
		g, err := q.CmGuardianName(ctx, sqlc.CmGuardianNameParams{TenantID: p.TenantID, UserID: &p.UserID, StudentID: studentID})
		if database.IsNoRows(err) {
			return errNotYourChild
		}
		if err != nil {
			return err
		}
		st, err := q.FoStudent(ctx, sqlc.FoStudentParams{TenantID: p.TenantID, ID: studentID})
		if database.IsNoRows(err) {
			return errNotYourChild
		}
		if err != nil {
			return err
		}
		subject, desc := squeeze(in.Subject), squeezeLines(in.Description)
		if subject == "" {
			return fieldErr("subject", "required", "Enter what the complaint is about.")
		}
		if desc == "" {
			return fieldErr("description", "required", "Describe the complaint.")
		}
		id := uuid.Must(uuid.NewV7())
		arg := sqlc.CmInsertParams{ID: id, TenantID: p.TenantID, BranchID: st.BranchID, Source: "portal",
			RaisedByUserID: &p.UserID, RaisedByName: g.FullName, RaisedByPhone: ptr(g.Phone), StudentID: &studentID,
			Category: in.Category, Subject: subject, Description: desc, Priority: "normal", CreatedBy: &p.UserID,
			CreatedAt: s.clock.Now()}
		if arg.ComplaintNo, err = s.numbers.NextNumber(ctx, tx, p.TenantID, "complaint", &st.BranchID); err != nil {
			return err
		}
		if err := q.CmInsert(ctx, arg); err != nil {
			return err
		}
		r, err := s.mine(ctx, q, p, id)
		if err != nil {
			return err
		}
		out, err = s.withUpdates(ctx, q, p, r, false)
		out = forFamily(out)
		if err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "complaint", "frontoffice.complaint.raise", id, &st.BranchID, nil, out, m)
	})
	return out, err
}

// ReplyToComplaint adds the guardian's reply; replying to a resolved complaint reopens it (D064).
func (s *Service) ReplyToComplaint(ctx context.Context, p *auth.Principal, id uuid.UUID, in commentRequest, m audit.Meta) (Complaint, error) {
	var out Complaint
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, err := s.mine(ctx, q, p, id)
		if err != nil {
			return err
		}
		if r.Status == statusClosed {
			return errComplaintClosed
		}
		note := squeezeLines(in.Note)
		if note == "" {
			return fieldErr("note", "required", "Write a reply.")
		}
		var from, to *string
		if r.Status == statusResolved {
			arg := statusFields(r, statusInProgress, "", s.clock.Now())
			arg.TenantID = p.TenantID
			if err := q.CmSetStatus(ctx, arg); err != nil {
				return err
			}
			reopened := statusInProgress
			from, to = &r.Status, &reopened
		}
		if err := s.note(ctx, q, p, id, r.RaisedByName, from, to, &note, false); err != nil {
			return err
		}
		if r, err = s.mine(ctx, q, p, id); err != nil {
			return err
		}
		out, err = s.withUpdates(ctx, q, p, r, false)
		out = forFamily(out)
		if err != nil || to == nil {
			return err
		}
		return s.audit(ctx, tx, p, "complaint", "frontoffice.complaint.reopen", id, &r.BranchID,
			map[string]any{"status": statusResolved}, map[string]any{"status": statusInProgress}, m)
	})
	return out, err
}

// ── Handlers ──

func (h *handler) complaintSummary(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.ComplaintSummary(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) complaints(w http.ResponseWriter, r *http.Request) {
	v := r.URL.Query()
	f := ComplaintFilter{Status: v.Get("status"), Category: v.Get("category"), Priority: v.Get("priority"),
		Q: v.Get("q"), Mine: v.Get("mine") == "true"}
	for name, dst := range map[string]**uuid.UUID{"assigned_to": &f.AssignedTo, "student_id": &f.StudentID} {
		if raw := v.Get(name); raw != "" {
			id, err := uuid.Parse(raw)
			if err != nil {
				httpx.Error(w, r, apperr.BadRequest("invalid_"+name, name+" must be a UUID."))
				return
			}
			*dst = &id
		}
	}
	if f.Status != "" && f.Status != "active" && transitions[f.Status] == nil && f.Status != statusClosed {
		httpx.Error(w, r, apperr.BadRequest("invalid_status", "Unknown status."))
		return
	}
	out, err := h.svc.Complaints(r.Context(), auth.MustPrincipal(r.Context()), f)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) complaintByID(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, errComplaint)
	var out Complaint
	if err == nil {
		out, err = h.svc.Complaint(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) logComplaint(w http.ResponseWriter, r *http.Request) {
	create(w, r, func(p *auth.Principal, in complaintRequest, m audit.Meta) (Complaint, error) {
		return h.svc.LogComplaint(r.Context(), p, in, m)
	})
}

func (h *handler) triageComplaint(w http.ResponseWriter, r *http.Request) {
	withID(w, r, errComplaint, http.StatusOK, func(p *auth.Principal, id uuid.UUID, in triageRequest, m audit.Meta) (Complaint, error) {
		return h.svc.TriageComplaint(r.Context(), p, id, in, m)
	})
}

func (h *handler) complaintStatus(w http.ResponseWriter, r *http.Request) {
	withID(w, r, errComplaint, http.StatusOK, func(p *auth.Principal, id uuid.UUID, in statusRequest, m audit.Meta) (Complaint, error) {
		return h.svc.SetComplaintStatus(r.Context(), p, id, in, m)
	})
}

func (h *handler) complaintComment(w http.ResponseWriter, r *http.Request) {
	withID(w, r, errComplaint, http.StatusCreated, func(p *auth.Principal, id uuid.UUID, in commentRequest, m audit.Meta) (Complaint, error) {
		return h.svc.CommentOnComplaint(r.Context(), p, id, in, m)
	})
}

func (h *handler) myComplaints(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.MyComplaints(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) myComplaint(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, errComplaint)
	var out Complaint
	if err == nil {
		out, err = h.svc.MyComplaint(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) raiseComplaint(w http.ResponseWriter, r *http.Request) {
	create(w, r, func(p *auth.Principal, in familyComplaintRequest, m audit.Meta) (Complaint, error) {
		return h.svc.RaiseComplaint(r.Context(), p, in, m)
	})
}

func (h *handler) replyToComplaint(w http.ResponseWriter, r *http.Request) {
	withID(w, r, errComplaint, http.StatusCreated, func(p *auth.Principal, id uuid.UUID, in commentRequest, m audit.Meta) (Complaint, error) {
		in.Internal = false // families can't write internal notes
		return h.svc.ReplyToComplaint(r.Context(), p, id, in, m)
	})
}
