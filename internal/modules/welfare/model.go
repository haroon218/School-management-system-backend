// Package welfare is student welfare (M21): health (4.7, D065).
package welfare

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
)

const (
	permHealthView   = "welfare.health.view"
	permHealthManage = "welfare.health.manage"
	permInfirmary    = "welfare.infirmary.record"
	permStudentView  = "students.student.view"

	maxListItems = 20
	maxItemLen   = 100
	// clockSkew is how far ahead of the server clock a typed time may be.
	clockSkew = 5 * time.Minute
	// familyVisitDays is how far back families see infirmary visits.
	familyVisitDays = 90
)

var (
	errStudent       = apperr.NotFound("Student")
	errVisit         = apperr.NotFound("Infirmary visit")
	errVaccination   = apperr.NotFound("Vaccination")
	errNotActive     = apperr.Rule("student_not_active", "Only current students can be seen at the infirmary.")
	errFuture        = apperr.Rule("future_time", "The time can't be in the future.")
	errNotInformed   = apperr.Rule("guardian_not_informed", "Inform a guardian before sending a student home.")
	errDuplicateDose = apperr.Conflict("duplicate_vaccination", "This dose is already recorded.")
	errFutureDate    = apperr.Rule("future_date", "The date can't be in the future.")
)

func fieldErr(field, code, msg string) error {
	return apperr.Validation([]apperr.FieldError{{Field: field, Code: code, Message: msg}})
}

func trimPtr(s *string) *string {
	if s == nil {
		return nil
	}
	t := strings.TrimSpace(*s)
	if t == "" {
		return nil
	}
	return &t
}

func squeeze(s string) string { return strings.Join(strings.Fields(s), " ") }

// cleanList trims, squeezes and de-duplicates (case-insensitively) a list such as allergies.
func cleanList(field string, in []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, v := range in {
		v = squeeze(v)
		if v == "" || seen[strings.ToLower(v)] {
			continue
		}
		if len([]rune(v)) > maxItemLen {
			return nil, fieldErr(field, "max", "Keep each entry under 100 characters.")
		}
		seen[strings.ToLower(v)] = true
		out = append(out, v)
	}
	if len(out) > maxListItems {
		return nil, fieldErr(field, "max", "List at most 20 entries.")
	}
	return out, nil
}

// Date is a calendar date serialised as YYYY-MM-DD.
type Date struct{ time.Time }

// MarshalJSON writes YYYY-MM-DD or null.
func (d Date) MarshalJSON() ([]byte, error) {
	if d.IsZero() {
		return []byte("null"), nil
	}
	return json.Marshal(d.Format(time.DateOnly))
}

// StudentCard is who the health record belongs to.
type StudentCard struct {
	ID           uuid.UUID `json:"id"`
	Name         string    `json:"name"`
	AdmissionNo  string    `json:"admission_no"`
	ClassName    string    `json:"class_name"`
	BloodGroup   string    `json:"blood_group"`
	MedicalNotes string    `json:"medical_notes"`
}

// Health is a student's medical profile with vaccinations and recent infirmary visits.
type Health struct {
	Student        StudentCard   `json:"student"`
	Allergies      []string      `json:"allergies"`
	Conditions     []string      `json:"conditions"`
	Medications    string        `json:"medications"`
	DietaryNotes   string        `json:"dietary_notes"`
	DoctorName     string        `json:"doctor_name"`
	DoctorPhone    string        `json:"doctor_phone"`
	EmergencyNotes string        `json:"emergency_notes"`
	UpdatedAt      *time.Time    `json:"updated_at"`
	Vaccinations   []Vaccination `json:"vaccinations"`
	Visits         []Visit       `json:"visits"`
}

// Alert is what staff must know at a glance (shown on the student profile).
type Alert struct {
	HasAlert    bool     `json:"has_alert"`
	Allergies   []string `json:"allergies"`
	Conditions  []string `json:"conditions"`
	Medications string   `json:"medications"`
}

// AlertRow is a student with allergies or conditions, for a class or section list.
type AlertRow struct {
	StudentID   uuid.UUID `json:"student_id"`
	Name        string    `json:"name"`
	AdmissionNo string    `json:"admission_no"`
	ClassName   string    `json:"class_name"`
	SectionName string    `json:"section_name"`
	Allergies   []string  `json:"allergies"`
	Conditions  []string  `json:"conditions"`
	Medications string    `json:"medications"`
}

// Vaccination is one dose given.
type Vaccination struct {
	ID      uuid.UUID `json:"id"`
	Vaccine string    `json:"vaccine"`
	Dose    string    `json:"dose"`
	GivenOn Date      `json:"given_on"`
	Notes   string    `json:"notes"`
}

// Visit is a trip to the infirmary.
type Visit struct {
	ID               uuid.UUID `json:"id"`
	BranchID         uuid.UUID `json:"branch_id"`
	StudentID        uuid.UUID `json:"student_id"`
	StudentName      string    `json:"student_name"`
	AdmissionNo      string    `json:"admission_no"`
	HasAlert         bool      `json:"has_alert"`
	VisitedAt        time.Time `json:"visited_at"`
	Complaint        string    `json:"complaint"`
	TemperatureDC    *int32    `json:"temperature_dc"`
	Treatment        string    `json:"treatment"`
	MedicationGiven  string    `json:"medication_given"`
	Outcome          string    `json:"outcome"`
	GuardianInformed bool      `json:"guardian_informed"`
	Notes            string    `json:"notes,omitempty"`
	AttendedByName   string    `json:"attended_by_name,omitempty"`
}

type profileRequest struct {
	Allergies      []string `json:"allergies" validate:"max=50"`
	Conditions     []string `json:"conditions" validate:"max=50"`
	Medications    *string  `json:"medications" validate:"omitempty,max=1000"`
	DietaryNotes   *string  `json:"dietary_notes" validate:"omitempty,max=1000"`
	DoctorName     *string  `json:"doctor_name" validate:"omitempty,max=100"`
	DoctorPhone    *string  `json:"doctor_phone" validate:"omitempty,max=30"`
	EmergencyNotes *string  `json:"emergency_notes" validate:"omitempty,max=1000"`
}

type vaccinationRequest struct {
	Vaccine string  `json:"vaccine" validate:"required,max=100"`
	Dose    string  `json:"dose" validate:"max=30"`
	GivenOn string  `json:"given_on" validate:"required,datetime=2006-01-02"`
	Notes   *string `json:"notes" validate:"omitempty,max=500"`
}

type visitRequest struct {
	StudentID        string     `json:"student_id" validate:"required,uuid"`
	VisitedAt        *time.Time `json:"visited_at"`
	Complaint        string     `json:"complaint" validate:"required,max=500"`
	TemperatureDC    *int32     `json:"temperature_dc" validate:"omitempty,min=300,max=450"`
	Treatment        *string    `json:"treatment" validate:"omitempty,max=1000"`
	MedicationGiven  *string    `json:"medication_given" validate:"omitempty,max=500"`
	Outcome          string     `json:"outcome" validate:"omitempty,oneof=returned_to_class rested sent_home referred"`
	GuardianInformed bool       `json:"guardian_informed"`
	Notes            *string    `json:"notes" validate:"omitempty,max=1000"`
}

// VisitFilter narrows the infirmary log.
type VisitFilter struct {
	Date      *time.Time
	StudentID *uuid.UUID
	Outcome   string
	Q         string
}

func dayBounds(day time.Time, loc *time.Location) (time.Time, time.Time) {
	start := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, loc)
	return start, start.AddDate(0, 0, 1)
}

// visitDecision checks how a visit ends: a student is sent home only once a guardian knows.
func visitDecision(outcome string, informed bool) (string, error) {
	if outcome == "" {
		outcome = "returned_to_class"
	}
	if outcome == "sent_home" && !informed {
		return outcome, errNotInformed
	}
	return outcome, nil
}
