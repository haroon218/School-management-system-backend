//go:build integration

package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/database"
)

type assignmentDTO struct {
	ID          uuid.UUID
	StudentName string `json:"student_name"`
	RouteName   string `json:"route_name"`
	StopName    string `json:"stop_name"`
	FeeMinor    int64  `json:"fee_minor"`
	Direction   string
	FromDate    string  `json:"from_date"`
	ToDate      *string `json:"to_date"`
	Active      bool
}

type boardingDTO struct {
	Marked  bool
	Boarded int
	Absent  int
	Entries []struct {
		StudentID   uuid.UUID `json:"student_id"`
		StudentName string    `json:"student_name"`
		StopName    string    `json:"stop_name"`
		Status      *string
	}
}

func TestTransportAssignment(t *testing.T) {
	a := newTestAPI(t)
	tok, tenantID := a.signup("tra-school", "owner@tra.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch := years[0].ID, years[0].BranchID
	roles := a.roles(tok)
	teacherTok, _ := a.inviteAndAccept(tok, "t@tra.test", roles["teacher"].ID)

	// The school's calendar date drives "today".
	var tz string
	if err := database.WithTenantTx(context.Background(), a.db.Pool, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, "SELECT timezone FROM tenants WHERE id = $1", tenantID).Scan(&tz)
	}); err != nil {
		t.Fatal(err)
	}
	loc, _ := time.LoadLocation(tz)
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	day := func(n int) string { return today.AddDate(0, 0, n).Format(time.DateOnly) }
	// Stretch the default year (it starts this month) so rides can start weeks ago.
	if err := database.WithTenantTx(context.Background(), a.db.Pool, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE academic_years SET start_date = $1, end_date = $2 WHERE id = $3", day(-200), day(160), year)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	var heads []feeHeadDTO
	expect(t, a.do("POST", "/fee-heads/defaults", tok, nil, &heads), 200, "heads")
	code := map[string]uuid.UUID{}
	for _, h := range heads {
		code[h.Code] = h.ID
	}
	var g1 struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 1", "code": "G1"}, &g1), 201, "g1")
	expect(t, a.do("POST", "/fee-structures", tok, map[string]any{
		"branch_id": branch, "academic_year_id": year, "class_id": g1.ID, "name": "G1",
		"lines": []map[string]any{{"fee_head_id": code["TUITION"], "amount_minor": 500000}},
	}, nil), 201, "structure")
	admit := func(first string, guardians []map[string]any) studentDTO {
		var s studentDTO
		expect(t, a.do("POST", "/students", tok, map[string]any{
			"branch_id": branch, "first_name": first, "dob": "2018-01-01", "gender": "male", "admission_date": "2024-01-01",
			"enrollment": map[string]any{"academic_year_id": year, "class_id": g1.ID}, "guardians": guardians,
		}, &s), 201, "admit "+first)
		return s
	}
	ali := admit("Ali", []map[string]any{{"relationship": "father", "guardian": map[string]any{"full_name": "Raza",
		"phone": "+923001111111", "email": "raza@tra.test"}}})
	sara, omar := admit("Sara", nil), admit("Omar", nil)

	// A two-seat van on Route A with two stops.
	var desigs []struct{ ID uuid.UUID }
	expect(t, a.do("GET", "/designations", tok, nil, &desigs), 200, "designations")
	var e employeeDTO
	expect(t, a.do("POST", "/employees", tok, map[string]any{"branch_id": branch, "first_name": "Aslam",
		"designation_id": desigs[0].ID, "joining_date": "2024-08-01"}, &e), 201, "employee")
	var driver crewDTO
	expect(t, a.do("POST", "/transport/crew", tok, map[string]any{"employee_id": e.ID, "role": "driver", "phone": "+923002222222"}, &driver), 201, "driver")
	var van vehicleDTO
	expect(t, a.do("POST", "/transport/vehicles", tok, map[string]any{"branch_id": branch, "reg_no": "LEB 77", "type": "van",
		"capacity": 2, "driver_id": driver.ID}, &van), 201, "van")
	var route routeDTO
	expect(t, a.do("POST", "/transport/routes", tok, map[string]any{"academic_year_id": year, "name": "Route A", "vehicle_id": van.ID}, &route), 201, "route")
	path := "/transport/routes/" + route.ID.String()
	expect(t, a.do("POST", path+"/stops", tok, map[string]any{"name": "Gulberg", "fee_minor": 300000, "pickup_time": "07:10", "drop_time": "14:20"}, &route), 201, "stop 1")
	expect(t, a.do("POST", path+"/stops", tok, map[string]any{"name": "Model Town", "fee_minor": 250000, "drop_time": "14:40"}, &route), 201, "stop 2")
	gulberg, model := route.Stops[0].ID, route.Stops[1].ID

	// Assign.
	assign := func(s studentDTO, stop uuid.UUID, extra map[string]any) map[string]any {
		m := map[string]any{"student_id": s.ID, "stop_id": stop, "from_date": day(-40)}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	expect(t, a.do("POST", "/transport/assignments", teacherTok, assign(ali, gulberg, nil), nil), 403, "teacher")
	var aliRide, saraRide assignmentDTO
	expect(t, a.do("POST", "/transport/assignments", tok, assign(ali, gulberg, nil), &aliRide), 201, "assign ali")
	if aliRide.StudentName != "Ali" || aliRide.StopName != "Gulberg" || aliRide.FeeMinor != 300000 || aliRide.Direction != "both" || !aliRide.Active {
		t.Fatalf("ali: %+v", aliRide)
	}
	expect(t, a.do("POST", "/transport/assignments", tok, assign(ali, model, map[string]any{"from_date": day(-1)}), nil), 409, "overlap")
	expect(t, a.do("POST", "/transport/assignments", tok, assign(sara, model, map[string]any{"from_date": day(-300)}), nil), 422, "before the year")
	expect(t, a.do("POST", "/transport/assignments", tok, assign(sara, model, map[string]any{"direction": "drop",
		"to_date": day(-50)}), nil), 422, "end before start")
	expect(t, a.do("POST", "/transport/assignments", tok, assign(sara, model, map[string]any{"direction": "drop"}), &saraRide), 201, "assign sara")
	expect(t, a.do("POST", "/transport/assignments", tok, assign(omar, gulberg, nil), nil), 422, "route full")
	expect(t, a.do("DELETE", "/transport/stops/"+model.String(), tok, nil, nil), 409, "stop in use")
	expect(t, a.do("DELETE", path, tok, nil, nil), 409, "route in use")

	var routes []struct{ Riders int }
	expect(t, a.do("GET", "/transport/routes", tok, nil, &routes), 200, "routes")
	if len(routes) != 1 || routes[0].Riders != 2 {
		t.Fatalf("riders: %+v", routes)
	}

	// Sara's ride ends yesterday; Omar then fits from today. A future ride can be deleted, a started one can't.
	expect(t, a.do("POST", "/transport/assignments/"+saraRide.ID.String()+"/end", tok, map[string]any{"to_date": day(-1)}, &saraRide), 200, "end sara")
	if saraRide.Active || saraRide.ToDate == nil || *saraRide.ToDate != day(-1) {
		t.Fatalf("ended: %+v", saraRide)
	}
	expect(t, a.do("POST", "/transport/assignments/"+saraRide.ID.String()+"/end", tok, map[string]any{"to_date": day(-1)}, nil), 409, "end twice")
	var omarRide assignmentDTO
	expect(t, a.do("POST", "/transport/assignments", tok, assign(omar, gulberg, map[string]any{"from_date": day(3)}), &omarRide), 201, "omar future")
	expect(t, a.do("DELETE", "/transport/assignments/"+omarRide.ID.String(), tok, nil, nil), 204, "delete future")
	expect(t, a.do("DELETE", "/transport/assignments/"+aliRide.ID.String(), tok, nil, nil), 409, "delete started")
	expect(t, a.do("POST", "/transport/assignments", tok, assign(omar, model, map[string]any{"from_date": day(0), "direction": "pickup"}), &omarRide), 201, "omar today")

	// Ali moves to Model Town from tomorrow: the Gulberg ride ends today.
	var moved assignmentDTO
	expect(t, a.do("POST", "/transport/assignments/"+aliRide.ID.String()+"/change", tok, map[string]any{"stop_id": model, "from_date": day(1)}, &moved), 201, "change")
	if moved.StopName != "Model Town" || moved.FromDate != day(1) || moved.Active {
		t.Fatalf("moved: %+v", moved)
	}
	var list []assignmentDTO
	expect(t, a.do("GET", "/transport/assignments?student_id="+ali.ID.String(), tok, nil, &list), 200, "ali rides")
	if len(list) != 2 {
		t.Fatalf("ali rides: %+v", list)
	}
	expect(t, a.do("GET", "/transport/assignments?route_id="+route.ID.String()+"&active_on="+day(0), tok, nil, &list), 200, "today")
	if len(list) != 2 { // Ali (Gulberg, last day) and Omar
		t.Fatalf("today: %+v", list)
	}

	// Boarding: drop trip today has only Ali (Omar rides pickup only); future days are refused.
	var b boardingDTO
	expect(t, a.do("GET", path+"/boarding?direction=drop", tok, nil, &b), 200, "drop roster")
	if b.Marked || len(b.Entries) != 1 || b.Entries[0].StudentName != "Ali" {
		t.Fatalf("drop roster: %+v", b)
	}
	expect(t, a.do("GET", path+"/boarding?direction=pickup&date="+day(0), tok, nil, &b), 200, "pickup roster")
	if len(b.Entries) != 2 {
		t.Fatalf("pickup roster: %+v", b)
	}
	mark := func(d string, recs ...map[string]any) map[string]any {
		return map[string]any{"date": d, "direction": "pickup", "records": recs}
	}
	expect(t, a.do("PUT", path+"/boarding", tok, mark(day(1)), nil), 422, "future")
	expect(t, a.do("PUT", path+"/boarding", tok, mark(day(0), map[string]any{"student_id": sara.ID, "status": "boarded"}), nil), 422, "not riding")
	expect(t, a.do("PUT", path+"/boarding", tok, mark(day(0), map[string]any{"student_id": ali.ID, "status": "boarded"},
		map[string]any{"student_id": omar.ID, "status": "absent"}), &b), 200, "mark")
	if !b.Marked || b.Boarded != 1 || b.Absent != 1 {
		t.Fatalf("marked: %+v", b)
	}
	expect(t, a.do("PUT", path+"/boarding", tok, mark(day(0), map[string]any{"student_id": omar.ID, "status": "boarded"}), &b), 200, "re-mark")
	if b.Boarded != 2 || b.Absent != 0 {
		t.Fatalf("re-marked: %+v", b)
	}

	// Invoices: this month carries Ali's transport (Gulberg, and Model Town from tomorrow; the latest ride wins).
	var pv struct {
		NetMinor int64 `json:"net_minor"`
		Lines    []struct {
			Description string
			GrossMinor  int64 `json:"gross_minor"`
		}
	}
	expect(t, a.do("POST", "/invoices/preview", tok, map[string]any{"student_id": sara.ID, "academic_year_id": year,
		"kind": "monthly", "month": today.AddDate(0, 0, -40).Format("2006-01"), "issue_date": day(0)}, &pv), 200, "sara preview")
	found := false
	for _, l := range pv.Lines {
		if strings.HasPrefix(l.Description, "Transport (Route A, Model Town)") {
			found = l.GrossMinor == 250000
		}
	}
	if !found {
		t.Fatalf("sara transport line: %+v", pv)
	}
	expect(t, a.do("POST", "/invoices/preview", tok, map[string]any{"student_id": ali.ID, "academic_year_id": year,
		"kind": "monthly", "month": today.AddDate(0, 0, -40).Format("2006-01"), "issue_date": day(0)}, &pv), 200, "ali preview")
	if pv.NetMinor != 800000 {
		t.Fatalf("ali preview: %+v", pv)
	}

	// Family portal.
	expect(t, a.do("POST", "/guardians/"+ali.Guardians[0].GuardianID.String()+"/portal-invite", tok, nil, nil), 200, "portal invite")
	var sess struct {
		AccessToken string `json:"access_token"`
	}
	expect(t, a.do("POST", "/auth/accept-invite", "", map[string]string{"token": a.mail.lastToken(t, "raza@tra.test"),
		"password": "parent-pass-1"}, &sess), 200, "accept")
	var mine struct {
		Rides []struct {
			StopName    string `json:"stop_name"`
			VehicleReg  string `json:"vehicle_reg"`
			DriverName  string `json:"driver_name"`
			DriverPhone string `json:"driver_phone"`
		}
		Boarding []struct{ Status string }
	}
	expect(t, a.do("GET", "/my/transport?student_id="+ali.ID.String(), sess.AccessToken, nil, &mine), 200, "my transport")
	if len(mine.Rides) != 2 || mine.Rides[0].StopName != "Gulberg" || mine.Rides[0].VehicleReg != "LEB 77" ||
		mine.Rides[0].DriverName != "Aslam" || len(mine.Boarding) != 1 || mine.Boarding[0].Status != "boarded" {
		t.Fatalf("mine: %+v", mine)
	}
	expect(t, a.do("GET", "/my/transport?student_id="+sara.ID.String(), sess.AccessToken, nil, nil), 404, "not my child")
}
