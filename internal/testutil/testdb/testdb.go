// Package testdb creates a throw-away, fully migrated PostgreSQL database for integration tests.
//
// Set TEST_DATABASE_ADMIN_URL to a superuser URL (e.g. postgres://postgres:postgres@localhost:5432/postgres).
// Tests are skipped when it is unset. Each call creates a database named sms_test_<random>, runs every
// migration as sms_owner, returns a pool for sms_app (so RLS is enforced exactly as in production),
// and drops the database when the test ends.
package testdb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/migrations"
)

// DB is a migrated test database.
type DB struct {
	Pool     *pgxpool.Pool // sms_app role (RLS enforced)
	AppURL   string
	OwnerURL string
}

// New creates the database or skips the test when TEST_DATABASE_ADMIN_URL is unset.
func New(t testing.TB) *DB {
	t.Helper()
	adminURL := os.Getenv("TEST_DATABASE_ADMIN_URL")
	if adminURL == "" {
		t.Skip("TEST_DATABASE_ADMIN_URL not set; skipping integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatalf("connect admin: %v", err)
	}
	defer func() { _ = admin.Close(ctx) }()

	// Roles are cluster-wide; create them once (same as deploy/initdb.sql).
	mustExec(t, admin, `DO $$ BEGIN
		IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'sms_owner') THEN CREATE ROLE sms_owner LOGIN PASSWORD 'sms_owner'; END IF;
		IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'sms_app')   THEN CREATE ROLE sms_app   LOGIN PASSWORD 'sms_app';   END IF;
	END $$`)

	name := "sms_test_" + randHex(6)
	mustExec(t, admin, "CREATE DATABASE "+name+" OWNER sms_owner")
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		c, err := pgx.Connect(ctx, adminURL)
		if err != nil {
			t.Logf("cleanup connect: %v", err)
			return
		}
		defer func() { _ = c.Close(ctx) }()
		if _, err := c.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)"); err != nil {
			t.Logf("drop test database: %v", err)
		}
	})

	dbAdmin, err := pgx.Connect(ctx, withDB(t, adminURL, name, "", ""))
	if err != nil {
		t.Fatalf("connect test db: %v", err)
	}
	for _, stmt := range []string{
		"GRANT CREATE, USAGE ON SCHEMA public TO sms_owner",
		"GRANT USAGE ON SCHEMA public TO sms_app",
		"ALTER DEFAULT PRIVILEGES FOR ROLE sms_owner IN SCHEMA public GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO sms_app",
		"ALTER DEFAULT PRIVILEGES FOR ROLE sms_owner IN SCHEMA public GRANT USAGE, SELECT ON SEQUENCES TO sms_app",
		"ALTER DEFAULT PRIVILEGES FOR ROLE sms_owner IN SCHEMA public GRANT EXECUTE ON FUNCTIONS TO sms_app",
	} {
		mustExec(t, dbAdmin, stmt)
	}
	_ = dbAdmin.Close(ctx)

	db := &DB{
		OwnerURL: withDB(t, adminURL, name, "sms_owner", "sms_owner"),
		AppURL:   withDB(t, adminURL, name, "sms_app", "sms_app"),
	}
	if err := migrations.Up(ctx, db.OwnerURL); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	db.Pool, err = database.NewPool(ctx, database.PoolConfig{URL: db.AppURL, MaxConns: 8, MinConns: 1, ConnLifetime: time.Minute})
	if err != nil {
		t.Fatalf("app pool: %v", err)
	}
	t.Cleanup(db.Pool.Close)
	return db
}

func mustExec(t testing.TB, c *pgx.Conn, sql string) {
	t.Helper()
	if _, err := c.Exec(context.Background(), sql); err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}

// withDB rewrites a URL's database (and optionally its credentials).
func withDB(t testing.TB, raw, db, user, pass string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}
	u.Path = "/" + db
	if user != "" {
		u.User = url.UserPassword(user, pass)
	}
	return u.String()
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
