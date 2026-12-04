# CLAUDE.md — School Management SaaS · Backend (Go)

Multi-tenant school ERP API. Go 1.26 · chi · PostgreSQL (RLS) · pgx · sqlc · goose · River.
Frontend lives in a separate repo: `haroon218/School-management-systenm-frontend` (Angular).

## Start every session like this (token-efficient)
1. Read `docs/PROGRESS.md` → find the **Next up** item. Do not read all docs.
2. Load only what the task needs:
   | Need | Read |
   |---|---|
   | What a module must do | `docs/product/MODULES.md` → only the `## Mxx` section |
   | Tables / columns | `docs/DATABASE.md` → only the `## Mxx` section |
   | Layering, folders, tenancy, auth | `docs/ARCHITECTURE.md` |
   | Code rules | `docs/STANDARDS.md` |
   | Endpoint shape, errors, pagination | `docs/API_CONVENTIONS.md` |
   | Why something was decided | `docs/DECISIONS.md` |
3. Use the skills: `/go-module` (build a module), `/db-migration` (new tables), `/session-handoff` (before you finish).

## Non-negotiable rules
- Layering: `handler → service → repository → sqlc`. No business logic in handlers, no SQL outside `internal/db/queries`.
- Modules never import each other. Cross-module calls use consumer-declared interfaces, wired in `internal/app`.
- Every tenant table: `tenant_id` + `SELECT setup_tenant_table('x')` (RLS + updated_at trigger). Tenant data access only via `database.WithTenantTx`.
- Every non-public route: `auth.Require(httpx.Error, "<perm>")`. New permissions are **appended** to `internal/core/rbac/catalog.go` (never reorder).
- Money = `int64` minor units (`*_minor`). Never float. Issued invoices are immutable.
- IDs = UUIDv7 generated in Go. Time from the injected `clock.Clock`.
- Errors = `apperr.*` → problem+json. Never leak internal errors.
- Never edit a merged migration. Never hand-edit `internal/db/sqlc/` (run `make sqlc`).
- Before committing: `go vet ./... && go test -race ./...` must pass. Update `docs/PROGRESS.md`.

## Commands
```
make compose-up        # postgres, redis, minio, mailpit, gotenberg
cp .env.example .env
make run               # API on :8080 (MIGRATE_ON_START=true applies migrations)
make test | make lint | make sqlc | make migrate-new name=fees_core
```

## Layout (short)
`cmd/api` · `internal/app` (wiring) · `internal/core/{config,deps,database,httpx,auth,rbac,apperr,validate,logger,clock}` ·
`internal/modules/<module>/{module,handler,service,repository,model,dto}.go` · `internal/db/{queries,sqlc}` · `migrations/` · `api/openapi.yaml`
