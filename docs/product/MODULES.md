# Module Specifications

> **Synced document**, the same in both repos (source of truth: backend). Tables and columns are in the backend's
> `docs/DATABASE.md`. Screens and routes are in the frontend's `docs/UI_MODULES.md`.
> Each module lists **Features**, **Business rules** and its **Permission prefix**. A permission has the form
> `<prefix>.<resource>.<action>`, where `<action>` is one of `view|create|update|delete|approve|export|manage`.

---

## M00 Platform & Subscriptions — `platform.*`
**Features**
- Public school sign-up wizard: school name, slug/subdomain, owner account, country, currency, timezone, plan → creates the tenant, its first branch, a default academic year, the default roles and the owner user.
- Plans: Free trial (30 days), Starter, Growth, Enterprise. Limits: students, branches, storage, SMS credits, and modules enabled.
- Subscriptions and billing: monthly or yearly billing, invoices to tenants, payment gateway (Stripe, plus local gateways such as JazzCash, Easypaisa or bank transfer), grace period, then suspension. **Suspended** means read-only access, never deletion.
- Feature flags per plan and per tenant.
- Platform console: tenant list, usage metrics, impersonation ("login as", time-boxed and audited), announcements to all tenants, support tickets.
- Tenant lifecycle: `trial → active → past_due → suspended → cancelled → purged` (purged only after a retention period and a data export).

**Rules**
- A slug is unique, lowercase, 3–40 characters, and cannot be a reserved word (`www`, `api`, `admin` …).
- Usage limits are checked on create (for example, adding a student beyond the plan limit is refused with `402 plan_limit_reached`).

## M01 Identity & Access — `iam.*`
**Features**
- Log in with email or phone plus a password. Optional TOTP MFA, mandatory for owners and admins on paid plans. Magic-link login for parents is optional.
- JWT access token (15 min) and a rotating refresh token (30 days, stored as a hash, reuse detection revokes the whole chain).
- Invitations: an admin invites staff, parents or students by email or SMS, and the invitee sets a password.
- Password reset and account lockout after 10 failed attempts within 15 minutes.
- RBAC: permissions (fixed catalog in code) → roles (per tenant, cloned from system templates) → user role assignments scoped to the **tenant** or to **branch(es)**.
- Data scopes on top of RBAC: a teacher sees only their own sections and subjects, a guardian only their own wards, a student only themself.
- Sessions list and "log out other devices".
- Audit log: who did what, when, from which IP, with a before/after diff for sensitive entities (fees, marks, payroll, roles).

**System role templates:** Owner, Principal, Branch Admin, Accountant, HR Manager, Teacher, Class Teacher, Parent, Student, Librarian, Transport Manager, Hostel Warden, Store Keeper, Receptionist.

## M02 School Setup — `school.*`
**Features**
- School profile: name, logo, contact details, registration number, affiliation board, motto, and the theme colour used on the frontend.
- Branches (campuses): address, contact details, principal, and settings that can override school defaults.
- Academic years: name, start and end date, status (`planned|active|closed`). Exactly one is **active** per branch. Closing a year locks its attendance, marks and invoices against edits unless a user has `school.academic_year.manage`.
- Terms within the year (semester or quarter).
- School calendar: holidays, events, working-day rules (weekly offs per branch).
- Infrastructure: buildings and rooms (capacity, type: classroom/lab/hall).
- Departments (Science, Admin …) and designations (Teacher, Senior Teacher, Clerk …).
- Settings registry (key/value with a JSON schema): grading defaults, roll-number format, admission-number format, invoice numbering, attendance mode (daily or per period), and the late-fee policy.
- Number sequences: gap-free, per tenant/branch/year, for admission numbers, invoice numbers and receipt numbers.
- Custom fields (D093): the school adds its own fields to student, guardian and staff records (text, paragraph, number, date, dropdown, checklist, yes/no, phone, email) with required, help text, order, "show in lists" and on/off. Forms, profiles, the student list (column and `cf.<key>` filter), CSV exports and the register reports use them.

## M03 Academic Structure — `academics.*`
**Features**
- Classes (grades) with an ordering (for promotion) and an optional **level** (Pre-primary, Primary, Middle, Secondary, Higher).
- Sections per class per academic year: capacity, class teacher, room.
- Subjects: code, name, type (`core|elective|co_scholastic`), and whether the subject is graded or marked.
- Class subjects: subjects offered in a class in a year, with periods per week and the max/pass marks defaults.
- Teacher assignments: which teacher teaches which subject in which section. This drives timetable, attendance and marks-entry permissions.
- Elective groups: a student chooses N of M electives.
- Curriculum and syllabus: units/chapters per class subject, lesson plans with progress tracking (Phase 3).
- Houses (Red, Blue …) for activities.

**Rules:** Sections and teacher assignments are scoped to an academic year. A new year can copy the previous year's structure with "Clone from last year".

## M04 Students & Guardians — `students.*`
**Features**
- Student profile: admission no (from the sequence), names, date of birth, gender, blood group, national ID / B-form, photo, religion, nationality, address, previous school, medical notes, custom fields.
- Guardians as separate people. **Many-to-many** with students through `student_guardians` (relationship: father, mother, guardian, grandparent, sibling, other; flags: `is_primary_contact`, `is_fee_payer`, `can_pickup`, `lives_with`). Siblings are worked out from shared guardians and drive sibling discounts.
- Enrollment per academic year: class, section, roll number, status (`active|promoted|detained|transferred|left|graduated|suspended`).
- Documents (birth certificate, previous results …) stored as files with metadata.
- Promotion wizard at year end: bulk promote, detain or graduate, with section reassignment.
- Transfer between branches, and leaving with a School Leaving Certificate (generated in M22).
- Bulk CSV/Excel import with validation, preview and per-row errors.
- Student 360° view: profile, guardians, attendance %, fee balance, results, activities, discipline and health in one page.

## M05 Admissions — `admissions.*`
**Features**
- Enquiries (lead CRM): source, follow-ups, status pipeline (`new → contacted → visited → applied → lost`).
- Online application form (public page per branch, fields configurable), document upload, application fee payment.
- Admission tests and interviews: schedule, marks, result.
- Decision `accepted|waitlisted|rejected`, and offer letter.
- Enrolment converts an accepted application into a student plus guardians plus an enrollment, and creates the admission-fee invoice.
- Seat availability per class/section.

## M06 Staff & HR — `hr.*`
**Features**
- Employee profile: employee code, personal details, CNIC/ID, contact, emergency contact, qualifications, experience, joining date, department, designation, employment type (`permanent|contract|visiting|probation`), bank details, documents.
- Contracts with history (start, end, salary reference, terms).
- Leave types (Casual, Sick, Annual, Maternity …) with yearly quotas, accrual and carry-forward rules. Leave requests go through an approval workflow (multi-level, optional).
- Staff attendance (manual, biometric import or geo/QR check-in), late arrival and early leave rules.
- Recruitment pipeline (Phase 4): job openings, applicants, interviews.
- Exit: resignation, termination, final settlement (links to payroll).
- Teachers are employees with `is_teaching = true` plus teacher assignments (M03).

## M07 Fees & Billing — `fees.*`
**Features**
- **Fee heads:** Tuition, Admission, Annual, Exam, Lab, Transport, Hostel, Computer, Fine, Misc. Attributes: frequency (`one_time|monthly|quarterly|term|yearly`), refundable flag, taxable flag, GL account mapping (for M14).
- **Fee structures:** per branch, academic year and class (an optional section or category override, e.g. a "new admission" category). Each structure has lines (fee head + amount + frequency + due day).
- **Installment plans:** split yearly fees into installments with due dates (monthly, quarterly, custom schedule).
- **Discounts and concessions:**
  - Discount types: `percentage|fixed`, applied to specific fee heads or all, with an optional cap.
  - Rule-based (automatic): sibling (2nd child 10 %, 3rd child 15 % …), staff child, early payment, and by category.
  - Manual per student: merit scholarship, need-based. Needs an approver (permission `fees.discount.approve`), a validity period and a reason.
  - Stacking policy per tenant: `best_only` or `stack_with_cap` (a cap % of gross).
- **Fines:** late fee (fixed per day, fixed once, or %), cheque bounce fine, with a waiver workflow.
- **Invoice generation:** bulk monthly or per installment for a class, section or the whole branch. Runs as a background job and is idempotent (one invoice per student per period). Includes arrears carried forward as a line, or as a separate open balance (setting).
- **Invoice / challan:** a printable bank challan (multiple copies: bank, school, student) with a barcode or QR, and a payment link.
- **Payments:** cash, cheque, bank deposit, bank transfer, card, online gateway, wallet. Partial payments are allowed and allocated to the oldest dues first (FIFO), or by a chosen allocation. Receipts get a gap-free number.
- **Advance and credit balance** per student (overpayments) that is auto-applied to future invoices.
- **Refunds and adjustments** (credit notes) need approval.
- **Student ledger:** a running statement per student and per family (all siblings).
- **Defaulters and reminders:** ageing buckets (0–30, 31–60, 61–90, 90+), automated SMS/email/WhatsApp reminders, and an optional block on result cards or admit cards for defaulters (tenant setting).
- **Reports:** collection by day, mode, cashier and fee head; outstanding; concessions given; projected vs collected.

**Rules**
- Money is stored as integer **minor units** (paisa/cents) with the tenant currency. Floats are never used.
- An issued invoice is immutable. Changes are made through credit notes or adjustments, never by editing amounts.
- Invoice total = Σ(lines) − Σ(discounts) + fines. Each line keeps its own `gross`, `discount` and `net`.
- Fee generation and payment posting create journal entries in M14 once accounting is enabled.

## M08 Attendance — `attendance.*`
**Features**
- Student attendance per day or per period (branch setting). Statuses: `present|absent|late|half_day|leave|excused`.
- Fast marking UI: all present by default, tap to change. Bulk via a register view. Offline queue on mobile.
- Leave requests from parents with teacher or admin approval, which mark attendance as `leave` automatically.
- Absence alerts to guardians (SMS/push) at a configurable time.
- Staff attendance (with M06), including biometric device import.
- Reports: daily summary, monthly register, attendance % per student/section, chronic-absentee list.
- **Rule:** attendance for a closed academic year or a holiday cannot be edited without `attendance.override`.

## M09 Timetable — `timetable.*`
**Features**
- Bell schedules (period templates) per branch, with different schedules per day (e.g. a short Friday).
- Timetable grid per section: day × period → subject, teacher, room.
- Conflict detection (hard rules): a teacher double-booked, a room double-booked, the teacher's max periods per day. Soft rules: subject periods per week met.
- Auto-generate (Phase 5, constraint solver) and manual drag-and-drop editing.
- Substitutions when a teacher is on leave, suggesting a free and qualified teacher.
- Views: by section, by teacher, by room. Published versions with an effective date.

## M10 Examinations & Results — `exams.*`
**Features**
- Assessment types: term exam, mid-term, final, monthly test, class test, quiz, practical, project, assignment, with weightage.
- Exam definition: name, term, classes, assessment type, schedule (date sheet: subject, date, time, room, invigilator).
- Admit cards (they can be blocked for fee defaulters, per setting).
- Marks entry: by subject teacher for their sections only. Supports grade-only subjects, absent/exempt flags, and practical plus theory components. A lock / submit / approve workflow.
- Grading scales (A+ ≥ 90 …) and GPA scales per tenant or level.
- Result computation (a background job): totals, percentage, grade, GPA, pass/fail per subject and overall, position/rank in section and class (ties handled), and a weighted aggregate across exams (e.g. Final = 30 % Mid + 70 % Final).
- Report cards: PDF templates per school, teacher remarks, principal signature, attendance summary, co-scholastic grades.
- Result publication to parents (a single publish action, with notification).
- Analytics: subject-wise averages, toppers, weak students, teacher performance.

## M11 Homework & Learning — `learning.*`
- Homework and assignments per section/subject with attachments, due date and submission by student (file or text), grading and feedback.
- Study materials library per class subject.
- Online quizzes (MCQ, true/false, short answer) with auto-grading, timer and attempts.
- Lesson plans and syllabus coverage tracking (with M03).

## M12 Communication — `comms.*`
- Announcements and notices: audience targeting by branch, class, section, role or specific users; attachments; scheduled publish; read receipts.
- Messaging: teacher ↔ guardian 1:1 threads, and class group broadcasts (one-way by default).
- Notification centre (in-app), push (FCM), email (SMTP/SES), SMS (pluggable providers), WhatsApp Business API.
- Templates with variables (`{{student.name}}`, `{{invoice.amount}}`) per channel and language.
- Event triggers: absence, fee due/overdue, result published, homework assigned, leave approved …
- Delivery log and credit usage (SMS credits per plan).
- Circulars needing guardian acknowledgement (e.g. trip consent forms).

## M13 Payroll — `payroll.*`
- Salary components: earnings (Basic, House Rent, Medical, Conveyance, Overtime …) and deductions (Tax, Provident Fund, EOBI, Loan installment, Absence deduction, Advance), each fixed or formula-based (`basic * 0.45`).
- Salary structures (templates) assigned to employees, with a revision history (increments).
- Payroll run per month and branch: `draft → computed → approved → paid → locked`. Pulls attendance and leave (unpaid leave deduction), loans and advances.
- Payslips (PDF, emailed), and a bank transfer file (CSV per bank format).
- Loans and advances with an installment schedule auto-deducted.
- Tax slabs per country/year (configurable), and year-end tax certificate.
- Posts a journal to M14.

## M14 Accounting / ERP — `accounts.*`
- Chart of accounts (a tree: Assets, Liabilities, Equity, Income, Expenses), seeded per tenant.
- Double-entry journal: every financial event (fee invoice, payment, refund, payroll, expense, purchase) posts a balanced entry. Manual journal vouchers need approval.
- Expenses: categories, vendors, bills, payments, attachments, approval workflow.
- Other income (canteen rent, donations …).
- Bank and cash accounts, and bank reconciliation.
- Budgets per department or category with variance tracking.
- Fiscal years and period close.
- Reports: trial balance, P&L, balance sheet, cash flow, day book, general ledger.

## M15 Activities & Events — `activities.*`
- Clubs and co-curricular activities (Debate, Robotics, Football): in-charge teacher, members, schedule, optional activity fee (links to M07).
- Events: sports day, annual function, trips. Participants, roles, consent forms (via M12), budget, gallery.
- Competitions and achievements recorded on the student profile and printed on report cards.
- Houses with points.

## M16 Library — `library.*`
- Catalog (ISBN, title, author, publisher, category, rack), copies with an accession number and barcode.
- Issue and return to students and staff, due dates, renewals, reservations, a fine policy (fine posted to the student fee ledger).
- Reports: overdue, popular books, inventory.

## M17 Transport — `transport.*`
- Vehicles (registration, capacity, fitness/insurance expiry alerts), drivers and conductors (from employees).
- Routes, stops (with geo coordinates) and pickup/drop times.
- Student assignment to route and stop, which creates a transport fee head line on their invoices.
- Live tracking integration (Phase 5), and boarding attendance.

## M18 Hostel — `hostel.*`
- Hostels, floors, rooms, beds. Allocation per student per year. Hostel fees through M07.
- Mess menu, visitor log, leave / out-pass.

## M19 Inventory, Assets & Store — `inventory.*`
- Items, categories, units, stock per store/location, stock movements (in, out, transfer, adjust).
- Vendors, purchase orders, goods receipt, which posts to M14.
- School store sales (uniforms, books) to students, charged to the fee ledger or paid in cash.
- Fixed assets register with depreciation and assignment to rooms or staff.

## M20 Front Office — `frontoffice.*`
- Visitor log (purpose, whom to meet, in/out time, photo).
- Student gate pass and early pickup, verified against guardians allowed to pick up.
- Complaints and grievances with status tracking. Postal dispatch and receive log. Phone call log.

## M21 Health & Discipline — `welfare.*`
- Medical profile, infirmary visits, vaccinations, allergies (shown as an alert on the student profile).
- Discipline incidents, actions, and parent notification. Positive behaviour points.

## M22 Documents & Certificates — `documents.*`
- Template designer (HTML → PDF) for ID cards, certificates (character, leaving, bonafide), admit cards, report cards, challans, receipts, payslips.
- Bulk generation and printing. A verification QR code on issued certificates.
- Issued-certificate register with a serial number.

## M23 Reports & Analytics — `reports.*`
- Role dashboards:
  - **Owner/Principal:** enrolment trend, today's attendance, fee collection vs target, outstanding, staff present, upcoming events, results overview.
  - **Accountant:** today's collection, by mode, defaulters, expenses vs income.
  - **Teacher:** today's timetable, pending attendance, pending marks entry, homework submissions.
  - **Parent:** each child's attendance, upcoming fees, latest results, notices.
- Report builder with saved filters. Export to CSV, Excel and PDF (async job for large exports).
- Platform analytics: MRR, churn, active tenants.

## M24 Files, Imports & Integrations — `system.*`
- File storage on S3-compatible object storage, using pre-signed upload/download and per-tenant prefixes.
- Generic import framework: upload → map columns → validate → preview → commit (a job), with an error report.
- Payment gateways, SMS gateways, biometric devices, Google/Microsoft SSO, a webhook outbox for third parties.

---

## Cross-cutting rules (all modules)

1. Every query is tenant-scoped, and branch- and year-scoped where the entity is.
2. Soft delete (`deleted_at`) applies to master data. Financial and academic records are **never** hard-deleted, only voided or reversed with an audit entry.
3. Every list endpoint supports search, filters, sort, pagination and export.
4. Every mutation of financial, marks, attendance or role data writes an audit-log entry.
5. Everything user-facing is i18n-ready: no hard-coded strings in the UI, and templates exist per language.
