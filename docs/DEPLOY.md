# Free demo deployment

Everything runs on free tiers, so anyone you send the link to can try EDVORA with a full demo school.

| Piece | Host (free) | Config in |
|---|---|---|
| Database (PostgreSQL 16+) | [Neon](https://neon.tech) | `deploy/neon-setup.sql`, `deploy/grants.sql` |
| API (this repo) | [Render](https://render.com) web service | `render.yaml`, `deploy/Dockerfile` |
| Web app (Angular) | [Vercel](https://vercel.com) | `vercel.json` in the frontend repo |
| Landing site (Next.js) | Vercel | defaults; env vars in its README |
| Demo data | `go run ./cmd/seed` | `cmd/seed` |

```
browser ──► web app (Vercel) ──/api/*──► API (Render) ──► Postgres (Neon)
```
The web app forwards `/api/*` to the API, so the browser sees one site and sign-in cookies stay first-party.

Free-tier notes: the Render service sleeps after 15 idle minutes. The first request after that takes about a
minute (open the site a minute before a demo). Neon pauses compute when idle and wakes in about a second.
File uploads (S3) and PDF downloads (Gotenberg) are off unless you add those services; everything else works.

## 1. Database (Neon)

1. Create a project (put the API in the same region, e.g. Neon us-east-2 ↔ Render Ohio). Keep the default database `neondb`.
2. **SQL Editor** → paste `deploy/neon-setup.sql` with two strong passwords in place of `CHANGE-ME-…` → Run.
3. Copy the connection string from **Connect**, with *Connection pooling* **off** (direct; the job queue uses
   `LISTEN/NOTIFY`). Make two URLs from it by swapping the user and password:
   - `MIGRATION_DATABASE_URL` = `postgresql://sms_owner:<owner-pw>@ep-….neon.tech/neondb?sslmode=require`
   - `DATABASE_URL` = `postgresql://sms_app:<app-pw>@ep-….neon.tech/neondb?sslmode=require`
4. Run `deploy/grants.sql` **as sms_owner**, e.g. `psql "$MIGRATION_DATABASE_URL" -f deploy/grants.sql`.
   It sets default privileges so every table the migrations create is usable by `sms_app`.

`sms_app` is not the table owner and has no BYPASSRLS, so Row-Level Security keeps each school's data apart.

## 2. API (Render)

1. Render → **New → Blueprint** → pick this repository. It reads `render.yaml` (Docker, free plan).
2. Fill the secret values it asks for:
   - `DATABASE_URL`, `MIGRATION_DATABASE_URL` from step 1
   - `JWT_PRIVATE_KEY_B64` = output of `openssl rand -base64 32` (keep it; changing it signs everyone out)
   - `APP_BASE_URL` and `CORS_ALLOWED_ORIGINS` = the web app URL from step 3 (set a placeholder now, fix it later)
   - Email, so invites and password resets reach people: create a free Brevo account, verify a sender address,
     create an API key (SMTP & API → API keys), then set `MAIL_PROVIDER=brevo`, `BREVO_API_KEY` and
     `MAIL_FROM="EDVORA <that-address>"`. Any SMTP provider also works (`MAIL_PROVIDER=smtp`, `SMTP_HOST`, `SMTP_PORT`,
     `SMTP_USERNAME`, `SMTP_PASSWORD`) on hosts that allow outbound SMTP; Render's free plan blocks SMTP ports.
     Without these, emails are only written to the API log.
3. Deploy. Migrations run on start. Check `https://<service>.onrender.com/readyz` → `{"status":"ok"}`.

## 3. Web app (Vercel)

1. Vercel → **Add New → Project** → import `School-management-systenm-frontend`. Settings come from `vercel.json`.
2. If the API is not at `https://edvora-api.onrender.com`, edit the `/api/:path*` destination in `vercel.json`.
3. Deploy, then put the web app URL into the API's `APP_BASE_URL` and `CORS_ALLOWED_ORIGINS` on Render.

## 4. Landing site (Vercel)

Import `School-management-landing` as another project. Set `NEXT_PUBLIC_SITE_URL` to its own URL and
`NEXT_PUBLIC_APP_URL` to the web app URL (adds “Sign in” to the header).

## 5. Demo data

From this repo (Go installed), point the seed at the **web app's** `/api/v1` and the owner database URL:

```bash
go run ./cmd/seed -api https://<web-app>.vercel.app/api/v1 -db "$MIGRATION_DATABASE_URL"
# where port 5432 is blocked, add -db-http (uses Neon's HTTPS SQL endpoint)
```

It creates **Greenfield Grammar School** in about a minute: classes 1–8 (12 sections, 168 students with
guardians and siblings), 21 staff, published timetables, fees since August with payments and dues,
45 days of attendance, a published mid-term with results, homework, notices, leave, enquiries, houses,
library, transport, activities, front office and health records. It runs only once per database
(sign-up refuses a second school with the same slug; pass `-slug` for another).

Every account uses the password `Demo@12345` (change with `-password`):

| Sign in | Sees |
|---|---|
| `owner@example.com` | Everything (school owner) |
| `principal@example.com` | Principal |
| `accountant@example.com` | Fees, payments, accounts |
| `hr@example.com` | Staff, leave, payroll |
| `reception@example.com` | Front office, enquiries |
| `teacher@example.com` | Teacher, class teacher of Class 1-A |
| `parent@example.com` | Parent of Ahmed (1-A) and Ayesha (3-A): web and parents' app |
| `platform@example.com` | EDVORA platform console (your team only) |

The `-db` URL is needed because invite emails are only logged on a demo, so the seed activates the staff and
parent accounts directly, and creates the platform-console admin (there is no API for that).
