package activities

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

// Achievements and house points (4.10b, D069).

const (
	permAchievements = "activities.achievements.manage"
	permHouses       = "activities.houses.award"
)

var (
	errAchievement    = apperr.NotFound("Achievement")
	errHousePoints    = apperr.NotFound("House points")
	errHouse          = apperr.Rule("invalid_house", "Choose a house of the year's branch.")
	errWrongHouse     = apperr.Rule("wrong_house", "The student belongs to another house.")
	errNotInYear      = apperr.Rule("not_enrolled", "The student wasn't enrolled in that academic year.")
	errEventElsewhere = apperr.Rule("invalid_event", "Choose an event of the same branch and year.")
	errFuture         = fieldErr("achieved_on", "invalid", "The day can't be in the future.")
	errNotYourPoints  = apperr.ForbiddenCode("not_your_points", "You can only take back points you gave.")
)

// Achievement is a student's award, prize or result in a competition.
type Achievement struct {
	ID             uuid.UUID  `json:"id"`
	StudentID      uuid.UUID  `json:"student_id"`
	StudentName    string     `json:"student_name"`
	AdmissionNo    string     `json:"admission_no"`
	AcademicYearID uuid.UUID  `json:"academic_year_id"`
	YearName       string     `json:"year_name"`
	Title          string     `json:"title"`
	Category       string     `json:"category"`
	Level          string     `json:"level"`
	Position       string     `json:"position"`
	AchievedOn     Date       `json:"achieved_on"`
	EventID        *uuid.UUID `json:"event_id"`
	EventTitle     string     `json:"event_title"`
	Description    string     `json:"description"`
	ShowOnReport   bool       `json:"show_on_report"`
	CreatedAt      time.Time  `json:"created_at"`
	branchID       uuid.UUID
}

type achievementRequest struct {
	StudentID      string  `json:"student_id" validate:"required,uuid"`
	AcademicYearID string  `json:"academic_year_id" validate:"required,uuid"`
	Title          string  `json:"title" validate:"required,max=150"`
	Category       string  `json:"category" validate:"required,oneof=academic sports arts leadership community other"`
	Level          string  `json:"level" validate:"required,oneof=school inter_school district provincial national international"`
	Position       *string `json:"position" validate:"omitempty,max=50"`
	AchievedOn     string  `json:"achieved_on" validate:"required,datetime=2006-01-02"`
	EventID        *string `json:"event_id" validate:"omitempty,uuid"`
	Description    *string `json:"description" validate:"omitempty,max=2000"`
	ShowOnReport   *bool   `json:"show_on_report"`
}

// AchievementFilter narrows the achievement list.
type AchievementFilter struct {
	StudentID, YearID, EventID *uuid.UUID
	Level, Category, Q         string
}

// HouseStanding is a house's points for the year.
type HouseStanding struct {
	HouseID  uuid.UUID `json:"house_id"`
	Name     string    `json:"name"`
	Color    string    `json:"color"`
	Points   int32     `json:"points"`
	Students int32     `json:"students"`
	Rank     int       `json:"rank"`
}

// HousePoints is one award (or deduction) of house points.
type HousePoints struct {
	ID            uuid.UUID  `json:"id"`
	HouseID       uuid.UUID  `json:"house_id"`
	HouseName     string     `json:"house_name"`
	Color         string     `json:"color"`
	Points        int32      `json:"points"`
	Reason        string     `json:"reason"`
	AwardedOn     Date       `json:"awarded_on"`
	StudentID     *uuid.UUID `json:"student_id"`
	StudentName   string     `json:"student_name"`
	EventID       *uuid.UUID `json:"event_id"`
	EventTitle    string     `json:"event_title"`
	AwardedByName string     `json:"awarded_by_name"`
	CanRemove     bool       `json:"can_remove"`
	CreatedAt     time.Time  `json:"created_at"`
}

type housePointsRequest struct {
	AcademicYearID string  `json:"academic_year_id" validate:"required,uuid"`
	HouseID        string  `json:"house_id" validate:"required,uuid"`
	Points         int32   `json:"points" validate:"required,min=-1000,max=1000,ne=0"`
	Reason         string  `json:"reason" validate:"required,max=200"`
	AwardedOn      *string `json:"awarded_on" validate:"omitempty,datetime=2006-01-02"`
	StudentID      *string `json:"student_id" validate:"omitempty,uuid"`
	EventID        *string `json:"event_id" validate:"omitempty,uuid"`
}

func achievementOf(r sqlc.AchListRow) Achievement {
	return Achievement{ID: r.ID, StudentID: r.StudentID, StudentName: r.StudentName, AdmissionNo: r.AdmissionNo,
		AcademicYearID: r.AcademicYearID, YearName: r.YearName, Title: r.Title, Category: r.Category, Level: r.Level,
		Position: r.Position, AchievedOn: Date{r.AchievedOn.Time}, EventID: r.EventID, EventTitle: r.EventTitle,
		Description: r.Description, ShowOnReport: r.ShowOnReport, CreatedAt: r.CreatedAt, branchID: r.BranchID}
}

func (s *Service) achievements(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, branches []uuid.UUID, f AchievementFilter, id *uuid.UUID) ([]Achievement, error) {
	rows, err := q.AchList(ctx, sqlc.AchListParams{TenantID: tenantID, BranchIds: branches, ID: id, StudentID: f.StudentID,
		AcademicYearID: f.YearID, EventID: f.EventID, Level: f.Level, Category: f.Category, Q: f.Q})
	out := make([]Achievement, 0, len(rows))
	for _, r := range rows {
		out = append(out, achievementOf(r))
	}
	return out, err
}

// Achievements lists achievements (a student's, a year's or an event's).
func (s *Service) Achievements(ctx context.Context, p *auth.Principal, f AchievementFilter) ([]Achievement, error) {
	var out []Achievement
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = s.achievements(ctx, q, p.TenantID, p.BranchIDs, f, nil)
		return err
	})
	return out, err
}

func (s *Service) achievement(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Achievement, error) {
	list, err := s.achievements(ctx, q, p.TenantID, p.BranchIDs, AchievementFilter{}, &id)
	if err != nil {
		return Achievement{}, err
	}
	if len(list) == 0 {
		return Achievement{}, errAchievement
	}
	return list[0], nil
}

type achChecked struct {
	studentID, yearID, branchID uuid.UUID
	title                       string
	day                         pgtype.Date
	event                       *uuid.UUID
	show                        bool
}

func (s *Service) checkAchievement(ctx context.Context, q *sqlc.Queries, p *auth.Principal, in achievementRequest) (achChecked, error) {
	c := achChecked{studentID: uuid.MustParse(in.StudentID), show: in.ShowOnReport == nil || *in.ShowOnReport}
	y, err := q.AchStudentYear(ctx, sqlc.AchStudentYearParams{TenantID: p.TenantID, StudentID: c.studentID,
		AcademicYearID: uuid.MustParse(in.AcademicYearID)})
	if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(y.BranchID) {
		return c, errNotInYear
	}
	if err != nil {
		return c, err
	}
	c.yearID, c.branchID = y.AcademicYearID, y.BranchID
	if c.title = squeeze(in.Title); c.title == "" {
		return c, fieldErr("title", "required", "Say what the achievement was.")
	}
	day, _ := time.Parse(time.DateOnly, in.AchievedOn)
	if day.After(s.today(ctx, q, p.TenantID)) {
		return c, errFuture
	}
	c.day = pgtype.Date{Time: day, Valid: true}
	if in.EventID != nil && *in.EventID != "" {
		ev, err := q.AchEventOf(ctx, sqlc.AchEventOfParams{TenantID: p.TenantID, ID: uuid.MustParse(*in.EventID)})
		if database.IsNoRows(err) || err == nil && (ev.BranchID != y.BranchID || ev.AcademicYearID != y.AcademicYearID) {
			return c, errEventElsewhere
		}
		if err != nil {
			return c, err
		}
		c.event = &ev.ID
	}
	return c, nil
}

// CreateAchievement records an achievement.
func (s *Service) CreateAchievement(ctx context.Context, p *auth.Principal, in achievementRequest, m audit.Meta) (Achievement, error) {
	var out Achievement
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		c, err := s.checkAchievement(ctx, q, p, in)
		if err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.AchInsert(ctx, sqlc.AchInsertParams{ID: id, TenantID: p.TenantID, StudentID: c.studentID,
			AcademicYearID: c.yearID, Title: c.title, Category: in.Category, Level: in.Level, Position: trimPtr(in.Position),
			AchievedOn: c.day, EventID: c.event, Description: trimPtr(in.Description), ShowOnReport: c.show,
			CreatedBy: &p.UserID}); err != nil {
			return err
		}
		if out, err = s.achievement(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "achievement", "activities.achievement.create", id, &c.branchID, nil, out, m)
	})
	return out, err
}

// UpdateAchievement edits an achievement (the student and year stay).
func (s *Service) UpdateAchievement(ctx context.Context, p *auth.Principal, id uuid.UUID, in achievementRequest, m audit.Meta) (Achievement, error) {
	var out Achievement
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.achievement(ctx, q, p, id)
		if err != nil {
			return err
		}
		if in.StudentID != before.StudentID.String() || in.AcademicYearID != before.AcademicYearID.String() {
			return fieldErr("student_id", "immutable", "Record a new achievement for another student or year.")
		}
		c, err := s.checkAchievement(ctx, q, p, in)
		if err != nil {
			return err
		}
		if err := q.AchUpdate(ctx, sqlc.AchUpdateParams{TenantID: p.TenantID, ID: id, Title: c.title, Category: in.Category,
			Level: in.Level, Position: trimPtr(in.Position), AchievedOn: c.day, EventID: c.event,
			Description: trimPtr(in.Description), ShowOnReport: c.show}); err != nil {
			return err
		}
		if out, err = s.achievement(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "achievement", "activities.achievement.update", id, &c.branchID, before, out, m)
	})
	return out, err
}

// DeleteAchievement removes an achievement.
func (s *Service) DeleteAchievement(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		a, err := s.achievement(ctx, q, p, id)
		if err != nil {
			return err
		}
		if err := q.AchDelete(ctx, sqlc.AchDeleteParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "achievement", "activities.achievement.delete", id, &a.branchID, a, nil, m)
	})
}

// MyAchievements lists a guardian's child's achievements (every year).
func (s *Service) MyAchievements(ctx context.Context, p *auth.Principal, studentID uuid.UUID) ([]Achievement, error) {
	var out []Achievement
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if err := s.guardianOf(ctx, q, p, studentID); err != nil {
			return err
		}
		var err error
		out, err = s.achievements(ctx, q, p.TenantID, nil, AchievementFilter{StudentID: &studentID}, nil)
		return err
	})
	return out, err
}

// ── House points ──

// year loads an academic year the caller may act in.
func (s *Service) year(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.ActYearRow, error) {
	y, err := q.ActYear(ctx, sqlc.ActYearParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(y.BranchID) {
		return y, errYear
	}
	return y, err
}

// Standings ranks the houses of a year's branch by points (ties share a rank).
func (s *Service) Standings(ctx context.Context, p *auth.Principal, yearID uuid.UUID) ([]HouseStanding, error) {
	out := []HouseStanding{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		y, err := s.year(ctx, q, p, yearID)
		if err != nil {
			return err
		}
		rows, err := q.HpStandings(ctx, sqlc.HpStandingsParams{TenantID: p.TenantID, BranchID: y.BranchID, AcademicYearID: y.ID})
		for i, r := range rows {
			rank := i + 1
			if i > 0 && r.Points == rows[i-1].Points {
				rank = out[i-1].Rank
			}
			out = append(out, HouseStanding{HouseID: r.ID, Name: r.Name, Color: r.Color, Points: r.Points,
				Students: r.Students, Rank: rank})
		}
		return err
	})
	return out, err
}

// canRemovePoints: whoever gave them, or an activities manager.
func canRemovePoints(p *auth.Principal, by *uuid.UUID) bool {
	return p.Can(permManage) || by != nil && *by == p.UserID && p.Can(permHouses)
}

// PointsLog lists the latest house points of a year (optionally one house).
func (s *Service) PointsLog(ctx context.Context, p *auth.Principal, yearID uuid.UUID, houseID *uuid.UUID) ([]HousePoints, error) {
	out := []HousePoints{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		y, err := s.year(ctx, q, p, yearID)
		if err != nil {
			return err
		}
		rows, err := q.HpLog(ctx, sqlc.HpLogParams{TenantID: p.TenantID, AcademicYearID: y.ID, HouseID: houseID})
		for _, r := range rows {
			out = append(out, HousePoints{ID: r.ID, HouseID: r.HouseID, HouseName: r.HouseName, Color: r.Color,
				Points: r.Points, Reason: r.Reason, AwardedOn: Date{r.AwardedOn.Time}, StudentID: r.StudentID,
				StudentName: r.StudentName, EventID: r.EventID, EventTitle: r.EventTitle, AwardedByName: r.AwardedByName,
				CanRemove: y.Status != "closed" && canRemovePoints(p, r.AwardedBy), CreatedAt: r.CreatedAt})
		}
		return err
	})
	return out, err
}

// AwardPoints gives (or, negative, takes away) house points.
func (s *Service) AwardPoints(ctx context.Context, p *auth.Principal, in housePointsRequest, m audit.Meta) (uuid.UUID, error) {
	id := uuid.Must(uuid.NewV7())
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		y, err := s.year(ctx, q, p, uuid.MustParse(in.AcademicYearID))
		if err != nil {
			return err
		}
		if y.Status == "closed" {
			return errYearClosed
		}
		h, err := q.HpHouse(ctx, sqlc.HpHouseParams{TenantID: p.TenantID, ID: uuid.MustParse(in.HouseID)})
		if database.IsNoRows(err) || err == nil && h.BranchID != y.BranchID {
			return errHouse
		}
		if err != nil {
			return err
		}
		reason := squeeze(in.Reason)
		if reason == "" {
			return fieldErr("reason", "required", "Say what the points are for.")
		}
		today := s.today(ctx, q, p.TenantID)
		day := today
		if in.AwardedOn != nil && *in.AwardedOn != "" {
			day, _ = time.Parse(time.DateOnly, *in.AwardedOn)
			if day.After(today) {
				return fieldErr("awarded_on", "invalid", "The day can't be in the future.")
			}
		}
		var student, event *uuid.UUID
		if in.StudentID != nil && *in.StudentID != "" {
			sid := uuid.MustParse(*in.StudentID)
			house, err := q.HpStudentHouse(ctx, sqlc.HpStudentHouseParams{TenantID: p.TenantID, ID: sid})
			if database.IsNoRows(err) {
				return errStudentNotFound
			}
			if err != nil {
				return err
			}
			if house == nil || *house != h.ID {
				return errWrongHouse
			}
			student = &sid
		}
		if in.EventID != nil && *in.EventID != "" {
			ev, err := q.AchEventOf(ctx, sqlc.AchEventOfParams{TenantID: p.TenantID, ID: uuid.MustParse(*in.EventID)})
			if database.IsNoRows(err) || err == nil && (ev.BranchID != y.BranchID || ev.AcademicYearID != y.ID) {
				return errEventElsewhere
			}
			if err != nil {
				return err
			}
			event = &ev.ID
		}
		if err := q.HpInsert(ctx, sqlc.HpInsertParams{ID: id, TenantID: p.TenantID, HouseID: h.ID, AcademicYearID: y.ID,
			Points: in.Points, Reason: reason, AwardedOn: pgtype.Date{Time: day, Valid: true}, StudentID: student,
			EventID: event, AwardedBy: &p.UserID}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "house_points", "activities.houses.award", id, &y.BranchID, nil,
			map[string]any{"house": h.Name, "points": in.Points, "reason": reason, "student_id": student}, m)
	})
	return id, err
}

// RemovePoints takes back an award (the giver, or an activities manager; not in a closed year).
func (s *Service) RemovePoints(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, err := q.HpGet(ctx, sqlc.HpGetParams{TenantID: p.TenantID, ID: id})
		if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(r.BranchID) {
			return errHousePoints
		}
		if err != nil {
			return err
		}
		if r.YearStatus == "closed" {
			return errYearClosed
		}
		if !canRemovePoints(p, r.AwardedBy) {
			return errNotYourPoints
		}
		if err := q.HpDelete(ctx, sqlc.HpDeleteParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "house_points", "activities.houses.remove", id, &r.BranchID, nil, nil, m)
	})
}
