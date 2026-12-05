package welfare

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
)

// Discipline and behaviour points (4.8, D066).

const (
	permDiscView   = "welfare.discipline.view"
	permDiscReport = "welfare.discipline.report"
	permDiscManage = "welfare.discipline.manage"
	permAward      = "welfare.behaviour.award"

	// maxAwardStudents is how many students one award may cover (a class).
	maxAwardStudents = 60
	// pointsUndoWindow is how long the giver may take points back without manage rights.
	pointsUndoWindow = 24 * time.Hour
	// familyPointsDays is how far back families see individual points (totals cover everything).
	familyPointsDays = 90
	summaryLen       = 140
)

var (
	errIncident        = apperr.NotFound("Incident")
	errAction          = apperr.NotFound("Action")
	errPoints          = apperr.NotFound("Points entry")
	errResolved        = apperr.Rule("incident_resolved", "Reopen the incident before changing it.")
	errAlreadyResolved = apperr.Rule("already_resolved", "The incident is already resolved.")
	errNotResolved     = apperr.Rule("not_resolved", "Only a resolved incident can be reopened.")
	errAlreadyNotified = apperr.Conflict("already_notified", "Guardians have already been told about this incident.")
	errNotifiedDelete  = apperr.Rule("incident_notified",
		"Guardians have been told about this incident, so it can't be deleted; resolve it instead.")
	errNotifyForbidden = apperr.ForbiddenCode("notify_not_allowed", "You can't tell guardians about incidents.")
	errPointsLocked    = apperr.ForbiddenCode("points_locked",
		"Only the person who gave these points can take them back, within a day.")
	errSuspensionDates = apperr.Rule("suspension_dates", "A suspension needs a start and an end date.")
	errDateOrder       = apperr.Rule("invalid_range", "The end date must be on or after the start date.")
	errBoardScope      = apperr.BadRequest("missing_class", "Choose a class or a section.")
)

// IncidentCategories and their labels (used in guardian notifications).
var IncidentCategories = map[string]string{
	"bullying": "Bullying", "fighting": "Fighting", "disruption": "Disrupting class", "disrespect": "Disrespect",
	"dishonesty": "Cheating or dishonesty", "truancy": "Truancy", "uniform": "Uniform", "property": "Damage to property",
	"devices": "Phones and devices", "other": "Other",
}

// Notifier tells guardians about an incident (Communication), adapted in internal/app.
type Notifier interface {
	IncidentReported(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, n IncidentNotice) error
}

// IncidentNotice is what guardians are told.
type IncidentNotice struct {
	StudentID  uuid.UUID
	IncidentID uuid.UUID
	Date       string // "Mon, 2 Jan 2006" in the school's time zone
	Category   string // label
	Severity   string
	Summary    string
}

// Action is a step taken over an incident.
type Action struct {
	ID          uuid.UUID `json:"id"`
	Action      string    `json:"action"`
	Details     string    `json:"details"`
	StartsOn    Date      `json:"starts_on"`
	EndsOn      Date      `json:"ends_on"`
	TakenByName string    `json:"taken_by_name,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

// Incident is a discipline incident.
type Incident struct {
	ID                 uuid.UUID  `json:"id"`
	BranchID           uuid.UUID  `json:"branch_id"`
	StudentID          uuid.UUID  `json:"student_id"`
	StudentName        string     `json:"student_name"`
	AdmissionNo        string     `json:"admission_no"`
	ClassName          string     `json:"class_name"`
	OccurredAt         time.Time  `json:"occurred_at"`
	Category           string     `json:"category"`
	Severity           string     `json:"severity"`
	Location           string     `json:"location"`
	Description        string     `json:"description"`
	Witnesses          string     `json:"witnesses,omitempty"`
	Status             string     `json:"status"`
	Resolution         string     `json:"resolution"`
	ResolvedAt         *time.Time `json:"resolved_at"`
	GuardianNotifiedAt *time.Time `json:"guardian_notified_at"`
	ReportedByName     string     `json:"reported_by_name,omitempty"`
	ActionCount        int32      `json:"action_count"`
	Actions            []Action   `json:"actions,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
	reportedBy         *uuid.UUID
}

// PointsEntry is merit (+) or demerit (−) points given to a student.
type PointsEntry struct {
	ID            uuid.UUID `json:"id"`
	StudentID     uuid.UUID `json:"student_id"`
	StudentName   string    `json:"student_name"`
	AdmissionNo   string    `json:"admission_no"`
	Points        int32     `json:"points"`
	Reason        string    `json:"reason"`
	AwardedOn     Date      `json:"awarded_on"`
	AwardedByName string    `json:"awarded_by_name,omitempty"`
	CanRemove     bool      `json:"can_remove"`
	CreatedAt     time.Time `json:"created_at"`
}

// Totals are a student's points.
type Totals struct {
	Merits   int32 `json:"merits"`
	Demerits int32 `json:"demerits"`
	Net      int32 `json:"net"`
}

// BoardRow is one student's points for a class or section.
type BoardRow struct {
	StudentID   uuid.UUID `json:"student_id"`
	Name        string    `json:"name"`
	AdmissionNo string    `json:"admission_no"`
	ClassName   string    `json:"class_name"`
	SectionName string    `json:"section_name"`
	Totals
}

// Behaviour is a student's discipline and points record.
type Behaviour struct {
	Student   StudentCard   `json:"student"`
	Totals    Totals        `json:"totals"`
	Points    []PointsEntry `json:"points"`
	Incidents []Incident    `json:"incidents"`
}

// AwardResult says how many students got points.
type AwardResult struct {
	Students int   `json:"students"`
	Points   int32 `json:"points"`
}

type incidentRequest struct {
	StudentID      string     `json:"student_id" validate:"required,uuid"`
	OccurredAt     *time.Time `json:"occurred_at"`
	Category       string     `json:"category" validate:"required,oneof=bullying fighting disruption disrespect dishonesty truancy uniform property devices other"`
	Severity       string     `json:"severity" validate:"required,oneof=minor moderate major"`
	Location       *string    `json:"location" validate:"omitempty,max=100"`
	Description    string     `json:"description" validate:"required,max=2000"`
	Witnesses      *string    `json:"witnesses" validate:"omitempty,max=500"`
	NotifyGuardian bool       `json:"notify_guardian"`
}

type actionRequest struct {
	Action   string  `json:"action" validate:"required,oneof=warning detention parent_meeting community_service suspension other"`
	Details  *string `json:"details" validate:"omitempty,max=1000"`
	StartsOn *string `json:"starts_on" validate:"omitempty,datetime=2006-01-02"`
	EndsOn   *string `json:"ends_on" validate:"omitempty,datetime=2006-01-02"`
}

type resolveRequest struct {
	Resolution string `json:"resolution" validate:"required,max=2000"`
}

type pointsRequest struct {
	StudentIDs []string `json:"student_ids" validate:"required,min=1,max=60,dive,uuid"`
	Points     int32    `json:"points" validate:"required,min=-10,max=10"`
	Reason     string   `json:"reason" validate:"required,max=200"`
	AwardedOn  *string  `json:"awarded_on" validate:"omitempty,datetime=2006-01-02"`
}

// IncidentFilter narrows the incident register.
type IncidentFilter struct {
	From, To  *time.Time
	StudentID *uuid.UUID
	Status    string
	Severity  string
	Category  string
	Q         string
}

// PointsFilter narrows the points log.
type PointsFilter struct {
	StudentID, ClassID, SectionID *uuid.UUID
	From, To                      *time.Time
}

// actionDates checks an action's dates: a suspension needs both, and the end can't come first.
func actionDates(action string, starts, ends *string) (*time.Time, *time.Time, error) {
	parse := func(s *string) *time.Time {
		if s == nil || *s == "" {
			return nil
		}
		t, _ := time.Parse(time.DateOnly, *s)
		return &t
	}
	from, to := parse(starts), parse(ends)
	if action == "suspension" && (from == nil || to == nil) {
		return nil, nil, errSuspensionDates
	}
	if to != nil && from == nil {
		from = to
	}
	if from != nil && to != nil && to.Before(*from) {
		return nil, nil, errDateOrder
	}
	return from, to, nil
}

// summary shortens a description for a notification.
func summary(s string) string {
	s = squeeze(s)
	if r := []rune(s); len(r) > summaryLen {
		return strings.TrimSpace(string(r[:summaryLen-1])) + "…"
	}
	return s
}

// uniqueIDs parses and de-duplicates student ids (validated as UUIDs already).
func uniqueIDs(in []string) []uuid.UUID {
	seen := map[uuid.UUID]bool{}
	out := make([]uuid.UUID, 0, len(in))
	for _, s := range in {
		id := uuid.MustParse(s)
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}
