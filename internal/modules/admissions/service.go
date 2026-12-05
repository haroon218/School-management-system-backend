// Package admissions implements M05 Admissions (2.6, D039): the enquiry pipeline with follow-ups, the online
// application form, applications with entrance tests and decisions, seat availability and enrolment.
package admissions

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/clock"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Numbers draws gap-free numbers from School Setup's sequences inside tx (kind "application").
type Numbers interface {
	NextNumber(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, kind string, branchID *uuid.UUID) (string, error)
}

// Students admits a student inside tx from a body shaped like POST /students; returns id and admission number.
type Students interface {
	AdmitInTx(ctx context.Context, tx pgx.Tx, p *auth.Principal, body []byte) (uuid.UUID, string, error)
}

// Service implements M05.
type Service struct {
	db       *pgxpool.Pool
	clock    clock.Clock
	numbers  Numbers
	students Students
	notify   Notifier
	files    Files
}

var (
	errEnquiry        = apperr.NotFound("Enquiry")
	errApplication    = apperr.NotFound("Application")
	errSchool         = apperr.NotFound("School")
	errBranchScope    = apperr.ForbiddenCode("branch_scope", "You can only work with admissions of your own branches.")
	errHasApplication = apperr.Conflict("enquiry_applied", "This enquiry already has an application.")
	errNotOpen        = apperr.Conflict("application_closed", "This application is already decided, enrolled or withdrawn.")
	errNotAccepted    = apperr.Conflict("not_accepted", "Only accepted applications can be enrolled.")
	errYearClosed     = apperr.Conflict("academic_year_closed", "That academic year is closed.")
	errFormClosed     = apperr.Conflict("admissions_closed", "Online applications are closed.")
	errClassFull      = apperr.Conflict("class_full", "No seats are left in this class; waitlist the applicant or accept anyway.")
)

func duplicateErr(no string) error {
	return apperr.Conflict("duplicate_application", "This child already has application "+no+" for this year.")
}

type fieldError struct{ field, code, msg string }

func validation(fe []fieldError) error {
	out := make([]apperr.FieldError, len(fe))
	for i, f := range fe {
		out[i] = apperr.FieldError{Field: f.field, Code: f.code, Message: f.msg}
	}
	return apperr.Validation(out)
}

func fieldErr(field, code, msg string) error { return validation([]fieldError{{field, code, msg}}) }

func newID() uuid.UUID { return uuid.Must(uuid.NewV7()) }

func (s *Service) tx(ctx context.Context, p *auth.Principal, fn func(context.Context, pgx.Tx, *sqlc.Queries) error) error {
	return database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		return fn(ctx, tx, sqlc.New(tx))
	})
}

func (s *Service) audit(ctx context.Context, tx pgx.Tx, p *auth.Principal, action, entity string, id uuid.UUID,
	branchID uuid.UUID, before, after any, m audit.Meta) error {
	var actor *uuid.UUID
	if p.UserID != uuid.Nil {
		actor = &p.UserID
	}
	return audit.Write(ctx, tx, audit.Entry{
		TenantID: p.TenantID, ActorID: actor, Action: action, EntityType: entity, EntityID: &id,
		BranchID: &branchID, Before: before, After: after,
	}, m)
}

func userPtr(p *auth.Principal) *uuid.UUID {
	if p.UserID == uuid.Nil {
		return nil
	}
	id := p.UserID
	return &id
}

// branchFilter turns the caller's branch scope into the list queries' filter (nil = every branch).
func branchFilter(p *auth.Principal) []uuid.UUID {
	if len(p.BranchIDs) == 0 {
		return nil
	}
	return p.BranchIDs
}

// today is the school's local date.
func (s *Service) today(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) time.Time {
	tz, err := q.AdmTenantZone(ctx, tenantID)
	if err != nil {
		tz = "UTC"
	}
	return clock.DateIn(s.clock.Now(), tz)
}

// clockDate is today's date in time zone tz.
func clockDate(s *Service, tz string) time.Time { return clock.DateIn(s.clock.Now(), tz) }

func pgDate(t *time.Time) pgtype.Date {
	if t == nil {
		return pgtype.Date{}
	}
	return pgtype.Date{Time: *t, Valid: true}
}

func datePtr(d pgtype.Date) *string {
	if !d.Valid {
		return nil
	}
	s := d.Time.Format(time.DateOnly)
	return &s
}

func parseDate(field string, v *string) (*time.Time, error) {
	if v == nil || strings.TrimSpace(*v) == "" {
		return nil, nil
	}
	t, err := time.Parse(time.DateOnly, strings.TrimSpace(*v))
	if err != nil {
		return nil, fieldErr(field, "date", "Use a date like 2026-04-01.")
	}
	return &t, nil
}

func trimPtr(v *string) *string {
	if v == nil {
		return nil
	}
	t := strings.TrimSpace(*v)
	if t == "" {
		return nil
	}
	return &t
}

func optUUID(field string, v *string) (*uuid.UUID, error) {
	if v == nil || *v == "" {
		return nil, nil
	}
	id, err := uuid.Parse(*v)
	if err != nil {
		return nil, fieldErr(field, "uuid", "Must be a UUID.")
	}
	return &id, nil
}

func rawOr(v json.RawMessage, def string) []byte {
	if len(v) == 0 || string(v) == "null" {
		return []byte(def)
	}
	return v
}

// classIn checks that classID is a class of branchID.
func classIn(ctx context.Context, q *sqlc.Queries, tenantID, branchID, classID uuid.UUID) (sqlc.AdmClassRow, error) {
	c, err := q.AdmClass(ctx, sqlc.AdmClassParams{TenantID: tenantID, ID: classID})
	if database.IsNoRows(err) || err == nil && c.BranchID != branchID {
		return c, fieldErr("class_id", "exists", "That class isn't in this branch.")
	}
	return c, err
}
