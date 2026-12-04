package httpx

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
)

type createReq struct {
	Name        string `json:"name" validate:"required,min=2,max=50"`
	AmountMinor int64  `json:"amount_minor" validate:"gte=0"`
}

func TestDecodeAndValidate(t *testing.T) {
	cases := []struct {
		name     string
		body     string
		wantOK   bool
		wantCode string
		status   int
	}{
		{"valid", `{"name":"Tuition","amount_minor":1000}`, true, "", 0},
		{"unknown field", `{"name":"Tuition","x":1}`, false, "malformed_json", 400},
		{"empty", ``, false, "empty_body", 400},
		{"invalid", `{"name":"T","amount_minor":-5}`, false, "validation_failed", 422},
		{"two objects", `{"name":"Tuition"}{"name":"x"}`, false, "malformed_json", 400},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			var dst createReq
			ok := DecodeAndValidate(rec, req, &dst)
			require.Equal(t, tc.wantOK, ok)
			if tc.wantOK {
				return
			}
			require.Equal(t, tc.status, rec.Code)
			require.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
			var p Problem
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &p))
			require.Equal(t, tc.wantCode, p.Code)
			if tc.wantCode == "validation_failed" {
				fields := map[string]bool{}
				for _, f := range p.Errors {
					fields[f.Field] = true
				}
				require.True(t, fields["name"])
				require.True(t, fields["amount_minor"])
			}
		})
	}
}

func TestErrorHidesInternalDetails(t *testing.T) {
	rec := httptest.NewRecorder()
	Error(rec, httptest.NewRequest(http.MethodGet, "/", nil), apperr.Internal(errFake("pq: secret sql")))
	require.Equal(t, 500, rec.Code)
	require.NotContains(t, rec.Body.String(), "secret sql")
}

type errFake string

func (e errFake) Error() string { return string(e) }

func TestCursorRoundTrip(t *testing.T) {
	c := Cursor{ID: [16]byte{1, 2, 3}}
	req := httptest.NewRequest(http.MethodGet, "/?limit=500&cursor="+c.Encode(), nil)
	p, err := ParsePage(req)
	require.NoError(t, err)
	require.Equal(t, MaxLimit, p.Limit)
	require.Equal(t, c.ID, p.Cursor.ID)
}
