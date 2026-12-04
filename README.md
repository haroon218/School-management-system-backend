# School Management SaaS — Backend

Multi-tenant school ERP API written in **Go 1.26**, using PostgreSQL (Row-Level Security), chi, pgx, sqlc, goose and River.
It covers admissions, academics, attendance, timetables, exams and results, fees, payroll, accounting, communication, transport, hostel, library and inventory.

## Quick start
```bash
make compose-up            # Postgres 17, Redis, MinIO, Mailpit, Gotenberg
cp .env.example .env
make run                   # http://localhost:8080/healthz
make test
```

## Documentation
| Doc | What |
|---|---|
| [docs/product/PRODUCT_PLAN.md](docs/product/PRODUCT_PLAN.md) | Vision, tenancy, personas, module map, phases |
| [docs/product/MODULES.md](docs/product/MODULES.md) | Feature and business-rule spec for all 25 modules |
| [docs/DATABASE.md](docs/DATABASE.md) | Full schema design |
| [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) | Stack, layering, tenancy, auth, performance |
| [docs/STANDARDS.md](docs/STANDARDS.md) | Coding standards |
| [docs/API_CONVENTIONS.md](docs/API_CONVENTIONS.md) | REST conventions, errors, pagination |
| [docs/PROGRESS.md](docs/PROGRESS.md) | What's done and what's next |
| [docs/DECISIONS.md](docs/DECISIONS.md) | Decision log |

The frontend is [School-management-systenm-frontend](https://github.com/haroon218/School-management-systenm-frontend) (Angular).
