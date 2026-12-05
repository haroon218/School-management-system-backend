package frontoffice

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/clock"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Numbers is what the front office needs from School Setup's number sequences (adapted in internal/app).
type Numbers interface {
	NextNumber(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, kind string, branchID *uuid.UUID) (string, error)
}

// Service is the front office.
type Service struct {
	db      *pgxpool.Pool
	clock   clock.Clock
	numbers Numbers
}

func (s *Service) tx(ctx context.Context, p *auth.Principal, fn func(context.Context, pgx.Tx, *sqlc.Queries) error) error {
	return database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		return fn(ctx, tx, sqlc.New(tx))
	})
}

func (s *Service) audit(ctx context.Context, tx pgx.Tx, p *auth.Principal, entity, action string, id uuid.UUID,
	branchID *uuid.UUID, before, after any, m audit.Meta) error {
	return audit.Write(ctx, tx, audit.Entry{TenantID: p.TenantID, ActorID: &p.UserID, Action: action, EntityType: entity,
		EntityID: &id, BranchID: branchID, Before: before, After: after}, m)
}

// zone is the school's time zone.
func (s *Service) zone(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) *time.Location {
	if tz, err := q.FoTenantZone(ctx, tenantID); err == nil {
		if l, err := time.LoadLocation(tz); err == nil {
			return l
		}
	}
	return time.UTC
}

// today is the school's calendar date (at UTC midnight).
func (s *Service) today(loc *time.Location) time.Time {
	n := s.clock.Now().In(loc)
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
}

func (s *Service) branch(ctx context.Context, q *sqlc.Queries, p *auth.Principal, raw string) (uuid.UUID, error) {
	id := uuid.MustParse(raw)
	if !p.CanAccessBranch(id) {
		return id, errBranch
	}
	ok, err := q.FoBranchOK(ctx, sqlc.FoBranchOKParams{TenantID: p.TenantID, ID: id})
	if err == nil && !ok {
		err = errBranch
	}
	return id, err
}

// at returns the given time, or now; a time ahead of now is refused.
func (s *Service) at(t *time.Time) (time.Time, error) {
	now := s.clock.Now()
	if t == nil {
		return now, nil
	}
	if t.After(now.Add(clockSkew)) {
		return now, errFuture
	}
	return *t, nil
}

func pgDay(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }

func parseDay(s *string) pgtype.Date {
	if s == nil || *s == "" {
		return pgtype.Date{}
	}
	t, _ := time.Parse(time.DateOnly, *s)
	return pgDay(t)
}

func dateOf(d pgtype.Date) *Date {
	if !d.Valid {
		return nil
	}
	return &Date{d.Time}
}

// Range is a list's school-local date range; both empty means today (or, with a search, any day).
type Range struct {
	From, To *time.Time
	Q        string
}

// instants turns the range into [from, to) instants in the school's zone.
func (s *Service) instants(r Range, loc *time.Location) (*time.Time, *time.Time) {
	if r.From == nil && r.To == nil {
		if r.Q != "" {
			return nil, nil
		}
		t := s.today(loc)
		r.From, r.To = &t, &t
	}
	var from, to *time.Time
	if r.From != nil {
		f, _ := dayBounds(*r.From, loc)
		from = &f
	}
	if r.To != nil {
		_, t := dayBounds(*r.To, loc)
		to = &t
	}
	return from, to
}

// ── Summary ──

// Summary counts today's visitors, gate passes, post and calls, and what's still open.
func (s *Service) Summary(ctx context.Context, p *auth.Principal) (Summary, error) {
	var out Summary
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		loc := s.zone(ctx, q, p.TenantID)
		day := s.today(loc)
		from, to := dayBounds(day, loc)
		r, err := q.FoSummary(ctx, sqlc.FoSummaryParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, FromAt: from, ToAt: to, Day: pgDay(day)})
		out = Summary{Date: Date{day}, VisitorsToday: int(r.VisitorsToday), InsideNow: int(r.InsideNow),
			GatePassesToday: int(r.GatePassesToday), PostToday: int(r.PostToday), PostPending: int(r.PostPending),
			CallsToday: int(r.CallsToday), FollowUpsDue: int(r.FollowUpsDue)}
		return err
	})
	return out, err
}

// ── Visitors ──

func visitorOf(r sqlc.FoVisitorsRow) Visitor {
	return Visitor{ID: r.ID, BranchID: r.BranchID, Name: r.Name, Phone: r.Phone, Purpose: r.Purpose, PurposeNote: r.PurposeNote,
		ToMeet: r.ToMeet, EmployeeID: r.EmployeeID, EmployeeName: r.EmployeeName, IDProof: r.IDProof, People: int(r.People),
		BadgeNo: r.BadgeNo, InAt: r.InAt, OutAt: r.OutAt, Notes: r.Notes}
}

// Visitors lists visitors who came in the range (or everyone still inside).
func (s *Service) Visitors(ctx context.Context, p *auth.Principal, r Range, inside bool) ([]Visitor, error) {
	out := []Visitor{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		arg := sqlc.FoVisitorsParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, Inside: inside, Q: r.Q}
		if !inside {
			arg.FromAt, arg.ToAt = s.instants(r, s.zone(ctx, q, p.TenantID))
		}
		rows, err := q.FoVisitors(ctx, arg)
		for _, v := range rows {
			out = append(out, visitorOf(v))
		}
		return err
	})
	return out, err
}

func (s *Service) visitor(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Visitor, error) {
	rows, err := q.FoVisitors(ctx, sqlc.FoVisitorsParams{TenantID: p.TenantID, ID: &id})
	if err != nil {
		return Visitor{}, err
	}
	if len(rows) == 0 || !p.CanAccessBranch(rows[0].BranchID) {
		return Visitor{}, errVisitor
	}
	return visitorOf(rows[0]), nil
}

// visitorArgs validates a visitor request into insert params.
func (s *Service) visitorArgs(ctx context.Context, q *sqlc.Queries, p *auth.Principal, in visitorRequest) (sqlc.FoInsertVisitorParams, error) {
	branch, err := s.branch(ctx, q, p, in.BranchID)
	if err != nil {
		return sqlc.FoInsertVisitorParams{}, err
	}
	inAt, err := s.at(in.InAt)
	if err != nil {
		return sqlc.FoInsertVisitorParams{}, err
	}
	var emp *uuid.UUID
	if in.EmployeeID != nil && *in.EmployeeID != "" {
		id := uuid.MustParse(*in.EmployeeID)
		e, err := q.FoEmployee(ctx, sqlc.FoEmployeeParams{TenantID: p.TenantID, ID: id})
		if database.IsNoRows(err) || err == nil && e.BranchID != branch {
			return sqlc.FoInsertVisitorParams{}, fieldErr("employee_id", "not_found", "Choose a staff member of this campus.")
		}
		if err != nil {
			return sqlc.FoInsertVisitorParams{}, err
		}
		emp = &id
	}
	name := squeeze(in.Name)
	if name == "" {
		return sqlc.FoInsertVisitorParams{}, fieldErr("name", "required", "Enter the visitor's name.")
	}
	people := in.People
	if people == 0 {
		people = 1
	}
	return sqlc.FoInsertVisitorParams{TenantID: p.TenantID, BranchID: branch, Name: name, Phone: trimPtr(in.Phone),
		Purpose: in.Purpose, PurposeNote: trimPtr(in.PurposeNote), ToMeet: trimPtr(in.ToMeet), EmployeeID: emp,
		IDProof: trimPtr(in.IDProof), People: int16(people), BadgeNo: trimPtr(in.BadgeNo), InAt: inAt, Notes: trimPtr(in.Notes),
		CreatedBy: &p.UserID}, nil
}

// CheckIn records a visitor arriving (now, or a typed earlier time).
func (s *Service) CheckIn(ctx context.Context, p *auth.Principal, in visitorRequest, m audit.Meta) (Visitor, error) {
	var out Visitor
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		arg, err := s.visitorArgs(ctx, q, p, in)
		if err != nil {
			return err
		}
		arg.ID = uuid.Must(uuid.NewV7())
		if err := q.FoInsertVisitor(ctx, arg); err != nil {
			return err
		}
		if out, err = s.visitor(ctx, q, p, arg.ID); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "visitor", "frontoffice.visitor.in", arg.ID, &arg.BranchID, nil, out, m)
	})
	return out, err
}

// UpdateVisitor corrects a visitor entry (its campus stays).
func (s *Service) UpdateVisitor(ctx context.Context, p *auth.Principal, id uuid.UUID, in visitorRequest, m audit.Meta) (Visitor, error) {
	var out Visitor
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.visitor(ctx, q, p, id)
		if err != nil {
			return err
		}
		in.BranchID = before.BranchID.String()
		if in.InAt == nil {
			in.InAt = &before.InAt
		}
		arg, err := s.visitorArgs(ctx, q, p, in)
		if err != nil {
			return err
		}
		if before.OutAt != nil && before.OutAt.Before(arg.InAt) {
			return fieldErr("in_at", "after_out", "The visitor can't arrive after they left.")
		}
		if err := q.FoUpdateVisitor(ctx, sqlc.FoUpdateVisitorParams{TenantID: p.TenantID, ID: id, Name: arg.Name, Phone: arg.Phone,
			Purpose: arg.Purpose, PurposeNote: arg.PurposeNote, ToMeet: arg.ToMeet, EmployeeID: arg.EmployeeID, IDProof: arg.IDProof,
			People: arg.People, BadgeNo: arg.BadgeNo, InAt: arg.InAt, Notes: arg.Notes}); err != nil {
			return err
		}
		if out, err = s.visitor(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "visitor", "frontoffice.visitor.update", id, &before.BranchID, before, out, m)
	})
	return out, err
}

// CheckOut records a visitor leaving.
func (s *Service) CheckOut(ctx context.Context, p *auth.Principal, id uuid.UUID, in checkoutRequest, m audit.Meta) (Visitor, error) {
	var out Visitor
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.visitor(ctx, q, p, id)
		if err != nil {
			return err
		}
		if before.OutAt != nil {
			return errCheckedOut
		}
		at, err := s.at(in.OutAt)
		if err != nil {
			return err
		}
		if at.Before(before.InAt) {
			if in.OutAt != nil {
				return fieldErr("out_at", "before_in", "The visitor can't leave before they arrived.")
			}
			at = before.InAt
		}
		if err := q.FoCheckoutVisitor(ctx, sqlc.FoCheckoutVisitorParams{TenantID: p.TenantID, ID: id, OutAt: &at}); err != nil {
			return err
		}
		if out, err = s.visitor(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "visitor", "frontoffice.visitor.out", id, &before.BranchID, nil, map[string]any{"out_at": at}, m)
	})
	return out, err
}

// DeleteVisitor removes a mistaken entry.
func (s *Service) DeleteVisitor(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.visitor(ctx, q, p, id)
		if err != nil {
			return err
		}
		if err := q.FoDeleteVisitor(ctx, sqlc.FoDeleteVisitorParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "visitor", "frontoffice.visitor.delete", id, &before.BranchID, before, nil, m)
	})
}

// ── Post ──

func postalOf(r sqlc.FoPostalRow) Postal {
	return Postal{ID: r.ID, BranchID: r.BranchID, Direction: r.Direction, Date: Date{r.Date.Time}, Party: r.Party, Address: r.Address,
		Kind: r.Kind, Courier: r.Courier, ReferenceNo: r.ReferenceNo, Subject: r.Subject, InternalParty: r.InternalParty,
		HandedOverAt: r.HandedOverAt, HandedOverTo: r.HandedOverTo, Notes: r.Notes}
}

// PostalFilter narrows the postal log.
type PostalFilter struct {
	Range
	Direction string
	Pending   bool
}

// PostalLog lists post received and sent (default: the last 30 days).
func (s *Service) PostalLog(ctx context.Context, p *auth.Principal, f PostalFilter) ([]Postal, error) {
	out := []Postal{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		arg := sqlc.FoPostalParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, Direction: f.Direction, Pending: f.Pending, Q: f.Q}
		switch {
		case f.From != nil || f.To != nil:
			if f.From != nil {
				arg.FromDate = pgDay(*f.From)
			}
			if f.To != nil {
				arg.ToDate = pgDay(*f.To)
			}
		case f.Q == "" && !f.Pending:
			t := s.today(s.zone(ctx, q, p.TenantID))
			arg.FromDate = pgDay(t.AddDate(0, 0, -29))
		}
		rows, err := q.FoPostal(ctx, arg)
		for _, r := range rows {
			out = append(out, postalOf(r))
		}
		return err
	})
	return out, err
}

func (s *Service) postal(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Postal, error) {
	rows, err := q.FoPostal(ctx, sqlc.FoPostalParams{TenantID: p.TenantID, ID: &id})
	if err != nil {
		return Postal{}, err
	}
	if len(rows) == 0 || !p.CanAccessBranch(rows[0].BranchID) {
		return Postal{}, errPostal
	}
	return postalOf(rows[0]), nil
}

func (s *Service) postalArgs(ctx context.Context, q *sqlc.Queries, p *auth.Principal, in postalRequest) (sqlc.FoInsertPostalParams, error) {
	branch, err := s.branch(ctx, q, p, in.BranchID)
	if err != nil {
		return sqlc.FoInsertPostalParams{}, err
	}
	d := parseDay(&in.Date)
	if d.Time.After(s.today(s.zone(ctx, q, p.TenantID))) {
		return sqlc.FoInsertPostalParams{}, fieldErr("date", "future", "The date can't be in the future.")
	}
	party := squeeze(in.Party)
	if party == "" {
		return sqlc.FoInsertPostalParams{}, fieldErr("party", "required", "Enter who it's from or to.")
	}
	kind := in.Kind
	if kind == "" {
		kind = "letter"
	}
	return sqlc.FoInsertPostalParams{TenantID: p.TenantID, BranchID: branch, Direction: in.Direction, Date: d, Party: party,
		Address: trimPtr(in.Address), Kind: kind, Courier: trimPtr(in.Courier), ReferenceNo: trimPtr(in.ReferenceNo),
		Subject: trimPtr(in.Subject), InternalParty: trimPtr(in.InternalParty), Notes: trimPtr(in.Notes), CreatedBy: &p.UserID}, nil
}

// LogPost records post received or dispatched.
func (s *Service) LogPost(ctx context.Context, p *auth.Principal, in postalRequest, m audit.Meta) (Postal, error) {
	var out Postal
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		arg, err := s.postalArgs(ctx, q, p, in)
		if err != nil {
			return err
		}
		arg.ID = uuid.Must(uuid.NewV7())
		if err := q.FoInsertPostal(ctx, arg); err != nil {
			return err
		}
		if out, err = s.postal(ctx, q, p, arg.ID); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "postal_log", "frontoffice.post.log", arg.ID, &arg.BranchID, nil, out, m)
	})
	return out, err
}

// UpdatePost corrects a postal entry (campus and direction stay).
func (s *Service) UpdatePost(ctx context.Context, p *auth.Principal, id uuid.UUID, in postalRequest, m audit.Meta) (Postal, error) {
	var out Postal
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.postal(ctx, q, p, id)
		if err != nil {
			return err
		}
		in.BranchID, in.Direction = before.BranchID.String(), before.Direction
		arg, err := s.postalArgs(ctx, q, p, in)
		if err != nil {
			return err
		}
		if err := q.FoUpdatePostal(ctx, sqlc.FoUpdatePostalParams{TenantID: p.TenantID, ID: id, Date: arg.Date, Party: arg.Party,
			Address: arg.Address, Kind: arg.Kind, Courier: arg.Courier, ReferenceNo: arg.ReferenceNo, Subject: arg.Subject,
			InternalParty: arg.InternalParty, Notes: arg.Notes}); err != nil {
			return err
		}
		if out, err = s.postal(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "postal_log", "frontoffice.post.update", id, &before.BranchID, before, out, m)
	})
	return out, err
}

// HandOver records incoming post given to the person it was for.
func (s *Service) HandOver(ctx context.Context, p *auth.Principal, id uuid.UUID, in handoverRequest, m audit.Meta) (Postal, error) {
	var out Postal
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.postal(ctx, q, p, id)
		switch {
		case err != nil:
			return err
		case before.Direction != "in":
			return errOutgoing
		case before.HandedOverAt != nil:
			return errHandedOver
		}
		now, to := s.clock.Now(), squeeze(in.HandedOverTo)
		if err := q.FoHandoverPostal(ctx, sqlc.FoHandoverPostalParams{TenantID: p.TenantID, ID: id, HandedOverAt: &now, HandedOverTo: &to}); err != nil {
			return err
		}
		if out, err = s.postal(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "postal_log", "frontoffice.post.handover", id, &before.BranchID, nil, map[string]any{"to": to}, m)
	})
	return out, err
}

// DeletePost removes a mistaken postal entry.
func (s *Service) DeletePost(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.postal(ctx, q, p, id)
		if err != nil {
			return err
		}
		if err := q.FoDeletePostal(ctx, sqlc.FoDeletePostalParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "postal_log", "frontoffice.post.delete", id, &before.BranchID, before, nil, m)
	})
}

// ── Calls ──

func callOf(r sqlc.FoCallsRow, today time.Time) Call {
	c := Call{ID: r.ID, BranchID: r.BranchID, Direction: r.Direction, CalledAt: r.CalledAt, Name: r.Name, Phone: r.Phone,
		Purpose: r.Purpose, Notes: r.Notes, FollowUpOn: dateOf(r.FollowUpOn), FollowedUpAt: r.FollowedUpAt}
	if r.DurationMinutes != nil {
		d := int(*r.DurationMinutes)
		c.DurationMinutes = &d
	}
	c.FollowUpDue = c.FollowUpOn != nil && c.FollowedUpAt == nil && !c.FollowUpOn.After(today)
	return c
}

// CallFilter narrows the call log.
type CallFilter struct {
	Range
	Purpose string
	// Due lists only open follow-ups due today or earlier (any call date).
	Due bool
}

// Calls lists calls in the range, or the follow-ups due.
func (s *Service) Calls(ctx context.Context, p *auth.Principal, f CallFilter) ([]Call, error) {
	out := []Call{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		loc := s.zone(ctx, q, p.TenantID)
		today := s.today(loc)
		arg := sqlc.FoCallsParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, Purpose: f.Purpose, Q: f.Q}
		if f.Due {
			arg.DueBy = pgDay(today)
		} else {
			arg.FromAt, arg.ToAt = s.instants(f.Range, loc)
		}
		rows, err := q.FoCalls(ctx, arg)
		for _, r := range rows {
			out = append(out, callOf(r, today))
		}
		return err
	})
	return out, err
}

func (s *Service) call(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Call, error) {
	rows, err := q.FoCalls(ctx, sqlc.FoCallsParams{TenantID: p.TenantID, ID: &id})
	if err != nil {
		return Call{}, err
	}
	if len(rows) == 0 || !p.CanAccessBranch(rows[0].BranchID) {
		return Call{}, errCall
	}
	return callOf(rows[0], s.today(s.zone(ctx, q, p.TenantID))), nil
}

func (s *Service) callArgs(ctx context.Context, q *sqlc.Queries, p *auth.Principal, in callRequest) (sqlc.FoInsertCallParams, error) {
	branch, err := s.branch(ctx, q, p, in.BranchID)
	if err != nil {
		return sqlc.FoInsertCallParams{}, err
	}
	at, err := s.at(in.CalledAt)
	if err != nil {
		return sqlc.FoInsertCallParams{}, err
	}
	name := squeeze(in.Name)
	if name == "" {
		return sqlc.FoInsertCallParams{}, fieldErr("name", "required", "Enter who called or was called.")
	}
	var dur *int16
	if in.DurationMinutes != nil {
		d := int16(*in.DurationMinutes)
		dur = &d
	}
	return sqlc.FoInsertCallParams{TenantID: p.TenantID, BranchID: branch, Direction: in.Direction, CalledAt: at, Name: name,
		Phone: trimPtr(in.Phone), Purpose: in.Purpose, Notes: trimPtr(in.Notes), DurationMinutes: dur,
		FollowUpOn: parseDay(in.FollowUpOn), CreatedBy: &p.UserID}, nil
}

// LogCall records a call taken or made, optionally with a follow-up date.
func (s *Service) LogCall(ctx context.Context, p *auth.Principal, in callRequest, m audit.Meta) (Call, error) {
	var out Call
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		arg, err := s.callArgs(ctx, q, p, in)
		if err != nil {
			return err
		}
		arg.ID = uuid.Must(uuid.NewV7())
		if err := q.FoInsertCall(ctx, arg); err != nil {
			return err
		}
		if out, err = s.call(ctx, q, p, arg.ID); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "call_log", "frontoffice.call.log", arg.ID, &arg.BranchID, nil, out, m)
	})
	return out, err
}

// UpdateCall corrects a call entry (its campus stays).
func (s *Service) UpdateCall(ctx context.Context, p *auth.Principal, id uuid.UUID, in callRequest, m audit.Meta) (Call, error) {
	var out Call
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.call(ctx, q, p, id)
		if err != nil {
			return err
		}
		in.BranchID = before.BranchID.String()
		if in.CalledAt == nil {
			in.CalledAt = &before.CalledAt
		}
		arg, err := s.callArgs(ctx, q, p, in)
		if err != nil {
			return err
		}
		if err := q.FoUpdateCall(ctx, sqlc.FoUpdateCallParams{TenantID: p.TenantID, ID: id, Direction: arg.Direction,
			CalledAt: arg.CalledAt, Name: arg.Name, Phone: arg.Phone, Purpose: arg.Purpose, Notes: arg.Notes,
			DurationMinutes: arg.DurationMinutes, FollowUpOn: arg.FollowUpOn}); err != nil {
			return err
		}
		if out, err = s.call(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "call_log", "frontoffice.call.update", id, &before.BranchID, before, out, m)
	})
	return out, err
}

// FollowUp marks a call's follow-up done (or open again).
func (s *Service) FollowUp(ctx context.Context, p *auth.Principal, id uuid.UUID, in followUpRequest, m audit.Meta) (Call, error) {
	var out Call
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.call(ctx, q, p, id)
		if err != nil {
			return err
		}
		if before.FollowUpOn == nil {
			return errNoFollowUp
		}
		var at *time.Time
		if in.Done {
			now := s.clock.Now()
			at = &now
		}
		if err := q.FoFollowedUp(ctx, sqlc.FoFollowedUpParams{TenantID: p.TenantID, ID: id, FollowedUpAt: at}); err != nil {
			return err
		}
		if out, err = s.call(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "call_log", "frontoffice.call.follow_up", id, &before.BranchID, nil, map[string]any{"done": in.Done}, m)
	})
	return out, err
}

// DeleteCall removes a mistaken call entry.
func (s *Service) DeleteCall(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.call(ctx, q, p, id)
		if err != nil {
			return err
		}
		if err := q.FoDeleteCall(ctx, sqlc.FoDeleteCallParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "call_log", "frontoffice.call.delete", id, &before.BranchID, before, nil, m)
	})
}
