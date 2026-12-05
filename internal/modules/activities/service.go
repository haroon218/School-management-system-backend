package activities

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/clock"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Service is clubs and activities.
type Service struct {
	db     *pgxpool.Pool
	clock  clock.Clock
	fees   Fees
	notify Notifier
	files  Files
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

func (s *Service) today(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) time.Time {
	loc := time.UTC
	if tz, err := q.ActTenantZone(ctx, tenantID); err == nil {
		if l, err := time.LoadLocation(tz); err == nil {
			loc = l
		}
	}
	n := s.clock.Now().In(loc)
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
}

func (s *Service) activityOf(p *auth.Principal, r sqlc.ActListRow) Activity {
	a := Activity{ID: r.ID, BranchID: r.BranchID, AcademicYearID: r.AcademicYearID, YearName: r.YearName, Name: r.Name,
		Type: r.Type, Description: r.Description, InchargeEmployeeID: r.InchargeEmployeeID, InchargeName: r.InchargeName,
		Venue: r.Venue, Schedule: parseSchedule(r.Schedule), Capacity: r.Capacity, FeeMinor: r.FeeMinor, Status: r.Status,
		MemberCount: r.MemberCount, CreatedAt: r.CreatedAt, inchargeUserID: r.InchargeUserID}
	a.CanManageMembers = canManageMembers(p, a)
	return a
}

// canManageMembers: managers, or the teacher in charge with members permission.
func canManageMembers(p *auth.Principal, a Activity) bool {
	return p.Can(permManage) || p.Can(permMembers) && a.inchargeUserID != nil && *a.inchargeUserID == p.UserID
}

func (s *Service) activity(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Activity, error) {
	rows, err := q.ActList(ctx, sqlc.ActListParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, ID: &id,
		IncludeArchived: true})
	if err != nil {
		return Activity{}, err
	}
	if len(rows) == 0 {
		return Activity{}, errActivity
	}
	return s.activityOf(p, rows[0]), nil
}

// List lists activities (Mine: those the caller is in charge of).
func (s *Service) List(ctx context.Context, p *auth.Principal, f Filter) ([]Activity, error) {
	out := []Activity{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		arg := sqlc.ActListParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, AcademicYearID: f.YearID, Type: f.Type,
			IncludeArchived: f.IncludeArchived, Q: f.Q}
		if f.Mine {
			arg.InchargeUserID = &p.UserID
		}
		rows, err := q.ActList(ctx, arg)
		for _, r := range rows {
			out = append(out, s.activityOf(p, r))
		}
		return err
	})
	return out, err
}

// Get is one activity.
func (s *Service) Get(ctx context.Context, p *auth.Principal, id uuid.UUID) (Activity, error) {
	var out Activity
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = s.activity(ctx, q, p, id)
		return err
	})
	return out, err
}

type checked struct {
	branchID, yearID uuid.UUID
	name             string
	schedule         []byte
	incharge         *uuid.UUID
}

// check validates an activity request against its branch and year.
func (s *Service) check(ctx context.Context, q *sqlc.Queries, p *auth.Principal, in activityRequest, except *uuid.UUID) (checked, error) {
	var c checked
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
	if y.Status == "closed" {
		return c, errYearClosed
	}
	c.branchID, c.yearID = y.BranchID, y.ID
	if c.name = squeeze(in.Name); c.name == "" {
		return c, fieldErr("name", "required", "Enter a name.")
	}
	taken, err := q.ActNameTaken(ctx, sqlc.ActNameTakenParams{TenantID: p.TenantID, BranchID: y.BranchID,
		AcademicYearID: y.ID, Name: c.name, ExceptID: except})
	if err != nil {
		return c, err
	}
	if taken {
		return c, errNameTaken
	}
	slots, err := cleanSchedule(in.Schedule)
	if err != nil {
		return c, err
	}
	if c.schedule, err = json.Marshal(slots); err != nil {
		return c, err
	}
	if in.InchargeEmployeeID != nil && *in.InchargeEmployeeID != "" {
		e, err := q.ActEmployee(ctx, sqlc.ActEmployeeParams{TenantID: p.TenantID, ID: uuid.MustParse(*in.InchargeEmployeeID)})
		if database.IsNoRows(err) || err == nil && (e.BranchID != y.BranchID || e.Status != "active") {
			return c, errEmployee
		}
		if err != nil {
			return c, err
		}
		c.incharge = &e.ID
	}
	return c, nil
}

func isUnique(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// Create sets up an activity.
func (s *Service) Create(ctx context.Context, p *auth.Principal, in activityRequest, m audit.Meta) (Activity, error) {
	var out Activity
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		c, err := s.check(ctx, q, p, in, nil)
		if err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		err = q.ActInsert(ctx, sqlc.ActInsertParams{ID: id, TenantID: p.TenantID, BranchID: c.branchID,
			AcademicYearID: c.yearID, Name: c.name, Type: in.Type, Description: trimPtr(in.Description),
			InchargeEmployeeID: c.incharge, Venue: trimPtr(in.Venue), Schedule: c.schedule, Capacity: in.Capacity,
			FeeMinor: in.FeeMinor, CreatedBy: &p.UserID})
		if isUnique(err) {
			return errNameTaken
		}
		if err != nil {
			return err
		}
		if out, err = s.activity(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "activity", "activities.activity.create", id, &c.branchID, nil, out, m)
	})
	return out, err
}

// Update edits an activity (its year and branch stay).
func (s *Service) Update(ctx context.Context, p *auth.Principal, id uuid.UUID, in activityRequest, m audit.Meta) (Activity, error) {
	var out Activity
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.activity(ctx, q, p, id)
		if err != nil {
			return err
		}
		if in.AcademicYearID != before.AcademicYearID.String() {
			return fieldErr("academic_year_id", "immutable", "An activity can't move to another year; create a new one.")
		}
		if before.Status == "archived" {
			return errArchived
		}
		c, err := s.check(ctx, q, p, in, &id)
		if err != nil {
			return err
		}
		if in.Capacity != nil && *in.Capacity < before.MemberCount {
			return errCapacity
		}
		err = q.ActUpdate(ctx, sqlc.ActUpdateParams{TenantID: p.TenantID, ID: id, Name: c.name, Type: in.Type,
			Description: trimPtr(in.Description), InchargeEmployeeID: c.incharge, Venue: trimPtr(in.Venue),
			Schedule: c.schedule, Capacity: in.Capacity, FeeMinor: in.FeeMinor})
		if isUnique(err) {
			return errNameTaken
		}
		if err != nil {
			return err
		}
		if out, err = s.activity(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "activity", "activities.activity.update", id, &before.BranchID, before, out, m)
	})
	return out, err
}

// SetArchived archives or restores an activity.
func (s *Service) SetArchived(ctx context.Context, p *auth.Principal, id uuid.UUID, archived bool, m audit.Meta) (Activity, error) {
	var out Activity
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		a, err := s.activity(ctx, q, p, id)
		if err != nil {
			return err
		}
		status := "active"
		if archived {
			status = "archived"
		}
		if err := q.ActSetStatus(ctx, sqlc.ActSetStatusParams{TenantID: p.TenantID, ID: id, Status: status}); err != nil {
			return err
		}
		if out, err = s.activity(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "activity", "activities.activity."+status, id, &a.BranchID,
			map[string]any{"status": a.Status}, map[string]any{"status": status}, m)
	})
	return out, err
}

// Delete removes an activity that never had members.
func (s *Service) Delete(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		a, err := s.activity(ctx, q, p, id)
		if err != nil {
			return err
		}
		had, err := q.ActEverHadMembers(ctx, sqlc.ActEverHadMembersParams{TenantID: p.TenantID, ActivityID: id})
		if err != nil {
			return err
		}
		if had {
			return errHasMembers
		}
		if err := q.ActDelete(ctx, sqlc.ActDeleteParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "activity", "activities.activity.delete", id, &a.BranchID, a, nil, m)
	})
}

// ── Members ──

func memberOf(r sqlc.ActMembersRow) Member {
	return Member{ID: r.ID, StudentID: r.StudentID, StudentName: r.StudentName, AdmissionNo: r.AdmissionNo,
		ClassName: r.ClassName, Role: r.Role, JoinedOn: Date{r.JoinedOn.Time}, LeftOn: Date{r.LeftOn.Time},
		InvoiceID: r.InvoiceID, InvoiceNo: r.InvoiceNo}
}

// Members lists an activity's members (and, with includeFormer, those who left).
func (s *Service) Members(ctx context.Context, p *auth.Principal, id uuid.UUID, includeFormer bool) ([]Member, error) {
	out := []Member{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if _, err := s.activity(ctx, q, p, id); err != nil {
			return err
		}
		rows, err := q.ActMembers(ctx, sqlc.ActMembersParams{TenantID: p.TenantID, ActivityID: id, IncludeFormer: includeFormer})
		for _, r := range rows {
			out = append(out, memberOf(r))
		}
		return err
	})
	return out, err
}

// membersOf loads an activity the caller may manage members of.
func (s *Service) membersOf(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Activity, error) {
	a, err := s.activity(ctx, q, p, id)
	if err != nil {
		return a, err
	}
	if !canManageMembers(p, a) {
		return a, errNotInCharge
	}
	return a, nil
}

// Join adds students (all or none). The activity fee is billed once per student and activity unless waived.
func (s *Service) Join(ctx context.Context, p *auth.Principal, id uuid.UUID, in joinRequest, m audit.Meta) (JoinResult, error) {
	var out JoinResult
	if in.WaiveFee && !p.Can(permManage) {
		return out, errWaive
	}
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		a, err := s.membersOf(ctx, q, p, id)
		if err != nil {
			return err
		}
		if a.Status == "archived" {
			return errArchived
		}
		today := s.today(ctx, q, p.TenantID)
		day := today
		if in.JoinedOn != nil && *in.JoinedOn != "" {
			day, _ = time.Parse(time.DateOnly, *in.JoinedOn)
		}
		seen := map[uuid.UUID]bool{}
		ids := []uuid.UUID{}
		for _, raw := range in.StudentIDs {
			sid := uuid.MustParse(raw)
			if !seen[sid] {
				seen[sid] = true
				ids = append(ids, sid)
			}
		}
		if a.Capacity != nil && int(a.MemberCount)+len(ids) > int(*a.Capacity) {
			return errFull
		}
		for _, sid := range ids {
			en, err := q.ActEnrollment(ctx, sqlc.ActEnrollmentParams{TenantID: p.TenantID, StudentID: sid,
				AcademicYearID: a.AcademicYearID, BranchID: a.BranchID})
			if database.IsNoRows(err) || err == nil && en.StudentStatus != "active" {
				return errNotEnrolled
			}
			if err != nil {
				return err
			}
			member, err := q.ActIsMember(ctx, sqlc.ActIsMemberParams{TenantID: p.TenantID, ActivityID: id, StudentID: sid})
			if err != nil {
				return err
			}
			if member {
				return errAlready
			}
			var invoice *uuid.UUID
			if a.FeeMinor > 0 && !in.WaiveFee && s.fees != nil {
				billed, err := q.ActWasBilled(ctx, sqlc.ActWasBilledParams{TenantID: p.TenantID, ActivityID: id, StudentID: sid})
				if err != nil {
					return err
				}
				if !billed {
					inv, _, ok, err := s.fees.ChargeStudent(ctx, tx, p.TenantID, &p.UserID, Charge{StudentID: sid,
						Description: a.Name + " (" + a.YearName + ")", AmountMinor: a.FeeMinor,
						Label: "Activity: " + a.Name, IssueDate: today})
					if err != nil {
						return err
					}
					if ok {
						invoice = &inv
						out.Billed++
					}
				}
			}
			if err := q.ActInsertMember(ctx, sqlc.ActInsertMemberParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID,
				ActivityID: id, StudentID: sid, Role: trimPtr(in.Role), JoinedOn: pgtype.Date{Time: day, Valid: true},
				InvoiceID: invoice, AddedBy: &p.UserID}); err != nil {
				if isUnique(err) {
					return errAlready
				}
				return err
			}
			out.Added++
		}
		return s.audit(ctx, tx, p, "activity", "activities.members.join", id, &a.BranchID, nil,
			map[string]any{"student_ids": ids, "billed": out.Billed, "waive_fee": in.WaiveFee, "joined_on": day.Format(time.DateOnly)}, m)
	})
	return out, err
}

// member loads a membership the caller may manage.
func (s *Service) member(ctx context.Context, q *sqlc.Queries, p *auth.Principal, memberID uuid.UUID) (sqlc.ActMemberRow, Activity, error) {
	mb, err := q.ActMember(ctx, sqlc.ActMemberParams{TenantID: p.TenantID, ID: memberID})
	if database.IsNoRows(err) {
		return mb, Activity{}, errMember
	}
	if err != nil {
		return mb, Activity{}, err
	}
	a, err := s.membersOf(ctx, q, p, mb.ActivityID)
	if errors.Is(err, errActivity) {
		err = errMember
	}
	return mb, a, err
}

// SetRole sets a member's role (captain, secretary …).
func (s *Service) SetRole(ctx context.Context, p *auth.Principal, memberID uuid.UUID, in roleRequest, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		mb, a, err := s.member(ctx, q, p, memberID)
		if err != nil {
			return err
		}
		if err := q.ActSetRole(ctx, sqlc.ActSetRoleParams{TenantID: p.TenantID, ID: mb.ID, Role: trimPtr(in.Role)}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "activity_member", "activities.members.role", mb.ID, &a.BranchID, nil,
			map[string]any{"role": trimPtr(in.Role)}, m)
	})
}

// Leave records that a student left (on a day, default today). Fees already billed stay billed.
func (s *Service) Leave(ctx context.Context, p *auth.Principal, memberID uuid.UUID, in leaveRequest, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		mb, a, err := s.member(ctx, q, p, memberID)
		if err != nil {
			return err
		}
		if mb.LeftOn.Valid {
			return errLeft
		}
		day := s.today(ctx, q, p.TenantID)
		if in.LeftOn != nil && *in.LeftOn != "" {
			day, _ = time.Parse(time.DateOnly, *in.LeftOn)
		}
		if day.Before(mb.JoinedOn.Time) {
			return fieldErr("left_on", "invalid", "The leaving day can't be before the joining day.")
		}
		if err := q.ActLeave(ctx, sqlc.ActLeaveParams{TenantID: p.TenantID, ID: mb.ID, LeftOn: pgtype.Date{Time: day, Valid: true}}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "activity_member", "activities.members.leave", mb.ID, &a.BranchID, nil,
			map[string]any{"student_id": mb.StudentID, "left_on": day.Format(time.DateOnly)}, m)
	})
}

// RemoveMember deletes a membership added by mistake (not once the fee was billed).
func (s *Service) RemoveMember(ctx context.Context, p *auth.Principal, memberID uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		mb, a, err := s.member(ctx, q, p, memberID)
		if err != nil {
			return err
		}
		if mb.InvoiceID != nil {
			return errMemberBilled
		}
		if err := q.ActDeleteMember(ctx, sqlc.ActDeleteMemberParams{TenantID: p.TenantID, ID: mb.ID}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "activity_member", "activities.members.remove", mb.ID, &a.BranchID,
			map[string]any{"student_id": mb.StudentID}, nil, m)
	})
}

func membershipsOf(rows []sqlc.ActStudentActivitiesRow) []Membership {
	out := make([]Membership, 0, len(rows))
	for _, r := range rows {
		out = append(out, Membership{ActivityID: r.ID, MemberID: r.MemberID, Name: r.Name, Type: r.Type, Venue: r.Venue,
			Schedule: parseSchedule(r.Schedule), InchargeName: r.InchargeName, YearName: r.YearName, Role: r.Role,
			JoinedOn: Date{r.JoinedOn.Time}})
	}
	return out
}

// StudentActivities lists a student's current activities (student profile).
func (s *Service) StudentActivities(ctx context.Context, p *auth.Principal, studentID uuid.UUID) ([]Membership, error) {
	var out []Membership
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.ActStudentActivities(ctx, sqlc.ActStudentActivitiesParams{TenantID: p.TenantID, StudentID: studentID,
			BranchIds: p.BranchIDs})
		out = membershipsOf(rows)
		return err
	})
	return out, err
}

// MyActivities lists a child's activities for their guardian.
func (s *Service) MyActivities(ctx context.Context, p *auth.Principal, studentID uuid.UUID) ([]Membership, error) {
	var out []Membership
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		ok, err := q.ActGuardianOf(ctx, sqlc.ActGuardianOfParams{TenantID: p.TenantID, StudentID: studentID, UserID: &p.UserID})
		if err != nil {
			return err
		}
		if !ok {
			return errStudentNotFound
		}
		rows, err := q.ActStudentActivities(ctx, sqlc.ActStudentActivitiesParams{TenantID: p.TenantID, StudentID: studentID})
		out = membershipsOf(rows)
		return err
	})
	return out, err
}
