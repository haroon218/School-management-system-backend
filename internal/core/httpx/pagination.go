package httpx

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
)

const (
	DefaultLimit = 25
	MaxLimit     = 100
)

// Cursor is an opaque keyset position: (created_at, id).
type Cursor struct {
	T  time.Time `json:"t"`
	ID uuid.UUID `json:"i"`
}

// Encode returns the opaque string form of c.
func (c Cursor) Encode() string {
	b, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(b)
}

// PageParams are parsed keyset pagination params.
type PageParams struct {
	Limit  int
	Cursor *Cursor
}

// ParsePage reads ?limit= and ?cursor= from the query.
func ParsePage(r *http.Request) (PageParams, error) {
	p := PageParams{Limit: DefaultLimit}
	q := r.URL.Query()
	if s := q.Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 {
			return p, apperr.BadRequest("invalid_limit", "limit must be a positive integer.")
		}
		p.Limit = min(n, MaxLimit)
	}
	if s := q.Get("cursor"); s != "" {
		c, err := DecodeCursor(s)
		if err != nil {
			return p, err
		}
		p.Cursor = c
	}
	return p, nil
}

// DecodeCursor parses the opaque form written by Cursor.Encode.
func DecodeCursor(s string) (*Cursor, error) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, apperr.BadRequest("invalid_cursor", "cursor is invalid.")
	}
	var c Cursor
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, apperr.BadRequest("invalid_cursor", "cursor is invalid.")
	}
	return &c, nil
}
