package students

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Year-end promotion wizard (M04, D041): move a class's active students into the next academic year
// (promote or detain) or end their schooling (graduate or leave), all in one transaction.

const maxPromotionItems = 500

var (
	errPromoYears  = apperr.Rule("promotion_years", "Promote from one academic year into a later, open year of the same branch.")
	errPromoBranch = apperr.ForbiddenCode("branch_scope", "You can only promote students of your own branches.")
)

// PromoYear is a year in the wizard.
type PromoYear struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Status    string    `json:"status"`
	StartDate string    `json:"start_date"`
	EndDate   string    `json:"end_date"`
}

// PromoClass is a class with its progress.
type PromoClass struct {
	ID          uuid.UUID  `json:"id"`
	Name        string     `json:"name"`
	NextClassID *uuid.UUID `json:"next_class_id"` // nil = the last class (students graduate)
	Active      int32      `json:"active"`        // still active in the from-year
	Placed      int32      `json:"placed"`        // of those, already placed in the to-year
	Done        int32      `json:"done"`          // promoted, detained, graduated or left
}

// PromoSection is a to-year section with its seats.
type PromoSection struct {
	ID       uuid.UUID `json:"id"`
	ClassID  uuid.UUID `json:"class_id"`
	Name     string    `json:"name"`
	Capacity *int32    `json:"capacity"`
	Enrolled int32     `json:"enrolled"`
}

// PromoOverview is the wizard's first screen.
type PromoOverview struct {
	FromYear PromoYear      `json:"from_year"`
	ToYear   PromoYear      `json:"to_year"`
	Classes  []PromoClass   `json:"classes"`
	Sections []PromoSection `json:"sections"`
}

// PromoStudent is an active student of the class being promoted.
type PromoStudent struct {
	EnrollmentID  uuid.UUID  `json:"enrollment_id"`
	StudentID     uuid.UUID  `json:"student_id"`
	FullName      string     `json:"full_name"`
	AdmissionNo   string     `json:"admission_no"`
	SectionID     *uuid.UUID `json:"section_id"`
	SectionName   string     `json:"section_name"`
	RollNo        string     `json:"roll_no"`
	PlacedIn      string     `json:"placed_in"` // class already holding them in the to-year ("" = none)
	AlreadyPlaced bool       `json:"already_placed"`
}

type promoYears struct{ from, to sqlc.PromoYearRow }

// years loads and checks the from/to pair: same branch, to-year later and not closed.
func (s *Service) promoYears(ctx context.Context, q *sqlc.Queries, p *auth.Principal, fromID, toID uuid.UUID) (promoYears, error) {
	var y promoYears
	var err error
	if y.from, err = q.PromoYear(ctx, sqlc.PromoYearParams{TenantID: p.TenantID, ID: fromID}); database.IsNoRows(err) {
		return y, fieldErr("from_year_id", "exists", "Academic year not found.")
	} else if err != nil {
		return y, err
	}
	if y.to, err = q.PromoYear(ctx, sqlc.PromoYearParams{TenantID: p.TenantID, ID: toID}); database.IsNoRows(err) {
		return y, fieldErr("to_year_id", "exists", "Academic year not found.")
	} else if err != nil {
		return y, err
	}
	if !p.CanAccessBranch(y.from.BranchID) {
		return y, errPromoBranch
	}
	if y.from.BranchID != y.to.BranchID || !y.to.StartDate.Time.After(y.from.StartDate.Time) || y.to.Status == "closed" {
		return y, errPromoYears
	}
	return y, nil
}

func toPromoYear(y sqlc.PromoYearRow) PromoYear {
	return PromoYear{ID: y.ID, Name: y.Name, Status: y.Status, StartDate: y.StartDate.Time.Format(time.DateOnly),
		EndDate: y.EndDate.Time.Format(time.DateOnly)}
}

// PromotionOverview lists the branch's classes with progress and the to-year's sections.
func (s *Service) PromotionOverview(ctx context.Context, p *auth.Principal, fromID, toID uuid.UUID) (PromoOverview, error) {
	var out PromoOverview
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		y, err := s.promoYears(ctx, q, p, fromID, toID)
		if err != nil {
			return err
		}
		out.FromYear, out.ToYear = toPromoYear(y.from), toPromoYear(y.to)
		classes, err := q.PromoClasses(ctx, sqlc.PromoClassesParams{TenantID: p.TenantID, BranchID: y.from.BranchID, FromYearID: fromID, ToYearID: toID})
		if err != nil {
			return err
		}
		out.Classes = make([]PromoClass, len(classes))
		for i, c := range classes {
			out.Classes[i] = PromoClass{ID: c.ID, Name: c.Name, Active: c.Active, Placed: c.Placed, Done: c.Done}
			if i+1 < len(classes) {
				next := classes[i+1].ID
				out.Classes[i].NextClassID = &next
			}
		}
		secs, err := q.PromoSections(ctx, sqlc.PromoSectionsParams{TenantID: p.TenantID, AcademicYearID: toID})
		if err != nil {
			return err
		}
		out.Sections = make([]PromoSection, len(secs))
		for i, sc := range secs {
			out.Sections[i] = PromoSection{ID: sc.ID, ClassID: sc.ClassID, Name: sc.Name, Capacity: sc.Capacity, Enrolled: sc.Enrolled}
		}
		return nil
	})
	return out, err
}

// PromotionRoster lists the active students of a class in the from-year.
func (s *Service) PromotionRoster(ctx context.Context, p *auth.Principal, fromID, toID, classID uuid.UUID) ([]PromoStudent, error) {
	out := []PromoStudent{}
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		if _, err := s.promoYears(ctx, q, p, fromID, toID); err != nil {
			return err
		}
		rows, err := q.PromoRoster(ctx, sqlc.PromoRosterParams{TenantID: p.TenantID, FromYearID: fromID, ToYearID: toID, ClassID: classID})
		for _, r := range rows {
			out = append(out, PromoStudent{EnrollmentID: r.EnrollmentID, StudentID: r.StudentID, FullName: r.FullName,
				AdmissionNo: r.AdmissionNo, SectionID: r.SectionID, SectionName: r.SectionName, RollNo: r.RollNo,
				PlacedIn: r.NextClassName, AlreadyPlaced: r.NextEnrollmentID != nil})
		}
		return err
	})
	return out, err
}

type promotionItem struct {
	EnrollmentID uuid.UUID  `json:"enrollment_id"`
	Action       string     `json:"action"` // promote | detain | graduate | leave
	ClassID      *uuid.UUID `json:"class_id"`
	SectionID    *uuid.UUID `json:"section_id"`
	RollNo       *string    `json:"roll_no"`
}

type promotionRequest struct {
	FromYearID  uuid.UUID       `json:"from_year_id"`
	ToYearID    uuid.UUID       `json:"to_year_id"`
	LeaveReason *string         `json:"leave_reason"`
	Items       []promotionItem `json:"items"`
}

// PromotionResult counts what was done.
type PromotionResult struct {
	Promoted  int `json:"promoted"`
	Detained  int `json:"detained"`
	Graduated int `json:"graduated"`
	Left      int `json:"left"`
}

func rowErr(name, msg string) error {
	return apperr.Validation([]apperr.FieldError{{Field: "items", Code: "row", Message: name + ": " + msg}})
}

// ApplyPromotion applies the decisions for a batch of from-year enrollments in one transaction.
// promote/detain: a new active enrollment in the to-year (detain defaults to the same class) and the old one
// is marked promoted/detained. graduate/leave: the old enrollment ends (graduated/left) and the student
// becomes alumni/left.
func (s *Service) ApplyPromotion(ctx context.Context, p *auth.Principal, in promotionRequest, m audit.Meta) (PromotionResult, error) {
	var res PromotionResult
	if len(in.Items) == 0 || len(in.Items) > maxPromotionItems {
		return res, fieldErr("items", "length", fmt.Sprintf("Send between 1 and %d students.", maxPromotionItems))
	}
	ids := make([]uuid.UUID, 0, len(in.Items))
	for _, it := range in.Items {
		if !slices.Contains([]string{"promote", "detain", "graduate", "leave"}, it.Action) {
			return res, fieldErr("items", "action", "Each student needs promote, detain, graduate or leave.")
		}
		if slices.Contains(ids, it.EnrollmentID) {
			return res, fieldErr("items", "duplicate", "A student appears twice.")
		}
		ids = append(ids, it.EnrollmentID)
	}
	reason := trimPtr(in.LeaveReason)
	if reason != nil && utf8.RuneCountInString(*reason) > 500 {
		return res, fieldErr("leave_reason", "length", "Keep the reason under 500 characters.")
	}
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		y, err := s.promoYears(ctx, q, p, in.FromYearID, in.ToYearID)
		if err != nil {
			return err
		}
		rows, err := q.PromoEnrollments(ctx, sqlc.PromoEnrollmentsParams{TenantID: p.TenantID, Ids: ids})
		if err != nil {
			return err
		}
		today := s.localToday(ctx, q, p.TenantID)
		start := y.to.StartDate.Time
		for _, it := range in.Items {
			i := slices.IndexFunc(rows, func(r sqlc.PromoEnrollmentsRow) bool { return r.ID == it.EnrollmentID })
			if i < 0 || rows[i].AcademicYearID != in.FromYearID {
				return fieldErr("items", "exists", "A student isn't enrolled in the from-year.")
			}
			e := rows[i]
			if e.Status != "active" {
				return rowErr(e.FullName, "already "+e.Status+" this year.")
			}
			status := map[string]string{"promote": "promoted", "detain": "detained", "graduate": "graduated", "leave": "left"}[it.Action]
			leftOn := today
			if it.Action == "promote" || it.Action == "detain" {
				classID := e.ClassID
				if it.ClassID != nil {
					classID = *it.ClassID
				}
				if it.Action == "promote" && it.ClassID == nil {
					return rowErr(e.FullName, "pick the class to promote into.")
				}
				pl := placement{yearID: in.ToYearID, classID: classID, sectionID: it.SectionID, rollNo: trimPtr(it.RollNo), on: start}
				if pl.rollNo != nil && pl.sectionID == nil {
					return rowErr(e.FullName, "a roll number needs a section.")
				}
				if err := s.enroll(ctx, q, p, e.StudentID, e.BranchID, pl); err != nil {
					if ae := apperr.As(err); ae != nil {
						msg := ae.Message
						if len(ae.Fields) > 0 {
							msg = ae.Fields[0].Message
						}
						if msg != "" {
							msg = strings.ToLower(msg[:1]) + msg[1:]
						}
						return rowErr(e.FullName, strings.TrimSuffix(msg, "."))
					}
					return err
				}
				leftOn = y.from.EndDate.Time
				if start.Before(leftOn) {
					leftOn = start
				}
			}
			var why *string
			if it.Action == "leave" {
				why = reason
			}
			if err := q.PromoCloseEnrollment(ctx, sqlc.PromoCloseEnrollmentParams{TenantID: p.TenantID, ID: e.ID, Status: status,
				LeftOn: pgDate(leftOn), LeaveReason: why, UpdatedBy: &p.UserID}); err != nil {
				return err
			}
			switch it.Action {
			case "promote":
				res.Promoted++
			case "detain":
				res.Detained++
			case "graduate", "leave":
				st := map[string]string{"graduate": "alumni", "leave": "left"}[it.Action]
				if err := q.PromoSetStudentStatus(ctx, sqlc.PromoSetStudentStatusParams{TenantID: p.TenantID, ID: e.StudentID, Status: st, UpdatedBy: &p.UserID}); err != nil {
					return err
				}
				if it.Action == "graduate" {
					res.Graduated++
				} else {
					res.Left++
				}
			}
			if err := s.audit(ctx, tx, p, "students.promotion."+it.Action, "student", e.StudentID, &e.BranchID,
				map[string]any{"enrollment_id": e.ID, "status": "active"},
				map[string]any{"status": status, "to_year_id": in.ToYearID, "class_id": it.ClassID, "section_id": it.SectionID}, m); err != nil {
				return err
			}
		}
		return nil
	})
	return res, err
}
