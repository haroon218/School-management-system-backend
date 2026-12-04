package httpx

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/validate"
)

// Decode reads a JSON body into dst, rejecting unknown fields and trailing data.
func Decode(r *http.Request, dst any) error {
	if ct := r.Header.Get("Content-Type"); ct != "" && !strings.HasPrefix(ct, "application/json") {
		return apperr.BadRequest("unsupported_media_type", "Content-Type must be application/json.")
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		switch {
		case errors.Is(err, io.EOF):
			return apperr.BadRequest("empty_body", "Request body must not be empty.")
		case errors.As(err, &maxErr):
			return apperr.BadRequest("body_too_large", "Request body is too large.")
		default:
			return apperr.BadRequest("malformed_json", "Request body is not valid JSON: "+err.Error())
		}
	}
	if dec.More() {
		return apperr.BadRequest("malformed_json", "Request body must contain a single JSON object.")
	}
	return nil
}

// DecodeAndValidate decodes and validates dst. On failure it writes the error response and returns false.
func DecodeAndValidate(w http.ResponseWriter, r *http.Request, dst any) bool {
	if err := Decode(r, dst); err != nil {
		Error(w, r, err)
		return false
	}
	if err := validate.Struct(dst); err != nil {
		Error(w, r, err)
		return false
	}
	return true
}
