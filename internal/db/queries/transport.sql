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
