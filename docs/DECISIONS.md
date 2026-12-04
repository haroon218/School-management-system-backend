# Architecture Decision Log

Short entries, newest at the bottom. Add one when you make a choice a future session might question.
Format: **ID · date · decision** — context → consequence.

- **D001 · 2026-12-04 · Modular monolith in Go.** A single team, and many modules share transactions (fees ↔ accounting) → one binary with strict module boundaries that can be split later.
- **D002 · 2026-12-04 · PostgreSQL with a shared schema + `tenant_id` + RLS.** This is cheap per tenant and scales to thousands of schools. RLS guards against a missed `WHERE`. The app role `sms_app` is not the table owner, so RLS is enforced. Migrations run as `sms_owner`.
- **D003 · 2026-12-04 · sqlc + pgx, no ORM.** SQL stays explicit and fast, and the generated code is type-safe. Trade-off: dynamic filters use the `sqlc.narg` pattern.
- **D004 · 2026-12-04 · goose with embedded SQL migrations.** They can run on start (`MIGRATE_ON_START`) or from the CLI.
- **D005 · 2026-12-04 · EdDSA JWT access tokens (15 min) + opaque rotating refresh tokens.** Permissions are embedded as a bitset (`perm` claim), so no DB hit is needed for authorization. The permission catalog is append-only to keep bit positions stable.
- **D006 · 2026-12-04 · Money as int64 minor units.** No floating-point errors. The currency is per tenant.
- **D007 · 2026-12-04 · UUIDv7 primary keys generated in Go.** They are time-ordered (index-friendly), and IDs are known before insert, which helps batch inserts and outbox events.
- **D008 · 2026-12-04 · River (Postgres) for background jobs.** Jobs can be enqueued in the same transaction as business writes, and no extra infrastructure is needed.
- **D009 · 2026-12-04 · RFC 9457 problem+json errors with a stable `code`.** The frontend maps `code` to i18n messages.
- **D010 · 2026-12-04 · Tenant = school organization, with Branch (campus) below it.** This supports school chains. Most academic data is branch- and academic-year-scoped.
- **D011 · 2026-12-04 · Integration tests use a real Postgres via `TEST_DATABASE_ADMIN_URL`, not testcontainers.** Docker isn't always available (cloud sessions); CI uses a `postgres:17` service. `internal/testutil/testdb` creates a random DB, migrates as `sms_owner` and returns an `sms_app` pool so RLS is exercised exactly as in production.
- **D012 · 2026-12-04 · `self_access` RLS policy on `tenant_memberships`.** Login must list a user's schools before any tenant is selected. A second permissive policy keyed on `app.user_id` (set with `database.SetUser`) allows SELECT of the caller's own rows only.
- **D013 · 2026-12-04 · Refresh tokens: opaque, SHA-256 hashed, rotated on every use, grouped in families.** Reusing a rotated token revokes the family (theft detection). Roles are re-read on every refresh, so permission changes apply within one access-token lifetime (15 min). Web = HttpOnly SameSite=Strict cookie on `/api/v1/auth`; mobile = body, opted in with `X-Client-Type: mobile`. Known trade-off: two browser tabs refreshing the same token at once can trip reuse detection (the frontend de-duplicates per tab; add a short grace window if it shows up in practice).
- **D014 · 2026-12-04 · Sign-up: one owner account per email (Phase 1).** An existing user joining another school goes through invites (1.5), not sign-up, to avoid taking over an account by re-registering.
- **D015 · 2026-12-04 · Client IP = `X-Forwarded-For` counted from the right by `TRUSTED_PROXY_HOPS` (default 0 = RemoteAddr).** chi's `RealIP` is deprecated as spoofable (it trusts the left-most entry / `X-Real-IP`), which would let clients dodge per-IP rate limits. Set the hop count to the number of our own proxies. Rate limits are in-memory per replica for now (Redis later).
- **D016 · 2026-12-04 · Modules talk through consumer-declared interfaces, adapted in `internal/app/wiring.go`.** Example: `platform.Identity` is implemented by `iam.Service` via `identityAdapter`; `platform` never imports `iam`.
- **D017 · 2026-12-04 · Anti-escalation "subset rule" for all access management.** You can only grant, remove, edit or suspend access that is a subset of your own permissions (and, if branch-scoped, inside your branches). One rule covers invites, role changes, role edits and suspensions, so a Principal can't create, demote or lock out an Owner. The Owner role is locked and a school always keeps ≥1 active owner.
- **D018 · 2026-12-04 · Invites reuse existing accounts.** One person = one `users` row across schools. Invite tokens are `auth_tokens(purpose=invite, meta.tenant_id)`, 7 days, single use; accepting a token for a new account requires setting a password. Custom role codes are `custom_<slug>` so they never collide with future system templates.

