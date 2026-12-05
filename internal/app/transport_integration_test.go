//go:build integration

package app

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

type crewDTO struct {
	ID           uuid.UUID
	Name         string
	Role         string
	LicenseState string `json:"license_state"`
	Vehicles     string
}

type vehicleDTO struct {
	ID         uuid.UUID
	RegNo      string `json:"reg_no"`
	DriverName string `json:"driver_name"`
	Status     string
	Routes     int
	Alerts     []struct {
		Document string
		Expired  bool
	}
}

type stopDTO struct {
	ID         uuid.UUID
	Name       string
	Lat        *float64
	PickupTime *string `json:"pickup_time"`
	FeeMinor   int64   `json:"fee_minor"`
	Sort       int
}

type routeDTO struct {
	ID          uuid.UUID
	Name        string
	VehicleReg  string `json:"vehicle_reg"`
	Capacity    int
	DriverName  string `json:"driver_name"`
	StopCount   int    `json:"stop_count"`
	MinFeeMinor int64  `json:"min_fee_minor"`
	MaxFeeMinor int64  `json:"max_fee_minor"`
	Stops       []stopDTO
}

func TestTransportSetup(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("tr-school", "owner@tr.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch := years[0].ID, years[0].BranchID
	roles := a.roles(tok)
	teacherTok, _ := a.inviteAndAccept(tok, "t@tr.test", roles["teacher"].ID)
	var desigs []struct{ ID uuid.UUID }
	expect(t, a.do("GET", "/designations", tok, nil, &desigs), 200, "designations")
	emp := func(name string) uuid.UUID {
		var e employeeDTO
		expect(t, a.do("POST", "/employees", tok, map[string]any{"branch_id": branch, "first_name": name,
			"designation_id": desigs[0].ID, "joining_date": "2024-08-01"}, &e), 201, name)
		return e.ID
	}
	aslam, bashir, karim := emp("Aslam"), emp("Bashir"), emp("Karim")
	today := time.Now().UTC()
	day := func(n int) string { return today.AddDate(0, 0, n).Format(time.DateOnly) }

	// Crew.
	var driver, conductor, driver2 crewDTO
	expect(t, a.do("POST", "/transport/crew", teacherTok, map[string]any{"employee_id": aslam, "role": "driver"}, nil), 403, "teacher")
	expect(t, a.do("POST", "/transport/crew", tok, map[string]any{"employee_id": aslam, "role": "driver",
		"license_no": "LHR-123", "license_expiry": day(10)}, &driver), 201, "driver")
	if driver.Name != "Aslam" || driver.LicenseState != "due" {
		t.Fatalf("driver: %+v", driver)
	}
	expect(t, a.do("POST", "/transport/crew", tok, map[string]any{"employee_id": aslam, "role": "conductor"}, nil), 409, "already crew")
	expect(t, a.do("POST", "/transport/crew", tok, map[string]any{"employee_id": bashir, "role": "conductor"}, &conductor), 201, "conductor")
	expect(t, a.do("POST", "/transport/crew", tok, map[string]any{"employee_id": karim, "role": "driver",
		"license_expiry": day(400)}, &driver2), 201, "driver 2")

	// Vehicles.
	var bus, van vehicleDTO
	vehicle := func(extra map[string]any) map[string]any {
		m := map[string]any{"branch_id": branch, "reg_no": " lea  1234 ", "type": "bus", "capacity": 40,
			"driver_id": driver.ID, "conductor_id": conductor.ID, "insurance_expiry": day(-2), "fitness_expiry": day(90)}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	expect(t, a.do("POST", "/transport/vehicles", tok, vehicle(map[string]any{"driver_id": conductor.ID}), nil), 422, "conductor as driver")
	expect(t, a.do("POST", "/transport/vehicles", tok, vehicle(nil), &bus), 201, "bus")
	if bus.RegNo != "LEA 1234" || bus.DriverName != "Aslam" || len(bus.Alerts) != 1 || bus.Alerts[0].Document != "insurance" || !bus.Alerts[0].Expired {
		t.Fatalf("bus: %+v", bus)
	}
	expect(t, a.do("POST", "/transport/vehicles", tok, vehicle(map[string]any{"reg_no": "LEA-9", "conductor_id": nil}), nil), 409, "driver busy")
	expect(t, a.do("POST", "/transport/vehicles", tok, vehicle(map[string]any{"reg_no": "LEA 1234", "driver_id": driver2.ID, "conductor_id": nil}), nil), 409, "duplicate reg")
	expect(t, a.do("POST", "/transport/vehicles", tok, vehicle(map[string]any{"reg_no": "LEB 77", "type": "van", "capacity": 12,
		"driver_id": driver2.ID, "conductor_id": nil, "insurance_expiry": nil}), &van), 201, "van")
	var crew []crewDTO
	expect(t, a.do("GET", "/transport/crew?role=driver", tok, nil, &crew), 200, "drivers")
	if len(crew) != 2 || crew[0].Vehicles == "" {
		t.Fatalf("drivers: %+v", crew)
	}
	expect(t, a.do("DELETE", "/transport/crew/"+driver.ID.String(), tok, nil, nil), 409, "crew in use")
	expect(t, a.do("PUT", "/transport/crew/"+driver.ID.String(), tok, map[string]any{"employee_id": aslam, "role": "conductor"}, nil), 409, "role change in use")

	var alerts []struct {
		Kind, Document string
		Expired        bool
	}
	expect(t, a.do("GET", "/transport/alerts", tok, nil, &alerts), 200, "alerts")
	if len(alerts) != 2 || alerts[0].Document != "insurance" || alerts[1].Document != "license" {
		t.Fatalf("alerts: %+v", alerts)
	}
	expect(t, a.do("GET", "/transport/alerts?days=120", tok, nil, &alerts), 200, "alerts 120")
	if len(alerts) != 4 { // both vehicles' fitness too
		t.Fatalf("alerts 120: %+v", alerts)
	}

	// Routes and stops.
	var route routeDTO
	expect(t, a.do("POST", "/transport/routes", tok, map[string]any{"academic_year_id": year, "name": "Route A  ", "vehicle_id": bus.ID}, &route), 201, "route")
	if route.VehicleReg != "LEA 1234" || route.Capacity != 40 || route.DriverName != "Aslam" {
		t.Fatalf("route: %+v", route)
	}
	expect(t, a.do("POST", "/transport/routes", tok, map[string]any{"academic_year_id": year, "name": "route a"}, nil), 409, "duplicate route")
	stop := func(name string, fee int64, extra map[string]any) map[string]any {
		m := map[string]any{"name": name, "fee_minor": fee}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	path := "/transport/routes/" + route.ID.String()
	expect(t, a.do("POST", path+"/stops", tok, stop("Gulberg", 300000, map[string]any{"lat": 31.5}), nil), 422, "lat only")
	expect(t, a.do("POST", path+"/stops", tok, stop("Gulberg", 300000, map[string]any{"pickup_time": "7:5"}), nil), 422, "bad time")
	expect(t, a.do("POST", path+"/stops", tok, stop("Gulberg", 300000, map[string]any{"lat": 31.516, "lng": 74.343,
		"pickup_time": "07:10", "drop_time": "14:20"}), &route), 201, "stop 1")
	expect(t, a.do("POST", path+"/stops", tok, stop("Model Town", 250000, nil), &route), 201, "stop 2")
	if len(route.Stops) != 2 || *route.Stops[0].PickupTime != "07:10" || *route.Stops[0].Lat != 31.516 || route.Stops[1].Lat != nil {
		t.Fatalf("stops: %+v", route.Stops)
	}
	first, second := route.Stops[0].ID, route.Stops[1].ID
	expect(t, a.do("PUT", path+"/stop-order", tok, map[string]any{"stop_ids": []uuid.UUID{second}}, nil), 422, "partial order")
	expect(t, a.do("PUT", path+"/stop-order", tok, map[string]any{"stop_ids": []uuid.UUID{second, first}}, &route), 200, "order")
	if route.Stops[0].Name != "Model Town" {
		t.Fatalf("order: %+v", route.Stops)
	}
	expect(t, a.do("PUT", "/transport/stops/"+second.String(), tok, stop("Model Town Park", 260000, map[string]any{"pickup_time": "06:55"}), &route), 200, "edit stop")
	if route.Stops[0].Name != "Model Town Park" || route.Stops[0].FeeMinor != 260000 {
		t.Fatalf("edited: %+v", route.Stops)
	}
	var routes []routeDTO
	expect(t, a.do("GET", "/transport/routes?academic_year_id="+year.String(), teacherTok, nil, nil), 403, "teacher can't see routes")
	expect(t, a.do("GET", "/transport/routes?academic_year_id="+year.String(), tok, nil, &routes), 200, "routes")
	if len(routes) != 1 || routes[0].StopCount != 2 || routes[0].MinFeeMinor != 260000 || routes[0].MaxFeeMinor != 300000 {
		t.Fatalf("routes: %+v", routes)
	}
	expect(t, a.do("DELETE", "/transport/vehicles/"+bus.ID.String(), tok, nil, nil), 409, "vehicle in use")
	expect(t, a.do("DELETE", "/transport/vehicles/"+van.ID.String(), tok, nil, nil), 204, "delete van")

	// Retiring a vehicle frees its crew; a retired vehicle can't serve a route.
	expect(t, a.do("PUT", "/transport/vehicles/"+bus.ID.String(), tok, vehicle(map[string]any{"status": "retired"}), &bus), 200, "retire")
	if bus.DriverName != "" || len(bus.Alerts) != 0 {
		t.Fatalf("retired: %+v", bus)
	}
	expect(t, a.do("POST", "/transport/routes", tok, map[string]any{"academic_year_id": year, "name": "Route B", "vehicle_id": bus.ID}, nil), 422, "retired vehicle")

	// Copy last year's routes into a new year.
	var next yearDTO
	expect(t, a.do("POST", "/academic-years", tok, map[string]any{"branch_id": branch, "name": "Next", "start_date": "2040-04-01",
		"end_date": "2041-03-31"}, &next), 201, "next year")
	var copied []routeDTO
	expect(t, a.do("POST", "/transport/routes/copy", tok, map[string]any{"academic_year_id": next.ID}, &copied), 201, "copy")
	if len(copied) != 1 || copied[0].StopCount != 2 || copied[0].VehicleReg != "" {
		t.Fatalf("copied: %+v", copied)
	}
	expect(t, a.do("POST", "/transport/routes/copy", tok, map[string]any{"academic_year_id": next.ID}, nil), 409, "copy twice")
	expect(t, a.do("POST", "/transport/routes/copy", tok, map[string]any{"academic_year_id": year}, nil), 409, "year has routes")
	expect(t, a.do("DELETE", "/transport/stops/"+first.String(), tok, nil, &route), 200, "delete stop")
	if len(route.Stops) != 1 {
		t.Fatalf("after delete: %+v", route.Stops)
	}
	expect(t, a.do("DELETE", path, tok, nil, nil), 204, "delete route")
	expect(t, a.do("GET", path, tok, nil, nil), 404, "gone")
}
