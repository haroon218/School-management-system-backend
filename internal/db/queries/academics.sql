-- M03 Academic structure.

-- ── Lookups into M02 (read-only; academics never writes school tables) ──
-- name: AcademicsYear :one
SELECT id, branch_id, name, status FROM academic_years WHERE tenant_id = @tenant_id AND id = @id;

-- name: AcademicsBranchExists :one
SELECT EXISTS (SELECT 1 FROM branches WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL);

-- name: AcademicsRoomBranch :one
SELECT branch_id FROM rooms WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL;

-- ── Class levels ────────────────────────────────────────────────────────
-- name: ListClassLevels :many
SELECT id, name, sort FROM class_levels WHERE tenant_id = @tenant_id ORDER BY sort, name;

-- name: InsertClassLevel :exec
INSERT INTO class_levels (id, tenant_id, name, sort) VALUES (@id, @tenant_id, @name, @sort);

-- name: UpdateClassLevel :execrows
UPDATE class_levels SET name = @name, sort = @sort WHERE tenant_id = @tenant_id AND id = @id;

-- name: DeleteClassLevel :execrows
DELETE FROM class_levels WHERE tenant_id = @tenant_id AND id = @id;

-- ── Classes ─────────────────────────────────────────────────────────────
-- name: ListClasses :many
SELECT c.id, c.branch_id, c.class_level_id, COALESCE(l.name, '')::text AS level_name, c.name, c.code, c.sort
FROM classes c LEFT JOIN class_levels l ON l.id = c.class_level_id
WHERE c.tenant_id = @tenant_id AND c.deleted_at IS NULL
  AND (sqlc.narg(branch_id)::uuid IS NULL OR c.branch_id = sqlc.narg(branch_id)::uuid)
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR c.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
ORDER BY c.sort, c.name;

-- name: GetClass :one
SELECT c.id, c.branch_id, c.class_level_id, COALESCE(l.name, '')::text AS level_name, c.name, c.code, c.sort
FROM classes c LEFT JOIN class_levels l ON l.id = c.class_level_id
WHERE c.tenant_id = @tenant_id AND c.id = @id AND c.deleted_at IS NULL;

-- name: InsertClass :exec
INSERT INTO classes (id, tenant_id, branch_id, class_level_id, name, code, sort, created_by)
VALUES (@id, @tenant_id, @branch_id, @class_level_id, @name, @code, @sort, @created_by);

-- name: UpdateClass :exec
UPDATE classes SET class_level_id = @class_level_id, name = @name, code = @code, sort = @sort, updated_by = @updated_by
WHERE tenant_id = @tenant_id AND id = @id;

-- name: CountClassSections :one
SELECT count(*)::int FROM sections WHERE tenant_id = @tenant_id AND class_id = @class_id;

-- name: SoftDeleteClass :exec
UPDATE classes SET deleted_at = now(), updated_by = @updated_by WHERE tenant_id = @tenant_id AND id = @id;

-- ── Sections ────────────────────────────────────────────────────────────
-- name: ListSections :many
SELECT s.id, s.class_id, c.name AS class_name, c.branch_id, s.academic_year_id, s.name, s.capacity,
       s.class_teacher_id, s.room_id, COALESCE(r.code, '')::text AS room_code
FROM sections s
JOIN classes c ON c.id = s.class_id
LEFT JOIN rooms r ON r.id = s.room_id
WHERE s.tenant_id = @tenant_id
  AND (sqlc.narg(academic_year_id)::uuid IS NULL OR s.academic_year_id = sqlc.narg(academic_year_id)::uuid)
  AND (sqlc.narg(class_id)::uuid IS NULL OR s.class_id = sqlc.narg(class_id)::uuid)
  AND (sqlc.narg(branch_id)::uuid IS NULL OR c.branch_id = sqlc.narg(branch_id)::uuid)
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR c.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
ORDER BY c.sort, c.name, s.name;

-- name: GetSection :one
SELECT s.id, s.class_id, c.name AS class_name, c.branch_id, s.academic_year_id, s.name, s.capacity,
       s.class_teacher_id, s.room_id, COALESCE(r.code, '')::text AS room_code
FROM sections s
JOIN classes c ON c.id = s.class_id
LEFT JOIN rooms r ON r.id = s.room_id
WHERE s.tenant_id = @tenant_id AND s.id = @id;

-- name: InsertSection :exec
INSERT INTO sections (id, tenant_id, class_id, academic_year_id, name, capacity, class_teacher_id, room_id, created_by)
VALUES (@id, @tenant_id, @class_id, @academic_year_id, @name, @capacity, @class_teacher_id, @room_id, @created_by);

-- name: UpdateSection :exec
UPDATE sections SET name = @name, capacity = @capacity, room_id = @room_id, updated_by = @updated_by
WHERE tenant_id = @tenant_id AND id = @id;

-- name: DeleteSection :exec
DELETE FROM sections WHERE tenant_id = @tenant_id AND id = @id;

-- ── Subjects ────────────────────────────────────────────────────────────
-- name: ListSubjects :many
SELECT id, name, code, type, assessment_mode, color FROM subjects
WHERE tenant_id = @tenant_id AND deleted_at IS NULL ORDER BY name;

-- name: GetSubject :one
SELECT id, name, code, type, assessment_mode, color FROM subjects
WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL;

-- name: InsertSubject :exec
INSERT INTO subjects (id, tenant_id, name, code, type, assessment_mode, color, created_by)
VALUES (@id, @tenant_id, @name, @code, @type, @assessment_mode, @color, @created_by);

-- name: UpdateSubject :exec
UPDATE subjects SET name = @name, code = @code, type = @type, assessment_mode = @assessment_mode, color = @color,
    updated_by = @updated_by
WHERE tenant_id = @tenant_id AND id = @id;

-- name: CountSubjectUses :one
SELECT count(*)::int FROM class_subjects WHERE tenant_id = @tenant_id AND subject_id = @subject_id;

-- name: SoftDeleteSubject :exec
UPDATE subjects SET deleted_at = now(), updated_by = @updated_by WHERE tenant_id = @tenant_id AND id = @id;

-- name: CountSubjectsByIDs :one
SELECT count(*)::int FROM subjects WHERE tenant_id = @tenant_id AND id = ANY(@ids::uuid[]) AND deleted_at IS NULL;

-- ── Curriculum (class subjects + elective groups) ───────────────────────
-- name: ListClassSubjects :many
SELECT cs.id, cs.subject_id, s.name AS subject_name, s.code AS subject_code, s.type AS subject_type,
       cs.periods_per_week, COALESCE(cs.max_marks::text, '')::text AS max_marks, COALESCE(cs.pass_marks::text, '')::text AS pass_marks,
       cs.is_optional, cs.elective_group_id, cs.sort
FROM class_subjects cs JOIN subjects s ON s.id = cs.subject_id
WHERE cs.tenant_id = @tenant_id AND cs.class_id = @class_id AND cs.academic_year_id = @academic_year_id
ORDER BY cs.sort, s.name;

-- name: UpsertClassSubject :exec
INSERT INTO class_subjects (id, tenant_id, class_id, academic_year_id, subject_id, periods_per_week, max_marks,
                            pass_marks, is_optional, elective_group_id, sort)
VALUES (@id, @tenant_id, @class_id, @academic_year_id, @subject_id, @periods_per_week,
        (sqlc.narg(max_marks)::text)::numeric, (sqlc.narg(pass_marks)::text)::numeric, @is_optional,
        @elective_group_id, @sort)
ON CONFLICT (class_id, academic_year_id, subject_id) DO UPDATE SET
    periods_per_week = EXCLUDED.periods_per_week, max_marks = EXCLUDED.max_marks, pass_marks = EXCLUDED.pass_marks,
    is_optional = EXCLUDED.is_optional, elective_group_id = EXCLUDED.elective_group_id, sort = EXCLUDED.sort;

-- Removes class subjects that are no longer in the curriculum.
-- name: DeleteClassSubjectsExcept :exec
DELETE FROM class_subjects
WHERE tenant_id = @tenant_id AND class_id = @class_id AND academic_year_id = @academic_year_id
  AND NOT (subject_id = ANY(@keep_subject_ids::uuid[]));

-- name: ListElectiveGroups :many
SELECT id, name, min_choices, max_choices FROM elective_groups
WHERE tenant_id = @tenant_id AND class_id = @class_id AND academic_year_id = @academic_year_id ORDER BY name;

-- name: UpsertElectiveGroup :one
INSERT INTO elective_groups (id, tenant_id, class_id, academic_year_id, name, min_choices, max_choices)
VALUES (@id, @tenant_id, @class_id, @academic_year_id, @name, @min_choices, @max_choices)
ON CONFLICT (class_id, academic_year_id, name) DO UPDATE SET
    min_choices = EXCLUDED.min_choices, max_choices = EXCLUDED.max_choices
RETURNING id;

-- name: DeleteElectiveGroupsExcept :exec
DELETE FROM elective_groups
WHERE tenant_id = @tenant_id AND class_id = @class_id AND academic_year_id = @academic_year_id
  AND NOT (id = ANY(@keep_ids::uuid[]));

-- ── Clone a year's structure ────────────────────────────────────────────
-- name: CountYearSections :one
SELECT count(*)::int FROM sections WHERE tenant_id = @tenant_id AND academic_year_id = @academic_year_id;

-- Source rows for "clone from last year" (IDs are minted in Go, so the copy loops in the service).
-- name: ListYearSections :many
SELECT s.class_id, s.name, s.capacity, s.class_teacher_id, s.room_id
FROM sections s JOIN classes c ON c.id = s.class_id AND c.deleted_at IS NULL
WHERE s.tenant_id = @tenant_id AND s.academic_year_id = @academic_year_id;

-- name: ListYearElectiveGroups :many
SELECT g.id, g.class_id, g.name, g.min_choices, g.max_choices
FROM elective_groups g JOIN classes c ON c.id = g.class_id AND c.deleted_at IS NULL
WHERE g.tenant_id = @tenant_id AND g.academic_year_id = @academic_year_id;

-- name: ListYearClassSubjects :many
SELECT cs.class_id, cs.subject_id, cs.periods_per_week, COALESCE(cs.max_marks::text, '')::text AS max_marks, COALESCE(cs.pass_marks::text, '')::text AS pass_marks,
       cs.is_optional, cs.elective_group_id, cs.sort
FROM class_subjects cs
JOIN classes c ON c.id = cs.class_id AND c.deleted_at IS NULL
JOIN subjects sj ON sj.id = cs.subject_id AND sj.deleted_at IS NULL
WHERE cs.tenant_id = @tenant_id AND cs.academic_year_id = @academic_year_id;

-- ── Houses ──────────────────────────────────────────────────────────────
-- name: ListHouses :many
SELECT id, branch_id, name, color, master_employee_id FROM houses
WHERE tenant_id = @tenant_id
  AND (sqlc.narg(branch_id)::uuid IS NULL OR branch_id = sqlc.narg(branch_id)::uuid)
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
ORDER BY name;

-- name: GetHouse :one
SELECT id, branch_id, name, color, master_employee_id FROM houses WHERE tenant_id = @tenant_id AND id = @id;

-- name: InsertHouse :exec
INSERT INTO houses (id, tenant_id, branch_id, name, color) VALUES (@id, @tenant_id, @branch_id, @name, @color);

-- name: UpdateHouse :exec
UPDATE houses SET name = @name, color = @color WHERE tenant_id = @tenant_id AND id = @id;

-- name: DeleteHouse :exec
DELETE FROM houses WHERE tenant_id = @tenant_id AND id = @id;

-- ── Teacher assignments ─────────────────────────────────────────────────
-- name: AcademicsEmployee :one
SELECT id, branch_id, full_name, is_teaching, status FROM employees
WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL;

-- name: SetSectionClassTeacher :exec
UPDATE sections SET class_teacher_id = @class_teacher_id, updated_by = @updated_by WHERE tenant_id = @tenant_id AND id = @id;

-- name: ListTeacherAssignments :many
SELECT ta.id, ta.academic_year_id, ta.section_id, s.name AS section_name, c.id AS class_id, c.name AS class_name,
       ta.subject_id, sj.name AS subject_name, ta.employee_id, e.full_name AS employee_name, ta.role
FROM teacher_assignments ta
JOIN sections s ON s.id = ta.section_id
JOIN classes c ON c.id = s.class_id
JOIN subjects sj ON sj.id = ta.subject_id
JOIN employees e ON e.id = ta.employee_id
WHERE ta.tenant_id = @tenant_id
  AND (sqlc.narg(academic_year_id)::uuid IS NULL OR ta.academic_year_id = sqlc.narg(academic_year_id)::uuid)
  AND (sqlc.narg(section_id)::uuid IS NULL OR ta.section_id = sqlc.narg(section_id)::uuid)
  AND (sqlc.narg(employee_id)::uuid IS NULL OR ta.employee_id = sqlc.narg(employee_id)::uuid)
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR c.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
ORDER BY c.sort, c.name, s.name, sj.name, ta.role;

-- name: GetTeacherAssignment :one
SELECT ta.id, ta.section_id, c.branch_id, ta.academic_year_id
FROM teacher_assignments ta JOIN sections s ON s.id = ta.section_id JOIN classes c ON c.id = s.class_id
WHERE ta.tenant_id = @tenant_id AND ta.id = @id;

-- name: InsertTeacherAssignment :exec
INSERT INTO teacher_assignments (id, tenant_id, academic_year_id, section_id, subject_id, employee_id, role, created_by)
VALUES (@id, @tenant_id, @academic_year_id, @section_id, @subject_id, @employee_id, @role, @created_by);

-- name: DeleteTeacherAssignment :exec
DELETE FROM teacher_assignments WHERE tenant_id = @tenant_id AND id = @id;

-- name: ClassSubjectExists :one
SELECT EXISTS (SELECT 1 FROM class_subjects
               WHERE tenant_id = @tenant_id AND class_id = @class_id AND academic_year_id = @academic_year_id AND subject_id = @subject_id);
