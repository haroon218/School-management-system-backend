package hostel

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// ── Mess menu ──

func menuOf(rows []sqlc.HlMenuRow) []MenuItem {
	out := make([]MenuItem, len(rows))
	for i, r := range rows {
		out[i] = MenuItem{Weekday: r.Weekday, Meal: r.Meal, Items: r.Items}
	}
	return out
}

// Menu is a hostel's weekly menu.
func (s *Service) Menu(ctx context.Context, p *auth.Principal, hostelID uuid.UUID) ([]MenuItem, error) {
	var out []MenuItem
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if _, err := s.hostel(ctx, q, p, hostelID, false); err != nil {
			return err
		}
		rows, err := q.HlMenu(ctx, sqlc.HlMenuParams{TenantID: p.TenantID, HostelID: hostelID})
		out = menuOf(rows)
		return err
	})
	return out, err
}

// SetMenu replaces a hostel's weekly menu.
func (s *Service) SetMenu(ctx context.Context, p *auth.Principal, hostelID uuid.UUID, in menuRequest, m audit.Meta) ([]MenuItem, error) {
	seen := map[[2]any]bool{}
	for i, it := range in.Items {
		k := [2]any{it.Weekday, it.Meal}
		if seen[k] {
			return nil, errDuplicateDay
		}
		seen[k] = true
		in.Items[i].Items = squeeze(it.Items)
	}
	var out []MenuItem
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		h, err := s.hostel(ctx, q, p, hostelID, false)
		if err != nil {
			return err
		}
		before, err := q.HlMenu(ctx, sqlc.HlMenuParams{TenantID: p.TenantID, HostelID: hostelID})
		if err != nil {
			return err
		}
		if err := q.HlClearMenu(ctx, sqlc.HlClearMenuParams{TenantID: p.TenantID, HostelID: hostelID}); err != nil {
			return err
		}
		for _, it := range in.Items {
			if it.Items == "" {
				continue
			}
			if err := q.HlInsertMenu(ctx, sqlc.HlInsertMenuParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID,
				HostelID: hostelID, Weekday: it.Weekday, Meal: it.Meal, Items: it.Items}); err != nil {
				return err
			}
		}
		rows, err := q.HlMenu(ctx, sqlc.HlMenuParams{TenantID: p.TenantID, HostelID: hostelID})
		if err != nil {
			return err
		}
		out = menuOf(rows)
		return s.audit(ctx, tx, p, "hostel", "hostel.menu.set", hostelID, &h.BranchID, menuOf(before), out, m)
	})
	return out, err
}

// guardianOf checks the caller is a guardian of the student.
func guardianOf(ctx context.Context, q *sqlc.Queries, p *auth.Principal, studentID uuid.UUID) error {
	ok, err := q.HsGuardianOf(ctx, sqlc.HsGuardianOfParams{TenantID: p.TenantID, StudentID: studentID, UserID: &p.UserID})
	if err != nil {
		return err
	}
	if !ok {
		return errStudent
	}
	return nil
}

// MyMenu is the menu of the hostel a family's child stays in today (nil when they don't board).
func (s *Service) MyMenu(ctx context.Context, p *auth.Principal, studentID uuid.UUID) (*MyMenu, error) {
	var out *MyMenu
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if err := guardianOf(ctx, q, p, studentID); err != nil {
			return err
		}
		st, err := q.HlCurrentStay(ctx, sqlc.HlCurrentStayParams{TenantID: p.TenantID, StudentID: studentID,
			Day: pgDay(s.today(ctx, q, p.TenantID))})
		if database.IsNoRows(err) {
			return nil
		}
		if err != nil {
			return err
		}
		rows, err := q.HlMenu(ctx, sqlc.HlMenuParams{TenantID: p.TenantID, HostelID: st.HostelID})
		out = &MyMenu{HostelID: st.HostelID, HostelName: st.HostelName, Items: menuOf(rows)}
		return err
	})
	return out, err
}

// ── Visitors ──

func visitorOf(r sqlc.HlVisitorsRow) Visitor {
	return Visitor{ID: r.ID, BranchID: r.BranchID, HostelID: r.HostelID, HostelName: r.HostelName, StudentID: r.StudentID,
		StudentName: r.StudentName, VisitorName: r.VisitorName, Relation: r.Relation, Phone: r.Phone, IDNo: r.IDNo,
		Purpose: r.Purpose, InAt: r.InAt, OutAt: r.OutAt, LoggedByName: r.LoggedByName}
}

// Visitors is the visitor log, newest first.
func (s *Service) Visitors(ctx context.Context, p *auth.Principal, f VisitorFilter) ([]Visitor, error) {
	out := []Visitor{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		arg := sqlc.HlVisitorsParams{TenantID: p.TenantID, HostelID: f.HostelID, Inside: f.Inside, BranchIds: p.BranchIDs}
		if f.Day != nil {
			loc := zone(ctx, q, p.TenantID)
			from := time.Date(f.Day.Year(), f.Day.Month(), f.Day.Day(), 0, 0, 0, 0, loc)
			to := from.AddDate(0, 0, 1)
			arg.FromAt, arg.ToAt = &from, &to
		}
		rows, err := q.HlVisitors(ctx, arg)
		for _, r := range rows {
			out = append(out, visitorOf(r))
		}
		return err
	})
	return out, err
}

func (s *Service) visitor(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Visitor, error) {
	rows, err := q.HlVisitors(ctx, sqlc.HlVisitorsParams{TenantID: p.TenantID, ID: &id, BranchIds: p.BranchIDs})
	if err != nil {
		return Visitor{}, err
	}
	if len(rows) == 0 {
		return Visitor{}, errVisitor
	}
	return visitorOf(rows[0]), nil
}

// LogVisitor records a visitor coming in (now, unless a time is given).
func (s *Service) LogVisitor(ctx context.Context, p *auth.Principal, in visitorRequest, m audit.Meta) (Visitor, error) {
	inAt := s.clock.Now()
	if in.InAt != nil {
		inAt = *in.InAt
	}
	var out Visitor
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		hostelID := uuid.MustParse(in.HostelID)
		h, err := s.hostel(ctx, q, p, hostelID, false)
		if err != nil {
			return fieldErr("hostel_id", "not_found", "Choose a hostel.")
		}
		var student *uuid.UUID
		if v := trimPtr(in.StudentID); v != nil {
			id := uuid.MustParse(*v)
			st, err := q.HlCurrentStay(ctx, sqlc.HlCurrentStayParams{TenantID: p.TenantID, StudentID: id,
				Day: pgDay(dateIn(inAt, zone(ctx, q, p.TenantID)))})
			if database.IsNoRows(err) || err == nil && st.HostelID != hostelID {
				return errNotResident
			}
			if err != nil {
				return err
			}
			student = &id
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.HlInsertVisitor(ctx, sqlc.HlInsertVisitorParams{ID: id, TenantID: p.TenantID, BranchID: h.BranchID,
			HostelID: hostelID, StudentID: student, VisitorName: squeeze(in.VisitorName), Relation: trimPtr(in.Relation),
			Phone: trimPtr(in.Phone), IDNo: trimPtr(in.IDNo), Purpose: trimPtr(in.Purpose), InAt: inAt,
			LoggedBy: &p.UserID}); err != nil {
			return err
		}
		if out, err = s.visitor(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "hostel_visitor", "hostel.visitor.in", id, &h.BranchID, nil, out, m)
	})
	return out, err
}

// VisitorOut records a visitor leaving now.
func (s *Service) VisitorOut(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (Visitor, error) {
	var out Visitor
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		v, err := s.visitor(ctx, q, p, id)
		if err != nil {
			return err
		}
		if v.OutAt != nil {
			return errAlreadyOut
		}
		now := s.clock.Now()
		if now.Before(v.InAt) {
			now = v.InAt
		}
		if _, err := q.HlVisitorOut(ctx, sqlc.HlVisitorOutParams{OutAt: &now, TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		if out, err = s.visitor(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "hostel_visitor", "hostel.visitor.out", id, &v.BranchID, v, out, m)
	})
	return out, err
}

// ── Out-passes ──

func (s *Service) passOf(r sqlc.HlPassesRow) Outpass {
	return Outpass{ID: r.ID, BranchID: r.BranchID, HostelID: r.HostelID, HostelName: r.HostelName, StudentID: r.StudentID,
		StudentName: r.StudentName, AdmissionNo: r.AdmissionNo, Reason: r.Reason, OutAt: r.OutAt,
		ExpectedInAt: r.ExpectedInAt, EscortName: r.EscortName, Status: r.Status, ByFamily: r.ByFamily,
		RequestedByName: r.RequestedByName, DecidedByName: r.DecidedByName, DecidedAt: r.DecidedAt,
		DecisionNote: r.DecisionNote, LeftAt: r.LeftAt, ReturnedAt: r.ReturnedAt,
		Overdue: overdue(r.Status, r.ExpectedInAt, s.clock.Now()), CreatedAt: r.CreatedAt}
}

// Outpasses lists out-passes, ones waiting for a decision first.
func (s *Service) Outpasses(ctx context.Context, p *auth.Principal, f OutpassFilter) ([]Outpass, error) {
	out := []Outpass{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.HlPasses(ctx, sqlc.HlPassesParams{TenantID: p.TenantID, HostelID: f.HostelID, StudentID: f.StudentID,
			Status: f.Status, BranchIds: p.BranchIDs})
		for _, r := range rows {
			out = append(out, s.passOf(r))
		}
		return err
	})
	return out, err
}

func (s *Service) pass(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID, branches []uuid.UUID) (Outpass, error) {
	rows, err := q.HlPasses(ctx, sqlc.HlPassesParams{TenantID: p.TenantID, ID: &id, BranchIds: branches})
	if err != nil {
		return Outpass{}, err
	}
	if len(rows) == 0 {
		return Outpass{}, errPass
	}
	return s.passOf(rows[0]), nil
}

// when writes a time the way families read it, in the school's zone.
func when(t time.Time, loc *time.Location) string { return t.In(loc).Format("Mon, 2 Jan 3:04 PM") }

func (s *Service) tell(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, o Outpass, update string, at time.Time) error {
	if s.notify == nil {
		return nil
	}
	return s.notify.OutpassUpdate(ctx, tx, p.TenantID, OutpassNotice{StudentID: o.StudentID, Ref: o.ID.String() + ":" + o.Status,
		Update: update, Hostel: o.HostelName, Reason: o.Reason, When: when(at, zone(ctx, q, p.TenantID))})
}

// issue creates an out-pass for a resident: approved when staff issue it, waiting when a family asks.
func (s *Service) issue(ctx context.Context, p *auth.Principal, in outpassRequest, family bool, m audit.Meta) (Outpass, error) {
	if !in.ExpectedInAt.After(in.OutAt) {
		return Outpass{}, errPassSpan
	}
	studentID := uuid.MustParse(in.StudentID)
	var out Outpass
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		if family {
			if err := guardianOf(ctx, q, p, studentID); err != nil {
				return err
			}
		}
		st, err := q.HlCurrentStay(ctx, sqlc.HlCurrentStayParams{TenantID: p.TenantID, StudentID: studentID,
			Day: pgDay(dateIn(in.OutAt, zone(ctx, q, p.TenantID)))})
		if database.IsNoRows(err) || err == nil && !family && !p.CanAccessBranch(st.BranchID) {
			return errNoStay
		}
		if err != nil {
			return err
		}
		clash, err := q.HlOpenPass(ctx, sqlc.HlOpenPassParams{TenantID: p.TenantID, StudentID: studentID,
			OutAt: in.OutAt, ExpectedInAt: in.ExpectedInAt})
		if err != nil {
			return err
		}
		if clash {
			return errPassClash
		}
		arg := sqlc.HlInsertPassParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID, BranchID: st.BranchID,
			HostelID: st.HostelID, StudentID: studentID, Reason: squeeze(in.Reason), OutAt: in.OutAt,
			ExpectedInAt: in.ExpectedInAt, EscortName: trimPtr(in.EscortName), Status: "requested",
			RequestedBy: &p.UserID, ByFamily: family}
		if !family {
			now := s.clock.Now()
			arg.Status, arg.DecidedBy, arg.DecidedAt = "approved", &p.UserID, &now
		}
		if err := q.HlInsertPass(ctx, arg); err != nil {
			return err
		}
		if out, err = s.pass(ctx, q, p, arg.ID, nil); err != nil {
			return err
		}
		if !family {
			if err := s.tell(ctx, tx, q, p, out, "The school has given an out-pass", out.OutAt); err != nil {
				return err
			}
		}
		return s.audit(ctx, tx, p, "hostel_outpass", "hostel.outpass.create", arg.ID, &st.BranchID, nil, out, m)
	})
	return out, err
}

// IssueOutpass is staff giving a resident an (approved) out-pass.
func (s *Service) IssueOutpass(ctx context.Context, p *auth.Principal, in outpassRequest, m audit.Meta) (Outpass, error) {
	return s.issue(ctx, p, in, false, m)
}

// RequestOutpass is a family asking for an out-pass; staff decide.
func (s *Service) RequestOutpass(ctx context.Context, p *auth.Principal, in outpassRequest, m audit.Meta) (Outpass, error) {
	return s.issue(ctx, p, in, true, m)
}

// step moves an out-pass along (approve, reject, out, in, cancel) and tells the family.
func (s *Service) step(ctx context.Context, p *auth.Principal, id uuid.UUID, action string, note *string, family bool,
	m audit.Meta) (Outpass, error) {
	var out Outpass
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		var branches []uuid.UUID
		if !family {
			branches = p.BranchIDs
		}
		before, err := s.pass(ctx, q, p, id, branches)
		if err != nil {
			return err
		}
		if family {
			if err := guardianOf(ctx, q, p, before.StudentID); err != nil {
				return errPass
			}
		}
		next := passNext(before.Status, action)
		if next == "" {
			return errPassState
		}
		now := s.clock.Now()
		arg := sqlc.HlSetPassParams{Status: next, TenantID: p.TenantID, ID: id}
		var update string
		at := now
		switch action {
		case "approve", "reject":
			arg.DecidedBy, arg.DecidedAt, arg.DecisionNote = &p.UserID, &now, trimPtr(note)
			update, at = "The school approved the out-pass", before.OutAt
			if action == "reject" {
				update = "The school turned down the out-pass"
			}
		case "out":
			arg.LeftAt = &now
			update = "Left the hostel"
		case "in":
			arg.ReturnedAt = &now
			update = "Came back to the hostel"
		case "cancel":
			arg.DecisionNote = trimPtr(note)
		}
		if err := q.HlSetPass(ctx, arg); err != nil {
			return err
		}
		if out, err = s.pass(ctx, q, p, id, nil); err != nil {
			return err
		}
		if update != "" {
			if err := s.tell(ctx, tx, q, p, out, update, at); err != nil {
				return err
			}
		}
		return s.audit(ctx, tx, p, "hostel_outpass", "hostel.outpass."+action, id, &before.BranchID, before, out, m)
	})
	return out, err
}

// DecideOutpass approves or turns down a family's request.
func (s *Service) DecideOutpass(ctx context.Context, p *auth.Principal, id uuid.UUID, in decideRequest, m audit.Meta) (Outpass, error) {
	action := "reject"
	if in.Approve {
		action = "approve"
	}
	return s.step(ctx, p, id, action, in.Note, false, m)
}

// OutpassLeft records the student leaving now.
func (s *Service) OutpassLeft(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (Outpass, error) {
	return s.step(ctx, p, id, "out", nil, false, m)
}

// OutpassReturned records the student coming back now.
func (s *Service) OutpassReturned(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (Outpass, error) {
	return s.step(ctx, p, id, "in", nil, false, m)
}

// CancelOutpass withdraws a pass that hasn't been used.
func (s *Service) CancelOutpass(ctx context.Context, p *auth.Principal, id uuid.UUID, in cancelRequest, m audit.Meta) (Outpass, error) {
	return s.step(ctx, p, id, "cancel", in.Note, false, m)
}

// MyOutpasses is a family's list of their child's out-passes.
func (s *Service) MyOutpasses(ctx context.Context, p *auth.Principal, studentID uuid.UUID) ([]Outpass, error) {
	out := []Outpass{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if err := guardianOf(ctx, q, p, studentID); err != nil {
			return err
		}
		rows, err := q.HlPasses(ctx, sqlc.HlPassesParams{TenantID: p.TenantID, StudentID: &studentID})
		for _, r := range rows {
			out = append(out, s.passOf(r))
		}
		return err
	})
	return out, err
}

// CancelMyOutpass is a family withdrawing a pass that hasn't been used.
func (s *Service) CancelMyOutpass(ctx context.Context, p *auth.Principal, id uuid.UUID, in cancelRequest, m audit.Meta) (Outpass, error) {
	return s.step(ctx, p, id, "cancel", in.Note, true, m)
}
