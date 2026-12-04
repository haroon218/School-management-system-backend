---
name: db-migration
description: Create a new goose SQL migration for a module's tables from docs/DATABASE.md, following the tenancy/RLS/index conventions. Use when a backlog item needs tables that are not yet in migrations/.
---

# Write a migration

1. Read only `docs/DATABASE.md` → `## 0. Conventions` and the target `## Mxx` section.
2. Check which tables already exist (the "Implemented tables" list in `docs/PROGRESS.md`).
3. Create the file: `make migrate-new name=<module>_<what>`. This makes `migrations/NNNNN_<name>.sql`. If the goose CLI is unavailable, copy the next number by hand.
4. Template for each tenant table:
```sql
-- +goose Up
CREATE TABLE fee_heads (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES tenants(id),
    name        text NOT NULL,
    code        text NOT NULL,
    frequency   text NOT NULL CHECK (frequency IN ('one_time','monthly','quarterly','term','yearly')),
    created_by  uuid,
    updated_by  uuid,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    deleted_at  timestamptz
);
CREATE UNIQUE INDEX ux_fee_heads__tenant_code ON fee_heads (tenant_id, code) WHERE deleted_at IS NULL;
SELECT setup_tenant_table('fee_heads');   -- RLS policy + updated_at trigger

-- +goose Down
DROP TABLE IF EXISTS fee_heads;
```
5. Rules:
   - FKs on every `*_id`, and an index on each FK column unless it leads a composite unique or index.
   - Composite indexes start with `tenant_id`.
   - Enums are `text CHECK (... IN ...)`. Money is `bigint *_minor` with a `CHECK (>= 0)` where it applies.
   - A table without `updated_at` (pure join or log) uses manual `ENABLE ROW LEVEL SECURITY` + `CREATE POLICY tenant_isolation ...` (see `audit_logs` in 00002).
   - Never modify a migration that has been pushed. Write a new one.
6. Verify against a real DB:
```bash
make compose-up && make run          # MIGRATE_ON_START applies it
# or: go run github.com/pressly/goose/v3/cmd/goose@latest -dir migrations postgres "$MIGRATION_DATABASE_URL" up
```
   Then test the down migration once (`make migrate-down` then `up` again).
7. Add the table names to "Implemented tables" in `docs/PROGRESS.md`. If you deviated from `docs/DATABASE.md`, update that doc too.
