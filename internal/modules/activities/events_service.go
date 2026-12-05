package activities

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// School events (4.10a, D068).

func pgDate(d *string) pgtype.Date {
	if d == nil || *d == "" {
		return pgtype.Date{}
	}
	t, _ := time.Parse(time.DateOnly, *d)
	return pgtype.Date{Time: t, Valid: true}
}

func eventOf(p *auth.Principal, r sqlc.EvListRow) Event {
	e := Event{ID: r.ID, BranchID: r.BranchID, AcademicYearID: r.AcademicYearID, YearName: r.YearName, Title: r.Title,
		Type: r.Type, Description: r.Description, Venue: r.Venue, StartsAt: r.StartsAt, EndsAt: r.EndsAt,
		OrganiserEmployeeID: r.OrganiserEmployeeID, OrganiserName: r.OrganiserName, BudgetMinor: r.BudgetMinor,
		SpentMinor: r.SpentMinor, RequiresConsent: r.RequiresConsent, ConsentNote: r.ConsentNote,
		ConsentDue: Date{r.ConsentDue.Time}, ConsentRequestedAt: r.ConsentRequestedAt,
		Consent: ConsentCounts{Given: r.ConsentGiven, Declined: r.ConsentDeclined, Pending: r.ConsentPending},
		Status:  r.Status, StudentCount: r.StudentCount, StaffCount: r.StaffCount, PhotoCount: r.PhotoCount,
		CreatedAt: r.CreatedAt, organiserUserID: r.OrganiserUserID}
	e.OverBudget = r.BudgetMinor != nil && r.SpentMinor > *r.BudgetMinor
	e.CanManage = canManageEvent(p, e)
	return e
}

// canManageEvent: event managers, or the organiser when they may manage activity members.
func canManageEvent(p *auth.Principal, e Event) bool {
	return p.Can(permEvents) || (p.Can(permMembers) || p.Can(permManage)) && e.organiserUserID != nil && *e.organiserUserID == p.UserID
}

func (s *Service) event(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Event, error) {
	rows, err := q.EvList(ctx, sqlc.EvListParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, ID: &id})
	if err != nil {
		return Event{}, err
	}
	if len(rows) == 0 {
		return Event{}, errEvent
	}
	return eventOf(p, rows[0]), nil
}

// managedEvent loads an event the caller may manage; open says it must not be cancelled.
func (s *Service) managedEvent(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID, open bool) (Event, error) {
	e, err := s.event(ctx, q, p, id)
	if err != nil {
		return e, err
	}
	if !canManageEvent(p, e) {
		return e, errNotOrganiser
	}
	if open && e.Status == "cancelled" {
		return e, errEventCancelled
	}
	return e, nil
}

// Events lists events.
func (s *Service) Events(ctx context.Context, p *auth.Principal, f EventFilter) ([]Event, error) {
	out := []Event{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		arg := sqlc.EvListParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, AcademicYearID: f.YearID, Type: f.Type,
			Status: f.Status, FromAt: f.From, ToAt: f.To, Q: f.Q}
		if f.Mine {
			arg.OrganiserUserID = &p.UserID
		}
		rows, err := q.EvList(ctx, arg)
		for _, r := range rows {
			out = append(out, eventOf(p, r))
		}
		return err
	})
	return out, err
}

// Event is one event.
func (s *Service) Event(ctx context.Context, p *auth.Principal, id uuid.UUID) (Event, error) {
	var out Event
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = s.event(ctx, q, p, id)
		return err
	})
	return out, err
}

type eventChecked struct {
	branchID, yearID uuid.UUID
	title            string
	organiser        *uuid.UUID
}

func (s *Service) checkEvent(ctx context.Context, q *sqlc.Queries, p *auth.Principal, in eventRequest) (eventChecked, error) {
	var c eventChecked
	y, err := q.ActYear(ctx, sqlc.ActYearParams{TenantID: p.TenantID, ID: uuid.MustParse(in.AcademicYearID)})
	if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(y.BranchID) {
		return c, errYear
	}
	if err != nil {
		return c, err
	}
	if in.BranchID != "" && in.BranchID != y.BranchID.String() {
		return c, errYear
	}
	c.branchID, c.yearID = y.BranchID, y.ID
	if c.title = squeeze(in.Title); c.title == "" {
		return c, fieldErr("title", "required", "Enter a title.")
	}
	if in.EndsAt.Before(in.StartsAt) {
		return c, fieldErr("ends_at", "invalid", "The event must end after it starts.")
	}
	if in.EndsAt.Sub(in.StartsAt) > maxEventDays*24*time.Hour {
		return c, fieldErr("ends_at", "invalid", "An event can last at most 31 days.")
	}
	if in.ConsentDue != nil && *in.ConsentDue != "" {
		due, _ := time.Parse(time.DateOnly, *in.ConsentDue)
		if due.After(in.StartsAt) {
			return c, fieldErr("consent_due", "invalid", "Consent must be due before the event starts.")
		}
	}
	if in.OrganiserEmployeeID != nil && *in.OrganiserEmployeeID != "" {
		e, err := q.ActEmployee(ctx, sqlc.ActEmployeeParams{TenantID: p.TenantID, ID: uuid.MustParse(*in.OrganiserEmployeeID)})
		if database.IsNoRows(err) || err == nil && (e.BranchID != y.BranchID || e.Status != "active") {
			return c, errOrganiser
		}
		if err != nil {
			return c, err
		}
		c.organiser = &e.ID
	}
	return c, nil
}

func consentFields(in eventRequest) (*string, pgtype.Date) {
	if !in.RequiresConsent {
		return nil, pgtype.Date{}
	}
	return trimPtr(in.ConsentNote), pgDate(in.ConsentDue)
}

// CreateEvent plans an event.
func (s *Service) CreateEvent(ctx context.Context, p *auth.Principal, in eventRequest, m audit.Meta) (Event, error) {
	var out Event
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		c, err := s.checkEvent(ctx, q, p, in)
		if err != nil {
			return err
		}
		note, due := consentFields(in)
		id := uuid.Must(uuid.NewV7())
		if err := q.EvInsert(ctx, sqlc.EvInsertParams{ID: id, TenantID: p.TenantID, BranchID: c.branchID,
			AcademicYearID: c.yearID, Title: c.title, Type: in.Type, Description: trimPtr(in.Description),
			Venue: trimPtr(in.Venue), StartsAt: in.StartsAt, EndsAt: in.EndsAt, OrganiserEmployeeID: c.organiser,
			BudgetMinor: in.BudgetMinor, RequiresConsent: in.RequiresConsent, ConsentNote: note, ConsentDue: due,
			CreatedBy: &p.UserID}); err != nil {
			return err
		}
		if out, err = s.event(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "event", "activities.event.create", id, &c.branchID, nil, out, m)
	})
	return out, err
}

// UpdateEvent edits an event (its year stays). Turning consent on asks every student; turning it off forgets answers.
func (s *Service) UpdateEvent(ctx context.Context, p *auth.Principal, id uuid.UUID, in eventRequest, m audit.Meta) (Event, error) {
	var out Event
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.managedEvent(ctx, q, p, id, true)
		if err != nil {
			return err
		}
		if in.AcademicYearID != before.AcademicYearID.String() {
			return fieldErr("academic_year_id", "immutable", "An event can't move to another year.")
		}
		c, err := s.checkEvent(ctx, q, p, in)
		if err != nil {
			return err
		}
		note, due := consentFields(in)
		if err := q.EvUpdate(ctx, sqlc.EvUpdateParams{TenantID: p.TenantID, ID: id, Title: c.title, Type: in.Type,
			Description: trimPtr(in.Description), Venue: trimPtr(in.Venue), StartsAt: in.StartsAt, EndsAt: in.EndsAt,
			OrganiserEmployeeID: c.organiser, BudgetMinor: in.BudgetMinor, RequiresConsent: in.RequiresConsent,
			ConsentNote: note, ConsentDue: due}); err != nil {
			return err
		}
		switch {
		case in.RequiresConsent && !before.RequiresConsent:
			err = q.EvStartConsent(ctx, sqlc.EvStartConsentParams{TenantID: p.TenantID, EventID: id})
		case !in.RequiresConsent && before.RequiresConsent:
			err = q.EvClearConsent(ctx, sqlc.EvClearConsentParams{TenantID: p.TenantID, EventID: id})
		}
		if err != nil {
			return err
		}
		if out, err = s.event(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "event", "activities.event.update", id, &before.BranchID, before, out, m)
	})
	return out, err
}

// SetEventStatus marks an event completed or cancelled, or back to planned.
func (s *Service) SetEventStatus(ctx context.Context, p *auth.Principal, id uuid.UUID, in statusRequest, m audit.Meta) (Event, error) {
	var out Event
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		e, err := s.managedEvent(ctx, q, p, id, false)
		if err != nil {
			return err
		}
		if e.Status == in.Status {
			out = e
			return nil
		}
		if err := q.EvSetStatus(ctx, sqlc.EvSetStatusParams{TenantID: p.TenantID, ID: id, Status: in.Status}); err != nil {
			return err
		}
		if out, err = s.event(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "event", "activities.event."+in.Status, id, &e.BranchID,
			map[string]any{"status": e.Status}, map[string]any{"status": in.Status}, m)
	})
	return out, err
}

// DeleteEvent removes an event planned by mistake (nothing recorded against it yet).
func (s *Service) DeleteEvent(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		e, err := s.managedEvent(ctx, q, p, id, false)
		if err != nil {
			return err
		}
		has, err := q.EvHasRecords(ctx, sqlc.EvHasRecordsParams{TenantID: p.TenantID, EventID: id})
		if err != nil {
			return err
		}
		if has {
			return errEventHasRecords
		}
		if err := q.EvDelete(ctx, sqlc.EvDeleteParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "event", "activities.event.delete", id, &e.BranchID, e, nil, m)
	})
}

// ── Participants ──

func participantOf(r sqlc.EvParticipantsRow) Participant {
	kind := "student"
	if r.StudentID == nil {
		kind = "staff"
	}
	return Participant{ID: r.ID, Kind: kind, StudentID: r.StudentID, EmployeeID: r.EmployeeID, Name: r.Name, Code: r.Code,
		Detail: r.Detail, Role: r.Role, ConsentStatus: r.ConsentStatus, ConsentAt: r.ConsentAt, ConsentNote: r.ConsentNote,
		ConsentByName: r.ConsentByName}
}

// Participants lists an event's students, then staff.
func (s *Service) Participants(ctx context.Context, p *auth.Principal, id uuid.UUID) ([]Participant, error) {
	out := []Participant{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if _, err := s.event(ctx, q, p, id); err != nil {
			return err
		}
		rows, err := q.EvParticipants(ctx, sqlc.EvParticipantsParams{TenantID: p.TenantID, EventID: id})
		for _, r := range rows {
			out = append(out, participantOf(r))
		}
		return err
	})
	return out, err
}

func uniqueIDs(raw []string) []uuid.UUID {
	seen := map[uuid.UUID]bool{}
	out := []uuid.UUID{}
	for _, r := range raw {
		id := uuid.MustParse(r)
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// AddParticipants adds students (named or whole sections) and staff. Anyone already taking part is skipped; a named
// student who isn't enrolled at the branch in the event's year fails the whole request.
func (s *Service) AddParticipants(ctx context.Context, p *auth.Principal, id uuid.UUID, in participantsRequest, m audit.Meta) (AddResult, error) {
	var out AddResult
	if len(in.StudentIDs)+len(in.SectionIDs)+len(in.EmployeeIDs) == 0 {
		return out, errNoParticipants
	}
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		e, err := s.managedEvent(ctx, q, p, id, true)
		if err != nil {
			return err
		}
		students := uniqueIDs(in.StudentIDs)
		for _, sid := range students {
			en, err := q.ActEnrollment(ctx, sqlc.ActEnrollmentParams{TenantID: p.TenantID, StudentID: sid,
				AcademicYearID: e.AcademicYearID, BranchID: e.BranchID})
			if database.IsNoRows(err) || err == nil && en.StudentStatus != "active" {
				return errNotEnrolled
			}
			if err != nil {
				return err
			}
		}
		if sections := uniqueIDs(in.SectionIDs); len(sections) > 0 {
			ids, err := q.EvSectionStudents(ctx, sqlc.EvSectionStudentsParams{TenantID: p.TenantID,
				AcademicYearID: e.AcademicYearID, BranchID: e.BranchID, SectionIds: sections})
			if err != nil {
				return err
			}
			seen := map[uuid.UUID]bool{}
			for _, sid := range students {
				seen[sid] = true
			}
			for _, sid := range ids {
				if !seen[sid] {
					seen[sid] = true
					students = append(students, sid)
				}
			}
		}
		staff := uniqueIDs(in.EmployeeIDs)
		for _, eid := range staff {
			emp, err := q.ActEmployee(ctx, sqlc.ActEmployeeParams{TenantID: p.TenantID, ID: eid})
			if database.IsNoRows(err) || err == nil && (emp.BranchID != e.BranchID || emp.Status != "active") {
				return errStaff
			}
			if err != nil {
				return err
			}
		}
		var consent *string
		if e.RequiresConsent {
			pending := "pending"
			consent = &pending
		}
		role := trimPtr(in.Role)
		for _, sid := range students {
			in, err := q.EvStudentInEvent(ctx, sqlc.EvStudentInEventParams{TenantID: p.TenantID, EventID: id, StudentID: &sid})
			if err != nil {
				return err
			}
			if in {
				out.Skipped++
				continue
			}
			if err := q.EvInsertParticipant(ctx, sqlc.EvInsertParticipantParams{ID: uuid.Must(uuid.NewV7()),
				TenantID: p.TenantID, EventID: id, StudentID: &sid, Role: role, ConsentStatus: consent, AddedBy: &p.UserID}); err != nil {
				return err
			}
			out.Added++
		}
		for _, eid := range staff {
			in, err := q.EvEmployeeInEvent(ctx, sqlc.EvEmployeeInEventParams{TenantID: p.TenantID, EventID: id, EmployeeID: &eid})
			if err != nil {
				return err
			}
			if in {
				out.Skipped++
				continue
			}
			if err := q.EvInsertParticipant(ctx, sqlc.EvInsertParticipantParams{ID: uuid.Must(uuid.NewV7()),
				TenantID: p.TenantID, EventID: id, EmployeeID: &eid, Role: role, AddedBy: &p.UserID}); err != nil {
				return err
			}
			out.Added++
		}
		if out.Added == 0 && out.Skipped > 0 && len(students)+len(staff) == out.Skipped && len(in.SectionIDs) == 0 {
			return errAlreadyIn
		}
		return s.audit(ctx, tx, p, "event", "activities.event.participants_add", id, &e.BranchID, nil,
			map[string]any{"students": len(students), "staff": len(staff), "added": out.Added}, m)
	})
	return out, err
}

// participant loads a participant of an event the caller may manage.
func (s *Service) participant(ctx context.Context, q *sqlc.Queries, p *auth.Principal, pid uuid.UUID) (sqlc.EvParticipantRow, Event, error) {
	r, err := q.EvParticipant(ctx, sqlc.EvParticipantParams{TenantID: p.TenantID, ID: pid})
	if database.IsNoRows(err) {
		return r, Event{}, errParticipant
	}
	if err != nil {
		return r, Event{}, err
	}
	e, err := s.managedEvent(ctx, q, p, r.EventID, true)
	if errors.Is(err, errEvent) {
		err = errParticipant
	}
	return r, e, err
}

// SetParticipantRole sets a participant's role.
func (s *Service) SetParticipantRole(ctx context.Context, p *auth.Principal, pid uuid.UUID, in roleRequest, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, e, err := s.participant(ctx, q, p, pid)
		if err != nil {
			return err
		}
		if err := q.EvSetParticipantRole(ctx, sqlc.EvSetParticipantRoleParams{TenantID: p.TenantID, ID: r.ID, Role: trimPtr(in.Role)}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "event_participant", "activities.event.participant_role", r.ID, &e.BranchID, nil,
			map[string]any{"role": trimPtr(in.Role)}, m)
	})
}

// RemoveParticipant takes someone off an event.
func (s *Service) RemoveParticipant(ctx context.Context, p *auth.Principal, pid uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, e, err := s.participant(ctx, q, p, pid)
		if err != nil {
			return err
		}
		if err := q.EvDeleteParticipant(ctx, sqlc.EvDeleteParticipantParams{TenantID: p.TenantID, ID: r.ID}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "event_participant", "activities.event.participant_remove", r.ID, &e.BranchID,
			map[string]any{"student_id": r.StudentID, "employee_id": r.EmployeeID}, nil, m)
	})
}

// RecordConsent records a guardian's answer given on paper or by phone (or resets it to pending).
func (s *Service) RecordConsent(ctx context.Context, p *auth.Principal, pid uuid.UUID, in consentRequest, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, e, err := s.participant(ctx, q, p, pid)
		if err != nil {
			return err
		}
		if !e.RequiresConsent || r.StudentID == nil {
			return errNoConsent
		}
		arg := sqlc.EvSetConsentParams{TenantID: p.TenantID, ID: r.ID, ConsentStatus: &in.Status}
		if in.Status != "pending" {
			now := s.clock.Now()
			arg.ConsentBy, arg.ConsentAt, arg.ConsentNote = &p.UserID, &now, trimPtr(in.Note)
		}
		if err := q.EvSetConsent(ctx, arg); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "event_participant", "activities.event.consent", r.ID, &e.BranchID,
			map[string]any{"consent_status": r.ConsentStatus}, map[string]any{"consent_status": in.Status, "by": "staff"}, m)
	})
}

// RequestConsent asks the guardians of every student still waiting to answer. It can be sent again as a reminder.
func (s *Service) RequestConsent(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (int, error) {
	var sent int
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		e, err := s.managedEvent(ctx, q, p, id, true)
		if err != nil {
			return err
		}
		if !e.RequiresConsent {
			return errNoConsent
		}
		if e.Status != "planned" {
			return errEventDone
		}
		ids, err := q.EvPendingStudents(ctx, sqlc.EvPendingStudentsParams{TenantID: p.TenantID, EventID: id})
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return errNothingPending
		}
		now := s.clock.Now()
		if s.notify != nil {
			loc := time.UTC
			if tz, err := q.ActTenantZone(ctx, p.TenantID); err == nil {
				if l, err := time.LoadLocation(tz); err == nil {
					loc = l
				}
			}
			n := ConsentNotice{EventID: id, Ref: id.String() + "@" + now.Format(time.RFC3339), Title: e.Title,
				When: e.StartsAt.In(loc).Format("Mon, 2 Jan 2006 3:04 PM"), Venue: e.Venue, Note: e.ConsentNote,
				StudentIDs: ids}
			if !e.ConsentDue.IsZero() {
				n.Due = e.ConsentDue.Format("Mon, 2 Jan 2006")
			}
			if err := s.notify.ConsentRequested(ctx, tx, p.TenantID, n); err != nil {
				return err
			}
		}
		if err := q.EvMarkConsentRequested(ctx, sqlc.EvMarkConsentRequestedParams{TenantID: p.TenantID, ID: id, At: &now}); err != nil {
			return err
		}
		sent = len(ids)
		return s.audit(ctx, tx, p, "event", "activities.event.consent_request", id, &e.BranchID, nil,
			map[string]any{"students": sent}, m)
	})
	return sent, err
}

// ── Budget ──

// Expenses lists an event's spending.
func (s *Service) Expenses(ctx context.Context, p *auth.Principal, id uuid.UUID) ([]Expense, error) {
	out := []Expense{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if _, err := s.event(ctx, q, p, id); err != nil {
			return err
		}
		rows, err := q.EvExpenses(ctx, sqlc.EvExpensesParams{TenantID: p.TenantID, EventID: id})
		for _, r := range rows {
			out = append(out, Expense{ID: r.ID, Description: r.Description, AmountMinor: r.AmountMinor,
				SpentOn: Date{r.SpentOn.Time}, CreatedByName: r.CreatedByName, CreatedAt: r.CreatedAt})
		}
		return err
	})
	return out, err
}

// AddExpense records money spent on an event (a planning record; pay it through Accounts).
func (s *Service) AddExpense(ctx context.Context, p *auth.Principal, id uuid.UUID, in expenseRequest, m audit.Meta) (Event, error) {
	var out Event
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		e, err := s.managedEvent(ctx, q, p, id, true)
		if err != nil {
			return err
		}
		desc := squeeze(in.Description)
		if desc == "" {
			return fieldErr("description", "required", "Say what the money was spent on.")
		}
		xid := uuid.Must(uuid.NewV7())
		if err := q.EvInsertExpense(ctx, sqlc.EvInsertExpenseParams{ID: xid, TenantID: p.TenantID, EventID: id,
			Description: desc, AmountMinor: in.AmountMinor, SpentOn: pgDate(&in.SpentOn), CreatedBy: &p.UserID}); err != nil {
			return err
		}
		if out, err = s.event(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "event_expense", "activities.event.expense_add", xid, &e.BranchID, nil,
			map[string]any{"event_id": id, "description": desc, "amount_minor": in.AmountMinor, "spent_on": in.SpentOn}, m)
	})
	return out, err
}

// DeleteExpense removes a spending line.
func (s *Service) DeleteExpense(ctx context.Context, p *auth.Principal, xid uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		x, err := q.EvExpense(ctx, sqlc.EvExpenseParams{TenantID: p.TenantID, ID: xid})
		if database.IsNoRows(err) {
			return errExpense
		}
		if err != nil {
			return err
		}
		e, err := s.managedEvent(ctx, q, p, x.EventID, true)
		if errors.Is(err, errEvent) {
			return errExpense
		}
		if err != nil {
			return err
		}
		if err := q.EvDeleteExpense(ctx, sqlc.EvDeleteExpenseParams{TenantID: p.TenantID, ID: xid}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "event_expense", "activities.event.expense_delete", xid, &e.BranchID,
			map[string]any{"event_id": x.EventID}, nil, m)
	})
}

// ── Photos ──

// PhotoUpload signs an upload for a gallery photo; attach it with AddPhoto.
func (s *Service) PhotoUpload(ctx context.Context, p *auth.Principal, id uuid.UUID, in photoUploadRequest) (Upload, error) {
	if s.files == nil {
		return Upload{}, apperr.Unavailable("storage_unavailable", "File storage isn’t set up.")
	}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		_, err := s.managedEvent(ctx, q, p, id, true)
		return err
	})
	if err != nil {
		return Upload{}, err
	}
	return s.files.UploadFor(ctx, p.TenantID, p.UserID, ownerEventPhoto, in.FileName, in.Mime, in.SizeBytes)
}

// AddPhoto puts an uploaded photo in the gallery (shared with families unless said otherwise).
func (s *Service) AddPhoto(ctx context.Context, p *auth.Principal, id uuid.UUID, in photoRequest, m audit.Meta) (Photo, error) {
	var out Photo
	if s.files == nil {
		return out, apperr.Unavailable("storage_unavailable", "File storage isn’t set up.")
	}
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		e, err := s.managedEvent(ctx, q, p, id, true)
		if err != nil {
			return err
		}
		fid := uuid.MustParse(in.FileID)
		if err := s.files.CompleteInTx(ctx, tx, p.TenantID, fid, ownerEventPhoto, p.UserID); err != nil {
			var ae *apperr.Error
			if errors.As(err, &ae) {
				return errPhotoFile
			}
			return err
		}
		shared := in.Shared == nil || *in.Shared
		out = Photo{ID: uuid.Must(uuid.NewV7()), FileID: fid, Shared: shared, CreatedAt: s.clock.Now()}
		if c := trimPtr(in.Caption); c != nil {
			out.Caption = *c
		}
		if err := q.EvInsertPhoto(ctx, sqlc.EvInsertPhotoParams{ID: out.ID, TenantID: p.TenantID, EventID: id, FileID: fid,
			Caption: trimPtr(in.Caption), Shared: shared, CreatedBy: &p.UserID}); err != nil {
			if isUnique(err) {
				return errPhotoUsed
			}
			return err
		}
		return s.audit(ctx, tx, p, "event_photo", "activities.event.photo_add", out.ID, &e.BranchID, nil,
			map[string]any{"event_id": id, "file_id": fid, "shared": shared}, m)
	})
	if err == nil {
		s.sign(ctx, p.TenantID, []*Photo{&out})
	}
	return out, err
}

// sign attaches short-lived download links (a photo whose file can't be signed keeps an empty url).
func (s *Service) sign(ctx context.Context, tenantID uuid.UUID, photos []*Photo) {
	if s.files == nil {
		return
	}
	for _, ph := range photos {
		if l, err := s.files.Link(ctx, tenantID, ph.FileID, ownerEventPhoto); err == nil {
			ph.URL, ph.ExpiresAt = l.URL, &l.ExpiresAt
		}
	}
}

func (s *Service) photos(ctx context.Context, tenantID uuid.UUID, rows []sqlc.EvPhotosRow) []Photo {
	out := make([]Photo, len(rows))
	ptrs := make([]*Photo, len(rows))
	for i, r := range rows {
		out[i] = Photo{ID: r.ID, FileID: r.FileID, Caption: r.Caption, Shared: r.Shared, CreatedAt: r.CreatedAt}
		ptrs[i] = &out[i]
	}
	s.sign(ctx, tenantID, ptrs)
	return out
}

// Photos is an event's gallery.
func (s *Service) Photos(ctx context.Context, p *auth.Principal, id uuid.UUID) ([]Photo, error) {
	var rows []sqlc.EvPhotosRow
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if _, err := s.event(ctx, q, p, id); err != nil {
			return err
		}
		var err error
		rows, err = q.EvPhotos(ctx, sqlc.EvPhotosParams{TenantID: p.TenantID, EventID: id})
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.photos(ctx, p.TenantID, rows), nil
}

func (s *Service) photo(ctx context.Context, q *sqlc.Queries, p *auth.Principal, phid uuid.UUID) (sqlc.EvPhotoRow, Event, error) {
	r, err := q.EvPhoto(ctx, sqlc.EvPhotoParams{TenantID: p.TenantID, ID: phid})
	if database.IsNoRows(err) {
		return r, Event{}, errPhoto
	}
	if err != nil {
		return r, Event{}, err
	}
	e, err := s.managedEvent(ctx, q, p, r.EventID, false)
	if errors.Is(err, errEvent) {
		err = errPhoto
	}
	return r, e, err
}

// UpdatePhoto changes a photo's caption or whether families see it.
func (s *Service) UpdatePhoto(ctx context.Context, p *auth.Principal, phid uuid.UUID, in photoUpdateRequest, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, e, err := s.photo(ctx, q, p, phid)
		if err != nil {
			return err
		}
		if err := q.EvUpdatePhoto(ctx, sqlc.EvUpdatePhotoParams{TenantID: p.TenantID, ID: r.ID, Caption: trimPtr(in.Caption),
			Shared: in.Shared}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "event_photo", "activities.event.photo_update", r.ID, &e.BranchID, nil,
			map[string]any{"caption": trimPtr(in.Caption), "shared": in.Shared}, m)
	})
}

// DeletePhoto takes a photo out of the gallery.
func (s *Service) DeletePhoto(ctx context.Context, p *auth.Principal, phid uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, e, err := s.photo(ctx, q, p, phid)
		if err != nil {
			return err
		}
		if err := q.EvDeletePhoto(ctx, sqlc.EvDeletePhotoParams{TenantID: p.TenantID, ID: r.ID}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "event_photo", "activities.event.photo_delete", r.ID, &e.BranchID,
			map[string]any{"event_id": r.EventID, "file_id": r.FileID}, nil, m)
	})
}

// ── Families ──

func (s *Service) guardianOf(ctx context.Context, q *sqlc.Queries, p *auth.Principal, studentID uuid.UUID) error {
	ok, err := q.ActGuardianOf(ctx, sqlc.ActGuardianOfParams{TenantID: p.TenantID, StudentID: studentID, UserID: &p.UserID})
	if err != nil {
		return err
	}
	if !ok {
		return errStudentNotFound
	}
	return nil
}

// canAnswer: the event asks for consent, is still planned and hasn't started.
func canAnswer(requires bool, status string, starts, now time.Time) bool {
	return requires && status == "planned" && now.Before(starts)
}

// MyEvents lists the events a guardian's child takes part in.
func (s *Service) MyEvents(ctx context.Context, p *auth.Principal, studentID uuid.UUID) ([]MyEvent, error) {
	out := []MyEvent{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if err := s.guardianOf(ctx, q, p, studentID); err != nil {
			return err
		}
		rows, err := q.EvStudentEvents(ctx, sqlc.EvStudentEventsParams{TenantID: p.TenantID, StudentID: &studentID})
		now := s.clock.Now()
		for _, r := range rows {
			out = append(out, MyEvent{ID: r.ID, Title: r.Title, Type: r.Type, Description: r.Description, Venue: r.Venue,
				StartsAt: r.StartsAt, EndsAt: r.EndsAt, Status: r.Status, Role: r.Role, RequiresConsent: r.RequiresConsent,
				ConsentNote: r.ConsentNote, ConsentDue: Date{r.ConsentDue.Time}, ConsentStatus: r.ConsentStatus,
				MyNote: r.MyNote, CanAnswer: canAnswer(r.RequiresConsent, r.Status, r.StartsAt, now),
				PhotoCount: r.PhotoCount})
		}
		return err
	})
	return out, err
}

// MyConsent records a guardian's answer for their child.
func (s *Service) MyConsent(ctx context.Context, p *auth.Principal, eventID uuid.UUID, in myConsentRequest, m audit.Meta) error {
	studentID := uuid.MustParse(in.StudentID)
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		if err := s.guardianOf(ctx, q, p, studentID); err != nil {
			return err
		}
		r, err := q.EvStudentParticipant(ctx, sqlc.EvStudentParticipantParams{TenantID: p.TenantID, EventID: eventID,
			StudentID: &studentID})
		if database.IsNoRows(err) || err == nil && r.Status == "cancelled" {
			return errEvent
		}
		if err != nil {
			return err
		}
		if !r.RequiresConsent {
			return errNoConsent
		}
		now := s.clock.Now()
		if !canAnswer(r.RequiresConsent, r.Status, r.StartsAt, now) {
			return errConsentClosed
		}
		if err := q.EvSetConsent(ctx, sqlc.EvSetConsentParams{TenantID: p.TenantID, ID: r.ID, ConsentStatus: &in.Decision,
			ConsentBy: &p.UserID, ConsentAt: &now, ConsentNote: trimPtr(in.Note)}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "event_participant", "activities.event.consent", r.ID, &r.BranchID,
			map[string]any{"consent_status": r.ConsentStatus}, map[string]any{"consent_status": in.Decision, "by": "guardian"}, m)
	})
}

// MyPhotos is an event's shared gallery, for the guardian of a child who took part.
func (s *Service) MyPhotos(ctx context.Context, p *auth.Principal, eventID, studentID uuid.UUID) ([]Photo, error) {
	var rows []sqlc.EvPhotosRow
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if err := s.guardianOf(ctx, q, p, studentID); err != nil {
			return err
		}
		r, err := q.EvStudentParticipant(ctx, sqlc.EvStudentParticipantParams{TenantID: p.TenantID, EventID: eventID,
			StudentID: &studentID})
		if database.IsNoRows(err) || err == nil && r.Status == "cancelled" {
			return errEvent
		}
		if err != nil {
			return err
		}
		rows, err = q.EvPhotos(ctx, sqlc.EvPhotosParams{TenantID: p.TenantID, EventID: eventID, SharedOnly: true})
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.photos(ctx, p.TenantID, rows), nil
}
