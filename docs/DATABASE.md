# Database Design (PostgreSQL 17)

> Canonical schema plan for all modules. **Implemented** tables live in `migrations/*.sql`. When you
> implement a module, turn its section here into a migration and mark it ✅ in `docs/PROGRESS.md`.
> Load only the section you need (search for `## M0x`).

## 0. Conventions (mandatory)

| Rule | Detail |
|---|---|
| Primary key | `id uuid PRIMARY KEY` holding a **UUIDv7**, generated in Go (`uuid.NewV7()`), so keys are time-ordered and index-friendly |
| Tenant column | `tenant_id uuid NOT NULL REFERENCES tenants(id)` on every tenant table, and the **first column of every composite index** |
| Branch / year | `branch_id`, `academic_year_id` where the entity is scoped that way |
| Timestamps | `created_at timestamptz NOT NULL DEFAULT now()`, `updated_at timestamptz NOT NULL DEFAULT now()` (a trigger keeps `updated_at` current) |
| Actor columns | `created_by uuid NULL`, `updated_by uuid NULL` (user ids) on business tables |
| Soft delete | `deleted_at timestamptz NULL` on master data only. Unique indexes are partial: `WHERE deleted_at IS NULL` |
| Money | `bigint` in minor units (`amount_minor`). Currency comes from `tenants.currency` (ISO 4217). Never `numeric` or float in Go |
| Percent | `numeric(5,2)` in the DB, decimal string in the API |
| Enums | `text` + `CHECK (col IN (...))`, not PG enum types, because they are easier to migrate |
| Names | `snake_case`, tables in plural, FK named `<entity>_id`, index `ix_<table>__<cols>`, unique `ux_<table>__<cols>` |
| Flexible data | `jsonb` only for truly dynamic data (custom fields, settings, template variables) |
| RLS | `ALTER TABLE x ENABLE ROW LEVEL SECURITY; CREATE POLICY tenant_isolation ON x USING (tenant_id = current_setting('app.tenant_id')::uuid);` The app sets `SET LOCAL app.tenant_id` per transaction. The migration role bypasses RLS |
| Optimistic locking | `version int NOT NULL DEFAULT 1` on entities edited concurrently (invoices, marks, timetable) |
| Search | `pg_trgm` GIN indexes on name/number columns used by search boxes |
| Partitioning | `audit_logs`, `attendance_records` and `notification_deliveries` are partitioned by month (range on `created_at`/`date`) once they pass about 50 M rows |

Columns `id, tenant_id, created_at, updated_at` are **implied** in every table below unless the table says *(global)*.
Notation: `col type [constraints]`. `?` means nullable. `→ table` means a foreign key.

---

## M00 Platform & Subscriptions

**plans** *(global)* — `code text UQ`, `name text`, `price_monthly_minor bigint`, `price_yearly_minor bigint`, `currency char(3)`, `limits jsonb` (`{"students":500,"branches":1,"storage_mb":5120,"sms_credits":1000}`), `features text[]` (module codes), `is_public bool`, `sort int`

**tenants** *(global)* — `slug citext UQ`, `name text`, `legal_name text?`, `status text CHECK(trial|active|past_due|suspended|cancelled|purged)`, `plan_id → plans`, `trial_ends_at timestamptz?`, `country char(2)`, `currency char(3)`, `timezone text`, `locale text`, `custom_domain citext? UQ`, `logo_file_id uuid?`, `brand_color text?`, `brand_hue smallint? CHECK(0..360)` (OKLCH hue for the frontend theme), `registration_no text?`, `affiliation text?`, `motto text?`, `contact jsonb` ({phone, email, website, address}), `settings jsonb`, `deleted_at?`

**subscriptions** — `plan_id → plans`, `status text CHECK(trialing|active|past_due|cancelled)`, `billing_cycle text CHECK(monthly|yearly)`, `current_period_start date`, `current_period_end date`, `cancel_at timestamptz?`, `gateway text?`, `gateway_ref text?`

**platform_invoices** — `subscription_id → subscriptions`, `number text UQ`, `amount_minor bigint`, `currency char(3)`, `status text CHECK(open|paid|void|uncollectible)`, `due_date date`, `paid_at?`, `gateway_ref?`

**feature_flags** *(global)* — `key text`, `tenant_id uuid?` (NULL = global default), `enabled bool`, `UQ(key, tenant_id)`

**usage_counters** — `metric text` (students|storage_mb|sms), `period date`, `value bigint`, `UQ(tenant_id, metric, period)`

**platform_admins** *(global)* — `user_id → users UQ`, `role text CHECK(super_admin|support|billing)`

---

## M01 Identity & Access

> **tenant_memberships** has a second permissive RLS policy `self_access` (`user_id = current_app_user_id()`, from `app.user_id`) so login can list a user's schools before a tenant is chosen (migration 00004).

**users** *(global — one person, many tenants)* — `email citext? UQ`, `phone text? UQ` (E.164), `password_hash text?` (argon2id), `full_name text`, `avatar_file_id uuid?`, `locale text?`, `email_verified_at?`, `phone_verified_at?`, `mfa_secret_enc bytea?`, `mfa_enabled bool`, `status text CHECK(active|locked|disabled)`, `failed_login_count int`, `locked_until timestamptz?`, `last_login_at?`, `deleted_at?`. CHECK: `email IS NOT NULL OR phone IS NOT NULL`

**tenant_memberships** — `user_id → users`, `status text CHECK(invited|active|suspended)`, `user_type text CHECK(staff|guardian|student|owner)`, `invited_by?`, `joined_at?`, `UQ(tenant_id, user_id)`. Links to the domain profile: `employee_id?`, `guardian_id?`, `student_id?`

**roles** — `name text`, `code text`, `description text?`, `is_system bool` (cloned template, cannot be deleted), `UQ(tenant_id, code)`

**permissions** *(global, seeded from the code catalog)* — `code text PK` (e.g. `fees.invoice.create`), `module text`, `description text`

**role_permissions** — `role_id → roles`, `permission_code → permissions`, `PK(role_id, permission_code)` (tenant_id kept for RLS)

**user_roles** — `membership_id → tenant_memberships`, `role_id → roles`, `branch_id uuid?` (NULL = all branches), `UQ(membership_id, role_id, branch_id)`

**refresh_tokens** *(global)* — `user_id → users`, `tenant_id uuid?`, `token_hash bytea UQ`, `family_id uuid`, `parent_id uuid?`, `user_agent text?`, `ip inet?`, `expires_at timestamptz`, `revoked_at?`, `replaced_by uuid?`

**auth_tokens** *(global, one-time use)* — `user_id`, `purpose text CHECK(password_reset|email_verify|phone_verify|invite|magic_link)`, `token_hash bytea UQ`, `expires_at`, `used_at?`, `meta jsonb?`

**audit_logs** (partitioned monthly) — `actor_user_id uuid?`, `impersonator_id uuid?`, `action text` (e.g. `fees.invoice.void`), `entity_type text`, `entity_id uuid?`, `branch_id uuid?`, `ip inet?`, `user_agent text?`, `before jsonb?`, `after jsonb?`, `request_id text?`. Index: `(tenant_id, entity_type, entity_id)`, `(tenant_id, created_at DESC)`

---

## M02 School Setup

**branches** — `name text`, `code text`, `address jsonb`, `phone text?`, `email text?`, `principal_employee_id uuid?`, `is_main bool`, `settings jsonb`, `status text CHECK(active|inactive)`, `deleted_at?`, `UQ(tenant_id, code)`

**academic_years** — `branch_id → branches`, `name text` (2026-27), `start_date date`, `end_date date`, `status text CHECK(planned|active|closed)`, partial `UQ(branch_id) WHERE status='active'`, CHECK `end_date > start_date`

**terms** — `academic_year_id → academic_years`, `name text`, `sequence smallint`, `start_date`, `end_date`

**calendar_events** — `branch_id uuid?` (NULL = all), `academic_year_id`, `type text CHECK(holiday|event|exam|ptm|vacation|other)`, `title text`, `description text?`, `start_date date`, `end_date date`, `all_day bool`, `audience jsonb?`, `is_working_day bool`

**weekly_offs** — `branch_id`, `weekday smallint CHECK(0..6)`, `UQ(branch_id, weekday)`

**buildings** — `branch_id`, `name`, `floors smallint?`, `deleted_at?`
**rooms** — `branch_id`, `building_id?`, `name`, `code`, `type text CHECK(classroom|lab|hall|library|office|other)`, `capacity int?`, `deleted_at?`

**departments** — `name`, `code`, `head_employee_id?`, `deleted_at?`
**designations** — `name`, `code`, `is_teaching bool`, `deleted_at?`

**settings** — `branch_id uuid?` (NULL = tenant level), `key text`, `value jsonb`, `UQ(tenant_id, branch_id, key)`. Branch value overrides tenant value overrides code default

**number_sequences** — `branch_id uuid?`, `academic_year_id uuid?`, `kind text` (admission|invoice|receipt|employee|certificate|voucher), `prefix text`, `next_value bigint`, `padding smallint`, `UQ(tenant_id, branch_id, academic_year_id, kind)`. Incremented with `UPDATE ... RETURNING` inside the business transaction, so numbering is gap-free

**files** — `owner_type text`, `owner_id uuid?`, `bucket_key text`, `file_name text`, `mime text`, `size_bytes bigint`, `checksum text`, `uploaded_by uuid`, `deleted_at?`

**custom_field_defs** (D093) — `entity text` (student|guardian|employee), `key text` (unique per school+entity, `^[a-z][a-z0-9_]{1,39}$`), `label text`, `type text` (text|textarea|number|date|select|multiselect|boolean|phone|email), `options jsonb` (array), `required bool`, `help text`, `in_list bool`, `sort_order int`, `is_active bool`, `created_by`/`updated_by`. Values are stored in the entity's `custom_fields jsonb`, keyed by `key`.

---

## M03 Academic Structure

**class_levels** — `name`, `sort` (Pre-primary, Primary …)
**classes** — `branch_id`, `class_level_id?`, `name` (Grade 5), `code`, `sort int` (promotion order), `deleted_at?`, `UQ(tenant_id, branch_id, code)`
**sections** — `class_id → classes`, `academic_year_id`, `name` (A), `capacity int?`, `class_teacher_id uuid? → employees`, `room_id?`, `UQ(class_id, academic_year_id, name)`
**subjects** — `name`, `code`, `type text CHECK(core|elective|co_scholastic)`, `assessment_mode text CHECK(marks|grade)`, `color text?`, `deleted_at?`, `UQ(tenant_id, code)`
**class_subjects** — `class_id`, `academic_year_id`, `subject_id`, `periods_per_week smallint?`, `max_marks numeric(6,2)?`, `pass_marks numeric(6,2)?`, `is_optional bool`, `elective_group_id uuid?`, `sort`, `UQ(class_id, academic_year_id, subject_id)`
**elective_groups** — `class_id`, `academic_year_id`, `name`, `min_choices smallint`, `max_choices smallint`
**teacher_assignments** — `academic_year_id`, `section_id`, `subject_id`, `employee_id`, `role text CHECK(primary|assistant)`, `UQ(section_id, subject_id, employee_id)`
**syllabus_units** (D058) — `branch_id`, `academic_year_id`, `class_id`, `subject_id`, `parent_id? → syllabus_units` (topics; one level), `title`, `sort`, `planned_periods smallint?`
**lesson_plans** (D058) — `branch_id`, `academic_year_id`, `section_id`, `subject_id`, `syllabus_unit_id?`, `planned_date date`, `periods smallint`, `title`, `objectives?`, `content?`, `resources?`, `status text CHECK(planned|done|skipped)`, `completed_at?` (set iff done), `reflection?`
**houses** — `branch_id`, `name`, `color`, `master_employee_id?`

---

## M04 Students & Guardians

**students** — `branch_id`, `admission_no text`, `first_name`, `last_name`, `full_name text GENERATED`, `dob date`, `gender text CHECK(male|female|other)`, `blood_group text?`, `national_id text?`, `religion text?`, `nationality char(2)?`, `photo_file_id?`, `address jsonb?`, `previous_school text?`, `admission_date date`, `category text?` (general|staff_child|scholarship …), `house_id?`, `status text CHECK(active|alumni|left|transferred|suspended)`, `custom_fields jsonb`, `deleted_at?`, `UQ(tenant_id, admission_no)`, trigram index on `full_name`

**guardians** — `user_id uuid? → users` (when portal access is granted), `full_name`, `phone text`, `alt_phone text?`, `email citext?`, `national_id text?`, `occupation text?`, `employer text?`, `annual_income_minor bigint?`, `address jsonb?`, `photo_file_id?`, `custom_fields jsonb`, `deleted_at?`, index `(tenant_id, phone)`

**student_guardians** — `student_id`, `guardian_id`, `relationship text CHECK(father|mother|guardian|grandparent|sibling|uncle|aunt|other)`, `is_primary_contact bool`, `is_fee_payer bool`, `can_pickup bool`, `lives_with bool`, `UQ(student_id, guardian_id)`. **Family** = connected students sharing a fee-payer guardian (used for sibling discounts and the family ledger)

**enrollments** — `student_id`, `academic_year_id`, `class_id`, `section_id?`, `roll_no text?`, `status text CHECK(active|promoted|detained|transferred|left|graduated|suspended)`, `enrolled_on date`, `left_on date?`, `leave_reason text?`, partial `UQ(student_id, academic_year_id) WHERE status <> 'transferred'`, index `(tenant_id, section_id, status)`

**student_electives** — `enrollment_id`, `class_subject_id`, `UQ(enrollment_id, class_subject_id)`
**student_documents** — `student_id`, `type text`, `file_id → files`, `verified_by?`, `verified_at?`
**student_transfers** — `student_id`, `from_branch_id`, `to_branch_id`, `date`, `reason`, `approved_by?`

---

## M05 Admissions

**admission_enquiries** — `branch_id`, `student_name`, `guardian_name`, `phone`, `email?`, `class_id?`, `source text` (walk_in|website|referral|social|ad), `status text CHECK(new|contacted|visited|applied|lost)`, `assigned_to uuid?`, `next_follow_up date?`, `notes text?`
**enquiry_followups** — `enquiry_id`, `date`, `mode text`, `note`, `by_user_id`
**admission_applications** — `branch_id`, `academic_year_id`, `class_id`, `enquiry_id?`, `application_no text`, `data jsonb` (form answers), `status text CHECK(draft|submitted|test_scheduled|accepted|waitlisted|rejected|enrolled|withdrawn)`, `test_at timestamptz?`, `test_score numeric?`, `decision_note?`, `fee_invoice_id?`, `student_id?` (after enrolment)
**admission_form_configs** — `branch_id`, `fields jsonb`, `is_open bool`, `application_fee_minor bigint`

---

## M06 Staff & HR

**employees** — `branch_id`, `user_id uuid?`, `employee_code`, `first_name`, `last_name`, `full_name GENERATED`, `gender`, `dob date?`, `national_id?`, `phone`, `email?`, `address jsonb?`, `photo_file_id?`, `department_id?`, `designation_id?`, `employment_type text CHECK(permanent|contract|visiting|probation)`, `is_teaching bool`, `joining_date date`, `exit_date date?`, `status text CHECK(active|on_leave|resigned|terminated)`, `bank_details_enc bytea?`, `qualifications jsonb`, `emergency_contact jsonb?`, `custom_fields jsonb`, `deleted_at?`, `UQ(tenant_id, employee_code)`
**employee_contracts** — `employee_id`, `start_date`, `end_date?`, `type`, `salary_structure_id?`, `terms text?`, `file_id?`
**employee_documents** — `employee_id`, `type`, `file_id`
**leave_types** — `name`, `code`, `yearly_quota numeric(5,1)`, `is_paid bool`, `carry_forward_max numeric(5,1)`, `applies_to text CHECK(staff|student|both)`
**leave_balances** — `employee_id`, `leave_type_id`, `year smallint`, `allocated numeric(5,1)`, `used numeric(5,1)`, `carried numeric(5,1)`, `UQ(employee_id, leave_type_id, year)`
**leave_requests** — `requester_type text CHECK(employee|student)`, `employee_id?`, `student_id?`, `leave_type_id?`, `from_date`, `to_date`, `half_day bool`, `days numeric(5,1)`, `reason`, `status text CHECK(pending|approved|rejected|cancelled)`, `approver_id?`, `decided_at?`, `requested_by_user_id`
**staff_attendance** — `employee_id`, `date`, `status text CHECK(present|absent|late|half_day|leave|holiday)`, `check_in timestamptz?`, `check_out timestamptz?`, `source text CHECK(manual|biometric|app)`, `UQ(employee_id, date)`

---

## M07 Fees & Billing

**fee_heads** — `name`, `code`, `frequency text CHECK(one_time|monthly|quarterly|term|yearly)`, `is_refundable bool`, `is_taxable bool`, `gl_account_id uuid?`, `sort`, `deleted_at?`, `UQ(tenant_id, code)`
**fee_structures** — `branch_id`, `academic_year_id`, `class_id`, `student_category text?` (NULL = default), `name`, `is_active bool`, `UQ(branch_id, academic_year_id, class_id, student_category)`
**fee_structure_lines** — `fee_structure_id`, `fee_head_id`, `amount_minor bigint CHECK(>=0)`, `frequency text`, `applicable_months smallint[]?` (e.g. 4..3 for monthly; NULL = all), `due_day smallint?`
**installment_plans** — `fee_structure_id`, `name`, `installments jsonb` (`[{"seq":1,"label":"Q1","due_date":"2026-04-10","percent":25}]`)
**discount_types** — `name`, `code`, `kind text CHECK(percentage|fixed)`, `value numeric(12,2)`, `applies_to_fee_head_ids uuid[]?` (NULL = all), `max_amount_minor bigint?`, `rule text CHECK(manual|sibling|staff_child|early_payment|category)`, `rule_config jsonb?` (sibling: `{"2":10,"3":15}`), `requires_approval bool`, `is_active bool`
**student_discounts** — `student_id`, `discount_type_id`, `academic_year_id`, `value_override numeric?`, `valid_from date`, `valid_to date?`, `reason text`, `status text CHECK(pending|approved|rejected|revoked)`, `approved_by?`, `approved_at?`
**fine_rules** — `branch_id?`, `name`, `kind text CHECK(per_day|fixed|percentage)`, `value numeric`, `grace_days smallint`, `max_amount_minor bigint?`, `fee_head_ids uuid[]?`
**invoice_batches** — `branch_id`, `academic_year_id`, `period_label text` (2026-05), `scope jsonb` (classes/sections), `status text CHECK(queued|running|done|failed)`, `total_invoices int`, `job_id text?`, `error text?`
**invoices** — `branch_id`, `academic_year_id`, `student_id`, `enrollment_id`, `batch_id?`, `number text`, `period_label text`, `issue_date date`, `due_date date`, `gross_minor bigint`, `discount_minor bigint`, `fine_minor bigint`, `net_minor bigint`, `paid_minor bigint`, `balance_minor bigint GENERATED (net - paid)`, `status text CHECK(draft|issued|partially_paid|paid|overdue|void)`, `voided_reason?`, `version int`, `UQ(tenant_id, number)`, `UQ(student_id, period_label, batch_kind)` for idempotency, index `(tenant_id, status, due_date)`
**invoice_lines** — `invoice_id`, `fee_head_id`, `description`, `gross_minor`, `discount_minor`, `net_minor`, `discount_breakdown jsonb` (`[{"discount_type_id":..,"amount_minor":..}]`)
**invoice_fines** — `invoice_id`, `fine_rule_id?`, `amount_minor`, `waived_minor`, `waiver_reason?`, `waived_by?`
**payments** — `branch_id`, `student_id`, `payer_guardian_id?`, `receipt_no text`, `amount_minor bigint CHECK(>0)`, `mode text CHECK(cash|cheque|bank_deposit|bank_transfer|card|online|wallet|adjustment)`, `reference text?`, `cheque_status text? CHECK(pending|cleared|bounced)`, `paid_at timestamptz`, `received_by uuid`, `gateway_txn_id text? UQ`, `status text CHECK(pending|completed|failed|reversed)`, `notes?`, `UQ(tenant_id, receipt_no)`
**payment_allocations** — `payment_id`, `invoice_id`, `invoice_line_id?`, `amount_minor`
**student_credits** — `student_id`, `source text CHECK(overpayment|refund_hold|adjustment)`, `amount_minor`, `remaining_minor`, `payment_id?`
**credit_notes** — `invoice_id`, `number`, `amount_minor`, `reason`, `status text CHECK(pending|approved|rejected)`, `approved_by?`
**refunds** — `student_id`, `payment_id?`, `amount_minor`, `mode`, `reason`, `status text CHECK(pending|approved|paid|rejected)`, `approved_by?`, `paid_at?`
**online_payment_intents** — `invoice_ids uuid[]`, `amount_minor`, `gateway text`, `gateway_ref text UQ`, `status text`, `raw jsonb`, `expires_at`

*Read model:* `v_student_ledger` (view) is the union of invoices (debit), payments (credit), credit notes and refunds, ordered by date. Defaulter ageing comes from a materialized view `mv_fee_ageing`, refreshed by a job.

---

## M08 Attendance

**attendance_sessions** — `section_id`, `date`, `period_id uuid?` (NULL for daily mode), `subject_id?`, `taken_by uuid`, `taken_at`, `is_locked bool`, `UQ(section_id, date, period_id)`
**attendance_records** (partition by month on `date`) — `session_id`, `student_id`, `date`, `status text CHECK(present|absent|late|half_day|leave|excused)`, `remarks?`, `UQ(session_id, student_id)`, index `(tenant_id, student_id, date)`
*Student leave requests reuse `leave_requests` (M06) with `requester_type='student'`.*
**biometric_devices** — `branch_id`, `name`, `serial`, `vendor`, `last_sync_at?`
**biometric_punches** — `device_id`, `person_type`, `person_id?`, `external_user_id`, `punched_at`, `processed bool`

---

## M09 Timetable

**bell_schedules** — `branch_id`, `academic_year_id`, `name`, `applies_weekdays smallint[]`
**periods** — `bell_schedule_id`, `name` (P1, Break), `start_time time`, `end_time time`, `is_break bool`, `sort`
**timetables** — `section_id`, `academic_year_id`, `version int`, `status text CHECK(draft|published|archived)`, `effective_from date`, `published_at?`
**timetable_slots** — `timetable_id`, `weekday smallint`, `period_id`, `subject_id?`, `employee_id?`, `room_id?`, `UQ(timetable_id, weekday, period_id)`. Conflict checks: an exclusion constraint or a service check on (`employee_id, weekday, period_id`) across published timetables
**substitutions** — `date`, `timetable_slot_id`, `original_employee_id`, `substitute_employee_id`, `reason?`, `created_by`
**teacher_constraints** — `employee_id` (unique), `max_periods_per_day smallint?` (1–20), `note?` (D088)
**teacher_unavailable_periods** — `employee_id`, `weekday`, `period_id` (→ periods, cascade), `UQ(employee_id, weekday, period_id)` (D088)

---

## M10 Examinations & Results

**grading_scales** — `name`, `type text CHECK(grade|gpa)`, `is_default bool`
**grading_scale_bands** — `grading_scale_id`, `min_percent numeric(5,2)`, `max_percent numeric(5,2)`, `grade text`, `grade_point numeric(3,2)?`, `remark text?`, `is_fail bool`
**assessment_types** — `name`, `code` (term|midterm|final|class_test|quiz|practical|project), `default_weight numeric(5,2)?`
**exams** — `branch_id`, `academic_year_id`, `term_id?`, `assessment_type_id`, `name`, `start_date?`, `end_date?`, `status text CHECK(draft|scheduled|ongoing|marks_entry|computed|published|locked)`, `grading_scale_id`, `block_defaulters bool`
**exam_classes** — `exam_id`, `class_id`
**exam_papers** — `exam_id`, `class_id`, `subject_id`, `date date?`, `start_time?`, `end_time?`, `room_id?`, `max_marks numeric(6,2)`, `pass_marks numeric(6,2)`, `components jsonb?` (`[{"code":"theory","max":75},{"code":"practical","max":25}]`), `UQ(exam_id, class_id, subject_id)`
**paper_invigilators** — `exam_paper_id`, `employee_id`, `room_id?`
**mark_sheets** — `exam_paper_id`, `section_id`, `status text CHECK(draft|submitted|approved)`, `submitted_by/at`, `approved_by/at`, `returned_reason?`, `UQ(exam_paper_id, section_id)` (workflow per paper × section, D035)
**marks** — `exam_paper_id`, `enrollment_id`, `marks_obtained numeric(6,2)?`, `component_marks jsonb?`, `grade text?` (grade-only subjects), `is_absent bool`, `is_exempt bool`, `remarks?`, `entered_by`, `version int`, `UQ(exam_paper_id, enrollment_id)`
**result_aggregations** — `branch_id`, `academic_year_id`, `name` (Final Result 2026), `class_ids uuid[]`, `components jsonb` (`[{"exam_id":..,"weight":30}]`), `grading_scale_id`, `status text CHECK(draft|computed|published|locked)`, `computed_at?`, `published_at?`
**results** — `exam_id?` XOR `aggregation_id?`, `enrollment_id`, `class_id`, `section_id?` (snapshot), `failed_subjects int`, `total_obtained numeric(8,2)`, `total_max numeric(8,2)`, `percentage numeric(5,2)`, `grade text?`, `gpa numeric(3,2)?`, `result text CHECK(pass|fail|compartment|withheld)`, `section_rank int?`, `class_rank int?`, `attendance_percent numeric(5,2)?`, `teacher_remarks?`, `principal_remarks?`, `published_at?`
**result_subjects** — `result_id`, `subject_id`, `mode` (marks|grade), `status` (sat|absent|exempt|missing), `obtained?`, `max?`, `pass_marks?`, `percentage?`, `grade?`, `grade_point?`, `is_pass bool` (D036); `exams` also gains `computed_at?`, `published_at?`
**co_scholastic_grades** — `enrollment_id`, `term_id?` (NULL = whole year), `area text` (from the `exams.co_scholastic` setting), `grade`, `entered_by`, `UQ NULLS NOT DISTINCT (enrollment_id, term_id, area)` (D037)

---

## M11 Homework & Learning

**homework** — `branch_id`, `academic_year_id`, `section_id`, `subject_id`, `title`, `description?`, `assigned_on date`, `due_at timestamptz`, `max_marks smallint?` (whole marks; null = unmarked), `allow_late bool`, `status text CHECK(draft|published)`, `published_at?`, `attachments uuid[]` (≤10), `created_by` (D056)
**homework_submissions** — `homework_id`, `student_id`, `status text CHECK(submitted|late|graded|returned)`, `submitted_at`, `submitted_by`, `content text?`, `attachments uuid[]` (≤5), `late bool`, `marks smallint?`, `feedback?`, `graded_by?`, `graded_at?`, `UQ(homework_id, student_id)`
**study_materials** — `branch_id`, `academic_year_id`, `class_id`, `subject_id`, `title`, `description?`, `kind text CHECK(file|link|note)`, `file_id?`, `url?`, `body?` (exactly the one the kind needs), `published bool`, `created_by` (D057)
**quizzes** — `branch_id`, `academic_year_id`, `section_id`, `subject_id`, `title`, `instructions?`, `opens_at`, `closes_at` (> opens), `duration_min smallint?` (1–300), `max_attempts smallint` (1–10), `shuffle bool`, `status text CHECK(draft|published)`, `published_at?`, `total_marks smallint`, `created_by`
**quiz_questions** — `quiz_id`, `sort`, `kind text CHECK(mcq|multi|true_false|short)`, `prompt`, `options jsonb` (strings), `answer jsonb` (index | sorted indexes | bool | accepted strings), `marks smallint` (1–100), `UQ(quiz_id, sort)`
**quiz_attempts** — `quiz_id`, `student_id`, `attempt_no`, `started_by`, `started_at`, `deadline_at`, `submitted_at?`, `answers jsonb` (question id → response), `score smallint?`, `question_order uuid[]`, `UQ(quiz_id, student_id, attempt_no)`

---

## M12 Communication

**announcements** — `branch_id?`, `title`, `body` (sanitized HTML), `audience jsonb` (`{"roles":[],"class_ids":[],"section_ids":[],"user_ids":[]}`), `attachments uuid[]`, `requires_ack bool`, `publish_at`, `expires_at?`, `status text CHECK(draft|scheduled|published|archived)`, `created_by`
**announcement_reads** — `announcement_id`, `user_id`, `read_at`, `acknowledged_at?`, `UQ(announcement_id, user_id)`
**message_threads** — `type text CHECK(direct|section_broadcast)`, `section_id?`, `subject text?`, `student_id?` (context), `last_message_at`
**thread_participants** — `thread_id`, `user_id`, `last_read_at?`, `muted bool`, `UQ(thread_id, user_id)`
**messages** — `thread_id`, `sender_user_id`, `body`, `attachments uuid[]`, `edited_at?`, `deleted_at?`
**notification_templates** — `event_key text` (attendance.absent, fees.invoice_due …), `channel text CHECK(in_app|email|sms|push|whatsapp)`, `locale`, `subject?`, `body`, `is_active`, `UQ(tenant_id, event_key, channel, locale)`
**notifications** (in-app inbox) — `user_id`, `event_key`, `title`, `body`, `link text?`, `data jsonb`, `read_at?`, index `(tenant_id, user_id, read_at)`
**notification_deliveries** (partitioned) — `notification_id?`, `channel`, `recipient text`, `provider text`, `status text CHECK(queued|sent|delivered|failed)`, `provider_ref?`, `error?`, `cost_units int`
**device_tokens** *(global)* — `user_id`, `platform text`, `token text UQ`, `last_seen_at`

---

## M13 Payroll

**salary_components** — `name`, `code`, `kind text CHECK(earning|deduction)`, `calc text CHECK(fixed|formula|attendance|loan)`, `formula text?`, `is_taxable bool`, `gl_account_id?`, `sort`
**salary_structures** — `name`, `description?`
**salary_structure_lines** — `salary_structure_id`, `component_id`, `amount_minor bigint?`, `formula text?`
**employee_salaries** — `employee_id`, `salary_structure_id`, `effective_from date`, `effective_to date?`, `overrides jsonb` (component → amount), `gross_minor bigint` (cached), `reason text?` (increment …)
**payroll_runs** — `branch_id`, `period date` (first day of month), `status text CHECK(draft|computed|approved|paid|locked)`, `totals jsonb`, `approved_by?`, `paid_at?`, `journal_entry_id?`, `UQ(branch_id, period)`
**payslips** — `payroll_run_id`, `employee_id`, `working_days numeric(4,1)`, `paid_days numeric(4,1)`, `gross_minor`, `deductions_minor`, `net_minor`, `lines jsonb` (component, amount), `bank_ref?`, `status text CHECK(draft|final|paid)`, `UQ(payroll_run_id, employee_id)`
**employee_loans** — `employee_id`, `type text CHECK(loan|advance)`, `principal_minor`, `installment_minor`, `start_period date`, `balance_minor`, `status text CHECK(active|closed)`
**tax_slabs** — `country char(2)`, `fiscal_year text`, `min_minor`, `max_minor?`, `fixed_minor`, `rate numeric(5,2)`

---

## M14 Accounting / ERP

**fiscal_years** — `name`, `start_date`, `end_date`, `status text CHECK(open|closed)`
**accounts** (chart of accounts) — `parent_id?`, `code text`, `name`, `type text CHECK(asset|liability|equity|income|expense)`, `is_group bool`, `is_system bool`, `branch_id?`, `UQ(tenant_id, code)`
**journal_entries** — `branch_id`, `fiscal_year_id`, `number text`, `date date`, `source_type text` (invoice|payment|refund|payroll|expense|manual|purchase), `source_id uuid?`, `memo text?`, `status text CHECK(draft|posted|reversed)`, `reversal_of uuid?`, `posted_by?`, `UQ(tenant_id, number)`. **Invariant:** Σ debit = Σ credit (a deferred constraint trigger)
**journal_lines** — `journal_entry_id`, `account_id`, `debit_minor bigint CHECK(>=0)`, `credit_minor bigint CHECK(>=0)`, `cost_center_id?`, `memo?`, CHECK exactly one side > 0
**cost_centers** — `name`, `code`, `department_id?`
**vendors** — `name`, `contact jsonb`, `tax_id?`, `payable_account_id?`, `deleted_at?`
**expenses** — `branch_id`, `vendor_id?`, `category_account_id`, `number`, `date`, `amount_minor`, `tax_minor`, `payment_mode`, `paid_from_account_id`, `status text CHECK(draft|pending_approval|approved|paid|rejected)`, `attachments uuid[]`, `journal_entry_id?`
**bank_accounts** — `account_id → accounts`, `bank_name`, `account_no_masked`, `iban_enc bytea?`, `branch_id?`
**bank_statement_lines** — `bank_account_id`, `date`, `description`, `amount_minor`, `matched_journal_line_id?`
**budgets** — `fiscal_year_id`, `account_id`, `cost_center_id?`, `amount_minor`

---

## M15 Activities & Events
**activities** (D067) — `branch_id`, `academic_year_id`, `name` (UQ per branch+year, case-insensitive), `type CHECK(club|sport|art|music|academic|other)`, `description?`, `incharge_employee_id → employees?`, `venue?`, `schedule jsonb` ([{weekday, start, end}]), `capacity? > 0`, `fee_minor ≥ 0` (one-time, billed on joining), `status CHECK(active|archived)`, `created_by?`
**activity_members** (D067) — `activity_id`, `student_id`, `role?`, `joined_on`, `left_on? ≥ joined_on`, `invoice_id → invoices?` (the fee, once per student and activity), `added_by?`; UQ(activity_id, student_id) WHERE left_on IS NULL
**events** (D068) — `branch_id`, `academic_year_id`, `title`, `type CHECK(sports_day|cultural|trip|competition|ceremony|meeting|other)`, `description?`, `venue?`, `starts_at`, `ends_at ≥ starts_at`, `organiser_employee_id → employees?`, `budget_minor? ≥ 0`, `requires_consent`, `consent_note?`, `consent_due?`, `consent_requested_at?`, `status CHECK(planned|completed|cancelled)`, `created_by?`
**event_participants** (D068) — `event_id`, exactly one of `student_id`/`employee_id`, `role?`, `consent_status? CHECK(pending|given|declined)` (students only), `consent_by?`, `consent_at?`, `consent_note?`, `added_by?`; UQ(event, student), UQ(event, employee)
**event_expenses** (D068) — `event_id`, `description`, `amount_minor > 0`, `spent_on`, `created_by?`
**event_photos** (D068) — `event_id`, `file_id → files` UQ, `caption?`, `shared` (families see it), `created_by?`
**achievements** (D069) — `student_id`, `academic_year_id`, `title`, `category CHECK(academic|sports|arts|leadership|community|other)`, `level CHECK(school|inter_school|district|provincial|national|international)`, `position?`, `achieved_on`, `event_id → events?`, `description?`, `show_on_report`, `created_by?`
**house_points** (D069) — `house_id → houses`, `academic_year_id`, `points` (≠ 0, ±1000), `reason`, `awarded_on`, `student_id?`, `event_id?`, `awarded_by?`
**achievements** — `student_id`, `title`, `category`, `level text CHECK(school|district|provincial|national|international)`, `position text?`, `date`, `certificate_file_id?`
**house_points** — `house_id`, `points int`, `reason`, `date`, `awarded_by`

## M16 Library
**books** (D059) — `isbn?` (digits, UQ among live books), `title` (trigram index), `subtitle?`, `authors text[]`, `publisher?`, `edition?`, `publish_year?`, `category?`, `language?`, `description?`, `deleted_at?`
**book_copies** (D059) — `book_id`, `branch_id`, `accession_no UQ(tenant)`, `barcode? UQ(tenant)`, `rack?`, `status text CHECK(available|issued|on_hold|lost|damaged|withdrawn)`, `price_minor?`, `acquired_on?`, `source? CHECK(purchase|donation|other)`, `notes?`
**book_issues** (D060) — `branch_id`, `copy_id`, `book_id`, `student_id?` / `employee_id?` (exactly one), `issued_at`, `due_on date`, `renewals`, `returned_at?`, `return_condition? CHECK(ok|damaged|lost)`, `fine_minor`, `charge_minor`, `fine_status CHECK(none|invoiced|due|collected|waived)`, `fine_invoice_id? → invoices`, `note?`, `issued_by?`, `returned_by?`; UQ(copy_id) WHERE returned_at IS NULL
**book_reservations** (D060) — `branch_id`, `book_id`, `student_id?` / `employee_id?`, `status CHECK(waiting|ready|fulfilled|cancelled|expired)`, `copy_id?` + `ready_until?` (set when ready), `created_by?`; UQ(copy_id) WHERE status = 'ready'
Copy status gains `on_hold`. Setting `library.policy` (branch-overridable).

## M17 Transport
**transport_crew** (D061) — `employee_id UQ(tenant)`, `role CHECK(driver|conductor)`, `license_no?`, `license_expiry?`, `phone?`, `notes?`
**vehicles** (D061) — `branch_id`, `reg_no UQ(tenant, upper)`, `type CHECK(bus|van|coaster|car|other)`, `make_model?`, `capacity`, `driver_id? → transport_crew`, `conductor_id? → transport_crew`, `insurance_expiry?`, `fitness_expiry?`, `permit_expiry?`, `gps_device_id?`, `status CHECK(active|maintenance|retired)`, `notes?`
**transport_routes** (D061) — `branch_id`, `academic_year_id`, `name UQ(tenant, year, lower)`, `code?`, `vehicle_id?`, `status CHECK(active|inactive)`, `notes?`
**route_stops** (D061) — `route_id` (cascade), `name`, `landmark?`, `lat/lng numeric(9,6)?` (both or neither), `pickup_time time?`, `drop_time time?`, `fee_minor`, `sort`
**student_transport** (D062) — `branch_id`, `academic_year_id`, `student_id`, `route_id`, `route_stop_id`, `direction CHECK(both|pickup|drop)`, `from_date`, `to_date?` (≥ from)
**vehicle_trips** (D062) — `branch_id`, `route_id`, `vehicle_id?`, `date`, `direction CHECK(pickup|drop)`, `marked_by`, `marked_at`, UQ(tenant, route, date, direction)
**trip_boardings** (D062) — `trip_id` (cascade), `student_id`, `status CHECK(boarded|absent)`, UQ(trip, student)
**student_transport** (4.4) — `student_id`, `academic_year_id`, `route_stop_id`, `direction text CHECK(both|pickup|drop)`, `from_date`, `to_date?`
**vehicle_trips** (4.4) — `vehicle_id`, `route_id`, `date`, `direction`, `started_at?`, `ended_at?` (boarding logs in `trip_boardings`)

## M18 Hostel
**hostels** (D070) — `branch_id`, `name` UQ(branch, lower), `type CHECK(boys|girls|mixed|staff)`, `warden_employee_id → employees?`, `phone?`, `address?`, `notes?`, `archived_at?`, `created_by?`
**hostel_rooms** (D070) — `hostel_id` (cascade), `floor`, `room_no` UQ(hostel, lower), `capacity 1..30` (beds 1..capacity), `fee_minor ≥ 0` (monthly), `notes?`, `archived_at?`
**hostel_allocations** (D070) — `branch_id`, `academic_year_id`, `student_id`, `hostel_id`, `room_id`, `bed_no ≥ 1`, `from_date`, `to_date?` (≥ from), `notes?`, `created_by?`

**hostel_menu** (D071) — `hostel_id`, `weekday 0–6`, `meal` (breakfast|lunch|snack|dinner), `items`; unique (hostel, weekday, meal).

**hostel_visitors** (D071) — `branch_id`, `hostel_id`, `student_id?`, `visitor_name`, `relation?`, `phone?`, `id_no?`, `purpose?`, `in_at`, `out_at?` (≥ in), `logged_by?`.

**hostel_outpasses** (D071) — `branch_id`, `hostel_id`, `student_id`, `reason`, `out_at`, `expected_in_at` (> out), `escort_name?`, `status` (requested|approved|rejected|out|returned|cancelled), `requested_by?`, `by_family`, `decided_by?`, `decided_at?`, `decision_note?`, `left_at?`, `returned_at?`.
**hostel_outpasses** (4.11b, planned) — `student_id`, `out_at`, `expected_in_at`, `in_at?`, `approved_by`, `guardian_id?`

## M19 Inventory, Assets & Store
**inventory_categories** (D072) — `name` (UQ lower), `active`
**inventory_units** (D072) — `name` (UQ lower), `symbol`, `decimals bool`
**inventory_items** (D072) — `category_id?`, `unit_id`, `name` (UQ lower), `sku?` (UQ lower), `description?`, `reorder_level numeric(12,3)?`, `is_saleable`, `sale_price_minor?`, `active`, `created_by?`
**inventory_stores** (D072) — `branch_id`, `name` (UQ per branch), `location?`, `keeper_employee_id?`, `active`
**stock_entries** (D072) — `branch_id`, `entry_no` (STK-, UQ tenant), `type CHECK(receive|issue|transfer|adjust|return)`, `store_id`, `to_store_id?` (transfers only, ≠ store), `entry_date`, `issued_to_employee_id?`, `issued_to?`, `reference?`, `notes?`, `created_by?`
**stock_movements** (D072) — `entry_id`, `store_id`, `item_id`, `moved_on`, `qty numeric(12,3)` (signed, ≠ 0), `unit_cost_minor`, `value_minor` (signed), `balance_qty` (after)
**stock_balances** (D072) — `store_id`, `item_id` (UQ pair), `qty ≥ 0`, `value_minor ≥ 0`; updated with each movement under a row lock
**purchase_orders** (D073) — `branch_id` (the store's), `po_no` (PO-, UQ tenant), `vendor_id → vendors`, `store_id`, `order_date`, `expected_date?` (≥ order_date), `status CHECK(draft|ordered|partial|received|closed|cancelled)`, `notes?`, `created_by?`, `ordered_at?`, `closed_at?`
**purchase_order_lines** (D073) — `po_id` (cascade), `line_no`, `item_id` (UQ per order), `qty numeric(12,3) > 0`, `unit_cost_minor`, `received_qty numeric(12,3)`
**stock_entries** gains (D073) `purchase_order_id?` and `bill_id? → expense_bills` — a goods receipt is a `receive` entry tied to its order and the pending bill it raised
**store_sales** (D074) — `branch_id` (the store's), `sale_no` (SAL-, UQ tenant), `store_id`, `student_id?`, `buyer_name?` (one of the two), `sale_date`, `payment CHECK(cash|fee_ledger)` (fee_ledger needs a student and an invoice), `total_minor`, `entry_id → stock_entries` (the issue), `invoice_id? → invoices`, `notes?`, `created_by?`
**store_sale_lines** (D074) — `sale_id`, `line_no`, `item_id` (UQ per sale), `qty numeric(12,3) > 0`, `unit_price_minor`, `amount_minor`
**assets** (D075) — `branch_id`, `asset_tag` (AST-, UQ tenant), `name`, `category`, `serial_no?`, `vendor_id? → vendors`, `purchase_date`, `cost_minor > 0`, `salvage_minor` (≤ cost), `depreciation_method CHECK(straight_line|none)`, `useful_life_months?` (set exactly when straight_line), `room_id?`, `employee_id?`, `status CHECK(in_use|in_store|under_repair|disposed)`, `disposed_on?` (set exactly when disposed), `disposal_value_minor?`, `disposal_note?`, `notes?`, `created_by?`
**asset_moves** (D075) — `asset_id` (cascade), `moved_on`, `status`, `room_id?`, `employee_id?`, `note?`, `created_by?`
**asset_depreciation** (D075) — `asset_id`, `month` (first day, UQ per asset), `amount_minor`, `created_by?`

## M20 Front Office
**visitors** (D063) — `branch_id`, `name`, `phone?`, `purpose CHECK(meeting|parent|admission|delivery|vendor|interview|official|other)`, `purpose_note?`, `to_meet?`, `employee_id?`, `id_proof?`, `people 1–50`, `badge_no?`, `photo_file_id?`, `in_at`, `out_at?` (≥ in_at), `notes?`
**gate_passes** (D063) — `branch_id`, `pass_no UQ(tenant)` (GP- per branch), `student_id`, `guardian_id?`, `picked_by_name`, `picked_by_relation`, `picked_by_phone?`, `picked_by_id_no?`, `authorised bool`, `override_reason?` (required when not authorised), `reason`, `out_at`, `returned_at?`, `issued_by`
**postal_logs** (D063) — `branch_id`, `direction CHECK(in|out)`, `date`, `party`, `address?`, `kind CHECK(letter|parcel|document|cheque|other)`, `courier?`, `reference_no?`, `subject?`, `internal_party?`, `handed_over_at?`, `handed_over_to?`, `notes?`
**call_logs** (D063) — `branch_id`, `direction CHECK(in|out)`, `called_at`, `name`, `phone?`, `purpose CHECK(enquiry|parent|complaint|vendor|official|other)`, `notes?`, `duration_minutes?`, `follow_up_on?`, `followed_up_at?`
**complaints** (D064) — `branch_id`, `complaint_no` (unique per tenant, `CMP-`), `source CHECK(walk_in|phone|email|letter|portal|staff)`, `raised_by_user_id?` (portal guardian), `raised_by_name`, `raised_by_phone?`, `student_id?`, `category CHECK(academic|fees|transport|facilities|staff|safety|other)`, `subject`, `description`, `priority CHECK(low|normal|high|urgent)`, `status CHECK(open|in_progress|resolved|closed)`, `assigned_to → employees?`, `resolution?`, `resolved_at?`, `closed_at?`
**complaint_updates** (D064) — `complaint_id` (cascade), `author_user_id?`, `author_name`, `from_status?`, `to_status?`, `note?`, `internal bool` (staff-only)

## M21 Health & Discipline
**medical_profiles** (D065) — `student_id UQ`, `allergies text[]`, `conditions text[]`, `medications?`, `dietary_notes?`, `doctor_name?`, `doctor_phone?`, `emergency_notes?`, `updated_by?` (blood group and medical notes stay on `students`)
**infirmary_visits** (D065) — `branch_id`, `student_id`, `visited_at`, `complaint`, `temperature_dc int? CHECK(300–450)` (tenths of °C), `treatment?`, `medication_given?`, `outcome CHECK(returned_to_class|rested|sent_home|referred)`, `guardian_informed bool`, `notes?` (staff only), `attended_by → users?`
**vaccinations** (D065) — `student_id`, `vaccine`, `dose` (UQ per student, case-insensitive), `given_on date`, `notes?`, `recorded_by?`
**discipline_incidents** (D066) — `branch_id`, `student_id`, `occurred_at`, `category CHECK(bullying|fighting|disruption|disrespect|dishonesty|truancy|uniform|property|devices|other)`, `severity CHECK(minor|moderate|major)`, `location?`, `description`, `witnesses?`, `status CHECK(open|resolved)`, `resolution?` (required when resolved), `resolved_at?`, `resolved_by?`, `guardian_notified_at?`, `notified_by?`, `reported_by?`
**discipline_actions** (D066) — `incident_id → discipline_incidents ON DELETE CASCADE`, `action CHECK(warning|detention|parent_meeting|community_service|suspension|other)`, `details?`, `starts_on?`, `ends_on?` (≥ starts_on; both required for a suspension), `taken_by?`
**behaviour_points** (D066) — `branch_id`, `student_id`, `points int CHECK(−10…10, ≠ 0)`, `reason`, `awarded_on date`, `awarded_by?`

## M22 Documents & Certificates
**document_templates** — `type text` (id_card|leaving_cert|character_cert|admit_card|report_card|challan|receipt|payslip|custom), `name`, `html text`, `css text?`, `page jsonb` (size, orientation, margins), `is_default bool`
**issued_documents** — `template_id`, `type`, `serial_no`, `subject_type`, `subject_id`, `file_id`, `verification_code text UQ`, `issued_by`, `issued_at`, `revoked_at?`

## M23/M24 System
**jobs** — managed by River (`river_job` tables). Domain-visible status lives in `background_tasks`: `type`, `status`, `progress int`, `result_file_id?`, `error?`, `requested_by`
**imports** — `entity text`, `file_id`, `mapping jsonb`, `status text CHECK(uploaded|validated|committing|done|failed)`, `total_rows int`, `error_rows int`, `error_file_id?`
**saved_reports** — `name`, `report_key`, `filters jsonb`, `owner_user_id`, `is_shared bool`
**outbox_events** — `topic`, `payload jsonb`, `published_at?` (transactional outbox for webhooks, notifications and search)
**webhook_endpoints** — `url`, `secret_enc bytea`, `events text[]`, `is_active`
**integrations** — `provider text`, `config_enc bytea`, `is_active`

---

## Key relationships (overview)

```
tenants 1─* branches 1─* academic_years 1─* terms
branches 1─* classes 1─* sections (per academic_year) *─1 employees (class teacher)
students *─* guardians (student_guardians)
students 1─* enrollments *─1 sections
sections 1─* teacher_assignments *─1 subjects, *─1 employees
fee_structures (branch, year, class) 1─* fee_structure_lines *─1 fee_heads
invoices 1─* invoice_lines; payments 1─* payment_allocations *─1 invoices
exams 1─* exam_papers 1─* marks *─1 enrollments → results
payroll_runs 1─* payslips *─1 employees
journal_entries 1─* journal_lines *─1 accounts
users 1─* tenant_memberships 1─* user_roles *─1 roles *─* permissions
```
