# API Conventions (REST, `/api/v1`)

> The frontend relies on these. Keep `api/openapi.yaml` as the contract. The frontend copy of this file is a summary.

## URLs
- Base: `/api/v1`. Plural kebab-case resources: `/students`, `/fee-structures/{id}/lines`.
- Sub-resources for ownership: `/students/{id}/guardians`. Actions that are not CRUD use a verb sub-path with `POST`:
  `/invoices/{id}/void`, `/exams/{id}/publish`, `/payroll-runs/{id}/approve`.
- The tenant is **never** in the URL (it comes from the token). The branch and year come from query or body params: `?branch_id=…&academic_year_id=…`.

## Requests
- JSON, `snake_case` fields. Unknown fields → `400`. Dates are `YYYY-MM-DD`; timestamps are RFC 3339 UTC.
- Money is an integer in minor units: `"amount_minor": 250000` (PKR 2,500.00). Percentages are decimal strings: `"10.50"`.
- `PATCH` uses partial update semantics (only the fields present). `PUT` is used only for full replacement of nested sets (e.g. role permissions).
- Concurrency: send `version` on updates of versioned entities. A mismatch returns `409`.
- `Idempotency-Key` header on payment, refund and invoice-generation `POST`s.

## Responses
Single resource:
```json
{ "data": { "id": "0192…", "name": "Tuition", "created_at": "2026-12-04T10:00:00Z" } }
```
List (cursor pagination by default):
```json
{ "data": [ … ], "meta": { "next_cursor": "eyJ0Ijo…", "has_more": true, "limit": 25 } }
```
Offset pagination (small admin tables, opt-in with `?page=`): `"meta": { "page": 1, "page_size": 25, "total": 340 }`

### List query parameters
`?q=search&limit=25&cursor=…&sort=-created_at,name&status=active&class_id=…`
- `limit` max is 100, default 25. `sort` takes a comma list, with `-` for descending, and only whitelisted fields.

## Errors — RFC 9457 `application/problem+json`
```json
{
  "type": "https://docs.app/errors/validation",
  "title": "Validation failed",
  "status": 422,
  "code": "validation_failed",
  "detail": "One or more fields are invalid.",
  "request_id": "01JF…",
  "errors": [ { "field": "amount_minor", "code": "gte", "message": "must be ≥ 0" } ]
}
```
| Status | `code` examples |
|---|---|
| 400 | `bad_request`, `malformed_json` |
| 401 | `unauthenticated`, `token_expired` |
| 402 | `plan_limit_reached`, `subscription_inactive` |
| 403 | `forbidden` |
| 404 | `not_found` |
| 409 | `conflict`, `version_conflict`, `duplicate` |
| 422 | `validation_failed`, business-rule codes such as `invoice_already_paid`, `academic_year_closed` |
| 429 | `rate_limited` |
| 500 | `internal_error` |

## Auth endpoints (M01)
| Method | Path | Notes |
|---|---|---|
| POST | `/auth/login` | `{login, password, tenant_slug?}` → `{access_token, refresh_token, expires_in, user, tenants[]}` |
| POST | `/auth/refresh` | Rotates the refresh token |
| POST | `/auth/logout` | Revokes the refresh token family |
| POST | `/auth/switch-tenant` | `{tenant_id}` → new tokens |
| POST | `/auth/forgot-password`, `/auth/reset-password` | — |
| GET | `/me` | Profile, memberships, permissions, branches |

Web clients receive the refresh token as an `HttpOnly; Secure; SameSite=Strict` cookie named `sms_refresh` on path `/api/v1/auth`. Mobile clients send `X-Client-Type: mobile` and receive/send `refresh_token` in the JSON body.
Token body: `{access_token, token_type: "Bearer", expires_in, refresh_token?}`.

Public sign-up: `POST /public/signup` → `201 {…tokens, tenant:{id,slug,name}}`; `GET /public/slug-available?slug=` → `{slug, available, reason?: invalid|reserved|taken}`.
Auth error codes: `invalid_credentials`, `account_locked` (401), `account_disabled`, `no_membership`, `tenant_inactive` (403; cancelled school), `tenant_read_only` (403 on writes while the school is suspended, D082), `impersonation_read_only` (403 on any write from a support impersonation session except `POST /impersonation/end`, D086), `invalid_code` (401; impersonation code used or expired), `missing_refresh_token`, `invalid_refresh_token` (401), `invalid_reset_token` (422), `slug_taken`, `slug_reserved`, `email_taken`, `phone_taken` (409), `rate_limited` (429).
`/me` and `/auth/switch-tenant` need a token but no permission (they act only on the caller).

## Long-running operations
`POST /invoice-batches` → `202 Accepted` + `{ "data": { "task_id": "…" } }`. Poll `GET /tasks/{id}` or subscribe to `GET /tasks/{id}/events` (SSE).

## Files
`POST /files/upload-url` → `{ upload_url, file_id }` (a pre-signed PUT). Then reference `file_id` in the entity. Downloads are `GET /files/{id}/url`.

## Versioning
Additive changes are allowed in v1. Breaking changes require `/api/v2` and a deprecation header on the old route.
