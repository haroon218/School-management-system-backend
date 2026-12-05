package admissions

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Applicant updates the family is told about (by email / SMS, through Communication).
const (
	NoticeReceived      = "received"
	NoticeTestScheduled = "test_scheduled"
	NoticeAccepted      = "accepted"
	NoticeWaitlisted    = "waitlisted"
	NoticeRejected      = "rejected"
)

// ApplicantNotice is one update for an applicant's guardian. Ref de-duplicates (the same update is sent once).
type ApplicantNotice struct {
	Kind  string
	Ref   string
	Name  string
	Email string
	Phone string
	Vars  map[string]string
}

// Notifier tells applicants' families about their application, inside the caller's transaction (wired in
// internal/app). Nil means no notifications.
type Notifier interface {
	NotifyApplicant(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, n ApplicantNotice) error
}

// notifyChange sends the update a change made, if any: a new or moved test, or a new decision.
func (s *Service) notifyChange(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, tenantID uuid.UUID, before, after Application) error {
	switch {
	case after.TestAt != nil && (before.TestAt == nil || !before.TestAt.Equal(*after.TestAt)):
		return s.notifyApplicant(ctx, tx, q, tenantID, NoticeTestScheduled, after, after.TestAt.UTC().Format(time.RFC3339))
	case after.Status != before.Status &&
		(after.Status == NoticeAccepted || after.Status == NoticeWaitlisted || after.Status == NoticeRejected):
		return s.notifyApplicant(ctx, tx, q, tenantID, after.Status, after, "")
	}
	return nil
}

func (s *Service) notifyApplicant(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, tenantID uuid.UUID, kind string, a Application, ref string) error {
	if s.notify == nil {
		return nil
	}
	tz, err := q.AdmTenantZone(ctx, tenantID)
	if err != nil {
		return err
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc = time.UTC
	}
	vars := map[string]string{
		"applicant.name": a.FirstName + " " + a.LastName, "application.number": a.ApplicationNo,
		"class.name": a.ClassName, "branch.name": a.BranchName, "year.name": a.YearName,
		"test.date": "", "test.venue": "", "offer.expires_on": "", "decision.note": "",
	}
	if a.TestAt != nil {
		vars["test.date"] = a.TestAt.In(loc).Format("Mon 2 Jan 2006, 3:04 PM")
	}
	if a.TestVenue != nil {
		vars["test.venue"] = *a.TestVenue
	}
	if a.OfferExpiresOn != nil {
		if d, err := time.Parse(time.DateOnly, *a.OfferExpiresOn); err == nil {
			vars["offer.expires_on"] = d.Format("2 Jan 2006")
		}
	}
	if a.DecisionNote != nil {
		vars["decision.note"] = *a.DecisionNote
	}
	n := ApplicantNotice{Kind: kind, Ref: a.ID.String() + "/" + kind, Name: a.GuardianName, Phone: a.GuardianPhone, Vars: vars}
	if ref != "" {
		n.Ref += "/" + ref
	}
	if a.GuardianEmail != nil {
		n.Email = *a.GuardianEmail
	}
	return s.notify.NotifyApplicant(ctx, tx, tenantID, n)
}
