package transport

import (
	"context"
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

func day(s string) time.Time {
	t, _ := time.Parse(time.DateOnly, s)
	return t
}

func pgDay(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }

func optClock(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func assignmentOf(r sqlc.TrAssignmentListRow, today time.Time) Assignment {
	a := Assignment{ID: r.ID, BranchID: r.BranchID, AcademicYearID: r.AcademicYearID, StudentID: r.StudentID,
		StudentName: r.FullName, AdmissionNo: r.AdmissionNo, ClassName: r.ClassName, RouteID: r.RouteID, RouteName: r.RouteName,
		StopID: r.RouteStopID, StopName: r.StopName, PickupTime: optClock(r.PickupTime), DropTime: optClock(r.DropTime),
		FeeMinor: r.FeeMinor, Direction: r.Direction, FromDate: Date{r.FromDate.Time}, ToDate: dateOf(r.ToDate)}
	a.Active = !a.FromDate.After(today) && (a.ToDate == nil || !a.ToDate.Before(today))
	return a
}

// AssignmentFilter narrows the assignment list.
type AssignmentFilter struct {
	YearID, RouteID, StudentID *uuid.UUID
	ActiveOn                   *time.Time
}

// Assignments lists who rides which route, by route, stop and name.
func (s *Service) Assignments(ctx context.Context, p *auth.Principal, f AssignmentFilter) ([]Assignment, error) {
	out := []Assignment{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		arg := sqlc.TrAssignmentListParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, AcademicYearID: f.YearID,
			RouteID: f.RouteID, StudentID: f.StudentID}
		if f.ActiveOn != nil {
			arg.ActiveOn = pgDay(*f.ActiveOn)
		}
		today := s.today(ctx, q, p.TenantID)
		rows, err := q.TrAssignmentList(ctx, arg)
		for _, r := range rows {
			out = append(out, assignmentOf(r, today))
		}
		return err
	})
	return out, err
}

func (s *Service) assignment(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Assignment, error) {
	rows, err := q.TrAssignmentList(ctx, sqlc.TrAssignmentListParams{TenantID: p.TenantID, ID: &id})
	if err != nil {
		return Assignment{}, err
	}
	if len(rows) == 0 || !p.CanAccessBranch(rows[0].BranchID) {
		return Assignment{}, errAssignment
	}
	return assignmentOf(rows[0], s.today(ctx, q, p.TenantID)), nil
}

// place checks a new ride (student, stop, dates) and inserts it. except is an assignment being replaced.
func (s *Service) place(ctx context.Context, q *sqlc.Queries, p *auth.Principal, studentID, stopID uuid.UUID,
	direction string, from time.Time, to *time.Time, except *uuid.UUID) (uuid.UUID, error) {
	st, err := q.TrStopRoute(ctx, sqlc.TrStopRouteParams{TenantID: p.TenantID, ID: stopID})
	if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(st.BranchID) {
		return uuid.Nil, fieldErr("stop_id", "not_found", "Choose a stop.")
	}
	if err != nil {
		return uuid.Nil, err
	}
	switch {
	case st.YearStatus == "closed":
		return uuid.Nil, errYearClosed
	case st.RouteStatus != "active":
		return uuid.Nil, errRouteOff
	}
	e, err := q.TrEnrollment(ctx, sqlc.TrEnrollmentParams{TenantID: p.TenantID, StudentID: studentID, AcademicYearID: st.AcademicYearID})
	if database.IsNoRows(err) {
		return uuid.Nil, errNotEnrolled
	}
	if err != nil {
		return uuid.Nil, err
	}
	if e.BranchID != st.BranchID {
		return uuid.Nil, errOtherBranch
	}
	if to != nil && to.Before(from) {
		return uuid.Nil, errEndBefore
	}
	if from.Before(st.YearStart.Time) || from.After(st.YearEnd.Time) || to != nil && to.After(st.YearEnd.Time) {
		return uuid.Nil, errOutsideYear
	}
	var toPg pgtype.Date
	if to != nil {
		toPg = pgDay(*to)
	}
	overlap, err := q.TrOverlapping(ctx, sqlc.TrOverlappingParams{TenantID: p.TenantID, StudentID: studentID,
		AcademicYearID: st.AcademicYearID, ExceptID: except, FromDate: pgDay(from), ToDate: toPg})
	if err != nil {
		return uuid.Nil, err
	}
	if overlap {
		return uuid.Nil, errOverlap
	}
	if st.Capacity > 0 {
		riders, err := q.TrRiders(ctx, sqlc.TrRidersParams{TenantID: p.TenantID, RouteID: st.RouteID, Day: pgDay(from)})
		if err != nil {
			return uuid.Nil, err
		}
		if riders >= st.Capacity {
			return uuid.Nil, errRouteFull
		}
	}
	if direction == "" {
		direction = "both"
	}
	if err := q.TrEnsureTransportHead(ctx, sqlc.TrEnsureTransportHeadParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID,
		CreatedBy: &p.UserID}); err != nil {
		return uuid.Nil, err
	}
	id := uuid.Must(uuid.NewV7())
	return id, q.TrInsertAssignment(ctx, sqlc.TrInsertAssignmentParams{ID: id, TenantID: p.TenantID, BranchID: st.BranchID,
		AcademicYearID: st.AcademicYearID, StudentID: studentID, RouteID: st.RouteID, RouteStopID: st.StopID,
		Direction: direction, FromDate: pgDay(from), ToDate: toPg, CreatedBy: &p.UserID})
}

// Assign puts a student on a route from a stop (D062). The stop's monthly fee goes on their invoices.
func (s *Service) Assign(ctx context.Context, p *auth.Principal, in assignRequest, m audit.Meta) (Assignment, error) {
	from := day(in.FromDate)
	var to *time.Time
	if v := trimPtr(in.ToDate); v != nil {
		t := day(*v)
		to = &t
	}
	var out Assignment
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		id, err := s.place(ctx, q, p, uuid.MustParse(in.StudentID), uuid.MustParse(in.StopID), in.Direction, from, to, nil)
		if err != nil {
			return err
		}
		if out, err = s.assignment(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "student_transport", "transport.assign", id, &out.BranchID, nil, out, m)
	})
	return out, err
}

// End stops a ride after a day (the last day it rides).
func (s *Service) End(ctx context.Context, p *auth.Principal, id uuid.UUID, in endRequest, m audit.Meta) (Assignment, error) {
	to := day(in.ToDate)
	var out Assignment
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.assignment(ctx, q, p, id)
		if err != nil {
			return err
		}
		if to.Before(before.FromDate.Time) {
			return errEndBefore
		}
		if before.ToDate != nil && before.ToDate.Before(s.today(ctx, q, p.TenantID)) {
			return errEnded
		}
		if err := q.TrEndAssignment(ctx, sqlc.TrEndAssignmentParams{TenantID: p.TenantID, ID: id, ToDate: pgDay(to)}); err != nil {
			return err
		}
		if out, err = s.assignment(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "student_transport", "transport.end", id, &before.BranchID, before, out, m)
	})
	return out, err
}

// Change moves a rider to another stop (or route, or direction) from a day: the old ride ends the day before.
func (s *Service) Change(ctx context.Context, p *auth.Principal, id uuid.UUID, in changeRequest, m audit.Meta) (Assignment, error) {
	from := day(in.FromDate)
	var out Assignment
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.assignment(ctx, q, p, id)
		if err != nil {
			return err
		}
		if !from.After(before.FromDate.Time) {
			return fieldErr("from_date", "after_start", "Change from a day after the current ride starts.")
		}
		if before.ToDate != nil && before.ToDate.Before(from) {
			return errEnded
		}
		end := from.AddDate(0, 0, -1)
		if err := q.TrEndAssignment(ctx, sqlc.TrEndAssignmentParams{TenantID: p.TenantID, ID: id, ToDate: pgDay(end)}); err != nil {
			return err
		}
		var to *time.Time
		if before.ToDate != nil {
			to = &before.ToDate.Time
		}
		direction := in.Direction
		if direction == "" {
			direction = before.Direction
		}
		newID, err := s.place(ctx, q, p, before.StudentID, uuid.MustParse(in.StopID), direction, from, to, &id)
		if err != nil {
			return err
		}
		if out, err = s.assignment(ctx, q, p, newID); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "student_transport", "transport.change", newID, &out.BranchID, before, out, m)
	})
	return out, err
}

// Unassign deletes a ride that hasn't started yet (a mistake); a started ride is ended instead.
func (s *Service) Unassign(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.assignment(ctx, q, p, id)
		if err != nil {
			return err
		}
		if !before.FromDate.After(s.today(ctx, q, p.TenantID)) {
			return errDeleteBilled
		}
		if err := q.TrDeleteAssignment(ctx, sqlc.TrDeleteAssignmentParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "student_transport", "transport.unassign", id, &before.BranchID, before, nil, m)
	})
}

// RouteRiders counts riders per route today (for the route list).
func (s *Service) riderCounts(ctx context.Context, q *sqlc.Queries, p *auth.Principal) (map[uuid.UUID]int, error) {
	rows, err := q.TrRouteRiders(ctx, sqlc.TrRouteRidersParams{TenantID: p.TenantID, Day: pgDay(s.today(ctx, q, p.TenantID))})
	out := map[uuid.UUID]int{}
	for _, r := range rows {
		out[r.RouteID] = int(r.Riders)
	}
	return out, err
}

// ── Boarding ──

func (s *Service) roster(ctx context.Context, q *sqlc.Queries, p *auth.Principal, routeID uuid.UUID, on time.Time, dir string) (Route, []sqlc.TrAssignmentListRow, error) {
	r, err := s.route(ctx, q, p, routeID)
	if err != nil {
		return r, nil, err
	}
	rows, err := q.TrAssignmentList(ctx, sqlc.TrAssignmentListParams{TenantID: p.TenantID, RouteID: &routeID, ActiveOn: pgDay(on)})
	out := rows[:0]
	for _, a := range rows {
		if rides(a.Direction, dir) {
			out = append(out, a)
		}
	}
	return r, out, err
}

func (s *Service) boarding(ctx context.Context, q *sqlc.Queries, p *auth.Principal, routeID uuid.UUID, on time.Time, dir string) (Boarding, error) {
	r, roster, err := s.roster(ctx, q, p, routeID, on, dir)
	if err != nil {
		return Boarding{}, err
	}
	out := Boarding{RouteID: r.ID, RouteName: r.Name, Date: Date{on}, Direction: dir, Entries: []BoardingEntry{}}
	marks := map[uuid.UUID]string{}
	trip, err := q.TrTrip(ctx, sqlc.TrTripParams{TenantID: p.TenantID, RouteID: routeID, Date: pgDay(on), Direction: dir})
	switch {
	case database.IsNoRows(err):
	case err != nil:
		return out, err
	default:
		out.Marked, out.MarkedAt, out.MarkedByName = true, &trip.MarkedAt, trip.MarkedByName
		bs, err := q.TrBoardings(ctx, sqlc.TrBoardingsParams{TenantID: p.TenantID, TripID: trip.ID})
		if err != nil {
			return out, err
		}
		for _, b := range bs {
			marks[b.StudentID] = b.Status
		}
	}
	for _, a := range roster {
		e := BoardingEntry{StudentID: a.StudentID, StudentName: a.FullName, AdmissionNo: a.AdmissionNo, ClassName: a.ClassName,
			StopName: a.StopName, StopTime: optClock(a.PickupTime)}
		if dir == "drop" {
			e.StopTime = optClock(a.DropTime)
		}
		if st, ok := marks[a.StudentID]; ok {
			e.Status = &st
			if st == "boarded" {
				out.Boarded++
			} else {
				out.Absent++
			}
		}
		out.Entries = append(out.Entries, e)
	}
	return out, nil
}

// Boarding is a route's riders for a day and direction with any marks.
func (s *Service) Boarding(ctx context.Context, p *auth.Principal, routeID uuid.UUID, on *time.Time, dir string) (Boarding, error) {
	var out Boarding
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		d := s.today(ctx, q, p.TenantID)
		if on != nil {
			d = *on
		}
		var err error
		out, err = s.boarding(ctx, q, p, routeID, d, dir)
		return err
	})
	return out, err
}

// MarkBoarding records who boarded a route's trip (today or earlier). Re-marking replaces the earlier marks.
func (s *Service) MarkBoarding(ctx context.Context, p *auth.Principal, routeID uuid.UUID, in boardingRequest, m audit.Meta) (Boarding, error) {
	on := day(in.Date)
	var out Boarding
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		if on.After(s.today(ctx, q, p.TenantID)) {
			return errFutureDay
		}
		r, roster, err := s.roster(ctx, q, p, routeID, on, in.Direction)
		if err != nil {
			return err
		}
		riding := map[uuid.UUID]bool{}
		for _, a := range roster {
			riding[a.StudentID] = true
		}
		for _, rec := range in.Records {
			if !riding[uuid.MustParse(rec.StudentID)] {
				return errNotRiding
			}
		}
		tripID, err := q.TrUpsertTrip(ctx, sqlc.TrUpsertTripParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID,
			BranchID: r.BranchID, RouteID: routeID, VehicleID: r.VehicleID, Date: pgDay(on), Direction: in.Direction,
			MarkedBy: &p.UserID, MarkedAt: s.clock.Now()})
		if err != nil {
			return err
		}
		for _, rec := range in.Records {
			if err := q.TrUpsertBoarding(ctx, sqlc.TrUpsertBoardingParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID,
				TripID: tripID, StudentID: uuid.MustParse(rec.StudentID), Status: rec.Status}); err != nil {
				return err
			}
		}
		if out, err = s.boarding(ctx, q, p, routeID, on, in.Direction); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "vehicle_trip", "transport.boarding.mark", tripID, &r.BranchID, nil,
			map[string]any{"date": in.Date, "direction": in.Direction, "boarded": out.Boarded, "absent": out.Absent}, m)
	})
	return out, err
}

// MyTransport is a child's ride and the last two weeks of boarding, for their guardian (own children only).
func (s *Service) MyTransport(ctx context.Context, p *auth.Principal, studentID uuid.UUID) (MyTransport, error) {
	out := MyTransport{Rides: []Ride{}, Boarding: []BoardingMark{}}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		ok, err := q.TrGuardianOf(ctx, sqlc.TrGuardianOfParams{TenantID: p.TenantID, StudentID: studentID, UserID: &p.UserID})
		if err != nil {
			return err
		}
		if !ok {
			return apperr.NotFound("Student")
		}
		today := s.today(ctx, q, p.TenantID)
		rides, err := q.TrMyRide(ctx, sqlc.TrMyRideParams{TenantID: p.TenantID, StudentID: studentID, Today: pgDay(today)})
		if err != nil {
			return err
		}
		for _, r := range rides {
			out.Rides = append(out.Rides, Ride{RouteName: r.RouteName, StopName: r.StopName, Landmark: r.Landmark,
				PickupTime: optClock(r.PickupTime), DropTime: optClock(r.DropTime), Direction: r.Direction,
				FromDate: Date{r.FromDate.Time}, ToDate: dateOf(r.ToDate), FeeMinor: r.FeeMinor, VehicleReg: r.VehicleReg,
				VehicleType: r.VehicleType, DriverName: r.DriverName, DriverPhone: r.DriverPhone,
				ConductorName: r.ConductorName, ConductorPhone: r.ConductorPhone})
		}
		marks, err := q.TrStudentBoardings(ctx, sqlc.TrStudentBoardingsParams{TenantID: p.TenantID, StudentID: studentID,
			FromDate: pgDay(today.AddDate(0, 0, -13)), ToDate: pgDay(today)})
		for _, b := range marks {
			out.Boarding = append(out.Boarding, BoardingMark{Date: Date{b.Date.Time}, Direction: b.Direction, Status: b.Status,
				RouteName: b.RouteName})
		}
		return err
	})
	return out, err
}
