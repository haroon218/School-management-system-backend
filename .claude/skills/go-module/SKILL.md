---
name: go-module
description: Build or extend a backend business module (e.g. fees, students, iam) end to end — migration, sqlc queries, repository, service, handler, routes, permissions, tests, OpenAPI. Use whenever implementing a backlog item from docs/PROGRESS.md or adding endpoints.
---

# Build a Go module

Work in this order. Read only the doc sections named, to save tokens.

## 0. Scope
- Read `docs/PROGRESS.md` (backlog item), then `docs/product/MODULES.md` → `## Mxx` and `docs/DATABASE.md` → `## Mxx`.
- Write down the use cases (e.g. "create fee head", "list fee heads") and the permission each one needs.

## 1. Schema
- If the tables don't exist yet, run the `/db-migration` skill first.

## 2. Permissions
- **Append** any missing codes to the end of `internal/core/rbac/catalog.go`. Never insert in the middle.
- Add them to the right system role templates in `internal/core/rbac/templates.go` (they are synced to `permissions` at startup; `templates_test.go` validates them).

## 3. Queries → `internal/db/queries/<module>.sql`
```sql
-- name: CreateFeeHead :one
INSERT INTO fee_heads (id, tenant_id, name, code, frequency, created_by)
VALUES (@id, @tenant_id, @name, @code, @frequency, @created_by)
RETURNING id, name, code, frequency, created_at;

-- name: ListFeeHeads :many
SELECT id, name, code, frequency, created_at FROM fee_heads
WHERE tenant_id = @tenant_id AND deleted_at IS NULL
  AND (sqlc.narg(q)::text IS NULL OR name ILIKE '%' || sqlc.narg(q) || '%')
  AND (sqlc.narg(cursor_ts)::timestamptz IS NULL OR (created_at, id) < (sqlc.narg(cursor_ts), sqlc.narg(cursor_id)::uuid))
ORDER BY created_at DESC, id DESC
LIMIT @lim;
```
Then run `make sqlc`. Fetch `limit+1` rows to work out `has_more`.

## 4. Files in `internal/modules/<module>/`
| File | Contents |
|---|---|
| `model.go` | Domain structs and status constants |
| `dto.go` | `CreateXRequest` with `json` + `validate` tags; `XResponse` |
| `repository.go` | `type repository struct{}`; methods take `pgx.Tx`, call `sqlc.New(tx)`, map errors (`database.IsNoRows` → `apperr.NotFound`, `IsUniqueViolation` → `apperr.Conflict`) |
| `service.go` | `type Service struct{ db *pgxpool.Pool; repo *repository; clock clock.Clock }`. Each use case runs `database.WithTenantTx(ctx, db, p.TenantID, …)`, checks data scope (`p.CanAccessBranch`), enforces rules, writes the audit log |
| `handler.go` | Thin: `httpx.DecodeAndValidate` → service → `httpx.JSON` / `httpx.List` / `httpx.Error` |
| `module.go` | `func New(d deps.Deps) *Module` and `Routes(r chi.Router)` with `auth.Require(httpx.Error, "perm")` on **every** route |

Route template:
```go
func (m *Module) Routes(r chi.Router) {
    r.Route("/fee-heads", func(r chi.Router) {
        r.With(auth.Require(httpx.Error, "fees.setup.view")).Get("/", m.h.list)
        r.With(auth.Require(httpx.Error, "fees.setup.manage")).Post("/", m.h.create)
        r.With(auth.Require(httpx.Error, "fees.setup.manage")).Patch("/{id}", m.h.update)
    })
}
```
Register the module in `internal/app/app.go → modules()`. Modules import `internal/core/deps` (never `internal/app`, which would be an import cycle).

## 5. Tests (required)
- `service_test.go`: table-driven tests of the business rules using a fake clock (money/marks math must be at 100 %).
- `//go:build integration` test (uses `internal/testutil/testdb`; run with `TEST_DATABASE_ADMIN_URL=… make test-integration`): create two tenants, write as A, assert B cannot read it (RLS). See `internal/app/integration_test.go`.
- `handler_test.go` for permission-denied (403) and validation (422) paths.

## 6. Contract and docs
- Add the paths and schemas to `api/openapi.yaml`.
- `go vet ./... && go test -race ./...` must pass.
- Run `/session-handoff`.

## Checklist before done
- [ ] Every route has a permission · [ ] every query filters `tenant_id` · [ ] money is int64 minor
- [ ] Audit log on sensitive writes · [ ] list endpoints paginate (cursor) · [ ] OpenAPI updated · [ ] tests green
