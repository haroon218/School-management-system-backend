# Backend Architecture

## 1. Stack (decided — see `docs/DECISIONS.md` before changing)

| Concern | Choice | Why |
|---|---|---|
| Language | Go 1.26 (latest stable; `go.mod` pins the toolchain) | Fast, simple, single binary, great concurrency |
| HTTP router | `go-chi/chi/v5` | Uses `net/http` types, composable middleware, no magic |
| Database | PostgreSQL 17 | RLS for tenancy, jsonb, partitioning, strong constraints |
| DB driver / pool | `jackc/pgx/v5` + `pgxpool` | Fastest PG driver, native types |
| Queries | `sqlc` (SQL-first, generated type-safe Go) | No ORM overhead, SQL is reviewable, compile-time safety |
| Migrations | `pressly/goose/v3`, SQL files embedded in the binary | Up/down, embedded, simple |
| Background jobs | `riverqueue/river` (Postgres-backed) | Transactional enqueue, no extra infrastructure |
| Validation | `go-playground/validator/v10` | Struct tags, custom validators |
| Auth | JWT access tokens (`golang-jwt/jwt/v5`, EdDSA) + opaque rotating refresh tokens; `argon2id` passwords | Stateless reads, revocable sessions |
| Logging | `log/slog` (JSON in prod, text in dev) | Standard library, structured |
| Config | Environment variables → typed struct (`caarlos0/env/v11`) | 12-factor |
| IDs | UUIDv7 (`google/uuid`) | Time-ordered, safe to expose |
| Cache / rate limit | Redis (optional, Phase 2+) | Rate limiting, hot lookups, idempotency keys |
| Files | S3-compatible (MinIO locally) via pre-signed URLs | The API never streams large files |
| PDF | HTML templates rendered by headless Chromium (Gotenberg service) | Pixel-perfect report cards and challans |
| Observability | OpenTelemetry traces + Prometheus `/metrics` (Phase 2) | Standard |
| Tests | `testing` + `testify/require` + `testcontainers-go` (Postgres) | Real DB in integration tests |
| API contract | OpenAPI 3.1 at `api/openapi.yaml` | The frontend generates its types from it |

## 2. Style: modular monolith, layered inside each module

One deployable (`cmd/api`) plus one worker (`cmd/worker`, same codebase). Modules are separate packages with strict
boundaries, so any module can later be split into its own service.

```
.
├── cmd/
│   ├── api/main.go            # HTTP server entrypoint
│   └── worker/main.go         # River workers (Phase 1+)
├── internal/
│   ├── app/                   # composition root: builds deps, registers modules & routes
│   ├── core/                  # cross-cutting infrastructure (no business logic)
│   │   ├── config/            # env config struct + loader
│   │   ├── database/          # pgxpool, Tx helpers (WithTx, WithTenantTx), health
│   │   ├── httpx/             # server, middleware, JSON respond/decode, problem errors, pagination
│   │   ├── auth/              # JWT issue/verify, password hashing, context principal
│   │   ├── rbac/              # permission catalog, RequirePermission middleware
│   │   ├── tenant/            # tenant context helpers
│   │   ├── validate/          # validator singleton + error translation
│   │   ├── apperr/            # typed domain errors (NotFound, Conflict, Forbidden, Validation…)
│   │   └── logger/
│   ├── db/
│   │   ├── queries/<module>.sql   # sqlc input, one file per module
│   │   └── sqlc/                  # GENERATED — never edit by hand
│   └── modules/
│       ├── platform/  (M00)  ├── iam/ (M01)  ├── school/ (M02)  ├── academics/ (M03)
│       ├── students/ (M04)   ├── admissions/ ├── hr/            ├── fees/ (M07) …
│       └── <module>/
│           ├── module.go      # New(deps) *Module + Routes(r chi.Router) — the ONLY wiring point
│           ├── handler.go     # HTTP layer: decode → validate → call service → respond
│           ├── service.go     # business rules, transactions, authorization of data scope
│           ├── repository.go  # wraps sqlc queries, maps rows ↔ domain types
│           ├── model.go       # domain types
│           ├── dto.go         # request / response structs with json + validate tags
│           ├── jobs.go        # River job args + workers (optional)
│           └── *_test.go
├── migrations/                # goose SQL migrations, embedded (00001_init.sql …)
├── api/openapi.yaml           # API contract (kept in sync with handlers)
├── deploy/                    # docker-compose (pg, minio, mailpit, gotenberg), Dockerfile
├── docs/                      # all planning & standards docs
└── .claude/skills/            # Claude Code skills for this repo
```

### Dependency rules (enforced in review)
1. `handler → service → repository → sqlc`. A handler never touches the DB, and a repository never holds business rules.
2. `modules/*` may import `core/*` and `db/sqlc`. **A module must not import another module's internals.** Cross-module calls
   go through a small interface declared in the *consumer* module and satisfied by the provider's service, wired in `internal/app`.
3. `core/*` never imports `modules/*`.
4. Cross-module side effects (send a notification when an invoice is issued) go through the **transactional outbox** or River jobs that are
   enqueued in the same transaction. There are no synchronous fan-out calls in request paths.

## 3. Request lifecycle

```
Request
 → RequestID → RealIP → slog access log → Recoverer → CORS → SecureHeaders → Timeout(30s) → BodyLimit
 → [public routes]  /healthz /readyz /api/v1/auth/* /api/v1/public/*
 → Authenticate (Bearer JWT → Principal{UserID, TenantID, MembershipID, Permissions bitset, BranchIDs})
 → RequirePermission("fees.invoice.create")       (route level)
 → Handler: decode + validate DTO
 → Service: database.WithTenantTx(ctx, tenantID, fn)  → sets `SET LOCAL app.tenant_id`, so RLS applies
 → Repository (sqlc) → Postgres
 ← Response: JSON envelope or RFC 9457 problem+json
```

## 4. Multi-tenancy
- The tenant is resolved from the JWT `tid` claim. A user who belongs to several tenants picks one at login (`POST /auth/switch-tenant`).
- **Defence in depth:** (a) every sqlc query filters by `tenant_id = $1`, and (b) Postgres RLS policies use `app.tenant_id`, which is set per transaction.
  The app connects as role `sms_app` (not the table owner, so RLS is enforced). Migrations run as `sms_owner`.
- Global tables (`users`, `plans`, `tenants`, `permissions`) have no RLS and are reached only through dedicated platform or IAM services.
- Branch scope: the principal carries the allowed `BranchIDs`. Services must call `principal.CanAccessBranch(id)` when an entity is branch-scoped.

## 5. Authorization
- The permission catalog is defined in code (`internal/core/rbac/catalog.go`) and synced into the `permissions` table at startup.
- Roles are data (per tenant). Each permission gets an index, so the role → permission set is packed into a bitset embedded in the JWT (`perm` claim, base64).
  After a role change, a `perm_version` bump on the membership invalidates old tokens on their next refresh.
- **Data-scope rules** (teacher → own sections, guardian → own wards) live in the service layer, never only in the UI.

## 6. Transactions, consistency and concurrency
- One transaction per use case (`service` method). Use `database.WithTenantTx`.
- Gap-free numbering (invoice/receipt/admission) uses `number_sequences` updated via `UPDATE … RETURNING` in the same tx.
- Optimistic locking (`version` column) on invoices, marks and timetables. A conflict returns `409 version_conflict`.
- Idempotency: `POST` endpoints that create money movements accept an `Idempotency-Key` header (stored for 24 h).
- Money arithmetic uses `int64` minor units. Percentages are computed with integer math and banker's rounding helpers in `core/money`.

## 7. Background jobs (River)
Bulk invoice generation, result computation, payroll compute, notification fan-out, imports, report exports, PDF generation,
materialized-view refresh. Jobs are enqueued **inside** the business transaction (`river.InsertTx`) and are idempotent by unique args.
Progress is exposed through the `background_tasks` table, which the UI polls or receives over SSE.

## 8. Performance guidelines
- Keyset (cursor) pagination for large lists; offset is allowed only for small admin lists (≤ 10k rows).
- Select only needed columns. Never `SELECT *` in sqlc queries for list endpoints.
- Avoid N+1 queries: batch-load with `= ANY($1::uuid[])`.
- Indexes: every FK column, plus `(tenant_id, <filter cols>)`. Check `EXPLAIN ANALYZE` for any new list query on a big table.
- Pool tuning: `max_conns = 4 × CPU`. Use statement timeouts (`SET LOCAL statement_timeout`) on report queries.
- Gzip responses > 1 KB. ETag on reference data (classes, subjects, fee heads).
- Dashboards use pre-aggregated materialized views refreshed by jobs, never live scans of the fact tables.

## 9. Security checklist (every endpoint)
- [ ] Route has `RequirePermission`, or is explicitly public
- [ ] Service enforces data scope (branch / own wards / own sections)
- [ ] Input validated (lengths, enums, ranges). Unknown JSON fields are rejected
- [ ] Tenant-scoped query plus RLS
- [ ] Audit log written for sensitive mutations
- [ ] No PII in logs (use the `logger.Redact` helpers)
- [ ] Rate limits on auth and public endpoints

## 10. Environments and running locally
`deploy/docker-compose.yml` runs Postgres 17, MinIO, Mailpit, Gotenberg and Redis. `make dev` starts the API with live reload (air).
See `README.md` for commands.
