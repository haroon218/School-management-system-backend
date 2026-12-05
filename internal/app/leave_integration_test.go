//go:build integration

package app

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
)

type leaveBalanceDTO struct {
	LeaveTypeID uuid.UUID `json:"leave_type_id"`
	Code        string
	Allocated   float64
	Carried     float64
	Used        float64
	Pending     float64
	Remaining   *float64
}

type leaveRequestDTO struct {
	ID           uuid.UUID
	Status       string
	Days         float64
	TypeCode     string  `json:"type_code"`
	DecisionNote *string `json:"decision_note"`
	Mine         bool
}

type myLeaveDTO struct {
	EmployeeID uuid.UUID `json:"employee_id"`
	Year       int
	Balances   []leaveBalanceDTO
	Requests   []leaveRequestDTO
}

func (m myLeaveDTO) balance(code string) leaveBalanceDTO {
	for _, b := range m.Balances {
		if b.Code == code {
			return b
		}
	}
	return leaveBalanceDTO{}
}

func TestStaffLeave(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("leave-school", "owner@leave.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	branch := years[0].BranchID
	roles := a.roles(tok)
	headTok, head := a.inviteAndAccept(tok, "head@leave.test", roles["principal"].ID)
	teacherTok, _ := a.inviteAndAccept(tok, "teacher@leave.test", roles["teacher"].ID)
	var emp employeeDTO
	expect(t, a.do("POST", "/employees", tok, map[string]any{
		"branch_id": branch, "first_name": "Hina", "joining_date": "2020-01-01", "user_id": head.UserID}, &emp), 201, "employee")

	// Default types are seeded on first use.
	var types []struct {
		ID   uuid.UUID
		Code string
	}
	expect(t, a.do("GET", "/leave/types", tok, nil, &types), 200, "types")
	if len(types) != 4 {
		t.Fatalf("types: %+v", types)
	}
	typ := map[string]uuid.UUID{}
	for _, ty := range types {
		typ[ty.Code] = ty.ID
	}
	expect(t, a.do("POST", "/leave/types", tok, map[string]any{"name": "Dup", "code": "CL"}, nil), 409, "dup code")
	expect(t, a.do("POST", "/leave/types", headTok, map[string]any{"name": "Study", "code": "ST", "yearly_quota": 2.5}, nil), 201, "principal manages")

	// Next year, first Monday of March, so self-service windows and the calendar year are stable.
	y := time.Now().Year() + 1
	mon := time.Date(y, 3, 1, 0, 0, 0, 0, time.UTC)
	for mon.Weekday() != time.Monday {
		mon = mon.AddDate(0, 0, 1)
	}
	day := func(n int) string { return mon.AddDate(0, 0, n).Format(time.DateOnly) }
	myPath := fmt.Sprintf("/my/leave?year=%d", y)

	var mine myLeaveDTO
	expect(t, a.do("GET", myPath, headTok, nil, &mine), 200, "my leave")
	if cl := mine.balance("CL"); mine.EmployeeID != emp.ID || cl.Allocated != 10 || cl.Remaining == nil || *cl.Remaining != 10 {
		t.Fatalf("my leave: %+v", mine)
	}
	if ul := mine.balance("UL"); ul.Remaining != nil {
		t.Fatalf("unpaid has no cap: %+v", ul)
	}
	expect(t, a.do("GET", "/my/leave", teacherTok, nil, nil), 422, "no employee record")

	// Mon..Sun spans one weekly off: 6 working days.
	var req leaveRequestDTO
	apply := map[string]any{"leave_type_id": typ["CL"], "from_date": day(0), "to_date": day(6), "reason": "Family wedding"}
	expect(t, a.do("POST", "/my/leave", headTok, apply, &req), 201, "apply")
	if req.Status != "pending" || req.Days != 6 || !req.Mine {
		t.Fatalf("request: %+v", req)
	}
	expect(t, a.do("POST", "/my/leave", headTok, map[string]any{"leave_type_id": typ["SL"], "from_date": day(2), "to_date": day(2)}, nil), 409, "overlap")
	expect(t, a.do("POST", "/my/leave", headTok, map[string]any{"leave_type_id": typ["CL"], "from_date": day(7), "to_date": day(13)}, nil), 409, "pending counts against balance")
	expect(t, a.do("POST", "/my/leave", headTok, map[string]any{"leave_type_id": typ["CL"], "from_date": day(7), "to_date": day(8), "half_day": true}, nil), 422, "half day is one date")
	expect(t, a.do("POST", "/my/leave", headTok, map[string]any{"leave_type_id": typ["CL"], "from_date": day(6), "to_date": day(6)}, nil), 422, "sunday only")
	expect(t, a.do("POST", "/my/leave", headTok, map[string]any{"leave_type_id": typ["SL"], "from_date": day(14), "to_date": day(24)}, nil), 409, "10 days > 8 sick")

	// Approval: not your own; teachers can't see the queue.
	path := "/leave/requests/" + req.ID.String()
	rec := a.do("POST", path+"/approve", headTok, nil, nil)
	expect(t, rec, 403, "own request")
	wantCode(t, rec.Body.String(), "own_request")
	expect(t, a.do("GET", "/leave/requests", teacherTok, nil, nil), 403, "teacher queue")
	var queue []leaveRequestDTO
	expect(t, a.do("GET", "/leave/requests?status=pending", tok, nil, &queue), 200, "queue")
	if len(queue) != 1 || queue[0].ID != req.ID {
		t.Fatalf("queue: %+v", queue)
	}
	expect(t, a.do("POST", path+"/approve", tok, map[string]any{"note": "Enjoy"}, &req), 200, "approve")
	if req.Status != "approved" || req.DecisionNote == nil || *req.DecisionNote != "Enjoy" {
		t.Fatalf("approved: %+v", req)
	}
	expect(t, a.do("POST", path+"/reject", tok, nil, nil), 409, "already decided")
	expect(t, a.do("GET", myPath, headTok, nil, &mine), 200, "after approve")
	if cl := mine.balance("CL"); cl.Used != 6 || cl.Pending != 0 || *cl.Remaining != 4 {
		t.Fatalf("balance after approve: %+v", cl)
	}

	staffStatus := func(date string) *string {
		var day struct {
			Employees []struct {
				EmployeeID uuid.UUID `json:"employee_id"`
				Status     *string
			}
		}
		expect(t, a.do("GET", "/staff-attendance?branch_id="+branch.String()+"&date="+date, tok, nil, &day), 200, "staff "+date)
		for _, e := range day.Employees {
			if e.EmployeeID == emp.ID {
				return e.Status
			}
		}
		t.Fatalf("employee missing on %s", date)
		return nil
	}
	if s := staffStatus(day(1)); s == nil || *s != "leave" {
		t.Fatalf("attendance on leave: %v", s)
	}

	// Cancelling before it starts returns the days and clears the marks.
	expect(t, a.do("POST", path+"/cancel", teacherTok, nil, nil), 404, "not the teacher's request")
	expect(t, a.do("POST", path+"/cancel", headTok, nil, &req), 200, "cancel")
	if req.Status != "cancelled" {
		t.Fatalf("cancelled: %+v", req)
	}
	expect(t, a.do("POST", path+"/cancel", headTok, nil, nil), 409, "cancel twice")
	if s := staffStatus(day(1)); s != nil {
		t.Fatalf("attendance after cancel: %v", *s)
	}
	expect(t, a.do("GET", myPath, headTok, nil, &mine), 200, "after cancel")
	if cl := mine.balance("CL"); cl.Used != 0 || *cl.Remaining != 10 {
		t.Fatalf("balance after cancel: %+v", cl)
	}

	// Half day, rejected with a note; HR applies on behalf and sets balances.
	expect(t, a.do("POST", "/my/leave", headTok, map[string]any{"leave_type_id": typ["SL"], "from_date": day(2), "to_date": day(2), "half_day": true}, &req), 201, "half day")
	if req.Days != 0.5 {
		t.Fatalf("half day: %+v", req)
	}
	expect(t, a.do("POST", "/leave/requests/"+req.ID.String()+"/reject", tok, map[string]any{"note": "Exam week"}, &req), 200, "reject")
	if req.Status != "rejected" {
		t.Fatalf("rejected: %+v", req)
	}
	expect(t, a.do("PUT", "/leave/balances", tok, map[string]any{"employee_id": emp.ID, "leave_type_id": typ["SL"], "year": y, "allocated": 12}, nil), 200, "set balance")
	expect(t, a.do("POST", "/leave/requests", tok, map[string]any{"employee_id": emp.ID, "leave_type_id": typ["SL"], "from_date": day(14), "to_date": day(24)}, &req), 201, "on behalf")
	if req.Days != 10 || req.Mine {
		t.Fatalf("on behalf: %+v", req)
	}
	var bal []leaveBalanceDTO
	expect(t, a.do("GET", fmt.Sprintf("/leave/balances?employee_id=%s&year=%d", emp.ID, y), tok, nil, &bal), 200, "balances")
	for _, b := range bal {
		if b.Code == "SL" && (b.Allocated != 12 || b.Pending != 10) {
			t.Fatalf("SL balance: %+v", b)
		}
	}
}
