# Module enhancements — Phase 7 (and the rest of Phase 6)

Goal: every module matches or beats what schools expect from a market-leading school ERP, and every rule a school
might want different is a setting, not a code change. Audit 2026-12-08: all 24 modules are feature-complete against
MODULES.md (168 tables), but depth is thin. Pass rules are fixed, payroll has no overtime, arrears or statutory
schemes, HR has no shifts, recruitment or appraisals, and approvals have one step everywhere.

Rules for every item: API + UI + tests + docs, one item at a time, a DECISIONS entry for each new rule. Settings
live with the module (rule tables per class level, department or designation where schools differ), and defaults
reproduce today's behaviour so no school changes on upgrade.

Status: ✅ done · ⏳ in progress · blank = planned. Build order is top to bottom (Wave 1 = what the owner asked for
first: exams, payroll, HR).

## Resume here (read first after "continue")

- **Current item:** E4 Admit cards. **Step:** frontend (backend pushed: migration 00069, `exams/admit.go` + `admit_card.html`, fees `OverdueByStudent`, routes, OpenAPI; D097 entry still to write). Local Mid-term exam has block_defaulters=true for testing (set back to false after).
- Steps for every item: backend (migration → queries → service → routes → unit/integration tests → OpenAPI) →
  frontend (models → api + demo → screens → specs) → local E2E (`scratchpad/e2e`) → DECISIONS entry → status here →
  PROGRESS in both repos → commit + push both → check Render deploy and the live page.
- Update the two lines above whenever a step finishes, so a new session knows where to pick up.
- Skipped on purpose (need the owner's accounts): payment gateways, SMS/WhatsApp, push, AI insights, SSO.

## Gaps against MODULES.md found in the 2026-12-08 audit (added to the waves below)

- M01: TOTP two-factor login, sessions list with "log out other devices" → **I1**, **I2** (Wave 3).
- M10: admit cards → E4. M22/M04: ID cards → S1. M24: webhook outbox → **W1** (Wave 3). Staff biometric import → H3.

## Wave 1 — Exams (M10)

| # | Item | Status |
|---|---|---|
| E1 | **Result rules per class level**: pass by subject (% or marks, theory/practical separately), aggregate minimum, compulsory subjects, "fail in more than N subjects = fail, up to N = supplementary"; grace marks (per subject and total cap, only to reach a pass); absence codes (Absent, Medical, Exempt, Late) and how each counts; rounding; rank method (competition 1-2-2-4 or dense 1-2-2-3, by percentage then by tie-break); result statuses (Pass, Pass by grace, Supplementary, Fail, Withheld) | ✅ D094 (theory/practical pass, total grace cap, "Late" code and a separate "Pass by grace" status deferred; the outcome note explains grace) |
| E2 | **Mark entry controls**: entry window and deadline per exam with teacher reminders; progress board per paper/section/teacher; CSV/Excel mark import; moderation of a paper (add, scale with cap) with audit; unlock requests after approval with a reason | ✅ D095 (an entry window start, per-paper deadlines and SMS reminders deferred) |
| E3 | **Date sheet and seating**: exam sessions (morning/afternoon), clash checks (class twice a day, invigilator double-booked, room over capacity), publish the date sheet to families; seating plan generator (rooms and capacity, mix classes, roll order, gaps), printable room charts and door lists; fair invigilation roster | ✅ D096 |
| E4 | **Admit cards**: per-exam card with photo, roll/seat, papers with dates and rooms, instructions; withheld for fee defaulters (exam setting); bulk PDF per class; QR to verify | |
| E5 | **Supplementary and improvement exams**: an exam linked to an earlier one for students with supplementary results (or opted in for improvement); the better/new mark replaces, the final status is recomputed | |
| E6 | **Result analysis**: per class/section/subject average, pass %, grade distribution, toppers and subject toppers, teacher-wise results, comparison across exams and years, student trend, weak-student list; all exportable | |
| E7 | **Report card designer**: per class level choose blocks (marks, grades, co-scholastic, attendance, rank, graph, remarks, signatures, grade key), remarks bank by grade band and bulk remarks entry, publish date, parent acknowledgement | |
| E8 | **Question bank and paper generator**: questions by subject/chapter/topic/difficulty/type/marks with answers, a blueprint picks questions, print-ready paper with sections and answer key | |
| E9 | **Recheck requests**: families ask for a recheck per paper (fee optional), teacher outcome, mark change audited and result recomputed | |
| E10 | **Cumulative results**: GPA/CGPA across terms and years, transcript PDF | |

## Wave 1 — HR (M06) and Payroll (M13)

| # | Item | Status |
|---|---|---|
| H1 | **Approval workflows** (Phase 6.8): multi-step chains by request type with conditions (amount, department, branch, days), approver = role, reporting manager or named person, delegation while on leave, escalation after N days; used by leave, claims, payroll runs, concessions, purchase orders, expenses | |
| P1 | **One-time earnings and deductions** per run (bonus, arrears, fines, allowances, advance recovery override), entered or imported by CSV, on the payslip | |
| P2 | **Attendance rules into pay**: late marks (e.g. 3 lates = ½ day), unapproved absence = loss of pay, half days, early leaving; overtime hours × rate (by component or hourly rate × multiplier) | |
| P3 | **Statutory and voluntary schemes**: provident fund, EOBI, social security, pension, health insurance — employee and employer share (% of a base or fixed), caps and ceilings; employer cost in the accrual; contribution reports; gratuity accrual | |
| P4 | **Increments and arrears**: bulk increment (% or fixed, by department/designation/grade) with an effective date; backdated revisions create arrears in the next run automatically | |
| P5 | **Holds and payment modes**: hold/release an employee in a run, pay by bank, cash or cheque per employee, partial pay | |
| P6 | **Payslips out**: email payslips when a run is locked; payslip shows YTD, leave balance and attendance (school chooses) | |
| P7 | **Reimbursement claims**: staff claim with receipts, approval, paid through payroll or Accounts | |
| P8 | **Payroll reports**: salary register, bank advice, component summary, department cost, YTD, scheme challans, change vs last month | |
| P9 | **Full and final**: leave encashment, gratuity, notice-pay recovery and pending loans in the settlement | |
| H2 | **Leave policies**: accrual (monthly/yearly, pro-rata from joining), carry-forward cap and expiry, encashment, sandwich rule, minimum notice, max consecutive days, document required after N days, half day and short leave (hours), comp-off for holiday work, eligibility (gender, probation, designation) | |
| H3 | **Shifts and staff attendance rules**: shifts with in/out times, grace, half-day threshold, early leaving, weekly offs per shift; rosters; CSV/biometric import; self check-in; regularisation requests | |
| H4 | **Recruitment**: job openings, careers page, applications, stage pipeline, interviews with panel scorecards, offer letter, hire → employee | |
| H5 | **Onboarding and exit checklists**: tasks per designation; exit clearance from library, accounts, inventory, hostel | |
| H6 | **Probation and confirmation**: due alerts, confirm or extend, letters | |
| H7 | **Appraisals**: cycles, KPI templates per designation, self and manager review, ratings, feeds increments | |
| H8 | **Training**: sessions, attendance, certificates, CPD hours per teacher | |
| H9 | **Disciplinary**: warnings, show-cause notices, letters, history | |
| H10 | **Letters and IDs**: experience and salary certificates from templates, staff ID cards, document expiry alerts, org chart | |
| H11 | **Self-service**: staff ask to update their profile (approved), see attendance, leave, payslips, claims | |

## Wave 2 — Fees (M07), Attendance (M08), Admissions (M05), Students (M04)

| # | Item | Status |
|---|---|---|
| F1 | Optional fee heads with per-student opt-in (transport, lunch, computer lab) (6.5) | |
| F2 | Proration for mid-year admission and leaving (6.5) | |
| F3 | Partial payment rules: minimum, allocation order (oldest first or head priority) (6.5) | |
| F4 | Family challan: one voucher for siblings (6.5) | |
| F5 | Cheque lifecycle: received → deposited → cleared or bounced with a bounce charge (6.6) | |
| F6 | Parent payment proof upload and verification (6.6) | |
| F7 | Reminder schedules: before due, after due with repeats, quiet hours, channels (6.7) | |
| F8 | Scholarships: merit/need, % or fixed, conditions, renewal per year | |
| F9 | Concession requests with approval (H1) | |
| F10 | Refunds and security deposits | |
| F11 | Challan and receipt designer: copies (bank/school/student), several banks, logo, notes | |
| F12 | Cashier day close: collections by mode and user, handover | |
| F13 | Defaulter actions: block results, admit cards or portal; letters | |
| F14 | Fee quote for enquiries | |
| A1 | Parent leave requests for children, class-teacher approval | |
| A2 | Late arrivals and late slips | |
| A3 | Attendance policies: minimum % for exam eligibility, alerts at thresholds | |
| A4 | Absence alert settings: immediate or daily digest, channels | |
| A5 | Biometric/RFID/QR import | |
| A6 | Attendance lock after N days, edit requests | |
| A7 | Consecutive-absence follow-up tasks | |
| AD1 | Entrance tests: schedule, rooms, marks, merit list | |
| AD2 | Interview scheduling | |
| AD3 | Seat matrix per class with quotas (sibling, staff child) | |
| AD4 | Waitlist with auto-offer | |
| AD5 | Offer letter with fee deadline and admission invoice | |
| AD6 | Enquiry source and campaign tracking, conversion funnel | |
| S1 | ID card designer and bulk print with QR/barcode | |
| S2 | Certificate workflow (TC, bonafide, character, leaving) with numbering and approval | |
| S3 | Leaving workflow with clearance (fees, library, hostel, transport) | |
| S4 | Student timeline: every event in one place | |
| S5 | Bulk updates: section, house, category, transport | |
| S6 | Alumni records | |

## Wave 3 — Everything else

| # | Item | Status |
|---|---|---|
| C1 | Picklists the school edits (6.2): categories, religions, enquiry sources, leaving reasons, document types, incident types | |
| C2 | Terminology per school (6.3): Class/Section/Roll no/Admission no/Term/House | |
| C3 | Number formats with tokens (6.4) | |
| C4 | Notification rules per event: channels, timing, quiet hours (6.7) | |
| C5 | Onboarding imports (6.11): staff, guardians, opening balances, marks | |
| C6 | Portal controls (6.12): which modules families see | |
| C7 | Urdu and right-to-left, bilingual documents | |
| C8 | Role dashboards with chosen widgets | |
| CM1 | Scheduled and recurring announcements, surveys and polls, PTM slot booking | |
| L1 | Library: barcode labels, book requests, digital links | |
| T1 | Transport: vehicle maintenance and fuel log, document expiry, fee by zone | |
| AC1 | Accounts: cost centres per branch, recurring journals, petty cash, cheque register | |
| FO1 | Front office: appointments, visitor pre-registration, early pick-up with guardian OTP | |
| LR1 | Learning: lesson plan approval, homework analytics, online class links | |
| IN1 | Inventory: reorder alerts, requisitions with approval | |
| I1 | Two-factor login (TOTP) with recovery codes; required for owners/admins when the school turns it on | |
| I2 | Active sessions list, log out one or all other devices | |
| W1 | Webhook outbox: the school registers URLs per event, signed deliveries with retries and a log | |
