// Package apperr defines typed domain errors that the HTTP layer maps to problem+json responses.
package apperr

import (
	"errors"
	"fmt"
	"net/http"
)

// Kind classifies an error and determines its HTTP status.
type Kind int

// Error kinds.
const (
	KindInternal Kind = iota
	KindBadRequest
	KindUnauthenticated
	KindPaymentRequired
	KindForbidden
	KindNotFound
	KindConflict
	KindValidation
	KindRateLimited
	KindUnavailable
)

var statusByKind = map[Kind]int{
	KindInternal:        http.StatusInternalServerError,
	KindBadRequest:      http.StatusBadRequest,
	KindUnauthenticated: http.StatusUnauthorized,
	KindPaymentRequired: http.StatusPaymentRequired,
	KindForbidden:       http.StatusForbidden,
	KindNotFound:        http.StatusNotFound,
	KindConflict:        http.StatusConflict,
	KindValidation:      http.StatusUnprocessableEntity,
	KindRateLimited:     http.StatusTooManyRequests,
	KindUnavailable:     http.StatusServiceUnavailable,
}

// FieldError describes one invalid input field.
type FieldError struct {
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Error is a domain error with a stable machine-readable code.
type Error struct {
	Kind    Kind
	Code    string // stable snake_case code, e.g. "invoice_already_paid"
	Message string // safe, human-readable message
	Fields  []FieldError
	Err     error // wrapped cause (never sent to clients)
}

func (e *Error) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s: %s: %v", e.Code, e.Message, e.Err)
	}
	return e.Code + ": " + e.Message
}

func (e *Error) Unwrap() error { return e.Err }

// Status returns the HTTP status code for the error.
func (e *Error) Status() int { return statusByKind[e.Kind] }

// As extracts an *Error from err. Unknown errors become internal errors.
func As(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return &Error{Kind: KindInternal, Code: "internal_error", Message: "An unexpected error occurred.", Err: err}
}

// Constructors.

func NotFound(entity string) *Error {
	return &Error{Kind: KindNotFound, Code: "not_found", Message: entity + " not found."}
}

func Conflict(code, msg string) *Error { return &Error{Kind: KindConflict, Code: code, Message: msg} }

func BadRequest(code, msg string) *Error {
	return &Error{Kind: KindBadRequest, Code: code, Message: msg}
}

// Rule is a business-rule violation (422) with a specific code.
func Rule(code, msg string) *Error { return &Error{Kind: KindValidation, Code: code, Message: msg} }

func Validation(fields []FieldError) *Error {
	return &Error{Kind: KindValidation, Code: "validation_failed", Message: "One or more fields are invalid.", Fields: fields}
}

func Unauthenticated(code, msg string) *Error {
	return &Error{Kind: KindUnauthenticated, Code: code, Message: msg}
}

// Unavailable is a feature that can't work right now (e.g. not configured): 503.
func Unavailable(code, msg string) *Error {
	return &Error{Kind: KindUnavailable, Code: code, Message: msg}
}

func Forbidden() *Error {
	return &Error{Kind: KindForbidden, Code: "forbidden", Message: "You do not have permission to perform this action."}
}

func PlanLimit(resource string) *Error {
	return &Error{Kind: KindPaymentRequired, Code: "plan_limit_reached", Message: "Your plan limit for " + resource + " has been reached."}
}

func RateLimited() *Error {
	return &Error{Kind: KindRateLimited, Code: "rate_limited", Message: "Too many requests. Please slow down."}
}

func Internal(err error) *Error {
	return &Error{Kind: KindInternal, Code: "internal_error", Message: "An unexpected error occurred.", Err: err}
}

// ForbiddenCode is a 403 with a specific code (e.g. "no_membership", "tenant_suspended").
func ForbiddenCode(code, msg string) *Error {
	return &Error{Kind: KindForbidden, Code: code, Message: msg}
}
