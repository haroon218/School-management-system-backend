// Package httpx contains HTTP helpers: JSON responses, RFC 9457 problems, decoding and middleware.
package httpx

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5/middleware"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
)

// Envelope wraps every successful response body.
type Envelope struct {
	Data any       `json:"data"`
	Meta *ListMeta `json:"meta,omitempty"`
}

// ListMeta carries pagination info for list responses.
type ListMeta struct {
	NextCursor string `json:"next_cursor,omitempty"`
	HasMore    bool   `json:"has_more"`
	Limit      int    `json:"limit,omitempty"`
	Page       int    `json:"page,omitempty"`
	PageSize   int    `json:"page_size,omitempty"`
	Total      *int64 `json:"total,omitempty"`
}

// Problem is an RFC 9457 problem details body.
type Problem struct {
	Type      string              `json:"type"`
	Title     string              `json:"title"`
	Status    int                 `json:"status"`
	Code      string              `json:"code"`
	Detail    string              `json:"detail,omitempty"`
	RequestID string              `json:"request_id,omitempty"`
	Errors    []apperr.FieldError `json:"errors,omitempty"`
}

const problemTypeBase = "https://docs.school-saas.app/errors/"

// JSON writes data wrapped in {"data": ...}.
func JSON(w http.ResponseWriter, status int, data any) {
	write(w, status, "application/json", Envelope{Data: data})
}

// List writes a list response with pagination meta.
func List(w http.ResponseWriter, data any, meta ListMeta) {
	write(w, http.StatusOK, "application/json", Envelope{Data: data, Meta: &meta})
}

// NoContent writes 204.
func NoContent(w http.ResponseWriter) { w.WriteHeader(http.StatusNoContent) }

// Error maps any error to a problem+json response and logs internal errors.
func Error(w http.ResponseWriter, r *http.Request, err error) {
	e := apperr.As(err)
	status := e.Status()
	reqID := middleware.GetReqID(r.Context())
	if status >= 500 {
		slog.ErrorContext(r.Context(), "request failed", "err", err, "request_id", reqID, "path", r.URL.Path)
	}
	write(w, status, "application/problem+json", Problem{
		Type:      problemTypeBase + e.Code,
		Title:     http.StatusText(status),
		Status:    status,
		Code:      e.Code,
		Detail:    e.Message,
		RequestID: reqID,
		Errors:    e.Fields,
	})
}

func write(w http.ResponseWriter, status int, contentType string, body any) {
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		slog.Error("encode response", "err", err)
	}
}
