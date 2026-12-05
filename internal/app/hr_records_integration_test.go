//go:build integration

package app

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
)

type contractDTO struct {
	ID          uuid.UUID
	Type        string
	StartDate   string  `json:"start_date"`
	EndDate     *string `json:"end_date"`
	SalaryMinor *int64  `json:"salary_minor"`
	FileName    string  `json:"file_name"`
	IsCurrent   bool    `json:"is_current"`
}

type exitDTO struct {
	Kind             string
	LastWorkingDay   string  `json:"last_working_day"`
	SettlementStatus string  `json:"settlement_status"`
	SettlementNote   *string `json:"settlement_note"`
	LeaveCancelled   int     `json:"leave_cancelled"`
}

// workday is the date, or the next day when it falls on a Sunday (the default weekly off).
func workday(y int, m time.Month, d int) string {
	t := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	if t.Weekday() == time.Sunday {
		t = t.AddDate(0, 0, 1)
	}
	return t.Format(time.DateOnly)
}

func TestHRRecords(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("hrrec-school", "owner@hrrec.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	branch := years[0].BranchID
	roles := a.roles(tok)
	staffTok, staff := a.inviteAndAccept(tok, "staff@hrrec.test", roles["principal"].ID)
	adminTok, _ := a.inviteAndAccept(tok, "admin@hrrec.test", roles["branch_admin"].ID)
	teacherTok, _ := a.inviteAndAccept(tok, "teacher@hrrec.test", roles["teacher"].ID)
	var emp employeeDTO
	expect(t, a.do("POST", "/employees", tok, map[string]any{"branch_id": branch, "first_name": "Rehan",
		"joining_date": "2020-01-01", "employment_type": "probation", "user_id": staff.UserID}, &emp), 201, "employee")
	base := "/employees/" + emp.ID.String()

	// Contracts: a probation period, then an open-ended permanent contract.
	var c contractDTO
	expect(t, a.do("POST", base+"/contracts", tok, map[string]any{"type": "probation", "start_date": "2020-01-01",
		"end_date": "2020-06-30", "salary_minor": 6000000}, &c), 201, "probation")
	file := a.uploadReady(t, tok, "employee_document", "appointment.pdf")
	expect(t, a.do("POST", base+"/contracts", tok, map[string]any{"type": "permanent", "start_date": "2020-07-01",
		"salary_minor": 8000000, "terms": "Two months' notice.", "file_id": file}, &c), 201, "permanent")
	if !c.IsCurrent || c.EndDate != nil || c.FileName != "appointment.pdf" || c.SalaryMinor == nil || *c.SalaryMinor != 8000000 {
		t.Fatalf("permanent: %+v", c)
	}
	permanent := c.ID
	var e struct {
		EmploymentType string `json:"employment_type"`
		Status         string
		ExitDate       *string `json:"exit_date"`
	}
	expect(t, a.do("GET", base, tok, nil, &e), 200, "employee")
	if e.EmploymentType != "permanent" {
		t.Fatalf("type synced from the current contract: %+v", e)
	}
	expect(t, a.do("POST", base+"/contracts", tok, map[string]any{"type": "contract", "start_date": "2020-05-01",
		"end_date": "2020-05-31"}, nil), 409, "overlap")
	expect(t, a.do("POST", base+"/contracts", tok, map[string]any{"type": "contract", "start_date": "2019-05-01"}, nil), 422, "before joining")
	// A newer open-ended contract ends the previous one the day before.
	expect(t, a.do("POST", base+"/contracts", tok, map[string]any{"type": "permanent", "start_date": "2024-01-01",
		"salary_minor": 12000000}, &c), 201, "raise")
	var list []contractDTO
	expect(t, a.do("GET", base+"/contracts", adminTok, nil, &list), 200, "contracts (view only)")
	if len(list) != 3 || list[0].ID != c.ID || list[1].EndDate == nil || *list[1].EndDate != "2023-12-31" || list[0].SalaryMinor != nil {
		t.Fatalf("contracts: %+v", list)
	}
	expect(t, a.do("PUT", base+"/contracts/"+permanent.String(), tok, map[string]any{"type": "permanent",
		"start_date": "2020-07-01", "end_date": "2023-12-31", "salary_minor": 8500000, "file_id": file}, &c), 200, "edit keeps own file")
	expect(t, a.do("GET", base+"/contracts", teacherTok, nil, nil), 403, "teacher")

	// Documents.
	expect(t, a.do("POST", base+"/documents", tok, map[string]any{"type": "contract", "file_id": file}, nil), 422, "file used by a contract")
	cnic := a.uploadReady(t, tok, "employee_document", "cnic.pdf")
	expect(t, a.do("POST", base+"/documents", tok, map[string]any{"type": "passport", "file_id": cnic}, nil), 422, "unknown type")
	var doc struct {
		ID         uuid.UUID
		FileName   string     `json:"file_name"`
		VerifiedAt *time.Time `json:"verified_at"`
	}
	expect(t, a.do("POST", base+"/documents", tok, map[string]any{"type": "national_id", "file_id": cnic}, &doc), 201, "add doc")
	expect(t, a.do("POST", base+"/documents", adminTok, map[string]any{"type": "cv", "file_id": cnic}, nil), 403, "view-only can't add")
	expect(t, a.do("DELETE", "/files/"+cnic.String(), tok, nil, nil), 409, "attached file can't be deleted")
	dpath := base + "/documents/" + doc.ID.String()
	expect(t, a.do("POST", dpath+"/verify", tok, nil, &doc), 200, "verify")
	if doc.VerifiedAt == nil || doc.FileName != "cnic.pdf" {
		t.Fatalf("doc: %+v", doc)
	}
	expect(t, a.do("DELETE", dpath, tok, nil, nil), 204, "remove doc")
	var docs []struct{ ID uuid.UUID }
	expect(t, a.do("GET", base+"/documents", adminTok, nil, &docs), 200, "docs")
	if len(docs) != 0 {
		t.Fatalf("docs after remove: %+v", docs)
	}

	// Leave after the last working day is cancelled by the exit (approved days go back).
	y := time.Now().Year() + 1
	var types []struct {
		ID   uuid.UUID
		Code string
	}
	expect(t, a.do("GET", "/leave/types", tok, nil, &types), 200, "types")
	var cl uuid.UUID
	for _, ty := range types {
		if ty.Code == "CL" {
			cl = ty.ID
		}
	}
	var req struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/my/leave", staffTok, map[string]any{"leave_type_id": cl,
		"from_date": workday(y, 3, 10), "to_date": workday(y, 3, 10)}, &req), 201, "leave 1")
	expect(t, a.do("POST", "/leave/requests/"+req.ID.String()+"/approve", tok, nil, nil), 200, "approve")
	expect(t, a.do("POST", "/my/leave", staffTok, map[string]any{"leave_type_id": cl,
		"from_date": workday(y, 4, 13), "to_date": workday(y, 4, 13)}, nil), 201, "leave 2")
	expect(t, a.do("POST", "/my/leave", staffTok, map[string]any{"leave_type_id": cl,
		"from_date": workday(y, 1, 12), "to_date": workday(y, 1, 12)}, nil), 201, "leave before exit")

	last := fmt.Sprintf("%d-02-27", y)
	exitBody := map[string]any{"kind": "resignation", "notice_date": fmt.Sprintf("%d-01-27", y), "last_working_day": last,
		"reason": "Moving abroad"}
	expect(t, a.do("POST", base+"/exit", tok, map[string]any{"kind": "resignation", "last_working_day": "2019-12-31"}, nil), 422, "before joining")
	expect(t, a.do("POST", base+"/exit", tok, map[string]any{"kind": "resignation", "notice_date": fmt.Sprintf("%d-03-01", y),
		"last_working_day": last}, nil), 422, "notice after last day")
	var x exitDTO
	expect(t, a.do("POST", base+"/exit", tok, exitBody, &x), 201, "exit")
	if x.SettlementStatus != "pending" || x.LeaveCancelled != 2 || x.LastWorkingDay != last {
		t.Fatalf("exit: %+v", x)
	}
	expect(t, a.do("POST", base+"/exit", tok, exitBody, nil), 409, "exit twice")
	expect(t, a.do("GET", base, tok, nil, &e), 200, "employee after exit")
	if e.Status != "resigned" || e.ExitDate == nil || *e.ExitDate != last {
		t.Fatalf("employee after exit: %+v", e)
	}
	expect(t, a.do("GET", base+"/contracts", tok, nil, &list), 200, "contracts after exit")
	if list[0].EndDate == nil || *list[0].EndDate != last {
		t.Fatalf("open contract ends on the last day: %+v", list[0])
	}
	var mine struct {
		Balances []leaveBalanceDTO
		Requests []leaveRequestDTO
	}
	expect(t, a.do("GET", fmt.Sprintf("/my/leave?year=%d", y), staffTok, nil, &mine), 200, "leave after exit")
	cancelled := 0
	for _, r := range mine.Requests {
		if r.Status == "cancelled" {
			cancelled++
		}
	}
	if cancelled != 2 || mine.Requests[0].Status == "" {
		t.Fatalf("requests after exit: %+v", mine.Requests)
	}
	for _, b := range mine.Balances {
		if b.Code == "CL" && (b.Used != 0 || b.Pending != 1) {
			t.Fatalf("CL after exit: %+v", b)
		}
	}

	rec := a.do("POST", base+"/status", tok, map[string]any{"status": "active"}, nil)
	expect(t, rec, 409, "status can't skip the exit")
	wantCode(t, rec.Body.String(), "exit_recorded")
	expect(t, a.do("POST", base+"/exit/settlement", tok, map[string]any{"status": "settled", "note": "Paid in full"}, &x), 200, "settle")
	if x.SettlementStatus != "settled" || x.SettlementNote == nil {
		t.Fatalf("settled: %+v", x)
	}
	expect(t, a.do("DELETE", base+"/exit", tok, nil, nil), 409, "settled exit stays")
	expect(t, a.do("POST", base+"/exit/settlement", tok, map[string]any{"status": "pending"}, nil), 200, "reopen settlement")
	expect(t, a.do("DELETE", base+"/exit", tok, nil, &e), 200, "undo exit")
	if e.Status != "active" || e.ExitDate != nil {
		t.Fatalf("after undo: %+v", e)
	}
	expect(t, a.do("GET", base+"/exit", tok, nil, nil), 404, "no exit")
}
