# Go Coding Standards

These rules are mandatory. Reviewers (human or Claude) reject code that breaks them.

## 1. General principles
- **SOLID, applied pragmatically:** small interfaces declared by the consumer; one reason to change per type; depend on interfaces at module boundaries only.
- **KISS / YAGNI:** no generic "base repository", no reflection-based magic, no premature abstraction. Three similar blocks are better than a wrong abstraction.
- **DRY for knowledge, not for lines:** a business rule lives in exactly one service function.
- Accept interfaces, return structs. Keep zero values useful.
- Errors are values: wrap with context (`fmt.Errorf("issue invoice %s: %w", id, err)`), and use domain errors from `core/apperr`.
- `context.Context` is the first parameter of every function that does I/O. Never store it in a struct.
- No global mutable state except the `slog` default logger and the validator singleton.

## 2. Formatting and tooling
- `gofmt` + `goimports` (local prefix = module path). `golangci-lint run` must pass (config in `.golangci.yml`).
- Enabled linters: govet, staticcheck, errcheck, revive, gosec, ineffassign, unused, bodyclose, sqlclosecheck, noctx, errorlint, gocritic, misspell, prealloc.
- `go test ./... -race` must pass before every commit.

## 3. Naming
| Thing | Convention | Example |
|---|---|---|
| Packages | short, lower, singular, no `util`/`common` | `fees`, `httpx` |
| Files | `snake_case.go` | `invoice_service.go` when a module grows |
| Exported types | nouns | `Invoice`, `FeeStructure` |
| Interfaces | behaviour (`-er`) or role | `InvoiceIssuer`, `StudentLookup` |
| Constructors | `New<Type>` | `NewService(repo, clock)` |
| Errors | `Err<Thing>` vars, or `apperr` constructors | `ErrInvoiceAlreadyPaid` |
| JSON fields | `snake_case` | `"admission_no"` |
| Routes | plural nouns, kebab-case | `/api/v1/fee-structures/{id}` |

## 4. Layer contracts

### Handler
```go
func (h *Handler) createFeeHead(w http.ResponseWriter, r *http.Request) {
    var req CreateFeeHeadRequest
    if !httpx.DecodeAndValidate(w, r, &req) { return }          // 400/422 handled inside
    out, err := h.svc.CreateFeeHead(r.Context(), auth.MustPrincipal(r.Context()), req)
    if err != nil { httpx.Error(w, r, err); return }             // maps apperr → problem+json
    httpx.JSON(w, http.StatusCreated, out)
}
```
- Handlers never contain business `if`s, never start transactions, and never call sqlc directly.

### Service
- Methods take `(ctx, principal, input)` and return `(output DTO or domain, error)`.
- They own transactions (`database.WithTenantTx`), invariants, data-scope checks, audit logging and job enqueueing.
- Time comes from an injected `clock.Clock`, never `time.Now()` directly (keeps tests deterministic).

### Repository
- A thin mapping over sqlc. Takes a `sqlc.DBTX`/`*sqlc.Queries` bound to the current tx.
- Translates `pgx.ErrNoRows` → `apperr.NotFound`, and unique violations (`23505`) → `apperr.Conflict` using the constraint name.

## 5. SQL (sqlc) rules
- One query file per module: `internal/db/queries/<module>.sql`. Name queries `-- name: ListInvoicesBySection :many`.
- Every tenant query has `tenant_id = @tenant_id` as its first predicate.
- Use named params (`@name`), `sqlc.narg` for optional filters, and `= ANY(@ids::uuid[])` for batches.
- List queries return explicit columns plus `LIMIT @limit` and a keyset `(created_at, id) < (@cursor_ts, @cursor_id)`.
- Generated code is committed. Run `make sqlc` after editing queries.

## 6. Migrations
- `migrations/NNNNN_<module>_<what>.sql` with `-- +goose Up` / `-- +goose Down`. Never edit a merged migration; add a new one.
- Every new tenant table gets: an RLS policy, an `updated_at` trigger, an index on `tenant_id` plus FKs, and a down migration.
- Use `CREATE INDEX CONCURRENTLY` (with `-- +goose NO TRANSACTION`) on big existing tables.

## 7. Errors and responses
- Domain errors: `apperr.NotFound("student")`, `apperr.Conflict("invoice_already_paid", msg)`, `apperr.Validation(fields)`,
  `apperr.Forbidden()`, `apperr.PlanLimit("students")`. `httpx.Error` maps them to status codes and problem types.
- Never leak internal errors or SQL to clients. Log them with `request_id` and return `500 internal_error`.

## 8. Testing
- **Unit:** service logic with fake repositories (hand-written fakes, no mocking frameworks). Use table-driven tests.
- **Integration:** `//go:build integration` tests that use testcontainers Postgres, run migrations, and exercise the repository plus service with RLS on.
- **HTTP:** `httptest` with the real router for the critical paths (auth, permissions, tenant isolation).
- **Must-have tests:** money calculations (discounts, fines, allocation), result computation, payroll compute, permission checks, and a cross-tenant isolation test per module.
- Target: ≥ 80 % coverage on `service.go` files of money/marks modules.

## 9. Logging and observability
- `slog` with fields: `request_id`, `tenant_id`, `user_id`, `module`. Use the levels Debug/Info/Warn/Error. No PII values (log IDs, not names or phones).
- Every job logs start, end, duration and the affected count.

## 10. Git workflow
- Branches: `feat/<module>-<short>`, `fix/…`, `chore/…`. Conventional commits (`feat(fees): bulk invoice generation`).
- A PR touches one module where possible, updates `api/openapi.yaml`, and updates `docs/PROGRESS.md`.
