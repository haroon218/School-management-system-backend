//go:build integration

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/clock"
	"github.com/haroon218/school-management-system-backend/internal/core/config"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/jobs"
	"github.com/haroon218/school-management-system-backend/internal/core/mailer"
	"github.com/haroon218/school-management-system-backend/internal/core/pdf"
	"github.com/haroon218/school-management-system-backend/internal/core/sms"
	"github.com/haroon218/school-management-system-backend/internal/core/storage"
	"github.com/haroon218/school-management-system-backend/internal/testutil/testdb"
)

type testAPI struct {
	t     *testing.T
	srv   http.Handler
	db    *testdb.DB
	mail  *captureMailer
	store *storage.Memory
	sms   *sms.Fake
}

// captureMailer records sent emails so tests can follow links (invites, resets).
type captureMailer struct {
	mu   sync.Mutex
	msgs []mailer.Message
}

func (c *captureMailer) Send(_ context.Context, m mailer.Message) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.msgs = append(c.msgs, m)
	return nil
}

// lastToken returns the token=… value from the newest email to `to`.
func (c *captureMailer) lastToken(t *testing.T, to string) string {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := len(c.msgs) - 1; i >= 0; i-- {
		if c.msgs[i].To == to {
			if m := tokenRe.FindStringSubmatch(c.msgs[i].Text); m != nil {
				return m[1]
			}
		}
	}
	t.Fatalf("no email with a token sent to %s", to)
	return ""
}

var tokenRe = regexp.MustCompile(`token=([A-Za-z0-9_-]+)`)

func newTestAPI(t *testing.T) *testAPI {
	db := testdb.New(t)
	t.Setenv("DATABASE_URL", db.AppURL)
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	tokens, err := auth.NewTokenManager(cfg.JWTIssuer, cfg.AccessTokenTTL, "")
	if err != nil {
		t.Fatal(err)
	}
	mail := &captureMailer{}
	smsFake := &sms.Fake{}
	q := jobs.New(db.Pool, log)
	q.PollInterval = 50 * time.Millisecond
	store := storage.NewMemory()
	d := deps.Deps{Cfg: cfg, Log: log, DB: db.Pool, Tokens: tokens, Clock: clock.System{}, Mailer: mail, Jobs: q, Storage: store, PDF: pdf.Fake{}, SMS: smsFake}
	mods, err := modules(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = q.Stop(ctx)
	})
	return &testAPI{t: t, srv: NewRouter(d, mods), db: db, mail: mail, store: store, sms: smsFake}
}

// do sends a request and decodes {"data": ...} into out (if non-nil). Returns the recorder.
func (a *testAPI) do(method, path, token string, body any, out any) *httptest.ResponseRecorder {
	a.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequestWithContext(a.t.Context(), method, "/api/v1"+path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	a.srv.ServeHTTP(rec, req)
	if out != nil && rec.Code < 300 {
		env := struct{ Data any }{Data: out}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			a.t.Fatalf("decode %s %s: %v", method, path, err)
		}
	}
	return rec
}

func (a *testAPI) signup(slug, email string) (token string, tenantID uuid.UUID) {
	a.t.Helper()
	var res struct {
		AccessToken string `json:"access_token"`
		Tenant      struct{ ID uuid.UUID }
	}
	rec := a.do("POST", "/public/signup", "", map[string]any{
		"school_name": "School " + slug, "slug": slug, "owner_name": "Owner " + slug, "email": email,
		"password": "correct-horse-1", "country": "PK", "currency": "PKR", "timezone": "Asia/Karachi",
	}, &res)
	if rec.Code != http.StatusCreated {
		a.t.Fatalf("signup %s: %d %s", slug, rec.Code, rec.Body)
	}
	return res.AccessToken, res.Tenant.ID
}

func TestSignupLoginAndTenantIsolation(t *testing.T) {
	api := newTestAPI(t)
	ctx := context.Background()

	tokA, tenantA := api.signup("school-a", "a@example.com")
	_, tenantB := api.signup("school-b", "b@example.com")

	// /me is scoped to the caller's tenant.
	var me struct {
		Tenant      struct{ ID uuid.UUID }
		Tenants     []struct{ ID uuid.UUID }
		Permissions []string
		Branches    []struct{ ID uuid.UUID }
		Years       []struct {
			StartDate string `json:"start_date"`
			EndDate   string `json:"end_date"`
		} `json:"academic_years"`
	}
	if rec := api.do("GET", "/me", tokA, nil, &me); rec.Code != http.StatusOK {
		t.Fatalf("/me: %d %s", rec.Code, rec.Body)
	}
	if me.Tenant.ID != tenantA || len(me.Tenants) != 1 || len(me.Branches) != 1 || len(me.Permissions) == 0 ||
		len(me.Years) != 1 || len(me.Years[0].StartDate) != 10 || me.Years[0].EndDate <= me.Years[0].StartDate {
		t.Fatalf("unexpected /me: %+v", me)
	}

	// Login works with the new credentials; wrong tenant slug is refused.
	if rec := api.do("POST", "/auth/login", "", map[string]string{"login": "A@example.com", "password": "correct-horse-1"}, nil); rec.Code != http.StatusOK {
		t.Fatalf("login: %d %s", rec.Code, rec.Body)
	}
	if rec := api.do("POST", "/auth/login", "", map[string]string{"login": "a@example.com", "password": "correct-horse-1", "tenant_slug": "school-b"}, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("login into foreign tenant: want 403, got %d", rec.Code)
	}
	if rec := api.do("POST", "/auth/switch-tenant", tokA, map[string]string{"tenant_id": tenantB.String()}, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("switch into foreign tenant: want 403, got %d", rec.Code)
	}

	// RLS: each tenant sees only its own rows; no tenant set → nothing.
	count := func(tenant uuid.UUID, table string) (n int) {
		err := database.WithTenantTx(ctx, api.db.Pool, tenant, func(ctx context.Context, tx pgx.Tx) error {
			return tx.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&n)
		})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, table := range []string{"branches", "academic_years", "roles", "role_permissions", "user_roles", "tenant_memberships", "subscriptions", "number_sequences", "audit_logs"} {
		a, b := count(tenantA, table), count(tenantB, table)
		if a == 0 || a != b {
			t.Errorf("%s: tenant A sees %d rows, tenant B sees %d (want equal, non-zero)", table, a, b)
		}
		var none int
		_ = database.WithTx(ctx, api.db.Pool, func(ctx context.Context, tx pgx.Tx) error {
			return tx.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&none)
		})
		if none != 0 {
			t.Errorf("%s: %d rows visible without a tenant", table, none)
		}
	}

	// Cross-tenant write is rejected by the RLS WITH CHECK clause.
	err := database.WithTenantTx(ctx, api.db.Pool, tenantA, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "INSERT INTO branches (id, tenant_id, name, code) VALUES ($1, $2, 'Evil', 'EVIL')", uuid.Must(uuid.NewV7()), tenantB)
		return err
	})
	if err == nil {
		t.Fatal("cross-tenant insert succeeded; RLS is not enforced")
	}
}

func TestRefreshRotationAndReuse(t *testing.T) {
	api := newTestAPI(t)
	api.signup("school-r", "r@example.com")

	login := func() string {
		var res struct {
			RefreshToken string `json:"refresh_token"`
		}
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"login":"r@example.com","password":"correct-horse-1"}`))
		req.Header.Set(auth.ClientTypeHeader, "mobile")
		rec := httptest.NewRecorder()
		api.srv.ServeHTTP(rec, req)
		env := struct{ Data any }{Data: &res}
		_ = json.Unmarshal(rec.Body.Bytes(), &env)
		return res.RefreshToken
	}
	refresh := func(token string) (int, string) {
		var res struct {
			RefreshToken string `json:"refresh_token"`
		}
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/auth/refresh", bytes.NewBufferString(`{"refresh_token":"`+token+`"}`))
		req.Header.Set(auth.ClientTypeHeader, "mobile")
		rec := httptest.NewRecorder()
		api.srv.ServeHTTP(rec, req)
		env := struct{ Data any }{Data: &res}
		_ = json.Unmarshal(rec.Body.Bytes(), &env)
		return rec.Code, res.RefreshToken
	}

	first := login()
	code, second := refresh(first)
	if code != http.StatusOK || second == "" || second == first {
		t.Fatalf("rotation failed: %d", code)
	}
	if code, _ := refresh(first); code != http.StatusUnauthorized {
		t.Fatalf("reusing a rotated token: want 401, got %d", code)
	}
	if code, _ := refresh(second); code != http.StatusUnauthorized {
		t.Fatalf("after reuse the whole family must be revoked: want 401, got %d", code)
	}
}
