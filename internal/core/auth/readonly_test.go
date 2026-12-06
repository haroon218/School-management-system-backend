package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestReadOnlyGuard(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	h := ReadOnlyGuard(func(w http.ResponseWriter, _ *http.Request, err error) {
		if !errors.Is(err, ErrReadOnly) && !errors.Is(err, ErrImpersonationReadOnly) {
			t.Fatalf("err: %v", err)
		}
		w.WriteHeader(http.StatusForbidden)
	}, "/api/v1/auth/")(ok)

	run := func(method, path string, p *Principal) int {
		r := httptest.NewRequestWithContext(WithPrincipal(context.Background(), p), method, path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec.Code
	}
	ro, rw := &Principal{ReadOnly: true}, &Principal{}
	imp := &Principal{ReadOnly: true, Impersonator: &Impersonator{Name: "Pat"}}
	for _, c := range []struct {
		method, path string
		p            *Principal
		want         int
	}{
		{"GET", "/api/v1/students", ro, 204},
		{"POST", "/api/v1/students", ro, 403},
		{"DELETE", "/api/v1/students/x", ro, 403},
		{"POST", "/api/v1/auth/switch-tenant", ro, 204},
		{"POST", "/api/v1/students", rw, 204},
		{"GET", "/api/v1/students", imp, 204},
		{"POST", "/api/v1/auth/switch-tenant", imp, 403},
		{"POST", ImpersonationEndPath, imp, 204},
	} {
		if got := run(c.method, c.path, c.p); got != c.want {
			t.Errorf("%s %s ro=%v: got %d want %d", c.method, c.path, c.p.ReadOnly, got, c.want)
		}
	}
}

func TestReadOnlyClaimRoundTrip(t *testing.T) {
	m, err := NewTokenManager("test", time.Minute, "")
	if err != nil {
		t.Fatal(err)
	}
	tok, _, err := m.Issue(&Principal{UserID: uuid.Must(uuid.NewV7()), ReadOnly: true}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.Verify(tok)
	if err != nil || !p.ReadOnly {
		t.Fatalf("round trip: %+v %v", p, err)
	}
}

func TestImpersonationClaimRoundTrip(t *testing.T) {
	m, err := NewTokenManager("test", time.Minute, "")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Second)
	sid := uuid.Must(uuid.NewV7())
	until := now.Add(30 * time.Minute)
	tok, exp, err := m.IssueUntil(&Principal{UserID: uuid.Must(uuid.NewV7()),
		Impersonator: &Impersonator{SessionID: sid, Name: "Pat Platform"}}, now, until)
	if err != nil || !exp.Equal(until) {
		t.Fatalf("issue: %v %v", exp, err)
	}
	p, err := m.Verify(tok)
	if err != nil || !p.ReadOnly || p.Impersonator == nil || p.Impersonator.SessionID != sid ||
		p.Impersonator.Name != "Pat Platform" || !p.Impersonator.Until.Equal(until) {
		t.Fatalf("round trip: %+v %v", p, err)
	}
}
