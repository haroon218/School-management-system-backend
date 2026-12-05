-- M17 Transport (4.3 setup, D061).

-- name: TrEmployee :one
SELECT e.id, e.branch_id, e.full_name, e.employee_code, e.status, e.phone
FROM employees e WHERE e.tenant_id = @tenant_id AND e.id = @id AND e.deleted_at IS NULL;

-- name: TrInsertCrew :exec
INSERT INTO transport_crew (id, tenant_id, employee_id, role, license_no, license_expiry, phone, notes)
VALUES (@id, @tenant_id, @employee_id, @role, sqlc.narg(license_no), sqlc.narg(license_expiry), sqlc.narg(phone), sqlc.narg(notes));

-- name: TrUpdateCrew :exec
UPDATE transport_crew SET role = @role, license_no = sqlc.narg(license_no), license_expiry = sqlc.narg(license_expiry),
    phone = sqlc.narg(phone), notes = sqlc.narg(notes)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: TrDeleteCrew :exec
DELETE FROM transport_crew WHERE tenant_id = @tenant_id AND id = @id;

-- name: TrCrewTaken :one
SELECT EXISTS (SELECT 1 FROM transport_crew WHERE tenant_id = @tenant_id AND employee_id = @employee_id)::bool;

-- name: TrCrewList :many
-- Crew with the employee's name and branch and the vehicle they're on (branch_ids NULL = all).
SELECT c.id, c.employee_id, c.role, c.license_no, c.license_expiry, c.phone, c.notes, c.created_at,
       e.full_name, e.employee_code, e.branch_id, e.status AS employee_status,
       COALESCE((SELECT string_agg(v.reg_no, ', ' ORDER BY v.reg_no) FROM vehicles v
                 WHERE v.tenant_id = c.tenant_id AND v.status <> 'retired' AND (v.driver_id = c.id OR v.conductor_id = c.id)), '')::text AS vehicles
FROM transport_crew c JOIN employees e ON e.id = c.employee_id
WHERE c.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR e.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(role)::text IS NULL OR c.role = sqlc.narg(role)::text)
ORDER BY c.role, e.full_name;

-- name: TrCrew :one
SELECT c.*, e.full_name, e.employee_code, e.branch_id, e.status AS employee_status
FROM transport_crew c JOIN employees e ON e.id = c.employee_id
WHERE c.tenant_id = @tenant_id AND c.id = @id;

-- name: TrCrewUsed :one
SELECT EXISTS (SELECT 1 FROM vehicles WHERE tenant_id = @tenant_id AND (driver_id = @id OR conductor_id = @id))::bool;

-- name: TrCrewBusy :one
-- Whether the crew member is already on another vehicle that isn't retired.
SELECT EXISTS (SELECT 1 FROM vehicles WHERE tenant_id = @tenant_id AND status <> 'retired'
               AND (driver_id = @crew_id OR conductor_id = @crew_id)
               AND id <> sqlc.narg(except_id)::uuid IS NOT FALSE)::bool;

-- name: TrRegTaken :one
SELECT EXISTS (SELECT 1 FROM vehicles WHERE tenant_id = @tenant_id AND upper(reg_no) = upper(@reg_no)
               AND id <> sqlc.narg(except_id)::uuid IS NOT FALSE)::bool;

-- name: TrInsertVehicle :exec
INSERT INTO vehicles (id, tenant_id, branch_id, reg_no, type, make_model, capacity, driver_id, conductor_id,
                      insurance_expiry, fitness_expiry, permit_expiry, gps_device_id, status, notes, created_by)
VALUES (@id, @tenant_id, @branch_id, @reg_no, @type, sqlc.narg(make_model), @capacity, sqlc.narg(driver_id),
        sqlc.narg(conductor_id), sqlc.narg(insurance_expiry), sqlc.narg(fitness_expiry), sqlc.narg(permit_expiry),
        sqlc.narg(gps_device_id), @status, sqlc.narg(notes), @created_by);

-- name: TrUpdateVehicle :exec
UPDATE vehicles SET reg_no = @reg_no, type = @type, make_model = sqlc.narg(make_model), capacity = @capacity,
    driver_id = sqlc.narg(driver_id), conductor_id = sqlc.narg(conductor_id), insurance_expiry = sqlc.narg(insurance_expiry),
    fitness_expiry = sqlc.narg(fitness_expiry), permit_expiry = sqlc.narg(permit_expiry),
    gps_device_id = sqlc.narg(gps_device_id), status = @status, notes = sqlc.narg(notes)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: TrDeleteVehicle :exec
DELETE FROM vehicles WHERE tenant_id = @tenant_id AND id = @id;

-- name: TrVehicleUsed :one
SELECT EXISTS (SELECT 1 FROM transport_routes WHERE tenant_id = @tenant_id AND vehicle_id = @id)::bool;

-- name: TrVehicleList :many
SELECT v.*, b.name AS branch_name,
       COALESCE(d.full_name, '')::text AS driver_name, COALESCE(cd.full_name, '')::text AS conductor_name,
       (SELECT count(*) FROM transport_routes r WHERE r.vehicle_id = v.id AND r.status = 'active')::int AS routes
FROM vehicles v
JOIN branches b ON b.id = v.branch_id
LEFT JOIN transport_crew dc ON dc.id = v.driver_id LEFT JOIN employees d ON d.id = dc.employee_id
LEFT JOIN transport_crew cc ON cc.id = v.conductor_id LEFT JOIN employees cd ON cd.id = cc.employee_id
WHERE v.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR v.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(id)::uuid IS NULL OR v.id = sqlc.narg(id)::uuid)
ORDER BY v.status = 'retired', v.reg_no;

-- name: TrYear :one
SELECT id, branch_id, name, status FROM academic_years WHERE tenant_id = @tenant_id AND id = @id;

-- name: TrPreviousYear :one
SELECT p.id FROM academic_years y
JOIN academic_years p ON p.tenant_id = y.tenant_id AND p.branch_id = y.branch_id AND p.start_date < y.start_date
WHERE y.tenant_id = @tenant_id AND y.id = @id
ORDER BY p.start_date DESC LIMIT 1;

-- name: TrRouteNameTaken :one
SELECT EXISTS (SELECT 1 FROM transport_routes WHERE tenant_id = @tenant_id AND academic_year_id = @academic_year_id
               AND lower(name) = lower(@name) AND id <> sqlc.narg(except_id)::uuid IS NOT FALSE)::bool;

-- name: TrInsertRoute :exec
INSERT INTO transport_routes (id, tenant_id, branch_id, academic_year_id, name, code, vehicle_id, status, notes, created_by)
VALUES (@id, @tenant_id, @branch_id, @academic_year_id, @name, sqlc.narg(code), sqlc.narg(vehicle_id), @status,
        sqlc.narg(notes), @created_by);

-- name: TrUpdateRoute :exec
UPDATE transport_routes SET name = @name, code = sqlc.narg(code), vehicle_id = sqlc.narg(vehicle_id), status = @status,
    notes = sqlc.narg(notes)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: TrDeleteRoute :exec
DELETE FROM transport_routes WHERE tenant_id = @tenant_id AND id = @id;

-- name: TrRouteList :many
-- Routes of a year with their vehicle and stop summary (branch_ids NULL = all).
SELECT r.*, y.name AS year_name, COALESCE(v.reg_no, '')::text AS vehicle_reg, COALESCE(v.capacity, 0)::int AS capacity,
       COALESCE(d.full_name, '')::text AS driver_name,
       (SELECT count(*) FROM route_stops s WHERE s.route_id = r.id)::int AS stops,
       COALESCE((SELECT min(s.fee_minor) FROM route_stops s WHERE s.route_id = r.id), 0)::bigint AS min_fee_minor,
       COALESCE((SELECT max(s.fee_minor) FROM route_stops s WHERE s.route_id = r.id), 0)::bigint AS max_fee_minor
FROM transport_routes r
JOIN academic_years y ON y.id = r.academic_year_id
LEFT JOIN vehicles v ON v.id = r.vehicle_id
LEFT JOIN transport_crew dc ON dc.id = v.driver_id LEFT JOIN employees d ON d.id = dc.employee_id
WHERE r.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR r.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(academic_year_id)::uuid IS NULL OR r.academic_year_id = sqlc.narg(academic_year_id)::uuid)
  AND (sqlc.narg(id)::uuid IS NULL OR r.id = sqlc.narg(id)::uuid)
ORDER BY r.status, r.name;

-- name: TrStops :many
SELECT id, route_id, name, landmark, (lat IS NOT NULL)::bool AS has_geo, COALESCE(lat, 0)::float8 AS lat,
       COALESCE(lng, 0)::float8 AS lng, COALESCE(to_char(pickup_time, 'HH24:MI'), '')::text AS pickup_time,
       COALESCE(to_char(drop_time, 'HH24:MI'), '')::text AS drop_time, fee_minor, sort
FROM route_stops WHERE tenant_id = @tenant_id AND route_id = @route_id
ORDER BY sort, created_at;

-- name: TrStop :one
SELECT s.id, s.route_id, r.branch_id FROM route_stops s JOIN transport_routes r ON r.id = s.route_id
WHERE s.tenant_id = @tenant_id AND s.id = @id;

-- name: TrNextStopSort :one
SELECT COALESCE(max(sort), 0)::int + 1 FROM route_stops WHERE tenant_id = @tenant_id AND route_id = @route_id;

-- name: TrInsertStop :exec
INSERT INTO route_stops (id, tenant_id, route_id, name, landmark, lat, lng, pickup_time, drop_time, fee_minor, sort)
VALUES (@id, @tenant_id, @route_id, @name, sqlc.narg(landmark), sqlc.narg(lat)::float8, sqlc.narg(lng)::float8,
        CAST(sqlc.narg(pickup_time)::text AS time), CAST(sqlc.narg(drop_time)::text AS time), @fee_minor, @sort);

-- name: TrUpdateStop :exec
UPDATE route_stops SET name = @name, landmark = sqlc.narg(landmark), lat = sqlc.narg(lat)::float8, lng = sqlc.narg(lng)::float8,
    pickup_time = CAST(sqlc.narg(pickup_time)::text AS time), drop_time = CAST(sqlc.narg(drop_time)::text AS time),
    fee_minor = @fee_minor
WHERE tenant_id = @tenant_id AND id = @id;

-- name: TrSetStopSort :exec
UPDATE route_stops SET sort = @sort WHERE tenant_id = @tenant_id AND id = @id;

-- name: TrDeleteStop :exec
DELETE FROM route_stops WHERE tenant_id = @tenant_id AND id = @id;

-- name: TrExpiring :many
-- Vehicle documents and driver licences that have expired or expire on or before @until (branch_ids NULL = all).
SELECT 'vehicle'::text AS kind, v.id, v.reg_no AS name, 'insurance'::text AS document, v.insurance_expiry AS expires_on, v.branch_id
FROM vehicles v
WHERE v.tenant_id = @tenant_id AND v.status <> 'retired' AND v.insurance_expiry <= @until
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR v.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
UNION ALL
SELECT 'vehicle'::text AS kind, v.id, v.reg_no AS name, 'fitness'::text AS document, v.fitness_expiry AS expires_on, v.branch_id
FROM vehicles v
WHERE v.tenant_id = @tenant_id AND v.status <> 'retired' AND v.fitness_expiry <= @until
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR v.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
UNION ALL
SELECT 'vehicle'::text AS kind, v.id, v.reg_no AS name, 'permit'::text AS document, v.permit_expiry AS expires_on, v.branch_id
FROM vehicles v
WHERE v.tenant_id = @tenant_id AND v.status <> 'retired' AND v.permit_expiry <= @until
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR v.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
UNION ALL
SELECT 'crew'::text, c.id, e.full_name, 'license'::text, c.license_expiry, e.branch_id
FROM transport_crew c JOIN employees e ON e.id = c.employee_id
WHERE c.tenant_id = @tenant_id AND c.license_expiry <= @until AND e.status IN ('active','on_leave')
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR e.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
ORDER BY 5, 3;

-- name: TrTenantZone :one
SELECT timezone FROM tenants WHERE id = @id;

-- name: TrRouteIDs :many
SELECT id FROM transport_routes WHERE tenant_id = @tenant_id AND academic_year_id = @academic_year_id ORDER BY name;

-- name: TrYearHasRoutes :one
SELECT EXISTS (SELECT 1 FROM transport_routes WHERE tenant_id = @tenant_id AND academic_year_id = @academic_year_id)::bool;

-- ── 4.4 assignment and boarding (D062) ──

-- name: TrEnsureTransportHead :exec
INSERT INTO fee_heads (id, tenant_id, name, code, frequency, sort, created_by)
VALUES (@id, @tenant_id, 'Transport', 'TRANSPORT', 'monthly', 800, @created_by)
ON CONFLICT (tenant_id, code) WHERE deleted_at IS NULL DO NOTHING;

-- name: TrEnrollment :one
-- The student's active enrollment in the year.
SELECT s.id AS student_id, s.full_name, s.admission_no, s.status AS student_status,
       c.branch_id, (c.name || COALESCE(' ' || sec.name, ''))::text AS class_name
FROM enrollments e
JOIN students s ON s.id = e.student_id AND s.deleted_at IS NULL
JOIN classes c ON c.id = e.class_id
LEFT JOIN sections sec ON sec.id = e.section_id
WHERE e.tenant_id = @tenant_id AND e.student_id = @student_id AND e.academic_year_id = @academic_year_id AND e.status = 'active';

-- name: TrStopRoute :one
SELECT s.id AS stop_id, s.name AS stop_name, s.fee_minor, r.id AS route_id, r.name AS route_name, r.branch_id,
       r.academic_year_id, r.status AS route_status, COALESCE(v.capacity, 0)::int AS capacity, y.status AS year_status,
       y.start_date AS year_start, y.end_date AS year_end
FROM route_stops s
JOIN transport_routes r ON r.id = s.route_id
JOIN academic_years y ON y.id = r.academic_year_id
LEFT JOIN vehicles v ON v.id = r.vehicle_id AND v.status <> 'retired'
WHERE s.tenant_id = @tenant_id AND s.id = @id;

-- name: TrOverlapping :one
-- Whether the student already rides (in the year) on any day of [from, to] (to NULL = open-ended).
SELECT EXISTS (SELECT 1 FROM student_transport
               WHERE tenant_id = @tenant_id AND student_id = @student_id AND academic_year_id = @academic_year_id
                 AND id <> sqlc.narg(except_id)::uuid IS NOT FALSE
                 AND from_date <= COALESCE(sqlc.narg(to_date)::date, 'infinity'::date)
                 AND COALESCE(to_date, 'infinity'::date) >= @from_date)::bool;

-- name: TrRiders :one
-- Students riding the route on a day.
SELECT count(*)::int FROM student_transport
WHERE tenant_id = @tenant_id AND route_id = @route_id AND from_date <= @day AND (to_date IS NULL OR to_date >= @day);

-- name: TrInsertAssignment :exec
INSERT INTO student_transport (id, tenant_id, branch_id, academic_year_id, student_id, route_id, route_stop_id, direction,
                               from_date, to_date, created_by)
VALUES (@id, @tenant_id, @branch_id, @academic_year_id, @student_id, @route_id, @route_stop_id, @direction, @from_date,
        sqlc.narg(to_date), @created_by);

-- name: TrEndAssignment :exec
UPDATE student_transport SET to_date = @to_date WHERE tenant_id = @tenant_id AND id = @id;

-- name: TrDeleteAssignment :exec
DELETE FROM student_transport WHERE tenant_id = @tenant_id AND id = @id;

-- name: TrAssignmentList :many
-- Assignments with student, route and stop (branch_ids NULL = all). active_on keeps those riding that day.
SELECT a.id, a.branch_id, a.academic_year_id, a.student_id, a.route_id, a.route_stop_id, a.direction, a.from_date, a.to_date,
       a.created_at, s.full_name, s.admission_no,
       COALESCE((SELECT c.name || COALESCE(' ' || sec.name, '') FROM enrollments e JOIN classes c ON c.id = e.class_id
                 LEFT JOIN sections sec ON sec.id = e.section_id
                 WHERE e.student_id = a.student_id AND e.academic_year_id = a.academic_year_id AND e.status = 'active'
                 LIMIT 1), '')::text AS class_name,
       r.name AS route_name, st.name AS stop_name, st.fee_minor,
       COALESCE(to_char(st.pickup_time, 'HH24:MI'), '')::text AS pickup_time,
       COALESCE(to_char(st.drop_time, 'HH24:MI'), '')::text AS drop_time
FROM student_transport a
JOIN students s ON s.id = a.student_id
JOIN transport_routes r ON r.id = a.route_id
JOIN route_stops st ON st.id = a.route_stop_id
WHERE a.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR a.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(academic_year_id)::uuid IS NULL OR a.academic_year_id = sqlc.narg(academic_year_id)::uuid)
  AND (sqlc.narg(route_id)::uuid IS NULL OR a.route_id = sqlc.narg(route_id)::uuid)
  AND (sqlc.narg(student_id)::uuid IS NULL OR a.student_id = sqlc.narg(student_id)::uuid)
  AND (sqlc.narg(id)::uuid IS NULL OR a.id = sqlc.narg(id)::uuid)
  AND (sqlc.narg(active_on)::date IS NULL OR (a.from_date <= sqlc.narg(active_on)::date
       AND (a.to_date IS NULL OR a.to_date >= sqlc.narg(active_on)::date)))
ORDER BY r.name, st.sort, s.full_name, a.from_date;

-- name: TrStopUsed :one
SELECT EXISTS (SELECT 1 FROM student_transport WHERE tenant_id = @tenant_id AND route_stop_id = @id)::bool;

-- name: TrRouteUsed :one
SELECT (EXISTS (SELECT 1 FROM student_transport a WHERE a.tenant_id = @tenant_id AND a.route_id = @id)
    OR EXISTS (SELECT 1 FROM vehicle_trips t WHERE t.tenant_id = @tenant_id AND t.route_id = @id))::bool;

-- name: TrRouteRiders :many
-- Per-route rider counts on a day (for capacity in the route list).
SELECT route_id, count(*)::int AS riders FROM student_transport
WHERE tenant_id = @tenant_id AND from_date <= @day AND (to_date IS NULL OR to_date >= @day)
GROUP BY route_id;

-- name: TrTrip :one
SELECT id, marked_at, COALESCE((SELECT u.full_name FROM users u WHERE u.id = t.marked_by), '')::text AS marked_by_name
FROM vehicle_trips t WHERE t.tenant_id = @tenant_id AND t.route_id = @route_id AND t.date = @date AND t.direction = @direction;

-- name: TrUpsertTrip :one
INSERT INTO vehicle_trips (id, tenant_id, branch_id, route_id, vehicle_id, date, direction, marked_by, marked_at)
VALUES (@id, @tenant_id, @branch_id, @route_id, sqlc.narg(vehicle_id), @date, @direction, @marked_by, @marked_at)
ON CONFLICT (tenant_id, route_id, date, direction) DO UPDATE SET marked_by = EXCLUDED.marked_by, marked_at = EXCLUDED.marked_at,
    vehicle_id = EXCLUDED.vehicle_id
RETURNING id;

-- name: TrBoardings :many
SELECT student_id, status FROM trip_boardings WHERE tenant_id = @tenant_id AND trip_id = @trip_id;

-- name: TrUpsertBoarding :exec
INSERT INTO trip_boardings (id, tenant_id, trip_id, student_id, status)
VALUES (@id, @tenant_id, @trip_id, @student_id, @status)
ON CONFLICT (trip_id, student_id) DO UPDATE SET status = EXCLUDED.status;

-- name: TrStudentBoardings :many
-- A student's boarding marks between two days, newest first.
SELECT t.date, t.direction, b.status, r.name AS route_name
FROM trip_boardings b JOIN vehicle_trips t ON t.id = b.trip_id JOIN transport_routes r ON r.id = t.route_id
WHERE b.tenant_id = @tenant_id AND b.student_id = @student_id AND t.date BETWEEN @from_date AND @to_date
ORDER BY t.date DESC, t.direction DESC;

-- name: TrMyRide :many
-- A student's current (or next) ride with vehicle and driver contact, for the family portal.
SELECT a.id, a.direction, a.from_date, a.to_date, r.name AS route_name, st.name AS stop_name, st.landmark,
       COALESCE(to_char(st.pickup_time, 'HH24:MI'), '')::text AS pickup_time,
       COALESCE(to_char(st.drop_time, 'HH24:MI'), '')::text AS drop_time, st.fee_minor,
       COALESCE(v.reg_no, '')::text AS vehicle_reg, COALESCE(v.type, '')::text AS vehicle_type,
       COALESCE(d.full_name, '')::text AS driver_name, COALESCE(dc.phone, d.phone, '')::text AS driver_phone,
       COALESCE(cd.full_name, '')::text AS conductor_name, COALESCE(cc.phone, cd.phone, '')::text AS conductor_phone
FROM student_transport a
JOIN transport_routes r ON r.id = a.route_id
JOIN route_stops st ON st.id = a.route_stop_id
LEFT JOIN vehicles v ON v.id = r.vehicle_id AND v.status <> 'retired'
LEFT JOIN transport_crew dc ON dc.id = v.driver_id LEFT JOIN employees d ON d.id = dc.employee_id
LEFT JOIN transport_crew cc ON cc.id = v.conductor_id LEFT JOIN employees cd ON cd.id = cc.employee_id
WHERE a.tenant_id = @tenant_id AND a.student_id = @student_id AND (a.to_date IS NULL OR a.to_date >= @today)
ORDER BY a.from_date
LIMIT 2;

-- name: TrGuardianOf :one
SELECT EXISTS (SELECT 1 FROM student_guardians sg JOIN guardians g ON g.id = sg.guardian_id
               JOIN tenant_memberships m ON m.tenant_id = g.tenant_id AND m.user_id = g.user_id AND m.status = 'active'
               WHERE sg.tenant_id = @tenant_id AND sg.student_id = @student_id AND g.user_id = @user_id)::bool;
