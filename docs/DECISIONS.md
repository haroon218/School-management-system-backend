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
