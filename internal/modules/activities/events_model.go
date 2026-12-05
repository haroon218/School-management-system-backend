package activities

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
)

// School events (4.10a, D068).

const (
	permEvents = "activities.events.manage"

	ownerEventPhoto = "event_photo"
	maxEventDays    = 31
	maxSections     = 50
)

var (
	errEvent           = apperr.NotFound("Event")
	errParticipant     = apperr.NotFound("Participant")
	errExpense         = apperr.NotFound("Expense")
	errPhoto           = apperr.NotFound("Photo")
	errNotOrganiser    = apperr.ForbiddenCode("not_organiser", "You can only manage events you organise.")
	errEventCancelled  = apperr.Rule("event_cancelled", "The event is cancelled; reopen it first.")
	errEventDone       = apperr.Rule("event_completed", "The event has already taken place.")
	errEventHasRecords = apperr.Rule("event_has_records", "The event has participants, spending or photos, so cancel it instead.")
	errNoConsent       = apperr.Rule("consent_not_required", "This event doesn't ask for consent.")
	errNothingPending  = apperr.Rule("nothing_pending", "Nobody is waiting to give consent.")
	errConsentClosed   = apperr.Rule("consent_closed", "Consent can no longer be changed for this event.")
	errAlreadyIn       = apperr.Conflict("already_participant", "Already taking part in the event.")
	errNoParticipants  = fieldErr("student_ids", "required", "Choose students, sections or staff to add.")
	errOrganiser       = apperr.Rule("invalid_organiser", "Choose a current staff member of the branch to organise it.")
	errStaff           = apperr.Rule("invalid_employee", "Choose current staff members of the branch.")
	errPhotoFile       = fieldErr("file_id", "not_ready", "Upload the photo first.")
	errPhotoUsed       = apperr.Conflict("photo_exists", "This photo is already in the gallery.")
)

// EventTypes are the kinds of event.
var EventTypes = []string{"sports_day", "cultural", "trip", "competition", "ceremony", "meeting", "other"}

// Notifier tells guardians that an event needs their consent (Communication, adapted in internal/app).
type Notifier interface {
	ConsentRequested(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, n ConsentNotice) error
}

// ConsentNotice asks the guardians of the students for consent to an event.
type ConsentNotice struct {
	EventID    uuid.UUID
	Ref        string
	Title      string
	When       string
	Venue      string
	Due        string
	Note       string
	StudentIDs []uuid.UUID
}

// Files is what events need from Files (adapted in internal/app).
type Files interface {
	UploadFor(ctx context.Context, tenantID, uploader uuid.UUID, ownerType, fileName, mime string, size int64) (Upload, error)
	CompleteInTx(ctx context.Context, tx pgx.Tx, tenantID, id uuid.UUID, ownerType string, uploader uuid.UUID) error
	Link(ctx context.Context, tenantID, id uuid.UUID, ownerType string) (Link, error)
}

// Upload is a signed upload for a pending photo.
type Upload struct {
	FileID    uuid.UUID         `json:"file_id"`
	FileName  string            `json:"file_name"`
	Method    string            `json:"method"`
	URL       string            `json:"url"`
	Headers   map[string]string `json:"headers,omitempty"`
	ExpiresAt time.Time         `json:"expires_at"`
}

// Link is a short-lived download of a photo.
type Link struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

// ConsentCounts summarises guardian answers.
type ConsentCounts struct {
	Given    int32 `json:"given"`
	Declined int32 `json:"declined"`
	Pending  int32 `json:"pending"`
}

// Event is a school event.
type Event struct {
	ID                  uuid.UUID     `json:"id"`
	BranchID            uuid.UUID     `json:"branch_id"`
	AcademicYearID      uuid.UUID     `json:"academic_year_id"`
	YearName            string        `json:"year_name"`
	Title               string        `json:"title"`
	Type                string        `json:"type"`
	Description         string        `json:"description"`
	Venue               string        `json:"venue"`
	StartsAt            time.Time     `json:"starts_at"`
	EndsAt              time.Time     `json:"ends_at"`
	OrganiserEmployeeID *uuid.UUID    `json:"organiser_employee_id"`
	OrganiserName       string        `json:"organiser_name"`
	BudgetMinor         *int64        `json:"budget_minor"`
	SpentMinor          int64         `json:"spent_minor"`
	OverBudget          bool          `json:"over_budget"`
	RequiresConsent     bool          `json:"requires_consent"`
	ConsentNote         string        `json:"consent_note"`
	ConsentDue          Date          `json:"consent_due"`
	ConsentRequestedAt  *time.Time    `json:"consent_requested_at"`
	Consent             ConsentCounts `json:"consent"`
	Status              string        `json:"status"`
	StudentCount        int32         `json:"student_count"`
	StaffCount          int32         `json:"staff_count"`
	PhotoCount          int32         `json:"photo_count"`
	CanManage           bool          `json:"can_manage"`
	CreatedAt           time.Time     `json:"created_at"`
	organiserUserID     *uuid.UUID
}

// Participant is a student or staff member taking part in an event.
type Participant struct {
	ID            uuid.UUID  `json:"id"`
	Kind          string     `json:"kind"` // student | staff
	StudentID     *uuid.UUID `json:"student_id"`
	EmployeeID    *uuid.UUID `json:"employee_id"`
	Name          string     `json:"name"`
	Code          string     `json:"code"`
	Detail        string     `json:"detail"`
	Role          string     `json:"role"`
	ConsentStatus *string    `json:"consent_status"`
	ConsentAt     *time.Time `json:"consent_at"`
	ConsentNote   string     `json:"consent_note"`
	ConsentByName string     `json:"consent_by_name"`
}

// Expense is money spent on an event.
type Expense struct {
	ID            uuid.UUID `json:"id"`
	Description   string    `json:"description"`
	AmountMinor   int64     `json:"amount_minor"`
	SpentOn       Date      `json:"spent_on"`
	CreatedByName string    `json:"created_by_name"`
	CreatedAt     time.Time `json:"created_at"`
}

// Photo is a picture in an event's gallery (url signed for a short while).
type Photo struct {
	ID        uuid.UUID  `json:"id"`
	FileID    uuid.UUID  `json:"file_id"`
	Caption   string     `json:"caption"`
	Shared    bool       `json:"shared"`
	URL       string     `json:"url"`
	ExpiresAt *time.Time `json:"expires_at"`
	CreatedAt time.Time  `json:"created_at"`
}

// AddResult says how many participants an add created.
type AddResult struct {
	Added   int `json:"added"`
	Skipped int `json:"skipped"` // already taking part
}

// MyEvent is an event a family's child takes part in.
type MyEvent struct {
	ID              uuid.UUID `json:"id"`
	Title           string    `json:"title"`
	Type            string    `json:"type"`
	Description     string    `json:"description"`
	Venue           string    `json:"venue"`
	StartsAt        time.Time `json:"starts_at"`
	EndsAt          time.Time `json:"ends_at"`
	Status          string    `json:"status"`
	Role            string    `json:"role"`
	RequiresConsent bool      `json:"requires_consent"`
	ConsentNote     string    `json:"consent_note"`
	ConsentDue      Date      `json:"consent_due"`
	ConsentStatus   *string   `json:"consent_status"`
	MyNote          string    `json:"my_note"`
	CanAnswer       bool      `json:"can_answer"`
	PhotoCount      int32     `json:"photo_count"`
}

type eventRequest struct {
	BranchID            string    `json:"branch_id" validate:"omitempty,uuid"`
	AcademicYearID      string    `json:"academic_year_id" validate:"required,uuid"`
	Title               string    `json:"title" validate:"required,max=150"`
	Type                string    `json:"type" validate:"required,oneof=sports_day cultural trip competition ceremony meeting other"`
	Description         *string   `json:"description" validate:"omitempty,max=4000"`
	Venue               *string   `json:"venue" validate:"omitempty,max=150"`
	StartsAt            time.Time `json:"starts_at" validate:"required"`
	EndsAt              time.Time `json:"ends_at" validate:"required"`
	OrganiserEmployeeID *string   `json:"organiser_employee_id" validate:"omitempty,uuid"`
	BudgetMinor         *int64    `json:"budget_minor" validate:"omitempty,min=0,max=100000000000"`
	RequiresConsent     bool      `json:"requires_consent"`
	ConsentNote         *string   `json:"consent_note" validate:"omitempty,max=2000"`
	ConsentDue          *string   `json:"consent_due" validate:"omitempty,datetime=2006-01-02"`
}

type statusRequest struct {
	Status string `json:"status" validate:"required,oneof=planned completed cancelled"`
}

type participantsRequest struct {
	StudentIDs  []string `json:"student_ids" validate:"max=500,dive,uuid"`
	SectionIDs  []string `json:"section_ids" validate:"max=50,dive,uuid"`
	EmployeeIDs []string `json:"employee_ids" validate:"max=100,dive,uuid"`
	Role        *string  `json:"role" validate:"omitempty,max=50"`
}

type consentRequest struct {
	Status string  `json:"status" validate:"required,oneof=pending given declined"`
	Note   *string `json:"note" validate:"omitempty,max=500"`
}

type myConsentRequest struct {
	StudentID string  `json:"student_id" validate:"required,uuid"`
	Decision  string  `json:"decision" validate:"required,oneof=given declined"`
	Note      *string `json:"note" validate:"omitempty,max=500"`
}

type expenseRequest struct {
	Description string `json:"description" validate:"required,max=200"`
	AmountMinor int64  `json:"amount_minor" validate:"min=1,max=100000000000"`
	SpentOn     string `json:"spent_on" validate:"required,datetime=2006-01-02"`
}

type photoUploadRequest struct {
	FileName  string `json:"file_name" validate:"required,max=255"`
	Mime      string `json:"mime" validate:"required,oneof=image/jpeg image/png image/webp"`
	SizeBytes int64  `json:"size_bytes" validate:"required,min=1,max=5242880"`
}

type photoRequest struct {
	FileID  string  `json:"file_id" validate:"required,uuid"`
	Caption *string `json:"caption" validate:"omitempty,max=200"`
	Shared  *bool   `json:"shared"`
}

type photoUpdateRequest struct {
	Caption *string `json:"caption" validate:"omitempty,max=200"`
	Shared  bool    `json:"shared"`
}

// EventFilter narrows the event list.
type EventFilter struct {
	YearID       *uuid.UUID
	Type, Status string
	Q            string
	From, To     *time.Time
	Mine         bool
}
