package transport

import (
	"context"
	"slices"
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

// Service is transport setup.
type Service struct {
	db    *pgxpool.Pool
	clock clock.Clock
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

// today is the school's calendar date (at UTC midnight).
func (s *Service) today(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) time.Time {
	loc := time.UTC
	if tz, err := q.TrTenantZone(ctx, tenantID); err == nil {
		if l, err := time.LoadLocation(tz); err == nil {
			loc = l
		}
	}
	n := s.clock.Now().In(loc)
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
}

func dateOf(d pgtype.Date) *Date {
	if !d.Valid {
		return nil
	}
	return &Date{d.Time}
}

func pgDate(field string, s *string) (pgtype.Date, error) {
	s = trimPtr(s)
	if s == nil {
		return pgtype.Date{}, nil
	}
	t, err := time.Parse(time.DateOnly, *s)
	if err != nil {
		return pgtype.Date{}, fieldErr(field, "date", "Must be a date (YYYY-MM-DD).")
	}
	return pgtype.Date{Time: t, Valid: true}, nil
}

func optUUID(s *string) *uuid.UUID {
	s = trimPtr(s)
	if s == nil {
		return nil
	}
	id := uuid.MustParse(*s)
	return &id
}

func alertOf(kind string, id uuid.UUID, name, doc string, d *Date, today time.Time) Alert {
	days := int(d.Sub(today).Hours() / 24)
	return Alert{Kind: kind, ID: id, Name: name, Document: doc, ExpiresOn: *d, Expired: days < 0, DaysLeft: days}
}

// ── Crew ──

func crewOf(r sqlc.TrCrewListRow, today time.Time) Crew {
	c := Crew{ID: r.ID, EmployeeID: r.EmployeeID, Name: r.FullName, EmployeeCode: r.EmployeeCode, BranchID: r.BranchID,
		Role: r.Role, LicenseNo: r.LicenseNo, LicenseExpiry: dateOf(r.LicenseExpiry), Phone: r.Phone, Notes: r.Notes,
		Vehicles: r.Vehicles, Active: r.EmployeeStatus == "active" || r.EmployeeStatus == "on_leave"}
	c.LicenseState = expiryState(c.LicenseExpiry, today, defaultAlertDays)
	return c
}

// CrewList lists drivers and conductors in the caller's branches; role narrows it.
func (s *Service) CrewList(ctx context.Context, p *auth.Principal, role string) ([]Crew, error) {
	out := []Crew{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		arg := sqlc.TrCrewListParams{TenantID: p.TenantID, BranchIds: p.BranchIDs}
		if role != "" {
			arg.Role = &role
		}
		today := s.today(ctx, q, p.TenantID)
		rows, err := q.TrCrewList(ctx, arg)
		for _, r := range rows {
			out = append(out, crewOf(r, today))
		}
		return err
	})
	return out, err
}

func (s *Service) loadCrew(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.TrCrewRow, error) {
	c, err := q.TrCrew(ctx, sqlc.TrCrewParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(c.BranchID) {
		return c, errCrew
	}
	return c, err
}

func (s *Service) crewByID(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Crew, error) {
	today := s.today(ctx, q, p.TenantID)
	rows, err := q.TrCrewList(ctx, sqlc.TrCrewListParams{TenantID: p.TenantID})
	for _, r := range rows {
		if r.ID == id {
			return crewOf(r, today), nil
		}
	}
	if err == nil {
		err = errCrew
	}
	return Crew{}, err
}

// AddCrew puts an active employee on the transport crew as a driver or conductor.
func (s *Service) AddCrew(ctx context.Context, p *auth.Principal, in crewRequest, m audit.Meta) (Crew, error) {
	exp, err := pgDate("license_expiry", in.LicenseExpiry)
	if err != nil {
		return Crew{}, err
	}
	var out Crew
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		e, err := q.TrEmployee(ctx, sqlc.TrEmployeeParams{TenantID: p.TenantID, ID: uuid.MustParse(in.EmployeeID)})
		if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(e.BranchID) {
			return errEmployee
		}
		if err != nil {
			return err
		}
		if e.Status != "active" && e.Status != "on_leave" {
			return fieldErr("employee_id", "inactive", "This employee has left.")
		}
		if taken, err := q.TrCrewTaken(ctx, sqlc.TrCrewTakenParams{TenantID: p.TenantID, EmployeeID: e.ID}); err != nil {
			return err
		} else if taken {
			return errCrewTaken
		}
		phone := trimPtr(in.Phone)
		if phone == nil {
			phone = e.Phone
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.TrInsertCrew(ctx, sqlc.TrInsertCrewParams{ID: id, TenantID: p.TenantID, EmployeeID: e.ID, Role: in.Role,
			LicenseNo: trimPtr(in.LicenseNo), LicenseExpiry: exp, Phone: phone, Notes: trimPtr(in.Notes)}); err != nil {
			return err
		}
		if out, err = s.crewByID(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "transport_crew", "transport.crew.create", id, &e.BranchID, nil, out, m)
	})
	return out, err
}

// UpdateCrew changes a crew member's role, licence and contact details.
func (s *Service) UpdateCrew(ctx context.Context, p *auth.Principal, id uuid.UUID, in crewRequest, m audit.Meta) (Crew, error) {
	exp, err := pgDate("license_expiry", in.LicenseExpiry)
	if err != nil {
		return Crew{}, err
	}
	var out Crew
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		c, err := s.loadCrew(ctx, q, p, id)
		if err != nil {
			return err
		}
		before, err := s.crewByID(ctx, q, p, id)
		if err != nil {
			return err
		}
		if in.Role != c.Role {
			if used, err := q.TrCrewUsed(ctx, sqlc.TrCrewUsedParams{TenantID: p.TenantID, ID: &id}); err != nil {
				return err
			} else if used {
				return errCrewUsed
			}
		}
		if err := q.TrUpdateCrew(ctx, sqlc.TrUpdateCrewParams{TenantID: p.TenantID, ID: id, Role: in.Role,
			LicenseNo: trimPtr(in.LicenseNo), LicenseExpiry: exp, Phone: trimPtr(in.Phone), Notes: trimPtr(in.Notes)}); err != nil {
			return err
		}
		if out, err = s.crewByID(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "transport_crew", "transport.crew.update", id, &c.BranchID, before, out, m)
	})
	return out, err
}

// RemoveCrew takes someone off the crew, unless a vehicle still names them.
func (s *Service) RemoveCrew(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		c, err := s.loadCrew(ctx, q, p, id)
		if err != nil {
			return err
		}
		if used, err := q.TrCrewUsed(ctx, sqlc.TrCrewUsedParams{TenantID: p.TenantID, ID: &id}); err != nil {
			return err
		} else if used {
			return errCrewUsed
		}
		if err := q.TrDeleteCrew(ctx, sqlc.TrDeleteCrewParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "transport_crew", "transport.crew.delete", id, &c.BranchID,
			map[string]any{"employee_id": c.EmployeeID, "role": c.Role}, nil, m)
	})
}

// ── Vehicles ──

func vehicleOf(r sqlc.TrVehicleListRow, today time.Time) Vehicle {
	v := Vehicle{ID: r.ID, BranchID: r.BranchID, BranchName: r.BranchName, RegNo: r.RegNo, Type: r.Type, MakeModel: r.MakeModel,
		Capacity: int(r.Capacity), DriverID: r.DriverID, DriverName: r.DriverName, ConductorID: r.ConductorID,
		ConductorName: r.ConductorName, InsuranceExpiry: dateOf(r.InsuranceExpiry), FitnessExpiry: dateOf(r.FitnessExpiry),
		PermitExpiry: dateOf(r.PermitExpiry), GpsDeviceID: r.GpsDeviceID, Status: r.Status, Notes: r.Notes,
		Routes: int(r.Routes), Alerts: []Alert{}}
	if v.Status == "retired" {
		return v
	}
	for _, d := range []struct {
		doc string
		on  *Date
	}{{"insurance", v.InsuranceExpiry}, {"fitness", v.FitnessExpiry}, {"permit", v.PermitExpiry}} {
		if st := expiryState(d.on, today, defaultAlertDays); st == "expired" || st == "due" {
			v.Alerts = append(v.Alerts, alertOf("vehicle", v.ID, v.RegNo, d.doc, d.on, today))
		}
	}
	return v
}

// Vehicles lists the fleet in the caller's branches; retired vehicles last.
func (s *Service) Vehicles(ctx context.Context, p *auth.Principal) ([]Vehicle, error) {
	out := []Vehicle{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		today := s.today(ctx, q, p.TenantID)
		rows, err := q.TrVehicleList(ctx, sqlc.TrVehicleListParams{TenantID: p.TenantID, BranchIds: p.BranchIDs})
		for _, r := range rows {
			out = append(out, vehicleOf(r, today))
		}
		return err
	})
	return out, err
}

func (s *Service) vehicle(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Vehicle, error) {
	rows, err := q.TrVehicleList(ctx, sqlc.TrVehicleListParams{TenantID: p.TenantID, ID: &id})
	if err != nil {
		return Vehicle{}, err
	}
	if len(rows) == 0 || !p.CanAccessBranch(rows[0].BranchID) {
		return Vehicle{}, errVehicle
	}
	return vehicleOf(rows[0], s.today(ctx, q, p.TenantID)), nil
}

// Vehicle returns one vehicle.
func (s *Service) Vehicle(ctx context.Context, p *auth.Principal, id uuid.UUID) (Vehicle, error) {
	var out Vehicle
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = s.vehicle(ctx, q, p, id)
		return err
	})
	return out, err
}

// crewFor checks a driver or conductor for a vehicle: the right role, the vehicle's branch, still employed and not
// on another vehicle.
func (s *Service) crewFor(ctx context.Context, q *sqlc.Queries, p *auth.Principal, field, role string, id *uuid.UUID,
	branchID uuid.UUID, vehicleID *uuid.UUID) error {
	if id == nil {
		return nil
	}
	c, err := q.TrCrew(ctx, sqlc.TrCrewParams{TenantID: p.TenantID, ID: *id})
	if database.IsNoRows(err) {
		return fieldErr(field, "not_found", "Choose someone from the transport crew.")
	}
	if err != nil {
		return err
	}
	switch {
	case c.Role != role:
		return fieldErr(field, "role", "This crew member isn't a "+role+".")
	case c.BranchID != branchID:
		return fieldErr(field, "branch", "This crew member works at another branch.")
	case c.EmployeeStatus != "active" && c.EmployeeStatus != "on_leave":
		return fieldErr(field, "inactive", "This crew member has left.")
	}
	busy, err := q.TrCrewBusy(ctx, sqlc.TrCrewBusyParams{TenantID: p.TenantID, CrewID: id, ExceptID: vehicleID})
	if err != nil {
		return err
	}
	if busy {
		return errCrewBusy
	}
	return nil
}

type vehicleFields struct {
	reg                        string
	driver, conductor          *uuid.UUID
	insurance, fitness, permit pgtype.Date
	status                     string
}

func (s *Service) checkVehicle(ctx context.Context, q *sqlc.Queries, p *auth.Principal, in vehicleRequest, branchID uuid.UUID,
	id *uuid.UUID) (vehicleFields, error) {
	f := vehicleFields{reg: normalizeReg(in.RegNo), driver: optUUID(in.DriverID), conductor: optUUID(in.ConductorID), status: in.Status}
	if f.status == "" {
		f.status = "active"
	}
	if f.reg == "" {
		return f, fieldErr("reg_no", "required", "Enter the registration number.")
	}
	var err error
	if f.insurance, err = pgDate("insurance_expiry", in.InsuranceExpiry); err != nil {
		return f, err
	}
	if f.fitness, err = pgDate("fitness_expiry", in.FitnessExpiry); err != nil {
		return f, err
	}
	if f.permit, err = pgDate("permit_expiry", in.PermitExpiry); err != nil {
		return f, err
	}
	if taken, err := q.TrRegTaken(ctx, sqlc.TrRegTakenParams{TenantID: p.TenantID, RegNo: f.reg, ExceptID: id}); err != nil {
		return f, err
	} else if taken {
		return f, errRegTaken
	}
	if f.status == "retired" {
		f.driver, f.conductor = nil, nil // a retired vehicle frees its crew
	}
	if f.driver != nil && f.conductor != nil && *f.driver == *f.conductor {
		return f, fieldErr("conductor_id", "same", "The conductor can't also be the driver.")
	}
	if err := s.crewFor(ctx, q, p, "driver_id", RoleDriver, f.driver, branchID, id); err != nil {
		return f, err
	}
	return f, s.crewFor(ctx, q, p, "conductor_id", RoleConductor, f.conductor, branchID, id)
}

// CreateVehicle adds a vehicle to a branch's fleet.
func (s *Service) CreateVehicle(ctx context.Context, p *auth.Principal, in vehicleRequest, m audit.Meta) (Vehicle, error) {
	branchID := uuid.MustParse(in.BranchID)
	if !p.CanAccessBranch(branchID) {
		return Vehicle{}, fieldErr("branch_id", "not_found", "Choose a branch.")
	}
	var out Vehicle
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		f, err := s.checkVehicle(ctx, q, p, in, branchID, nil)
		if err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.TrInsertVehicle(ctx, sqlc.TrInsertVehicleParams{ID: id, TenantID: p.TenantID, BranchID: branchID,
			RegNo: f.reg, Type: in.Type, MakeModel: trimPtr(in.MakeModel), Capacity: int32(in.Capacity), //nolint:gosec // ≤ 200
			DriverID: f.driver, ConductorID: f.conductor, InsuranceExpiry: f.insurance, FitnessExpiry: f.fitness,
			PermitExpiry: f.permit, GpsDeviceID: trimPtr(in.GpsDeviceID), Status: f.status, Notes: trimPtr(in.Notes),
			CreatedBy: &p.UserID}); err != nil {
			return err
		}
		if out, err = s.vehicle(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "vehicle", "transport.vehicle.create", id, &branchID, nil, out, m)
	})
	return out, err
}

// UpdateVehicle edits a vehicle (its branch stays).
func (s *Service) UpdateVehicle(ctx context.Context, p *auth.Principal, id uuid.UUID, in vehicleRequest, m audit.Meta) (Vehicle, error) {
	var out Vehicle
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.vehicle(ctx, q, p, id)
		if err != nil {
			return err
		}
		f, err := s.checkVehicle(ctx, q, p, in, before.BranchID, &id)
		if err != nil {
			return err
		}
		if err := q.TrUpdateVehicle(ctx, sqlc.TrUpdateVehicleParams{TenantID: p.TenantID, ID: id, RegNo: f.reg, Type: in.Type,
			MakeModel: trimPtr(in.MakeModel), Capacity: int32(in.Capacity), DriverID: f.driver, ConductorID: f.conductor, //nolint:gosec // ≤ 200
			InsuranceExpiry: f.insurance, FitnessExpiry: f.fitness, PermitExpiry: f.permit,
			GpsDeviceID: trimPtr(in.GpsDeviceID), Status: f.status, Notes: trimPtr(in.Notes)}); err != nil {
			return err
		}
		if out, err = s.vehicle(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "vehicle", "transport.vehicle.update", id, &before.BranchID, before, out, m)
	})
	return out, err
}

// DeleteVehicle removes a vehicle no route has ever used (otherwise retire it).
func (s *Service) DeleteVehicle(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.vehicle(ctx, q, p, id)
		if err != nil {
			return err
		}
		if used, err := q.TrVehicleUsed(ctx, sqlc.TrVehicleUsedParams{TenantID: p.TenantID, ID: &id}); err != nil {
			return err
		} else if used {
			return errVehicleUsed
		}
		if err := q.TrDeleteVehicle(ctx, sqlc.TrDeleteVehicleParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "vehicle", "transport.vehicle.delete", id, &before.BranchID, before, nil, m)
	})
}

// Alerts lists vehicle documents and driving licences that have expired or expire within days (default 30).
func (s *Service) Alerts(ctx context.Context, p *auth.Principal, days int) ([]Alert, error) {
	if days <= 0 {
		days = defaultAlertDays
	}
	out := []Alert{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		today := s.today(ctx, q, p.TenantID)
		rows, err := q.TrExpiring(ctx, sqlc.TrExpiringParams{TenantID: p.TenantID, BranchIds: p.BranchIDs,
			Until: pgtype.Date{Time: today.AddDate(0, 0, days), Valid: true}})
		for _, r := range rows {
			out = append(out, alertOf(r.Kind, r.ID, r.Name, r.Document, &Date{r.ExpiresOn.Time}, today))
		}
		return err
	})
	return out, err
}

// ── Routes and stops ──

func routeOf(r sqlc.TrRouteListRow) Route {
	return Route{ID: r.ID, BranchID: r.BranchID, AcademicYearID: r.AcademicYearID, YearName: r.YearName, Name: r.Name,
		Code: r.Code, VehicleID: r.VehicleID, VehicleReg: r.VehicleReg, Capacity: int(r.Capacity), DriverName: r.DriverName,
		Status: r.Status, Notes: r.Notes, StopCount: int(r.Stops), MinFeeMinor: r.MinFeeMinor, MaxFeeMinor: r.MaxFeeMinor}
}

func stopsOf(rows []sqlc.TrStopsRow) []Stop {
	out := make([]Stop, 0, len(rows))
	for _, r := range rows {
		st := Stop{ID: r.ID, Name: r.Name, Landmark: r.Landmark, FeeMinor: r.FeeMinor, Sort: int(r.Sort)}
		if r.HasGeo {
			lat, lng := r.Lat, r.Lng
			st.Lat, st.Lng = &lat, &lng
		}
		if r.PickupTime != "" {
			v := r.PickupTime
			st.PickupTime = &v
		}
		if r.DropTime != "" {
			v := r.DropTime
			st.DropTime = &v
		}
		out = append(out, st)
	}
	return out
}

// Routes lists routes (optionally of one academic year) in the caller's branches.
func (s *Service) Routes(ctx context.Context, p *auth.Principal, yearID *uuid.UUID) ([]Route, error) {
	out := []Route{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.TrRouteList(ctx, sqlc.TrRouteListParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, AcademicYearID: yearID})
		if err != nil {
			return err
		}
		riders, err := s.riderCounts(ctx, q, p)
		for _, r := range rows {
			rt := routeOf(r)
			rt.Riders = riders[rt.ID]
			out = append(out, rt)
		}
		return err
	})
	return out, err
}

func (s *Service) route(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Route, error) {
	rows, err := q.TrRouteList(ctx, sqlc.TrRouteListParams{TenantID: p.TenantID, ID: &id})
	if err != nil {
		return Route{}, err
	}
	if len(rows) == 0 || !p.CanAccessBranch(rows[0].BranchID) {
		return Route{}, errRoute
	}
	out := routeOf(rows[0])
	riders, err := s.riderCounts(ctx, q, p)
	if err != nil {
		return out, err
	}
	out.Riders = riders[id]
	stops, err := q.TrStops(ctx, sqlc.TrStopsParams{TenantID: p.TenantID, RouteID: id})
	out.Stops = stopsOf(stops)
	return out, err
}

// Route returns a route with its stops in order.
func (s *Service) Route(ctx context.Context, p *auth.Principal, id uuid.UUID) (Route, error) {
	var out Route
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = s.route(ctx, q, p, id)
		return err
	})
	return out, err
}

func (s *Service) year(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.TrYearRow, error) {
	y, err := q.TrYear(ctx, sqlc.TrYearParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(y.BranchID) {
		return y, errYear
	}
	if err == nil && y.Status == "closed" {
		return y, errYearClosed
	}
	return y, err
}

func (s *Service) checkRouteVehicle(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id *uuid.UUID, branchID uuid.UUID) error {
	if id == nil {
		return nil
	}
	v, err := s.vehicle(ctx, q, p, *id)
	if err == errVehicle || err == nil && v.BranchID != branchID {
		return fieldErr("vehicle_id", "not_found", "Choose a vehicle of this branch.")
	}
	if err == nil && v.Status == "retired" {
		return fieldErr("vehicle_id", "retired", "This vehicle is retired.")
	}
	return err
}

// CreateRoute adds a route to an academic year (in that year's branch).
func (s *Service) CreateRoute(ctx context.Context, p *auth.Principal, in routeRequest, m audit.Meta) (Route, error) {
	var out Route
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		y, err := s.year(ctx, q, p, uuid.MustParse(in.AcademicYearID))
		if err != nil {
			return err
		}
		name, vehicle := normalizeName(in.Name), optUUID(in.VehicleID)
		if name == "" {
			return fieldErr("name", "required", "Name the route.")
		}
		if taken, err := q.TrRouteNameTaken(ctx, sqlc.TrRouteNameTakenParams{TenantID: p.TenantID, AcademicYearID: y.ID, Name: name}); err != nil {
			return err
		} else if taken {
			return errRouteName
		}
		if err := s.checkRouteVehicle(ctx, q, p, vehicle, y.BranchID); err != nil {
			return err
		}
		status := in.Status
		if status == "" {
			status = "active"
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.TrInsertRoute(ctx, sqlc.TrInsertRouteParams{ID: id, TenantID: p.TenantID, BranchID: y.BranchID,
			AcademicYearID: y.ID, Name: name, Code: trimPtr(in.Code), VehicleID: vehicle, Status: status,
			Notes: trimPtr(in.Notes), CreatedBy: &p.UserID}); err != nil {
			return err
		}
		if out, err = s.route(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "transport_route", "transport.route.create", id, &y.BranchID, nil, out, m)
	})
	return out, err
}

// UpdateRoute renames a route, changes its vehicle or status (its year stays).
func (s *Service) UpdateRoute(ctx context.Context, p *auth.Principal, id uuid.UUID, in routeRequest, m audit.Meta) (Route, error) {
	var out Route
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.route(ctx, q, p, id)
		if err != nil {
			return err
		}
		name, vehicle := normalizeName(in.Name), optUUID(in.VehicleID)
		if name == "" {
			return fieldErr("name", "required", "Name the route.")
		}
		if taken, err := q.TrRouteNameTaken(ctx, sqlc.TrRouteNameTakenParams{TenantID: p.TenantID,
			AcademicYearID: before.AcademicYearID, Name: name, ExceptID: &id}); err != nil {
			return err
		} else if taken {
			return errRouteName
		}
		if vehicle == nil || before.VehicleID == nil || *vehicle != *before.VehicleID {
			if err := s.checkRouteVehicle(ctx, q, p, vehicle, before.BranchID); err != nil {
				return err
			}
		}
		status := in.Status
		if status == "" {
			status = before.Status
		}
		if err := q.TrUpdateRoute(ctx, sqlc.TrUpdateRouteParams{TenantID: p.TenantID, ID: id, Name: name, Code: trimPtr(in.Code),
			VehicleID: vehicle, Status: status, Notes: trimPtr(in.Notes)}); err != nil {
			return err
		}
		if out, err = s.route(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "transport_route", "transport.route.update", id, &before.BranchID, before, out, m)
	})
	return out, err
}

// DeleteRoute removes a route and its stops; a route anyone was ever assigned to is kept (retire it instead).
func (s *Service) DeleteRoute(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.route(ctx, q, p, id)
		if err != nil {
			return err
		}
		if used, err := q.TrRouteUsed(ctx, sqlc.TrRouteUsedParams{TenantID: p.TenantID, ID: id}); err != nil || used {
			return cmpErr(err, errRouteUsed)
		}
		if err := q.TrDeleteRoute(ctx, sqlc.TrDeleteRouteParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "transport_route", "transport.route.delete", id, &before.BranchID, before, nil, m)
	})
}

// CopyRoutes copies the previous academic year's routes and stops into a year that has none (vehicles kept).
func (s *Service) CopyRoutes(ctx context.Context, p *auth.Principal, in copyRequest, m audit.Meta) ([]Route, error) {
	out := []Route{}
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		y, err := s.year(ctx, q, p, uuid.MustParse(in.AcademicYearID))
		if err != nil {
			return err
		}
		if has, err := q.TrYearHasRoutes(ctx, sqlc.TrYearHasRoutesParams{TenantID: p.TenantID, AcademicYearID: y.ID}); err != nil {
			return err
		} else if has {
			return errHasRoutes
		}
		prev, err := q.TrPreviousYear(ctx, sqlc.TrPreviousYearParams{TenantID: p.TenantID, ID: y.ID})
		if database.IsNoRows(err) {
			return errNoPrevious
		}
		if err != nil {
			return err
		}
		ids, err := q.TrRouteIDs(ctx, sqlc.TrRouteIDsParams{TenantID: p.TenantID, AcademicYearID: prev})
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return errNoPrevious
		}
		for _, oldID := range ids {
			old, err := s.route(ctx, q, p, oldID)
			if err != nil {
				return err
			}
			vehicle := old.VehicleID
			if vehicle != nil {
				if v, err := s.vehicle(ctx, q, p, *vehicle); err != nil || v.Status == "retired" {
					vehicle = nil
				}
			}
			id := uuid.Must(uuid.NewV7())
			if err := q.TrInsertRoute(ctx, sqlc.TrInsertRouteParams{ID: id, TenantID: p.TenantID, BranchID: y.BranchID,
				AcademicYearID: y.ID, Name: old.Name, Code: old.Code, VehicleID: vehicle, Status: old.Status, Notes: old.Notes,
				CreatedBy: &p.UserID}); err != nil {
				return err
			}
			for _, st := range old.Stops {
				if err := q.TrInsertStop(ctx, sqlc.TrInsertStopParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID,
					RouteID: id, Name: st.Name, Landmark: st.Landmark, Lat: st.Lat, Lng: st.Lng, PickupTime: st.PickupTime,
					DropTime: st.DropTime, FeeMinor: st.FeeMinor, Sort: int32(st.Sort)}); err != nil { //nolint:gosec // small
					return err
				}
			}
			r, err := s.route(ctx, q, p, id)
			if err != nil {
				return err
			}
			r.Stops = nil
			out = append(out, r)
		}
		return s.audit(ctx, tx, p, "academic_year", "transport.route.copy", y.ID, &y.BranchID,
			map[string]any{"from_year_id": prev}, map[string]any{"routes": len(out)}, m)
	})
	return out, err
}

func stopParams(in stopRequest) (name string, landmark, pickup, drop *string, err error) {
	if err = in.check(); err != nil {
		return
	}
	name = normalizeName(in.Name)
	if name == "" {
		err = fieldErr("name", "required", "Name the stop.")
	}
	return name, trimPtr(in.Landmark), trimPtr(in.PickupTime), trimPtr(in.DropTime), err
}

// AddStop appends a stop to a route.
func (s *Service) AddStop(ctx context.Context, p *auth.Principal, routeID uuid.UUID, in stopRequest, m audit.Meta) (Route, error) {
	name, landmark, pickup, drop, err := stopParams(in)
	if err != nil {
		return Route{}, err
	}
	var out Route
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, err := s.route(ctx, q, p, routeID)
		if err != nil {
			return err
		}
		sort, err := q.TrNextStopSort(ctx, sqlc.TrNextStopSortParams{TenantID: p.TenantID, RouteID: routeID})
		if err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.TrInsertStop(ctx, sqlc.TrInsertStopParams{ID: id, TenantID: p.TenantID, RouteID: routeID, Name: name,
			Landmark: landmark, Lat: in.Lat, Lng: in.Lng, PickupTime: pickup, DropTime: drop, FeeMinor: in.FeeMinor,
			Sort: sort}); err != nil {
			return err
		}
		if out, err = s.route(ctx, q, p, routeID); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "route_stop", "transport.stop.create", id, &r.BranchID, nil, in, m)
	})
	return out, err
}

func (s *Service) loadStop(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.TrStopRow, error) {
	st, err := q.TrStop(ctx, sqlc.TrStopParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(st.BranchID) {
		return st, errStop
	}
	return st, err
}

// UpdateStop edits a stop; it returns the whole route.
func (s *Service) UpdateStop(ctx context.Context, p *auth.Principal, id uuid.UUID, in stopRequest, m audit.Meta) (Route, error) {
	name, landmark, pickup, drop, err := stopParams(in)
	if err != nil {
		return Route{}, err
	}
	var out Route
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		st, err := s.loadStop(ctx, q, p, id)
		if err != nil {
			return err
		}
		before, err := s.route(ctx, q, p, st.RouteID)
		if err != nil {
			return err
		}
		if err := q.TrUpdateStop(ctx, sqlc.TrUpdateStopParams{TenantID: p.TenantID, ID: id, Name: name, Landmark: landmark,
			Lat: in.Lat, Lng: in.Lng, PickupTime: pickup, DropTime: drop, FeeMinor: in.FeeMinor}); err != nil {
			return err
		}
		if out, err = s.route(ctx, q, p, st.RouteID); err != nil {
			return err
		}
		var old any
		for _, x := range before.Stops {
			if x.ID == id {
				old = x
			}
		}
		return s.audit(ctx, tx, p, "route_stop", "transport.stop.update", id, &st.BranchID, old, in, m)
	})
	return out, err
}

// DeleteStop removes a stop; it returns the route.
func (s *Service) DeleteStop(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (Route, error) {
	var out Route
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		st, err := s.loadStop(ctx, q, p, id)
		if err != nil {
			return err
		}
		if used, err := q.TrStopUsed(ctx, sqlc.TrStopUsedParams{TenantID: p.TenantID, ID: id}); err != nil || used {
			return cmpErr(err, errStopUsed)
		}
		if err := q.TrDeleteStop(ctx, sqlc.TrDeleteStopParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		if out, err = s.route(ctx, q, p, st.RouteID); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "route_stop", "transport.stop.delete", id, &st.BranchID, nil, nil, m)
	})
	return out, err
}

// OrderStops sets the order of a route's stops; every stop must be listed once.
func (s *Service) OrderStops(ctx context.Context, p *auth.Principal, routeID uuid.UUID, in orderRequest, m audit.Meta) (Route, error) {
	var out Route
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, err := s.route(ctx, q, p, routeID)
		if err != nil {
			return err
		}
		have := make([]uuid.UUID, 0, len(r.Stops))
		for _, st := range r.Stops {
			have = append(have, st.ID)
		}
		want := make([]uuid.UUID, 0, len(in.StopIDs))
		for _, v := range in.StopIDs {
			want = append(want, uuid.MustParse(v))
		}
		if !sameIDs(have, want) {
			return errStopOrder
		}
		for i, id := range want {
			if err := q.TrSetStopSort(ctx, sqlc.TrSetStopSortParams{TenantID: p.TenantID, ID: id, Sort: int32(i + 1)}); err != nil { //nolint:gosec // ≤ 200
				return err
			}
		}
		if out, err = s.route(ctx, q, p, routeID); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "transport_route", "transport.stop.order", routeID, &r.BranchID, nil, in, m)
	})
	return out, err
}

// sameIDs reports whether b is a permutation of a.
func sameIDs(a, b []uuid.UUID) bool {
	if len(a) != len(b) {
		return false
	}
	x, y := slices.Clone(a), slices.Clone(b)
	cmp := func(i, j uuid.UUID) int { return slices.Compare(i[:], j[:]) }
	slices.SortFunc(x, cmp)
	slices.SortFunc(y, cmp)
	return slices.Equal(x, y)
}

// cmpErr returns err if set, else the domain error.
func cmpErr(err, domain error) error {
	if err != nil {
		return err
	}
	return domain
}
