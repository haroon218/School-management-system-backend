// Package students implements M04 Students & Guardians: profiles, guardians (many-to-many), enrollments.
package students

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/customfields"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Numbers issues admission numbers (School Setup's sequences, wired in internal/app).
type Numbers interface {
	NextNumber(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, kind string, branchID *uuid.UUID) (string, error)
}

// Date is a calendar date serialised as YYYY-MM-DD (null when zero).
type Date struct{ time.Time }

// MarshalJSON writes YYYY-MM-DD or null.
func (d Date) MarshalJSON() ([]byte, error) {
	if d.IsZero() {
		return []byte("null"), nil
	}
	return json.Marshal(d.Format(time.DateOnly))
}

func fromPG(d pgtype.Date) Date {
	if !d.Valid {
		return Date{}
	}
	return Date{d.Time}
}

func pgDate(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }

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

func parseDate(field, s string) (time.Time, error) {
	t, err := time.Parse(time.DateOnly, strings.TrimSpace(s))
	if err != nil {
		return t, fieldErr(field, "date", "Use YYYY-MM-DD.")
	}
	return t, nil
}

func optUUID(field string, s *string) (*uuid.UUID, error) {
	if s == nil || *s == "" {
		return nil, nil
	}
	id, err := uuid.Parse(*s)
	if err != nil {
		return nil, fieldErr(field, "uuid", "Must be a UUID.")
	}
	return &id, nil
}

// object returns raw if it is a JSON object, def when empty/null, or an error.
func object(field string, raw json.RawMessage, def string) ([]byte, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return []byte(def), nil
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return nil, fieldErr(field, "object", field+" must be an object.")
	}
	return raw, nil
}

// customValues validates a request's custom_fields against the school's definitions for the entity (D093) and
// merges them onto the stored values. "Required" is enforced when creating with a custom_fields object (forms);
// imports and clients that send none are not blocked by fields added later.
func customValues(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, entity string, current []byte, patch json.RawMessage) ([]byte, error) {
	defs, err := customfields.Load(ctx, q, tenantID, entity)
	if err != nil {
		return nil, err
	}
	creating := current == nil && len(patch) > 0
	out, errs := customfields.Apply(defs, current, patch, creating)
	if len(errs) > 0 {
		return nil, apperr.Validation(errs)
	}
	return out, nil
}

// escapeLike escapes LIKE wildcards in user search input.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(strings.TrimSpace(s))
}
