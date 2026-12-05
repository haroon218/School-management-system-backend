# Progress Tracker — Backend

> **Read this first every session.** Keep it short: update the checkboxes, the "Next up" pointer and one line
> in the Session log. Detailed specs are in the other docs, so do not copy them here.

## Next up
**Phase 2 done.** Pick up the pending follow-ups in this order: (1) ✅ promotion API done (D041); (2) ✅ fees dates in school time zone; (3) comms follow-ups (✅ fee-due reminders; ✅ messaging threads D042; ✅ guardian portal invites D043; push/WhatsApp, real SMS gateway); (4) admissions (✅ applicant notifications D044; ✅ office document uploads + student documents D045; ✅ online-form uploads D046). **Now: Phase 4 backlog below, item 4.4 (transport assignment, fee line, boarding).** 4.1 library catalog (D059) and 4.2 circulation (D060) done in API and UI; 4.3 transport setup (D061) done in API. Phase 3 done in API and UI. 3.1 leave (D047) and 3.2 staff records (D048) done in API and UI; 3.3 payroll setup (D049) done in API and UI; 3.4 payroll runs (D050) done in API and UI; 3.5 loans, advances and tax (D051) done in API and UI; 3.6 accounting core (D052) done in API and UI; 3.7 auto-posting (D053) done (API only, journals show it in the existing UI); 3.8 expenses, other income, bank/cash accounts (D054) done in API and UI; 3.9 financial reports, budgets, bank reconciliation (D055) done in API and UI; 3.10 homework (D056) done in API and UI; 3.11 study materials and quizzes (D057) done in API and UI; 3.12 lesson plans and syllabus coverage (D058) done in API and UI. Frontend: promotion wizard shipped; fee reminders done; messaging shipped; guardian portal invite button can build against `POST /guardians/{id}/portal-invite` (D043).

## Status by phase

### Phase 0 — Foundation ✅
- [x] Product plan, module specs, DB design, architecture, standards, API conventions (`docs/`)
- [x] Go module, chi server, graceful shutdown, `/healthz`, `/readyz`
- [x] Core: config, slog logger, apperr → problem+json, decode/validate, cursor pagination, security headers, CORS, body limit
- [x] Auth core: argon2id passwords, EdDSA JWT, Principal, `Authenticate` + `Require` middleware
- [x] RBAC: append-only permission catalog + bitset
- [x] DB: pgx pool, `WithTx` / `WithTenantTx` (sets `app.tenant_id`), unique-violation helpers
- [x] Migrations 00001–00003: helpers (`setup_tenant_table`), platform + IAM tables, branches / academic years / terms / settings / sequences / files
- [x] RLS verified manually: no tenant → 0 rows; cross-tenant insert blocked
- [x] Tooling: Makefile, docker-compose, Dockerfile, sqlc.yaml, golangci, CI workflow, `.claude/skills`
- [x] Unit tests: auth, httpx, rbac (all passing)

### Phase 1 — MVP backlog
| # | Item | Module | Status |
|---|---|---|---|
| 1.1 | Seed `permissions` from the catalog at startup; system role templates (Owner, Principal, Accountant, Teacher, Parent …) with their permission lists | M01 | ✅ |
| 1.2 | `POST /public/signup`: create tenant + main branch + active academic year + roles + owner user, in one tx. Seed plans (trial/starter/growth) | M00 | ✅ |
| 1.3 | Auth: login, refresh rotation with reuse detection, logout, switch-tenant, `/me`, lockout, forgot/reset password | M01 | ✅ |
| 1.4 | Integration-test harness (real PG via `TEST_DATABASE_ADMIN_URL`, see D011) and a cross-tenant isolation test | core | ✅ |
| 1.5 | Users & roles API: invite user, list users, CRUD roles, assign roles (branch-scoped), audit log writer + list | M01 | ✅ |
| 1.6 | School profile, branches CRUD, academic years (activate/close), terms, settings, number sequences service | M02 | ✅ |
| 1.6b | Calendar events, weekly offs, buildings & rooms, departments & designations | M02 | ✅ |
| 1.7 | Classes, sections, subjects, class-subjects, teacher assignments, clone-from-last-year | M03 | ✅ (teacher assignments → 1.8) |
| 1.8 | Employees (basic), departments, designations | M06 | ✅ (+ M03 teacher assignments, class teachers) |
| 1.9 | Students, guardians, student_guardians, enrollments, documents, search, 360° endpoint | M04 | ✅ (documents/electives/transfers API later) |
| 1.10 | Student CSV import (validate → preview → commit job) | M04/M24 | ✅ (River job queue added) |
| 1.11 | Fee heads, fee structures + lines, installment plans | M07 | ✅ |
| 1.12 | Discount types (rules: sibling, staff child, manual) + student discounts with approval | M07 | ✅ |
| 1.13 | Invoice generation batch job (River), idempotent; invoice calc engine with unit tests | M07 | ✅ |
| 1.14 | Payments + FIFO allocation + receipts + credits; student/family ledger; fines | M07 | ✅ |
| 1.15 | Dashboard endpoints: admin KPIs, accountant KPIs | M23 | ✅ |
| 1.16 | File upload (S3 pre-signed) | M24 | ✅ |

### Phase 2 — Academic operations backlog
| # | Item | Module | Status |
|---|---|---|---|
| 2.1 | Student attendance (daily; per period after 2.2), registers, summaries; staff attendance basic | M08 | ✅ |
| 2.2 | Timetable: periods, slots, teacher/room clash checks, section & teacher views | M09 | ✅ |
| 2.2b | Per-period attendance on the timetable (`attendance.mode=period`) | M08 | ✅ |
| 2.3 | Exams: exam types, schedules, marks entry (per subject/component), grading | M10 | ✅ |
| 2.4 | Results & report cards (PDF via Gotenberg), co-scholastic grades, promotion suggestions | M10 | ✅ |
| 2.5 | Communication: notices, SMS/email/push outbox, templates, parent notifications | M12 | ✅ (push/WhatsApp/fee-due later) |
| 2.6 | Admissions pipeline: enquiry → application → test → offer → admit | M05 | ✅ (notifications/uploads later) |
| 2.7 | Documents & certificates (templates, numbering, student documents on files) | M22 | ✅ |

### Phase 3 — Back office ERP (M06 full, M13, M14, M11)
| # | Item | Module | Status |
|---|---|---|---|
| 3.1 | Staff leave: leave types (seeded), yearly balances with carry-forward, requests (self-service `/my/leave` + on behalf), approve/reject/cancel, working days from the school calendar, approved leave marks staff attendance | M06 | ✅ |
| 3.2 | Employee contracts (history), employee documents, exit (resignation/termination with settlement flag) | M06 | ✅ |
| 3.3 | Payroll setup: salary components (fixed / % of basic), salary structures, employee salary assignments with revision history | M13 | ✅ |
| 3.4 | Payroll runs per month + branch (draft → computed → approved → paid → locked), unpaid-leave and absence deductions, payslips PDF + email, bank transfer CSV | M13 | ✅ |
| 3.5 | Loans & advances with installment schedules (auto-deducted), tax slabs + yearly tax certificate | M13 | ✅ |
| 3.6 | Accounting core: chart of accounts (seeded tree), fiscal years + period close, double-entry journals (balanced, immutable once posted), manual vouchers with approval, general ledger + trial balance | M14 | ✅ |
| 3.7 | Auto-posting: fee invoices, payments, reversals, credits; payroll runs | M14 | ✅ |
| 3.8 | Expenses (categories, vendors, bills, payments, approval), other income, bank/cash accounts | M14 | ✅ |
| 3.9 | Financial reports (P&L, balance sheet, cash flow, day book), budgets with variance, bank reconciliation | M14 | ✅ |
| 3.10 | Homework: assignments per section/subject with attachments, student submissions, grading + feedback | M11 | ✅ D056 |
| 3.11 | Study materials library, online quizzes (MCQ / true-false / short answer, auto-grading, timer, attempts) | M11 | ✅ D057 |
| 3.12 | Lesson plans and syllabus coverage | M11 | ✅ D058 |

### Phase 4 — Campus life (M15–M21)
| # | Item | Module | Status |
|---|---|---|---|
| 4.1 | Library catalog: books (ISBN, title, authors, publisher, category, rack), copies with accession numbers / barcodes, catalog search | M16 | ✅ D059 |
| 4.2 | Library circulation: issue / return / renew to students and staff, due dates, reservations, fine policy (fines to the student fee ledger), overdue / popular / inventory reports | M16 | ✅ D060 |
| 4.3 | Transport setup: vehicles (fitness / insurance expiry alerts), drivers and conductors, routes, stops with coordinates and pickup / drop times | M17 | ✅ D061 |
| 4.4 | Transport assignment of students to route + stop (transport fee line on invoices), boarding attendance | M17 | |
| 4.5 | Front office: visitor log, gate passes / early pickup checked against authorised guardians, postal dispatch / receive, call log | M20 | |
| 4.6 | Complaints and grievances with status tracking (staff + family portal) | M20 | |
| 4.7 | Health: medical profile, allergies alert, infirmary visits, vaccinations | M21 | |
| 4.8 | Discipline incidents, actions, parent notification; positive behaviour points | M21 | |
| 4.9 | Activities: clubs with in-charge, members, schedule, optional activity fee | M15 | |
| 4.10 | Events (participants, roles, consent via M12, budget, gallery), achievements on the student profile and report cards, house points | M15 | |
| 4.11 | Hostel: hostels, floors, rooms, beds, allocation per year, hostel fees; mess menu, visitor log, out-passes | M18 | |
| 4.12 | Inventory: items, categories, units, stores, stock movements; purchase orders and goods receipt (posts to M14) | M19 | |
| 4.13 | School store sales to students (fee ledger or cash) | M19 | |
| 4.14 | Fixed assets register with depreciation and assignment to rooms / staff | M19 | |

### Phase 5+ — see `docs/product/PRODUCT_PLAN.md §5`

## Implemented tables (migrations)
`plans, tenants, subscriptions, feature_flags, users, platform_admins, tenant_memberships, permissions, roles,
role_permissions, user_roles, refresh_tokens, auth_tokens, audit_logs, branches, academic_years, terms, settings,
number_sequences, files, calendar_events, weekly_offs, buildings, rooms, departments, designations,
class_levels, classes, sections, subjects, elective_groups, class_subjects, houses, employees, teacher_assignments, students, guardians, student_guardians, enrollments,
student_electives, student_documents, student_transfers, imports, fee_heads, fee_structures,
fee_structure_lines, installment_plans, discount_types, student_discounts, invoice_batches, invoices, invoice_lines,
payments, payment_allocations, student_credits, credit_applications, invoice_fines, attendance_sessions,
attendance_records, staff_attendance, bell_schedules, periods, timetables, timetable_slots, substitutions,
grading_scales, grading_scale_bands, assessment_types, exams, exam_classes, exam_papers, paper_invigilators, mark_sheets, marks,
result_aggregations, results, result_subjects, co_scholastic_grades, announcements, announcement_reads,
notification_templates, notifications, notification_deliveries, admission_enquiries, enquiry_followups,
admission_form_configs, admission_applications, application_documents, document_templates, issued_documents, leave_types, leave_balances, leave_requests, employee_contracts, employee_documents, employee_exits` (+ River: `river_*`)

## Implemented endpoints
`GET /healthz`, `GET /readyz` ·
`POST /public/signup`, `GET /public/slug-available` (platform) ·
`POST /auth/login|refresh|logout|switch-tenant|forgot-password|reset-password|accept-invite`, `GET /me`, `GET /public/invite` (iam) ·
`/users` (list, get, invite, resend/cancel invite, roles, status), `/roles` CRUD, `/permissions`, `/audit-logs` (iam) ·
school, academics, hr: see `api/openapi.yaml` ·
`/students` (list/search, admit, 360°, patch, archive, enroll, link/unlink guardians), `/enrollments/{id}`, `/guardians`, `/students/imports` (+ `/{id}`, `/{id}/commit`) (students) ·
`/fee-heads` (+ `/defaults`), `/fee-structures` (+ `/{id}/lines`, `/{id}/installment-plans`), `/installment-plans/{id}`, `/discount-types`, `/student-discounts` (+ approve/reject/revoke), `/invoice-batches` (+ `/preview`, `/{id}`), `/invoices` (+ `/{id}`, `/preview`, `/{id}/void`, `/late-fees`, `/{id}/waive-fine`), `/payments` (+ `/{id}`, `/{id}/reverse`), `/fee-defaulters`, `/fee-ledger/students/{id}`, `/fee-ledger/families/{guardian_id}` (fees) ·
`/dashboard/admin`, `/dashboard/accountant` (reports) ·
`/files/uploads`, `/files/{id}` (+ `/complete`, DELETE) (files) ·
`/attendance/daily`, `/attendance/sections/{id}` (+ `/register`), `/attendance/students/{id}`, `/staff-attendance` (attendance) ·
`/timetable/lookups`, `/timetable/bell-schedules` (+ `/{id}`), `/timetable/sections/{id}` (+ `/draft`, `/publish`), `/timetable/teachers/{id}`, `/timetable/rooms/{id}`, `/timetable/substitutions` (+ `/candidates`, `/{id}`) (timetable)
`/exams` (+ `/lookups`, `/grading-scales`, `/assessment-types`, `/mark-sheets`, `/papers/{id}/sections/{sectionId}` + submit/approve/return, `/{id}` + `/status`, `/papers`, `/approve-all`, `/results` + compute/publish/unpublish/lock/reopen, `/report-cards.pdf`), `/exams/results/{id}` (+ `/remarks`, `/report-card`, `.pdf`), `/exams/aggregations` (+ `/{id}`, `/results`, `/compute`, publish/unpublish/lock, `/report-cards.pdf`, `/promotion`), `/exams/co-scholastic` (exams) ·
`/announcements` (+ `/lookups`, `/audience-count`, `/{id}`, publish/archive, `/receipts`), `/my/notices` (+ `/{id}`, `/acknowledge`, `/attachments/{fileId}`), `/my/notifications` (+ `/unread`, `/read-all`, `/{id}/read`), `/notification-templates`, `/notification-deliveries` (+ `/stats`) (comms)

## Session log (newest first, one line each)
- 2026-12-05 — 4.1 Library catalog (M16, D059): new `library` module. Migration 00040 (`books`, `book_copies`, `accession` number sequence per branch, permissions library.catalog.view/manage). `/library/books` (search by title with trigram, author, ISBN, accession/barcode; category and branch filters; cursor paging), create with copies, edit, soft delete; `/library/books/{id}/copies` (auto or manual accession numbers); `/library/copies/{id}` (barcode, rack, price, status rules); `/library/copies/lookup?code=`; `/library/categories`. OpenAPI 0.38.0. Unit + integration tests green.
- 2026-12-05 — 3.12 Lesson plans & syllabus (M11, D058): migration 00039 (`syllabus_units`, `lesson_plans`, permissions learning.plan.view/assign/manage). `/syllabus` (units → topics per class subject/year, section coverage status), `/syllabus/units` CRUD, `/syllabus/order`, `/syllabus/copy` (from the newest earlier year), `/syllabus/coverage` (per section subject: topics covered, periods, overdue/upcoming), `/lesson-plans` (date-range planner, CRUD, `/{id}/status` done/skipped/planned with reflection, lookups). OpenAPI 0.37.0. Unit + integration tests green.
- 2026-12-05 — 3.11 Study materials & quizzes (M11, D057): migration 00038 (`study_materials`, `quizzes`, `quiz_questions`, `quiz_attempts`, permissions learning.content.view/assign/manage). `/learning/lookups`, `/materials` (file/link/note per class subject, drafts, file links), `/quizzes` (mcq/multi/true-false/short questions, publish, lock once started, results per student with marking) and the family side `/my/materials`, `/my/quizzes` (start/resume, save, submit with auto-grading, deadline + grace with lazy sweep, review after close). Files owner type `study_material`. OpenAPI 0.36.0. Unit + integration tests green.
- 2026-12-05 — 3.10 Homework (M11, D056): new `learning` module, migration 00037 (`homework`, `homework_submissions`, permissions learning.homework.view/assign/manage). `/homework` (lookups of what the caller may set homework for, list scoped to what a teacher teaches, create/edit/publish/delete, roster with pending/missing, receive/grade/return, file links) and the family side `/my/homework` (children, list, detail, upload, hand in/replace, file links). Files gains owner types `homework`/`homework_submission`, `CreateUploadFor` and `Link`. OpenAPI 0.35.0. Unit + integration tests green.
- 2026-12-05 — 3.9 Reports, budgets, reconciliation (M14, D055): migration 00036 (`budgets`, `budget_lines`, `bank_reconciliations`, `bank_reconciliation_items`). `/accounts/reports/{profit-loss,balance-sheet,cash-flow,day-book}`, `/accounts/budgets` (+ variance pro-rated by days), `/accounts/reconciliations` (start, edit statement, tick/untick lines, complete when balanced, discard). OpenAPI 0.34.0. Unit + integration tests green.
- 2026-12-05 — 3.8 Expenses & other income (M14, D054): migration 00035 (`money_kind` on accounts, `vendors`, `expense_bills` + lines, `expense_payments`, `income_receipts`, BIL-/INC- sequences, permissions accounts.expense.manage / accounts.expense.approve). `/accounts/money-accounts`, `/accounts/vendors`, `/accounts/bills` (draft/submit/approve/reject/void, payments + payment void), `/accounts/income` (+ void); all post to the ledger (sources expense, income). Attachments deferred. OpenAPI 0.33.0. Integration test green.
- 2026-12-05 — 3.7 Auto-posting (M14, D053): `accounts.PostAuto`/`ReverseAuto` (system-key lines, merge, next open day, auto fiscal year, lazy system accounts incl. new 2600 payroll deductions payable); fees post invoices, advances applied, payments by mode, reversals, late fees, waivers and voids; payroll posts accrual on approve, mirror on reopen, payment on pay, loan disbursement and write-off. Adapters `feesLedger`/`payrollLedger` in wiring. Unit + integration tests green. OpenAPI 0.32.0.
- 2026-12-05 — 3.6 Accounting core (M14, D052): migration 00034 (`fiscal_years`, `accounts`, `journal_entries`, `journal_lines`; immutability + balance triggers), permissions accounts.ledger.view / setup.manage / journal.create / journal.approve, setting `accounts.fiscal_year_start_month`. New module `accounts`: `/accounts/chart` (seeded tree, balances), `/accounts/fiscal-years` (+ lock, close with closing entries), `/accounts/journals` (vouchers draft/submit/approve/reject/reverse, keyset list), `/accounts/ledger`, `/accounts/trial-balance`. OpenAPI 0.31.0. Integration test green.
- 2026-12-05 — 3.2 Staff records (M06, D048): migration 00029 (`employee_contracts`, `employee_documents`, `employee_exits`), `/employees/{id}/contracts` (history, auto-close previous open contract, overlap 409, employment_type sync, salary only for hr.employee.manage), `/documents` (typed, verify, remove), `/exit` (record → status + contracts end + later leave cancelled; settlement pending/settled/waived; undo while pending). Status endpoint refuses reactivation over a recorded exit. OpenAPI 0.27.0. Integration test green.
- 2026-12-05 — 3.3 Payroll setup (M13, D049): migration 00030 (`salary_components`, `salary_structures` + lines, `employee_salaries` revisions with breakdown snapshot), permissions payroll.setup.manage / salary.view / salary.manage. `/payroll/components`, `/payroll/structures` (defaults seeded lazily), `/payroll/salaries` register + preview, `/payroll/employees/{id}/salary` history, revise (ordered, closes previous), delete latest. Pure `Compute` with unit tests. OpenAPI 0.28.0. Integration test green.
- 2026-12-05 — 3.4 Payroll runs (M13, D050): migration 00031 (`employee_pay_accounts`, `payroll_runs`, `payslips`), permissions payroll.run.view/manage/approve + payroll.payslip.own. `/payroll/runs` create+compute (prorated by calendar days and revisions, unpaid leave + absence docked at gross/day, skipped staff listed), recompute, approve/reopen/pay/lock, delete, bank-file CSV, payslip PDFs; `/payroll/employees/{id}/account`; `/my/payslips` (+pdf). New comms event `payroll.payslip` (in-app + email via `NotifyUsers`). Pure `ComputeSlip` unit tests. OpenAPI 0.29.0. Integration test green.
- 2026-12-05 — 3.5 Loans, advances and tax (M13, D051): migration 00032 (`employee_loans`, `loan_recoveries`, `tax_slabs`, `payslips.taxable_minor`), permission payroll.loan.manage, setting `payroll.fiscal_year_start_month` (default 7). `/payroll/loans` list/create/detail/cancel, `/payroll/tax-slabs` GET/PUT, tax certificate JSON+PDF for staff and `/my`; `/my/loans`. Run computation adds `TAX` (annualised slabs) then `LOAN`/`ADVANCE` recoveries, capped at net. Pure tax maths unit-tested. OpenAPI 0.30.0. Integration test green.
- 2026-12-05 — Fix: branches after the main one got the same number-sequence prefixes, so their first invoice/receipt/employee code collided with the main branch's (numbers are unique per school). New branches now get `<PREFIX><CODE>-` (e.g. `INV-NORTH-`); migration 00033 renames existing non-main branches' default prefixes.
- 2026-12-05 — 3.1 Staff leave (M06, D047): migration 00028 (`leave_types`, `leave_balances`, `leave_requests`; `hr.leave.apply|approve|manage`), default types seeded lazily, balances with carry-forward, `/my/leave` + `/leave/types|balances|requests` (approve/reject/cancel), working days from the school calendar, approval marks staff attendance `leave`. OpenAPI 0.26.0. Integration test green.
- 2026-12-05 — Online-form document uploads (D046): `POST /public/admissions/{school}/{branch}/uploads` + `documents[]` on apply (completed in the submit transaction) and on office create; files `CreatePublicUpload`/`CompleteInTx`. OpenAPI 0.25.0. Integration tests green.
- 2026-12-05 — Documents (D045): migration 00027 (`application_documents`, unique file on `student_documents`), files owner type `application_document` + `Retag`; `/students/{id}/documents` list/attach/verify/remove (+ `documents[]` on POST /students); `/admissions/applications/{id}/documents` list/attach/remove; enrolment hands documents over. OpenAPI 0.24.0. Integration tests green.
- 2026-12-05 — Admissions applicant notifications (D044): events `admissions.received|test_scheduled|accepted|waitlisted|rejected` with default email/SMS templates, sent to the application's guardian email/phone via comms `NotifyContacts` (ref = application+kind+change, idempotent). OpenAPI 0.23.0. Integration tests green.
- 2026-12-05 — Guardian portal invites (D043): `POST /guardians/{id}/portal-invite` → IAM `InvitePortal` (Parent system role, idempotent), links `guardians.user_id`; guardians gain `portal_status`. OpenAPI 0.22.0. Messaging integration test now uses the real invite + accept.
- 2026-12-05 — Messaging (M12, D042): migration 00026 (`message_threads`, `thread_participants`, `messages`; `comms.message.send` for owner/principal/branch admin/teachers/receptionist), `/my/threads` list/start/recipients/get/older/reply, unread `messages` count, `comms.message` in-app template. OpenAPI 0.21.0. Integration test green.
- 2026-12-05 — Fee reminders: `POST /fee-reminders` {kind due|overdue, branch/year/class/section/student filters, within_days, min_days, dry_run} under new `fees.reminder.send` (migration 00025; owner/principal/accountant). Comms events `fees.due` / `fees.overdue` with default in-app/email/SMS templates; one reminder per student per kind per day. OpenAPI 0.20.0. Frontend: "Send reminders" on defaulters.
- 2026-12-05 — Fees "today" defaults (invoice issue date, overdue filter, late-fee as-of, defaulters) now use the school's time zone via `clock.DateIn` (was the UTC date). `clock` unit test.
- 2026-12-05 — M04 year-end promotion: `GET /promotions` (overview), `GET /promotions/roster`, `POST /promotions` (promote/detain/graduate/leave, all-or-nothing, section capacity, student status alumni/left) under `students.promotion.manage`. D041. OpenAPI 0.19.0. Integration test green.
- 2026-12-05 — 2.7 Documents & certificates (M22): migration 00024 (`document_templates`, `issued_documents`; 4 `documents.*` permissions, receptionist + branch admin view/issue), module `documents`: templates CRUD + starter templates + placeholder validation, preview, bulk issue (certificate serials, verification code + QR, stored snapshot), register, single/bulk PDF, revoke, public `GET /public/verify/{school}/{code}`. D040. OpenAPI 0.18.0. Unit + integration tests green.
- 2026-12-04 — `GET /admissions/lookups` also returns the branch form's `fields` and `application_fee_minor` (office entry by staff without `admissions.setup.manage`). OpenAPI 0.17.1.
- 2026-12-04 — 2.6 Admissions (M05): migration 00023 (`admission_enquiries`, `enquiry_followups`, `admission_form_configs`, `admission_applications`; 5 `admissions.*` permissions, receptionist gets enquiry + application view/manage), module `admissions`: enquiries CRUD + status + follow-ups (due filter), applications (office + online, `application` numbers, duplicate check, enquiry link), test/score/fee/decision (seat check, `class_full`)/withdraw, enrolment via `students.AdmitInTx` (guardian reuse by phone), seats, summary, lookups, per-branch online form config + public form/apply. D039. OpenAPI 0.17.0. Unit + integration tests green.
- 2026-12-04 — Notices return `readers` (recipients with a portal account) so read/ack percentages exclude email/SMS-only guardians.
- 2026-12-04 — Notice attachments: files owner type `announcement` (upload comms.announcement.manage, view comms.announcement.view, PDF/images ≤ 10 MB); notices only accept ready `announcement` files; recipients download via `GET /my/notices/{id}/attachments/{fileId}`; attached files can't be deleted (409 `file_in_use`). OpenAPI 0.16.2.
- 2026-12-04 — Comms composer support: `GET /announcements/lookups` (staff roles, active-year sections, sms_enabled) and `POST /announcements/audience-count` (people / in-app / email / SMS reach) under `comms.announcement.manage`, so branch admins can target audiences without iam/academics permissions. OpenAPI 0.16.1.
- 2026-12-04 — 2.5 Communication (M12): migration 00022 (`announcements`, `announcement_reads`, `notification_templates`, `notifications`, `notification_deliveries`; 4 `comms.*` permissions granted to system roles), `core/sms` (Sender: Disabled/Log/Fake, `SMS_PROVIDER`), module `comms`: notices CRUD + publish/schedule (River)/archive + receipts, `/my/notices` feed with read/ack, in-app inbox + unread badge, templates (built-in defaults, school overrides, variable check), email/SMS outbox with River delivery jobs + log/stats; guardian alerts on absence (today's daily register, once per day) and results publish via consumer interfaces (D038). OpenAPI 0.16.0. Unit + integration tests green.
- 2026-12-04 — 2.4 part 2 Report cards (M10): `core/pdf` (Gotenberg HTML→PDF client, `GOTENBERG_URL`, Disabled/Fake), migration 00021 `co_scholastic_grades` + setting `exams.co_scholastic`; `GET|PUT /exams/co-scholastic`, `GET /exams/results/{id}/report-card` (+ `.pdf`), `GET /exams/{id}/report-cards.pdf?section_id=`, `GET /exams/aggregations/{id}/report-cards.pdf`, `GET /exams/aggregations/{id}/promotion` (D037). Fixed: admission/enrollment dates defaulted to the UTC date instead of the school's (`clock.DateIn`); this broke the attendance test in the evening UTC. Unit + integration tests green.
- 2026-12-04 — 2.4 part 1 Results (M10): migration 00020 (`result_aggregations`, `results`, `result_subjects`, `exams.computed_at/published_at`; 3 `exams.results.*` permissions granted to system roles), setting `exams.compartment_max_subjects`; `calc.go` (totals, grade/GPA, pass/compartment/fail/withheld, competition ranks per section and class, weighted means), `GET /exams/{id}/results`, `POST …/results/compute|publish|unpublish|lock|reopen`, `GET /exams/results/{id}`, `PUT …/remarks` (class teacher / principal), aggregations CRUD + `/results`, `/compute`, `/publish|unpublish|lock` (D036). Unit + integration tests green.
- 2026-12-04 — `GET /timetable/lookups` (sections, staff, rooms, teacher assignments for a branch/year under timetable.view, so teachers without hr.employee.view can use the timetable screens).
- 2026-12-04 — 2.2b Per-period attendance: migration 00018 (`attendance_day_sessions` view, security_invoker: daily register else the first period), `GET|PUT /attendance/sections/{id}` take `period_id` (lesson of the timetable in effect; lesson teacher or substitute may mark), response adds `mode`, `lessons`, `period`; day-level figures and the dashboard read the view (D034). Integration test extended.
- 2026-12-04 — 2.2 Timetable (M09): migration 00017 (`bell_schedules`, `periods`, `timetables` versioned draft/published/archived, `timetable_slots`, `substitutions`; FK `attendance_sessions.period_id` → periods; 3 `timetable.*` permissions granted to existing system roles), module `timetable`: bell schedules CRUD (one per weekday, period ids kept on edit, in-use guards), `GET /timetable/sections/{id}` + `PUT|DELETE …/draft` + `POST …/publish` (clashes by time overlap with other published timetables, subject load vs periods_per_week, effective dates), `GET /timetable/teachers/{id}` and `/rooms/{id}` (week in effect), cover board `GET|POST /timetable/substitutions`, `/substitutions/candidates`, `DELETE /substitutions/{id}` (D033). Unit + integration tests green.
- 2026-12-04 — 2.1 Attendance (M08): migration 00016 (`attendance_sessions`, `attendance_records`, `staff_attendance`; grants 6 new `attendance.*` permissions to existing system roles), module `attendance` with `GET /attendance/daily`, `GET|PUT /attendance/sections/{id}` (all-present default, closed day/year, lock, edit window `attendance.edit_window_days` + override, teacher-own-section scope, audited), `GET /attendance/sections/{id}/register?month=`, `GET /attendance/students/{id}`, `GET|PUT /staff-attendance`; calendar via a School Setup adapter; admin dashboard `attendance` block filled (D032). Unit + integration tests green.
- 2026-12-04 — `GET /fee-defaulters` (per-student overdue totals, oldest due date, days overdue, class/section, fee-payer phone; filters branch/year/class/section/min_days/q; keyset on oldest due date; meta.total) and `GET /payments?invoice_id=` for the frontend cashier/defaulters (F1.12).
- 2026-12-04 — `GET /invoices` filters `class_id`, `section_id` (the invoiced enrollment) and `overdue=true` (unpaid/part paid past due) for the F1.11 invoices list.
- 2026-12-04 — `/me` academic years now carry `start_date` / `end_date` (finance screens list a year's months without needing `school.academic_year.view`).
- 2026-12-04 — `POST /invoice-batches/preview`: dry run of a batch (same body/validation) → students in scope, invoices, already invoiced, gross/discount/net totals per class, skipped with reasons; for the F1.11 generation wizard. Integration test extended.
- 2026-12-04 — Employees PATCH: `gender: ""` now clears it (was rejected by `oneof`); value checked in the service. Integration test extended. Found while building F1.8 staff screens.
- 2026-12-04 — Import row errors: validator messages rewritten for CSV cells (dates, gender, blood group) instead of "is invalid (datetime)"; found while wiring the frontend import wizard (F1.6).
- 2026-12-04 — F1.4 support: `PATCH /school` accepts `logo_file_id` (a ready `school_logo` upload, "" clears); a file used as the logo can't be deleted (409 `file_in_use`). OpenAPI 0.15.1.
- 2026-12-04 — 1.16 Files: `core/storage` (S3/MinIO via minio-go pre-signed URLs, `Disabled` when unconfigured → 503, `Memory` for tests), config `S3_*`, migration 00015 (files.status pending|ready), `files` module with an owner-type registry (permissions, MIME allow-list, size caps; no SVG/HTML), per-tenant keys, complete = size check. D031. **Phase 1 backend done.**
- 2026-12-04 — 1.15 Dashboards: new read-only `reports` module (own queries over other tables, D022), admin + accountant dashboards in the school time zone, branch-scoped, blocks computed concurrently. D030.
- 2026-12-04 — 1.14 Payments: migration 00014 (payments, payment_allocations, student_credits, credit_applications, invoice_fines; append-only triggers), explicit-then-FIFO allocation, idempotency key (body or `Idempotency-Key` header), receipts `RCT-`, overpayment → advance auto-applied on the next invoice, reversal, late fees (`fees.late_fee_policy`, validated) + waivers, student/family ledger. D029.
- 2026-12-04 — 1.13 Invoices: pure calc engine `fees/calc.go` (table tests), migration 00013 (invoice_batches, invoices with generated balance + one live invoice per student/year/period, invoice_lines, immutability triggers), River job `fees.invoice_batch` (one tx per student, resumable), preview, void. D028.
- 2026-12-04 — 1.12 Discounts: migration 00012 (discount_types with percent in hundredths or amount_minor + rule/rule_config, student_discounts with pending/approved/rejected/revoked), maker-checker approval, settings `fees.discount_stacking` + `fees.discount_cap_percent`. Rule-based types are applied by the 1.13 engine.
- 2026-12-04 — 1.11 Fees setup: migration 00011 (fee_heads, fee_structures with NULLS NOT DISTINCT category override, fee_structure_lines, installment_plans), `fees` module: heads (+ idempotent defaults, tenant-wide only, in-use guard), structures with line upsert by head + annual totals, installment plans (percent in hundredths, exact integer split, single default). Closed years read-only.
- 2026-12-04 — 1.10 CSV import: River job queue (`core/jobs`, River schema migrated by `migrations.Up` / `cmd/migrate`), migration 00010 `imports`, student import with header auto-mapping + aliases, day-first dates, guardian matching by phone, validation = dry run of the real admission in savepoints (rolled back), all-or-nothing commit job with skip_invalid. Error-report file waits for 1.16 uploads.
- 2026-12-04 — 1.9 Students: migration 00009 (students, guardians, student_guardians, enrollments, electives, documents, transfers), `students` module — admission in one tx (sequence number, new/existing guardians with primary/fee-payer defaults, first enrollment with section capacity + roll checks), list with search (name/admission/guardian phone) + class/section/year filters, 360° view with siblings, guardian search/CRUD/link rules, placement changes. Admission-number template setting, electives, documents and transfers APIs still to do.
- 2026-12-04 — 1.8 HR: migration 00008 (employees + deferred employee FKs, teacher_assignments), `hr` module (directory with search/filters/cursor, profile, status/exit), codes from number sequences via `numbersAdapter`; teacher assignments + class teacher in `academics`. Bank details encryption deferred (needs a KMS/key decision).
- 2026-12-04 — 1.7 Academics: migration 00007 (class_levels, classes, sections, subjects, elective_groups, class_subjects, houses), `academics` module, curriculum upsert keeping IDs, exact marks (numeric ↔ JSON number, no floats), clone-from-last-year, closed-year guard. Teacher assignments moved to 1.8 (need employees).
- 2026-12-04 — 1.6b: migration 00006 (calendar_events, weekly_offs, buildings, rooms, departments, designations), calendar + working-days service (`ClosedDays` for attendance/fees), infra CRUD, seeded departments/designations + Sunday off. Integration test green.
- 2026-12-04 — 1.6 School setup: `school` module (profile, branches with plan limit, academic years + terms with rollover, settings registry with branch overrides, number sequences + gap-free `NextNumber`). Sign-up bootstrap moved to `school` via `platform.Setup`. Migration 00005. Integration test incl. concurrent numbering + branch scope.
- 2026-12-04 — 1.5 Users & roles: invites (new + existing accounts, accept flow), role assignment (branch-scoped), suspend/reactivate, custom roles, permission catalog, audit-log list. Anti-escalation (subset rule) + last-owner guard. Integration tests green.
- 2026-12-04 — Phase 1 items 1.1–1.4: migration 00004 (plans seed, brand_hue, self_access), role templates + permission sync, `iam` + `platform` modules, audit writer, log mailer, per-IP rate limiting, integration harness + RLS isolation & refresh-reuse tests, CI Postgres job. Smoke-tested sign-up → login → /me → refresh → reset.
- 2026-12-04 — Phase 0 done: planning docs, Go skeleton, core packages, migrations 1–3, skills, CI. Tests green.
