package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/rbac"
)

func TestPasswordHashAndVerify(t *testing.T) {
	hash, err := HashPassword("S3cure!pass")
	require.NoError(t, err)
	require.Contains(t, hash, "$argon2id$")

	ok, err := VerifyPassword("S3cure!pass", hash)
	require.NoError(t, err)
	require.True(t, ok)

	ok, err = VerifyPassword("wrong", hash)
	require.NoError(t, err)
	require.False(t, ok)

	_, err = VerifyPassword("x", "not-a-hash")
	require.Error(t, err)
}

func TestTokenRoundTrip(t *testing.T) {
	m, err := NewTokenManager("test", 15*time.Minute, "")
	require.NoError(t, err)

	branch := uuid.Must(uuid.NewV7())
	in := &Principal{
		UserID:       uuid.Must(uuid.NewV7()),
		TenantID:     uuid.Must(uuid.NewV7()),
		MembershipID: uuid.Must(uuid.NewV7()),
		UserType:     "staff",
		BranchIDs:    []uuid.UUID{branch},
		Perms:        rbac.NewSet("fees.invoice.view", "students.student.view"),
	}
	tok, _, err := m.Issue(in, time.Now())
	require.NoError(t, err)

	out, err := m.Verify(tok)
	require.NoError(t, err)
	require.Equal(t, in.UserID, out.UserID)
	require.Equal(t, in.TenantID, out.TenantID)
	require.True(t, out.Can("fees.invoice.view"))
	require.False(t, out.Can("fees.invoice.create"))
	require.True(t, out.CanAccessBranch(branch))
	require.False(t, out.CanAccessBranch(uuid.Must(uuid.NewV7())))
}

func TestTokenExpired(t *testing.T) {
	m, err := NewTokenManager("test", time.Minute, "")
	require.NoError(t, err)
	tok, _, err := m.Issue(&Principal{UserID: uuid.Must(uuid.NewV7())}, time.Now().Add(-time.Hour))
	require.NoError(t, err)

	_, err = m.Verify(tok)
	require.Equal(t, "token_expired", apperr.As(err).Code)
}

func TestTokenFromOtherKeyRejected(t *testing.T) {
	a, _ := NewTokenManager("test", time.Minute, "")
	b, _ := NewTokenManager("test", time.Minute, "")
	tok, _, _ := a.Issue(&Principal{UserID: uuid.Must(uuid.NewV7())}, time.Now())
	_, err := b.Verify(tok)
	require.Equal(t, "invalid_token", apperr.As(err).Code)
}

func TestRequireMiddleware(t *testing.T) {
	var gotStatus int
	onErr := func(w http.ResponseWriter, _ *http.Request, err error) {
		gotStatus = apperr.As(err).Status()
		w.WriteHeader(gotStatus)
	}
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	h := Require(onErr, "fees.invoice.create")(ok)

	cases := []struct {
		name string
		p    *Principal
		want int
	}{
		{"anonymous", nil, http.StatusUnauthorized},
		{"missing permission", &Principal{Perms: rbac.NewSet("fees.invoice.view")}, http.StatusForbidden},
		{"has permission", &Principal{Perms: rbac.NewSet("fees.invoice.create")}, http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
			if tc.p != nil {
				req = req.WithContext(WithPrincipal(req.Context(), tc.p))
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			require.Equal(t, tc.want, rec.Code)
		})
	}
}

func TestRequireUnknownPermissionPanics(t *testing.T) {
	require.Panics(t, func() { Require(nil, "nope.nothing.view") })
}
