package hostel

import (
	"context"
	"slices"
	"strings"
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

// Service is the hostel module.
type Service struct {
	db     *pgxpool.Pool
	clock  clock.Clock
	notify Notifier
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
	return dateIn(s.clock.Now(), zone(ctx, q, tenantID))
}

// zone is the school's time zone.
func zone(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) *time.Location {
	if tz, err := q.HsTenantZone(ctx, tenantID); err == nil {
		if l, err := time.LoadLocation(tz); err == nil {
			return l
		}
	}
	return time.UTC
}

// dateIn is the calendar date of an instant in a zone (at UTC midnight).
func dateIn(t time.Time, loc *time.Location) time.Time {
	n := t.In(loc)
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
}

func day(s string) time.Time {
	t, _ := time.Parse(time.DateOnly, s)
	return t
}

func pgDay(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }

func pgOpt(t *time.Time) pgtype.Date {
	if t == nil {
		return pgtype.Date{}
	}
	return pgDay(*t)
}

func dateOf(d pgtype.Date) *Date {
	if !d.Valid {
		return nil
	}
	return &Date{d.Time}
}

func squeeze(s string) string { return strings.Join(strings.Fields(s), " ") }

// ── Hostels ──

func hostelOf(r sqlc.HsHostelsRow) Hostel {
	return Hostel{ID: r.ID, BranchID: r.BranchID, BranchName: r.BranchName, Name: r.Name, Type: r.Type,
		WardenID: r.WardenEmployeeID, WardenName: r.WardenName, WardenPhone: r.WardenPhone, Phone: r.Phone,
		Address: r.Address, Notes: r.Notes, Active: r.Active, Rooms: r.Rooms, Beds: r.Beds, Occupied: r.Occupied,
		CreatedAt: r.CreatedAt}
}

func roomOf(r sqlc.HsRoomsRow) Room {
	return Room{ID: r.ID, HostelID: r.HostelID, Floor: r.Floor, RoomNo: r.RoomNo, Capacity: r.Capacity,
		FeeMinor: r.FeeMinor, Notes: r.Notes, Active: r.Active, Occupied: r.Occupied}
}

// Hostels lists the hostels the caller can see, with beds taken today.
func (s *Service) Hostels(ctx context.Context, p *auth.Principal, branchID *uuid.UUID, archived bool) ([]Hostel, error) {
	out := []Hostel{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.HsHostels(ctx, sqlc.HsHostelsParams{Day: pgDay(s.today(ctx, q, p.TenantID)), TenantID: p.TenantID,
			BranchID: branchID, BranchIds: p.BranchIDs, IncludeArchived: archived})
		for _, r := range rows {
			out = append(out, hostelOf(r))
		}
		return err
	})
	return out, err
}

func (s *Service) hostel(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID, rooms bool) (Hostel, error) {
	today := pgDay(s.today(ctx, q, p.TenantID))
	rows, err := q.HsHostels(ctx, sqlc.HsHostelsParams{Day: today, TenantID: p.TenantID, ID: &id, IncludeArchived: true})
	if err != nil {
		return Hostel{}, err
	}
	if len(rows) == 0 || !p.CanAccessBranch(rows[0].BranchID) {
		return Hostel{}, errHostel
	}
	h := hostelOf(rows[0])
	if rooms {
		rs, err := q.HsRooms(ctx, sqlc.HsRoomsParams{Day: today, TenantID: p.TenantID, HostelID: &id})
		if err != nil {
			return h, err
		}
		h.RoomList = make([]Room, 0, len(rs))
		for _, r := range rs {
			h.RoomList = append(h.RoomList, roomOf(r))
		}
	}
	return h, nil
}

// Hostel returns a hostel with its rooms.
func (s *Service) Hostel(ctx context.Context, p *auth.Principal, id uuid.UUID) (Hostel, error) {
	var out Hostel
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = s.hostel(ctx, q, p, id, true)
		return err
	})
	return out, err
}

func (s *Service) checkHostel(ctx context.Context, q *sqlc.Queries, p *auth.Principal, branchID uuid.UUID, in hostelRequest,
	except *uuid.UUID) (string, *uuid.UUID, error) {
	name := squeeze(in.Name)
	if name == "" {
		return "", nil, fieldErr("name", "required", "Give the hostel a name.")
	}
	taken, err := q.HsNameTaken(ctx, sqlc.HsNameTakenParams{TenantID: p.TenantID, BranchID: branchID, Name: name, ExceptID: except})
	if err != nil {
		return "", nil, err
	}
	if taken {
		return "", nil, errNameTaken
	}
	var warden *uuid.UUID
	if w := trimPtr(in.WardenID); w != nil {
		id, err := q.HsWarden(ctx, sqlc.HsWardenParams{TenantID: p.TenantID, ID: uuid.MustParse(*w), BranchID: branchID})
		if database.IsNoRows(err) {
			return "", nil, fieldErr("warden_employee_id", "not_found", "Choose a current employee of the branch.")
		}
		if err != nil {
			return "", nil, err
		}
		warden = &id
	}
	return name, warden, nil
}

// CreateHostel adds a hostel to a branch.
func (s *Service) CreateHostel(ctx context.Context, p *auth.Principal, in hostelRequest, m audit.Meta) (Hostel, error) {
	branchID := uuid.MustParse(in.BranchID)
	if !p.CanAccessBranch(branchID) {
		return Hostel{}, fieldErr("branch_id", "not_found", "Choose a branch.")
	}
	var out Hostel
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		name, warden, err := s.checkHostel(ctx, q, p, branchID, in, nil)
		if err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.HsInsertHostel(ctx, sqlc.HsInsertHostelParams{ID: id, TenantID: p.TenantID, BranchID: branchID, Name: name,
			Type: in.Type, WardenEmployeeID: warden, Phone: trimPtr(in.Phone), Address: trimPtr(in.Address),
			Notes: trimPtr(in.Notes), CreatedBy: &p.UserID}); err != nil {
			if database.IsForeignKeyViolation(err) {
				return fieldErr("branch_id", "not_found", "Choose a branch.")
			}
			return err
		}
		if out, err = s.hostel(ctx, q, p, id, true); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "hostel", "hostel.create", id, &branchID, nil, out, m)
	})
	return out, err
}

// UpdateHostel edits a hostel (its branch stays). Archiving needs it empty from today on.
func (s *Service) UpdateHostel(ctx context.Context, p *auth.Principal, id uuid.UUID, in hostelRequest, m audit.Meta) (Hostel, error) {
	var out Hostel
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.hostel(ctx, q, p, id, false)
		if err != nil {
			return err
		}
		name, warden, err := s.checkHostel(ctx, q, p, before.BranchID, in, &id)
		if err != nil {
			return err
		}
		active := in.Active == nil || *in.Active
		today := pgDay(s.today(ctx, q, p.TenantID))
		if before.Active && !active {
			busy, err := q.HsHostelHasStudents(ctx, sqlc.HsHostelHasStudentsParams{TenantID: p.TenantID, ID: id, Day: today})
			if err != nil {
				return err
			}
			if busy {
				return errHasStudents
			}
		}
		if in.Type != before.Type {
			genders, err := q.HsHostelGenders(ctx, sqlc.HsHostelGendersParams{TenantID: p.TenantID, ID: id, Day: today})
			if err != nil {
				return err
			}
			if slices.ContainsFunc(genders, func(g string) bool { return !fits(in.Type, g) }) {
				return errTypeClash
			}
		}
		if err := q.HsUpdateHostel(ctx, sqlc.HsUpdateHostelParams{TenantID: p.TenantID, ID: id, Name: name, Type: in.Type,
			WardenEmployeeID: warden, Phone: trimPtr(in.Phone), Address: trimPtr(in.Address), Notes: trimPtr(in.Notes),
			Active: active}); err != nil {
			return err
		}
		if out, err = s.hostel(ctx, q, p, id, true); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "hostel", "hostel.update", id, &before.BranchID, before, out, m)
	})
	return out, err
}

// DeleteHostel removes a hostel nobody has stayed in (with its rooms).
func (s *Service) DeleteHostel(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		h, err := s.hostel(ctx, q, p, id, false)
		if err != nil {
			return err
		}
		used, err := q.HsHostelUsed(ctx, sqlc.HsHostelUsedParams{TenantID: p.TenantID, ID: id})
		if err != nil {
			return err
		}
		if used {
			return errHostelUsed
		}
		if err := q.HsDeleteHostel(ctx, sqlc.HsDeleteHostelParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "hostel", "hostel.delete", id, &h.BranchID, h, nil, m)
	})
}

// ── Rooms ──

func (s *Service) room(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.HsRoomRow, error) {
	r, err := q.HsRoom(ctx, sqlc.HsRoomParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(r.BranchID) {
		return r, errRoom
	}
	return r, err
}

func (s *Service) roomOut(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Room, error) {
	rs, err := q.HsRooms(ctx, sqlc.HsRoomsParams{Day: pgDay(s.today(ctx, q, p.TenantID)), TenantID: p.TenantID, ID: &id})
	if err != nil || len(rs) == 0 {
		return Room{}, err
	}
	return roomOf(rs[0]), nil
}

func (s *Service) checkRoom(ctx context.Context, q *sqlc.Queries, p *auth.Principal, hostelID uuid.UUID, in roomRequest,
	except *uuid.UUID) (string, string, error) {
	floor, no := squeeze(in.Floor), squeeze(in.RoomNo)
	if floor == "" {
		return "", "", fieldErr("floor", "required", "Say which floor.")
	}
	if no == "" {
		return "", "", fieldErr("room_no", "required", "Give the room a number.")
	}
	taken, err := q.HsRoomTaken(ctx, sqlc.HsRoomTakenParams{TenantID: p.TenantID, HostelID: hostelID, RoomNo: no, ExceptID: except})
	if err != nil {
		return "", "", err
	}
	if taken {
		return "", "", errRoomTaken
	}
	return floor, no, nil
}

// AddRoom adds a room to a hostel.
func (s *Service) AddRoom(ctx context.Context, p *auth.Principal, hostelID uuid.UUID, in roomRequest, m audit.Meta) (Room, error) {
	var out Room
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		h, err := s.hostel(ctx, q, p, hostelID, false)
		if err != nil {
			return err
		}
		floor, no, err := s.checkRoom(ctx, q, p, hostelID, in, nil)
		if err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.HsInsertRoom(ctx, sqlc.HsInsertRoomParams{ID: id, TenantID: p.TenantID, HostelID: hostelID, Floor: floor,
			RoomNo: no, Capacity: in.Capacity, FeeMinor: in.FeeMinor, Notes: trimPtr(in.Notes)}); err != nil {
			return err
		}
		if out, err = s.roomOut(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "hostel_room", "hostel.room.create", id, &h.BranchID, nil, out, m)
	})
	return out, err
}

// UpdateRoom edits a room. Capacity can't drop below a bed in use; archiving needs it empty from today on.
func (s *Service) UpdateRoom(ctx context.Context, p *auth.Principal, id uuid.UUID, in roomRequest, m audit.Meta) (Room, error) {
	var out Room
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, err := s.room(ctx, q, p, id)
		if err != nil {
			return err
		}
		before, err := s.roomOut(ctx, q, p, id)
		if err != nil {
			return err
		}
		floor, no, err := s.checkRoom(ctx, q, p, r.HostelID, in, &id)
		if err != nil {
			return err
		}
		active := in.Active == nil || *in.Active
		top, err := q.HsRoomTopBed(ctx, sqlc.HsRoomTopBedParams{TenantID: p.TenantID, ID: id, Day: pgDay(s.today(ctx, q, p.TenantID))})
		if err != nil {
			return err
		}
		if int(in.Capacity) < int(top) {
			return errCapacityUsed
		}
		if !active && top > 0 {
			return errHasStudents
		}
		if err := q.HsUpdateRoom(ctx, sqlc.HsUpdateRoomParams{TenantID: p.TenantID, ID: id, Floor: floor, RoomNo: no,
			Capacity: in.Capacity, FeeMinor: in.FeeMinor, Notes: trimPtr(in.Notes), Active: active}); err != nil {
			return err
		}
		if out, err = s.roomOut(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "hostel_room", "hostel.room.update", id, &r.BranchID, before, out, m)
	})
	return out, err
}

// DeleteRoom removes a room nobody has stayed in.
func (s *Service) DeleteRoom(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, err := s.room(ctx, q, p, id)
		if err != nil {
			return err
		}
		used, err := q.HsRoomUsed(ctx, sqlc.HsRoomUsedParams{TenantID: p.TenantID, ID: id})
		if err != nil {
			return err
		}
		if used {
			return errRoomUsed
		}
		if err := q.HsDeleteRoom(ctx, sqlc.HsDeleteRoomParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "hostel_room", "hostel.room.delete", id, &r.BranchID, nil, nil, m)
	})
}

// Beds lists a room's beds on a day (default today) with whoever has each.
func (s *Service) Beds(ctx context.Context, p *auth.Principal, roomID uuid.UUID, on *time.Time) ([]Bed, error) {
	var out []Bed
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		r, err := s.room(ctx, q, p, roomID)
		if err != nil {
			return err
		}
		d := s.today(ctx, q, p.TenantID)
		if on != nil {
			d = *on
		}
		rows, err := q.HsAllocations(ctx, sqlc.HsAllocationsParams{TenantID: p.TenantID, RoomID: &roomID, ActiveOn: pgDay(d)})
		if err != nil {
			return err
		}
		out = make([]Bed, r.Capacity)
		for i := range out {
			out[i].BedNo = int16(i + 1)
		}
		for _, a := range rows {
			if int(a.BedNo) <= len(out) {
				b := &out[a.BedNo-1]
				b.AllocationID, b.StudentID, b.StudentName, b.AdmissionNo, b.ClassName, b.ToDate =
					&a.ID, &a.StudentID, a.FullName, a.AdmissionNo, a.ClassName, dateOf(a.ToDate)
			}
		}
		return nil
	})
	return out, err
}

// ── Allocations ──

func allocationOf(r sqlc.HsAllocationsRow, today time.Time) Allocation {
	a := Allocation{ID: r.ID, BranchID: r.BranchID, AcademicYearID: r.AcademicYearID, StudentID: r.StudentID,
		StudentName: r.FullName, AdmissionNo: r.AdmissionNo, Gender: r.Gender, ClassName: r.ClassName, HostelID: r.HostelID,
		HostelName: r.HostelName, RoomID: r.RoomID, RoomNo: r.RoomNo, Floor: r.Floor, BedNo: r.BedNo, FeeMinor: r.FeeMinor,
		FromDate: Date{r.FromDate.Time}, ToDate: dateOf(r.ToDate), Notes: r.Notes, CreatedAt: r.CreatedAt}
	a.Active = !a.FromDate.After(today) && (a.ToDate == nil || !a.ToDate.Before(today))
	return a
}

// Allocations lists who stays where.
func (s *Service) Allocations(ctx context.Context, p *auth.Principal, f AllocationFilter) ([]Allocation, error) {
	out := []Allocation{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		today := s.today(ctx, q, p.TenantID)
		rows, err := q.HsAllocations(ctx, sqlc.HsAllocationsParams{TenantID: p.TenantID, AcademicYearID: f.YearID,
			HostelID: f.HostelID, RoomID: f.RoomID, StudentID: f.StudentID, ActiveOn: pgOpt(f.ActiveOn),
			BranchIds: p.BranchIDs, Q: f.Q})
		for _, r := range rows {
			out = append(out, allocationOf(r, today))
		}
		return err
	})
	return out, err
}

func (s *Service) allocation(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Allocation, error) {
	rows, err := q.HsAllocations(ctx, sqlc.HsAllocationsParams{TenantID: p.TenantID, ID: &id})
	if err != nil {
		return Allocation{}, err
	}
	if len(rows) == 0 || !p.CanAccessBranch(rows[0].BranchID) {
		return Allocation{}, errAllocation
	}
	return allocationOf(rows[0], s.today(ctx, q, p.TenantID)), nil
}

// place checks a stay (student, year, room, bed, dates) and inserts it. except is a stay being replaced.
func (s *Service) place(ctx context.Context, q *sqlc.Queries, p *auth.Principal, studentID, yearID, roomID uuid.UUID,
	bed *int16, from time.Time, to *time.Time, notes *string, except *uuid.UUID) (uuid.UUID, error) {
	y, err := q.HsYear(ctx, sqlc.HsYearParams{TenantID: p.TenantID, ID: yearID})
	if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(y.BranchID) {
		return uuid.Nil, errYear
	}
	if err != nil {
		return uuid.Nil, err
	}
	if y.Status == "closed" {
		return uuid.Nil, errYearClosed
	}
	r, err := s.room(ctx, q, p, roomID)
	if err != nil {
		return uuid.Nil, fieldErr("room_id", "not_found", "Choose a room.")
	}
	if !r.Active || !r.HostelActive {
		return uuid.Nil, errInactive
	}
	if r.BranchID != y.BranchID {
		return uuid.Nil, fieldErr("room_id", "other_branch", "Choose a room of the year's branch.")
	}
	e, err := q.HsEnrollment(ctx, sqlc.HsEnrollmentParams{TenantID: p.TenantID, StudentID: studentID, AcademicYearID: yearID})
	if database.IsNoRows(err) {
		return uuid.Nil, errNotEnrolled
	}
	if err != nil {
		return uuid.Nil, err
	}
	if e.BranchID != r.BranchID {
		return uuid.Nil, errOtherBranch
	}
	if !fits(r.HostelType, e.Gender) {
		return uuid.Nil, errWrongHostel
	}
	if to != nil && to.Before(from) {
		return uuid.Nil, errEndBefore
	}
	if from.Before(y.StartDate.Time) || from.After(y.EndDate.Time) || to != nil && to.After(y.EndDate.Time) {
		return uuid.Nil, errOutsideYear
	}
	overlap, err := q.HsOverlapping(ctx, sqlc.HsOverlappingParams{TenantID: p.TenantID, StudentID: studentID,
		AcademicYearID: yearID, ExceptID: except, FromDate: pgDay(from), ToDate: pgOpt(to)})
	if err != nil {
		return uuid.Nil, err
	}
	if overlap {
		return uuid.Nil, errOverlap
	}
	// Lock the room so two people can't take the same bed at once.
	if err := q.HsLockRoom(ctx, sqlc.HsLockRoomParams{TenantID: p.TenantID, ID: roomID}); err != nil {
		return uuid.Nil, err
	}
	busy, err := q.HsBedsBusy(ctx, sqlc.HsBedsBusyParams{TenantID: p.TenantID, RoomID: roomID, ExceptID: except,
		FromDate: pgDay(from), ToDate: pgOpt(to)})
	if err != nil {
		return uuid.Nil, err
	}
	var b int16
	switch {
	case bed == nil:
		if b = freeBed(r.Capacity, busy); b == 0 {
			return uuid.Nil, errRoomFull
		}
	case *bed < 1 || *bed > r.Capacity:
		return uuid.Nil, errBedRange
	case slices.Contains(busy, *bed):
		return uuid.Nil, errBedTaken
	default:
		b = *bed
	}
	if err := q.HsEnsureHostelHead(ctx, sqlc.HsEnsureHostelHeadParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID,
		CreatedBy: &p.UserID}); err != nil {
		return uuid.Nil, err
	}
	id := uuid.Must(uuid.NewV7())
	return id, q.HsInsertAllocation(ctx, sqlc.HsInsertAllocationParams{ID: id, TenantID: p.TenantID, BranchID: r.BranchID,
		AcademicYearID: yearID, StudentID: studentID, HostelID: r.HostelID, RoomID: roomID, BedNo: b, FromDate: pgDay(from),
		ToDate: pgOpt(to), Notes: notes, CreatedBy: &p.UserID})
}

// Allocate places a student in a bed (the lowest free one when none is chosen). The room's monthly fee is billed.
func (s *Service) Allocate(ctx context.Context, p *auth.Principal, in allocateRequest, m audit.Meta) (Allocation, error) {
	from := day(in.FromDate)
	var to *time.Time
	if v := trimPtr(in.ToDate); v != nil {
		t := day(*v)
		to = &t
	}
	var out Allocation
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		id, err := s.place(ctx, q, p, uuid.MustParse(in.StudentID), uuid.MustParse(in.AcademicYearID),
			uuid.MustParse(in.RoomID), in.BedNo, from, to, trimPtr(in.Notes), nil)
		if err != nil {
			return err
		}
		if out, err = s.allocation(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "hostel_allocation", "hostel.allocate", id, &out.BranchID, nil, out, m)
	})
	return out, err
}

// End sets a stay's last night.
func (s *Service) End(ctx context.Context, p *auth.Principal, id uuid.UUID, in endRequest, m audit.Meta) (Allocation, error) {
	to := day(in.ToDate)
	var out Allocation
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.allocation(ctx, q, p, id)
		if err != nil {
			return err
		}
		if to.Before(before.FromDate.Time) {
			return errEndBefore
		}
		if before.ToDate != nil && before.ToDate.Before(s.today(ctx, q, p.TenantID)) {
			return errEnded
		}
		if y, err := q.HsYear(ctx, sqlc.HsYearParams{TenantID: p.TenantID, ID: before.AcademicYearID}); err != nil {
			return err
		} else if to.After(y.EndDate.Time) {
			return errOutsideYear
		}
		if err := q.HsEndAllocation(ctx, sqlc.HsEndAllocationParams{TenantID: p.TenantID, ID: id, ToDate: pgDay(to)}); err != nil {
			return err
		}
		if out, err = s.allocation(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "hostel_allocation", "hostel.end", id, &before.BranchID, before, out, m)
	})
	return out, err
}

// Move puts a student in another room or bed from a day: the old stay ends the day before.
func (s *Service) Move(ctx context.Context, p *auth.Principal, id uuid.UUID, in moveRequest, m audit.Meta) (Allocation, error) {
	from := day(in.FromDate)
	var out Allocation
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.allocation(ctx, q, p, id)
		if err != nil {
			return err
		}
		if !from.After(before.FromDate.Time) {
			return errMoveDate
		}
		if before.ToDate != nil && before.ToDate.Before(from) {
			return errEnded
		}
		var to *time.Time
		if before.ToDate != nil {
			to = &before.ToDate.Time
		}
		prev := from.AddDate(0, 0, -1)
		if err := q.HsEndAllocation(ctx, sqlc.HsEndAllocationParams{TenantID: p.TenantID, ID: id, ToDate: pgDay(prev)}); err != nil {
			return err
		}
		nid, err := s.place(ctx, q, p, before.StudentID, before.AcademicYearID, uuid.MustParse(in.RoomID), in.BedNo, from, to,
			nil, &id)
		if err != nil {
			return err
		}
		if out, err = s.allocation(ctx, q, p, nid); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "hostel_allocation", "hostel.move", nid, &before.BranchID, before, out, m)
	})
	return out, err
}

// Unallocate deletes a stay that hasn't started (a mistake); started ones are ended instead.
func (s *Service) Unallocate(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		a, err := s.allocation(ctx, q, p, id)
		if err != nil {
			return err
		}
		if !a.FromDate.After(s.today(ctx, q, p.TenantID)) {
			return errStarted
		}
		if err := q.HsDeleteAllocation(ctx, sqlc.HsDeleteAllocationParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "hostel_allocation", "hostel.unallocate", id, &a.BranchID, a, nil, m)
	})
}

// MyHostel is a family's view of their child's current and upcoming stays.
func (s *Service) MyHostel(ctx context.Context, p *auth.Principal, studentID uuid.UUID) ([]MyStay, error) {
	out := []MyStay{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		ok, err := q.HsGuardianOf(ctx, sqlc.HsGuardianOfParams{TenantID: p.TenantID, StudentID: studentID, UserID: &p.UserID})
		if err != nil {
			return err
		}
		if !ok {
			return errStudent
		}
		rows, err := q.HsMyHostel(ctx, sqlc.HsMyHostelParams{TenantID: p.TenantID, StudentID: studentID,
			Day: pgDay(s.today(ctx, q, p.TenantID))})
		for _, r := range rows {
			out = append(out, MyStay{ID: r.ID, HostelName: r.HostelName, HostelPhone: r.HostelPhone, Address: r.Address,
				RoomNo: r.RoomNo, Floor: r.Floor, BedNo: r.BedNo, FromDate: Date{r.FromDate.Time}, ToDate: dateOf(r.ToDate),
				WardenName: r.WardenName, WardenPhone: r.WardenPhone})
		}
		return err
	})
	return out, err
}
