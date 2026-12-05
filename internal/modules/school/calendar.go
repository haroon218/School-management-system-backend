package school

import (
	"context"
	"encoding/json"
	"slices"
	"sort"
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

func checkWindow(from, to time.Time) error {
	if to.Before(from) {
		return apperr.BadRequest("invalid_range", "to must not be before from.")
	}
	if to.Sub(from) > maxRangeDays*24*time.Hour {
		return apperr.BadRequest("range_too_long", "Ask for at most 400 days at a time.")
	}
	return nil
}

// ListEvents returns calendar events overlapping [from, to]. With a branch, all-school events are included.
// Branch-scoped users only see all-school events and their branches' events.
func (s *Service) ListEvents(ctx context.Context, p *auth.Principal, branchID *uuid.UUID, from, to time.Time) ([]EventResponse, error) {
	if err := checkWindow(from, to); err != nil {
		return nil, err
	}
	if branchID != nil && !p.CanAccessBranch(*branchID) {
		return nil, apperr.NotFound("Branch")
	}
	out := []EventResponse{}
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := sqlc.New(tx).ListCalendarEvents(ctx, sqlc.ListCalendarEventsParams{
			TenantID: p.TenantID, FromDate: pgDate(from), ToDate: pgDate(to), BranchID: branchID, BranchIds: scopeIDs(p),
		})
		if err != nil {
			return err
		}
		for _, r := range rows {
			out = append(out, toEvent(sqlc.GetCalendarEventRow(r)))
		}
		// School events (D068) appear read-only alongside calendar entries (D069).
		evs, err := sqlc.New(tx).ListSchoolEventsOnCalendar(ctx, sqlc.ListSchoolEventsOnCalendarParams{
			TenantID: p.TenantID, FromDate: pgDate(from), ToDate: pgDate(to), BranchID: branchID, BranchIds: scopeIDs(p),
		})
		for _, e := range evs {
			link := "/events/" + e.ID.String()
			out = append(out, EventResponse{ID: e.ID, BranchID: &e.BranchID, AcademicYearID: &e.AcademicYearID,
				Type: "event", Title: e.Title, Description: e.Description, StartDate: fromPG(e.StartDate),
				EndDate: fromPG(e.EndDate), AllDay: true, IsWorkingDay: true, CreatedAt: e.CreatedAt,
				Source: "event", Link: &link})
		}
		sort.SliceStable(out, func(i, j int) bool { return out[i].StartDate.Time.Before(out[j].StartDate.Time) })
		return err
	})
	return out, err
}

type eventInput struct {
	branchID, yearID *uuid.UUID
	start, end       time.Time
}

func parseEvent(in eventRequest) (eventInput, error) {
	var ei eventInput
	var err error
	if in.BranchID != nil {
		id, _ := uuid.Parse(*in.BranchID)
		ei.branchID = &id
	}
	if in.AcademicYearID != nil {
		id, _ := uuid.Parse(*in.AcademicYearID)
		ei.yearID = &id
	}
	if ei.start, err = dateField("start_date", in.StartDate); err != nil {
		return ei, err
	}
	if ei.end, err = dateField("end_date", in.EndDate); err != nil {
		return ei, err
	}
	if ei.end.Before(ei.start) {
		return ei, apperr.Validation([]apperr.FieldError{{Field: "end_date", Code: "after", Message: "End date can't be before the start date."}})
	}
	if ei.end.Sub(ei.start) > maxRangeDays*24*time.Hour {
		return ei, apperr.Validation([]apperr.FieldError{{Field: "end_date", Code: "max_length", Message: "An event can span at most 400 days."}})
	}
	if len(in.Audience) > 0 && string(in.Audience) != "null" && !isObject(in.Audience) {
		return ei, apperr.Validation([]apperr.FieldError{{Field: "audience", Code: "object", Message: "audience must be an object."}})
	}
	return ei, nil
}

// validateEventRefs checks branch access and that the academic year (if any) belongs to the branch.
func validateEventRefs(ctx context.Context, q *sqlc.Queries, p *auth.Principal, ei eventInput) error {
	if !canAccess(p, ei.branchID) {
		return errBranchScope
	}
	if ei.branchID != nil {
		if _, err := loadBranch(ctx, q, p, *ei.branchID); err != nil {
			return err
		}
	}
	if ei.yearID != nil {
		y, err := q.GetAcademicYear(ctx, sqlc.GetAcademicYearParams{TenantID: p.TenantID, ID: *ei.yearID})
		if err != nil {
			return notFound(err, "Academic year")
		}
		if ei.branchID != nil && y.BranchID != *ei.branchID {
			return apperr.Rule("year_branch_mismatch", "The academic year belongs to another branch.")
		}
	}
	return nil
}

func workingDefault(in eventRequest) bool {
	if in.IsWorkingDay != nil {
		return *in.IsWorkingDay
	}
	return in.Type != "holiday" && in.Type != "vacation"
}

func audienceJSON(raw json.RawMessage) []byte {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	return raw
}

// CreateEvent adds a calendar entry. Holidays and vacations are non-working by default.
func (s *Service) CreateEvent(ctx context.Context, p *auth.Principal, in eventRequest, m audit.Meta) (EventResponse, error) {
	ei, err := parseEvent(in)
	if err != nil {
		return EventResponse{}, err
	}
	var out EventResponse
	err = database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		if err := validateEventRefs(ctx, q, p, ei); err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		allDay := in.AllDay == nil || *in.AllDay
		if err := q.InsertCalendarEvent(ctx, sqlc.InsertCalendarEventParams{
			ID: id, TenantID: p.TenantID, BranchID: ei.branchID, AcademicYearID: ei.yearID, Type: in.Type,
			Title: strings.TrimSpace(in.Title), Description: trimPtr(in.Description), StartDate: pgDate(ei.start),
			EndDate: pgDate(ei.end), AllDay: allDay, Audience: audienceJSON(in.Audience), IsWorkingDay: workingDefault(in),
			CreatedBy: &p.UserID,
		}); err != nil {
			return err
		}
		r, err := q.GetCalendarEvent(ctx, sqlc.GetCalendarEventParams{TenantID: p.TenantID, ID: id})
		if err != nil {
			return err
		}
		out = toEvent(r)
		return audit.Write(ctx, tx, audit.Entry{
			TenantID: p.TenantID, ActorID: &p.UserID, Action: "school.calendar.create", EntityType: "calendar_event",
			EntityID: &id, BranchID: ei.branchID, After: out,
		}, m)
	})
	return out, err
}

// UpdateEvent replaces an event (full update: send every field).
func (s *Service) UpdateEvent(ctx context.Context, p *auth.Principal, id uuid.UUID, in eventRequest, m audit.Meta) (EventResponse, error) {
	ei, err := parseEvent(in)
	if err != nil {
		return EventResponse{}, err
	}
	var out EventResponse
	err = database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		cur, err := q.GetCalendarEvent(ctx, sqlc.GetCalendarEventParams{TenantID: p.TenantID, ID: id})
		if err != nil {
			return notFound(err, "Event")
		}
		if !canAccess(p, cur.BranchID) {
			return errBranchScope
		}
		if err := validateEventRefs(ctx, q, p, ei); err != nil {
			return err
		}
		allDay := in.AllDay == nil || *in.AllDay
		if err := q.UpdateCalendarEvent(ctx, sqlc.UpdateCalendarEventParams{
			BranchID: ei.branchID, AcademicYearID: ei.yearID, Type: in.Type, Title: strings.TrimSpace(in.Title),
			Description: trimPtr(in.Description), StartDate: pgDate(ei.start), EndDate: pgDate(ei.end), AllDay: allDay,
			Audience: audienceJSON(in.Audience), IsWorkingDay: workingDefault(in), UpdatedBy: &p.UserID,
			TenantID: p.TenantID, ID: id,
		}); err != nil {
			return err
		}
		r, err := q.GetCalendarEvent(ctx, sqlc.GetCalendarEventParams{TenantID: p.TenantID, ID: id})
		if err != nil {
			return err
		}
		out = toEvent(r)
		return audit.Write(ctx, tx, audit.Entry{
			TenantID: p.TenantID, ActorID: &p.UserID, Action: "school.calendar.update", EntityType: "calendar_event",
			EntityID: &id, BranchID: ei.branchID, Before: toEvent(cur), After: out,
		}, m)
	})
	return out, err
}

// DeleteEvent removes an event.
func (s *Service) DeleteEvent(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		cur, err := q.GetCalendarEvent(ctx, sqlc.GetCalendarEventParams{TenantID: p.TenantID, ID: id})
		if err != nil {
			return notFound(err, "Event")
		}
		if !canAccess(p, cur.BranchID) {
			return errBranchScope
		}
		if err := q.DeleteCalendarEvent(ctx, sqlc.DeleteCalendarEventParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{
			TenantID: p.TenantID, ActorID: &p.UserID, Action: "school.calendar.delete", EntityType: "calendar_event",
			EntityID: &id, BranchID: cur.BranchID, Before: toEvent(cur),
		}, m)
	})
}

// ── Weekly offs & working days ──────────────────────────────────────────

// ListWeeklyOffs returns weekly offs per visible branch (or one branch).
func (s *Service) ListWeeklyOffs(ctx context.Context, p *auth.Principal, branchID *uuid.UUID) ([]WeeklyOffsResponse, error) {
	if branchID != nil && !p.CanAccessBranch(*branchID) {
		return nil, apperr.NotFound("Branch")
	}
	var out []WeeklyOffsResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		branches, err := q.ListBranches(ctx, sqlc.ListBranchesParams{TenantID: p.TenantID, Ids: scopeIDs(p)})
		if err != nil {
			return err
		}
		offs, err := q.ListWeeklyOffs(ctx, sqlc.ListWeeklyOffsParams{TenantID: p.TenantID, BranchID: branchID})
		if err != nil {
			return err
		}
		for _, b := range branches {
			if branchID != nil && b.ID != *branchID {
				continue
			}
			w := WeeklyOffsResponse{BranchID: b.ID, Weekdays: []int16{}}
			for _, o := range offs {
				if o.BranchID == b.ID {
					w.Weekdays = append(w.Weekdays, o.Weekday)
				}
			}
			out = append(out, w)
		}
		return nil
	})
	return out, err
}

// SetWeeklyOffs replaces a branch's weekly days off (at least one working weekday must remain).
func (s *Service) SetWeeklyOffs(ctx context.Context, p *auth.Principal, branchID uuid.UUID, days []int16, m audit.Meta) (WeeklyOffsResponse, error) {
	slices.Sort(days)
	days = slices.Compact(days)
	if len(days) > 6 {
		return WeeklyOffsResponse{}, apperr.Rule("no_working_days", "At least one weekday must be a working day.")
	}
	out := WeeklyOffsResponse{BranchID: branchID, Weekdays: days}
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		if _, err := loadBranch(ctx, q, p, branchID); err != nil {
			return err
		}
		if err := setWeeklyOffs(ctx, q, p.TenantID, branchID, days); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{
			TenantID: p.TenantID, ActorID: &p.UserID, Action: "school.calendar.weekly_offs", EntityType: "branch",
			EntityID: &branchID, BranchID: &branchID, After: out,
		}, m)
	})
	return out, err
}

func setWeeklyOffs(ctx context.Context, q *sqlc.Queries, tenantID, branchID uuid.UUID, days []int16) error {
	if err := q.DeleteWeeklyOffs(ctx, sqlc.DeleteWeeklyOffsParams{TenantID: tenantID, BranchID: branchID}); err != nil {
		return err
	}
	for _, d := range days {
		if err := q.InsertWeeklyOff(ctx, sqlc.InsertWeeklyOffParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, BranchID: branchID, Weekday: d,
		}); err != nil {
			return err
		}
	}
	return nil
}

// ClosedDays lists the non-working days of a branch in [from, to]: weekly offs plus non-working events
// (holidays, vacations). It runs on the caller's transaction so attendance and fees can use it.
func (s *Service) ClosedDays(ctx context.Context, tx pgx.Tx, tenantID, branchID uuid.UUID, from, to time.Time) ([]ClosedDay, error) {
	q := sqlc.New(tx)
	offs, err := q.ListWeeklyOffs(ctx, sqlc.ListWeeklyOffsParams{TenantID: tenantID, BranchID: &branchID})
	if err != nil {
		return nil, err
	}
	closures, err := q.ListClosuresWithTitle(ctx, sqlc.ListClosuresWithTitleParams{
		TenantID: tenantID, BranchID: &branchID, FromDate: pgDate(from), ToDate: pgDate(to),
	})
	if err != nil {
		return nil, err
	}
	weekly := make([]int16, len(offs))
	for i, o := range offs {
		weekly[i] = o.Weekday
	}
	spans := make([]closure, len(closures))
	for i, c := range closures {
		spans[i] = closure{start: c.StartDate.Time, end: c.EndDate.Time, title: c.Title}
	}
	return closedDays(from, to, weekly, spans), nil
}

type closure struct {
	start, end time.Time
	title      string
}

// closedDays is the pure part of ClosedDays (unit-tested). Event closures win over weekly offs in the reason.
func closedDays(from, to time.Time, weekly []int16, spans []closure) []ClosedDay {
	out := []ClosedDay{}
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		reason := ""
		for _, c := range spans {
			if !d.Before(c.start) && !d.After(c.end) {
				reason = c.title
				break
			}
		}
		if reason == "" && slices.Contains(weekly, int16(d.Weekday())) { //nolint:gosec // 0..6
			reason = "weekly_off"
		}
		if reason != "" {
			out = append(out, ClosedDay{Date: Date{d}, Reason: reason})
		}
	}
	return out
}

// WorkingDays summarises [from, to] for a branch.
func (s *Service) WorkingDays(ctx context.Context, p *auth.Principal, branchID uuid.UUID, from, to time.Time) (WorkingDaysResponse, error) {
	if err := checkWindow(from, to); err != nil {
		return WorkingDaysResponse{}, err
	}
	out := WorkingDaysResponse{BranchID: branchID, From: Date{from}, To: Date{to}}
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := loadBranch(ctx, sqlc.New(tx), p, branchID); err != nil {
			return err
		}
		closed, err := s.ClosedDays(ctx, tx, p.TenantID, branchID, from, to)
		if err != nil {
			return err
		}
		out.Closed = closed
		out.WorkingDays = int(to.Sub(from).Hours()/24) + 1 - len(closed)
		return nil
	})
	return out, err
}

func toEvent(r sqlc.GetCalendarEventRow) EventResponse {
	return EventResponse{
		ID: r.ID, BranchID: r.BranchID, AcademicYearID: r.AcademicYearID, Type: r.Type, Title: r.Title,
		Description: r.Description, StartDate: fromPG(r.StartDate), EndDate: fromPG(r.EndDate), AllDay: r.AllDay,
		Audience: r.Audience, IsWorkingDay: r.IsWorkingDay, CreatedAt: r.CreatedAt, Source: "calendar",
	}
}
