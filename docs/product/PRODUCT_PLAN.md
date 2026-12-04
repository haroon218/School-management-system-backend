# Product Plan — School Management SaaS

> **Synced document.** This file is the same in both repos (`School-management-system-backend` is the
> source of truth). If you change it, copy it into `School-management-systenm-frontend/docs/product/` too.

## 1. Vision

A multi-tenant SaaS that runs a whole school or school chain: admissions, academics, attendance, timetables,
exams and results, fees and finance, payroll and HR, communication, activities, transport, hostel, library and
inventory. Each portal (Platform, School Admin, Teacher, Parent, Student, Accountant) shows only what that role needs,
on fast, well-designed dashboards.

## 2. Tenancy model

```
Platform (us)
 └── Tenant  = a School organization (single school or a chain/trust)   ← billing & subscription unit
      └── Branch = a campus of that school (≥ 1, "Main Campus" created by default)
           └── Academic data (classes, students, fees, …) belongs to a branch + academic year
```

- Each tenant gets a subdomain (`{slug}.app-domain.com`) and can add a custom domain later.
- All tenant data lives in one PostgreSQL database. Every tenant table has `tenant_id`, and Postgres Row-Level
  Security (RLS) enforces it as a second line of defence.
- A user (identified by email or phone) can belong to several tenants. A parent with children in two schools
  uses one login.

## 3. Personas and portals

| Persona | Portal | Core jobs |
|---|---|---|
| Platform super-admin / support | Platform console | Onboard schools, plans and billing, feature flags, support impersonation (audited) |
| School owner / principal | School admin | Configure the school, see KPIs, approvals |
| Branch admin / office staff | School admin | Admissions, students, staff, timetable, notices |
| Accountant | School admin (finance) | Fee structures, invoices, collections, expenses, payroll, ledgers |
| Teacher | Teacher portal | Attendance, marks entry, homework, timetable, class messages, leave |
| Parent / guardian | Parent portal (web + mobile) | Children's attendance, results, fees and online payment, notices, messaging |
| Student | Student portal | Timetable, homework, results, materials, quizzes |
| HR manager | School admin (HR) | Staff records, contracts, leave, staff attendance, payroll inputs |
| Librarian, transport, hostel, store manager | School admin (module views) | Their module only |

The roles above are **system role templates**. Each school can clone them and edit permissions (see `MODULES.md → IAM`).

## 4. Module map

| # | Module | Phase |
|---|---|---|
| M00 | Platform & Subscriptions (SaaS) | 1 |
| M01 | Identity & Access (IAM, RBAC, audit) | 1 |
| M02 | School Setup (profile, branches, academic years, terms, calendar, settings) | 1 |
| M03 | Academic Structure (classes, sections, subjects, curriculum) | 1 |
| M04 | Students & Guardians (profiles, relationships, documents, promotion) | 1 |
| M05 | Admissions (enquiry → application → test → enrolment) | 2 |
| M06 | Staff & HR (employees, departments, contracts, leave) | 1 (basic) / 3 (full) |
| M07 | Fees & Billing (fee structures, discounts, invoices, payments, fines) | 1 |
| M08 | Attendance (students, staff, leave requests) | 2 |
| M09 | Timetable (bell schedules, slots, substitutions) | 2 |
| M10 | Examinations & Results (exams, tests, marks, grading, report cards) | 2 |
| M11 | Homework & Learning (assignments, materials, online quizzes) | 3 |
| M12 | Communication (announcements, messaging, SMS/email/push, templates) | 2 |
| M13 | Payroll (salary structures, payroll runs, payslips, loans) | 3 |
| M14 | Accounting / ERP (chart of accounts, journals, expenses, budgets) | 3 |
| M15 | Activities & Events (clubs, sports, events, achievements, school calendar) | 4 |
| M16 | Library | 4 |
| M17 | Transport | 4 |
| M18 | Hostel | 4 |
| M19 | Inventory, Assets & Store | 4 |
| M20 | Front Office (visitors, gate passes, complaints) | 4 |
| M21 | Health & Discipline | 4 |
| M22 | Documents & Certificates (ID cards, certificates, PDF templates) | 2 |
| M23 | Reports & Analytics (role dashboards, exports) | Every phase |
| M24 | Files, Imports & Integrations (S3 storage, CSV import, payment gateways, biometric) | Every phase |

## 5. Delivery phases

| Phase | Goal | Modules | Exit criteria |
|---|---|---|---|
| **0 — Foundation** | Project skeletons, standards, CI, design system, auth plumbing | — | Both apps build; health endpoint; login screen; app shell; 15+ shared UI components |
| **1 — MVP "run the office"** | Register a school, set it up, enrol students, bill and collect fees | M00–M04, M06 basic, M07 | A school can onboard by itself, import students, generate fee invoices with discounts and record payments; dashboards for admin and accountant |
| **2 — Academic operations** | Day-to-day teaching | M05, M08, M09, M10, M12, M22 | Attendance, timetable, exams with report cards, parent notifications |
| **3 — Back office ERP** | Money and people | M06 full, M11, M13, M14 | Payroll run with payslips; double-entry ledger linked to fees and payroll |
| **4 — Campus life** | Everything else on campus | M15–M21 | Library, transport, hostel, inventory, activities live |
| **5 — Scale & delight** | Growth | Mobile apps, analytics, AI insights, integrations marketplace | — |

## 6. Non-functional requirements

| Area | Target |
|---|---|
| Performance | API p95 < 200 ms for reads and < 400 ms for writes; dashboard first paint < 1.5 s on 4G; Angular initial bundle < 300 KB gzip |
| Scale | 5,000 tenants, 10 M students in total, 2,000 req/s on modest hardware (modular monolith with horizontal API replicas) |
| Availability | 99.9 % monthly |
| Security | OWASP ASVS L2; argon2id passwords; MFA for admins; RLS tenant isolation; full audit log; PII encrypted at rest |
| Privacy | Data export and delete per tenant; guardians see only their own wards |
| Localisation | i18n (English first, Urdu/Arabic RTL-ready), per-tenant currency, timezone, date format and academic-year pattern |
| Accessibility | WCAG 2.2 AA |
| Offline tolerance | Teacher attendance and marks entry queue writes and retry (Phase 2) |

## 7. Glossary

- **Academic year (session):** e.g. 2026–2027. Most records are scoped to one.
- **Term:** a subdivision of an academic year (semester or quarter). Exams and fee installments can be tied to a term.
- **Class (grade):** e.g. Grade 5. **Section:** e.g. 5-A. A student is enrolled into one section per academic year.
- **Fee head:** a type of charge (Tuition, Admission, Lab, Transport). **Fee structure:** the fee heads and amounts for a class in an academic year.
- **Invoice (challan):** a bill issued to a student for one or more fee heads for a period.
- **Guardian:** a parent or other responsible adult linked to a student through a relationship (Father, Mother, Guardian …).
