//go:build integration

package app

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/database"
)

type issueDTO struct {
	ID            uuid.UUID
	AccessionNo   string `json:"accession_no"`
	BorrowerName  string `json:"borrower_name"`
	DueOn         string `json:"due_on"`
	Renewals      int
	ReturnedAt    *string    `json:"returned_at"`
	FineMinor     int64      `json:"fine_minor"`
	ChargeMinor   int64      `json:"charge_minor"`
	FineStatus    string     `json:"fine_status"`
	FineInvoiceID *uuid.UUID `json:"fine_invoice_id"`
	FineInvoiceNo string     `json:"fine_invoice_no"`
	Overdue       bool
	DaysOverdue   int    `json:"days_overdue"`
	HeldFor       string `json:"held_for"`
}

type reservationDTO struct {
	ID            uuid.UUID
	Status        string
	QueuePosition int     `json:"queue_position"`
	CopyAccession *string `json:"copy_accession_no"`
	ReadyUntil    *string `json:"ready_until"`
}

type cardDTO struct {
	Name          string
	Open          int
	OverdueCount  int  `json:"overdue_count"`
	CanBorrow     bool `json:"can_borrow"`
	Blocked       string
	Issues        []issueDTO
	History       []issueDTO
	Reservations  []reservationDTO
	FinesDueMinor int64 `json:"fines_due_minor"`
}

func TestLibraryCirculation(t *testing.T) {
	a := newTestAPI(t)
	tok, tenantID := a.signup("circ-school", "owner@circ.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch := years[0].ID, years[0].BranchID
	var cls, sec struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 4", "code": "G4"}, &cls), 201, "class")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": cls.ID, "academic_year_id": year, "name": "A"}, &sec), 201, "sec")
	enrol := map[string]any{"academic_year_id": year, "class_id": cls.ID, "section_id": sec.ID}
	var ali, sara studentDTO
	expect(t, a.do("POST", "/students", tok, map[string]any{"branch_id": branch, "first_name": "Ali", "dob": "2016-01-01",
		"gender": "male", "enrollment": enrol, "guardians": []map[string]any{{"relationship": "father", "is_primary_contact": true,
			"guardian": map[string]any{"full_name": "Raza Ahmed", "phone": "+923001110000", "email": "raza@circ.test"}}}}, &ali), 201, "ali")
	expect(t, a.do("POST", "/students", tok, map[string]any{"branch_id": branch, "first_name": "Sara", "dob": "2016-01-01",
		"gender": "female", "enrollment": enrol}, &sara), 201, "sara")
	var desigs []struct {
		ID   uuid.UUID
		Code string
	}
	expect(t, a.do("GET", "/designations", tok, nil, &desigs), 200, "designations")
	roles := a.roles(tok)
	teacherTok, mem := a.inviteAndAccept(tok, "t@circ.test", roles["teacher"].ID)
	var emp employeeDTO
	expect(t, a.do("POST", "/employees", tok, map[string]any{"branch_id": branch, "first_name": "Ayesha",
		"designation_id": desigs[0].ID, "joining_date": "2024-08-01", "user_id": mem.UserID}, &emp), 201, "employee")

	var web, tables bookDTO
	expect(t, a.do("POST", "/library/books", tok, map[string]any{"title": "Charlotte's Web",
		"copies": map[string]any{"branch_id": branch, "count": 1, "price_minor": 90000}}, &web), 201, "web")
	expect(t, a.do("POST", "/library/books", tok, map[string]any{"title": "Maths Tables",
		"copies": map[string]any{"branch_id": branch, "count": 2, "price_minor": 25000}}, &tables), 201, "tables")
	webCopy := web.CopyList[0].AccessionNo // ACC-00001

	expect(t, a.do("PUT", "/settings/library.policy", tok, map[string]any{"value": map[string]any{"loan_days_student": 14,
		"loan_days_staff": 30, "max_books_student": 1, "max_books_staff": 5, "max_renewals": 1, "fine_per_day_minor": 500,
		"max_fine_minor": 0, "grace_days": 0, "hold_days": 3, "block_when_overdue": true}}, nil), 200, "policy")
	expect(t, a.do("PUT", "/settings/library.policy", tok, map[string]any{"value": map[string]any{"loan_days_student": 0}}, nil), 422, "bad policy")

	// Borrowers.
	var found []struct {
		Type string
		ID   uuid.UUID
	}
	expect(t, a.do("GET", "/library/borrowers?q=ay", tok, nil, &found), 200, "search")
	if len(found) != 1 || found[0].Type != "employee" {
		t.Fatalf("search: %+v", found)
	}
	expect(t, a.do("GET", "/library/borrowers?q=ay", teacherTok, nil, nil), 403, "teacher can't run the desk")

	// Issue and limits.
	var aliLoan issueDTO
	expect(t, a.do("POST", "/library/issues", tok, map[string]any{"code": "acc-00001"}, nil), 422, "no borrower")
	expect(t, a.do("POST", "/library/issues", tok, map[string]any{"code": "nope", "student_id": ali.ID}, nil), 404, "no copy")
	expect(t, a.do("POST", "/library/issues", tok, map[string]any{"code": webCopy, "student_id": ali.ID, "due_on": "2001-01-01"}, nil), 422, "past due")
	expect(t, a.do("POST", "/library/issues", tok, map[string]any{"code": webCopy, "student_id": ali.ID}, &aliLoan), 201, "issue")
	if aliLoan.AccessionNo != webCopy || aliLoan.FineStatus != "none" || aliLoan.Overdue || aliLoan.ReturnedAt != nil {
		t.Fatalf("loan: %+v", aliLoan)
	}
	expectCode(t, a.do("POST", "/library/issues", tok, map[string]any{"code": webCopy, "student_id": sara.ID}, nil).Code, 409, "copy out")
	expectCode(t, a.do("POST", "/library/issues", tok, map[string]any{"code": tables.CopyList[0].AccessionNo, "student_id": ali.ID}, nil).Code, 422, "limit")

	// Reservations.
	var res reservationDTO
	expect(t, a.do("POST", "/library/reservations", tok, map[string]any{"book_id": tables.ID, "branch_id": branch, "student_id": sara.ID}, nil), 422, "on shelf")
	expect(t, a.do("POST", "/library/reservations", tok, map[string]any{"book_id": web.ID, "branch_id": branch, "student_id": ali.ID}, nil), 409, "has it")
	expect(t, a.do("POST", "/library/reservations", tok, map[string]any{"book_id": web.ID, "branch_id": branch, "student_id": sara.ID}, &res), 201, "reserve")
	if res.Status != "waiting" || res.QueuePosition != 1 {
		t.Fatalf("reservation: %+v", res)
	}
	expect(t, a.do("POST", "/library/reservations", tok, map[string]any{"book_id": web.ID, "branch_id": branch, "student_id": sara.ID}, nil), 409, "twice")
	expectCode(t, a.do("POST", "/library/issues/"+aliLoan.ID.String()+"/renew", tok, nil, nil).Code, 422, "renew with a queue")

	// Overdue: block, then return with a fine invoiced to the fee account; the copy is held for Sara.
	if err := database.WithTenantTx(context.Background(), a.db.Pool, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE book_issues SET due_on = due_on - 17 WHERE id = $1`, aliLoan.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var card cardDTO
	expect(t, a.do("GET", "/library/borrowers/student/"+ali.ID.String(), tok, nil, &card), 200, "card")
	if card.Open != 1 || card.OverdueCount != 1 || card.CanBorrow || card.Blocked != "overdue" || card.Issues[0].DaysOverdue != 3 {
		t.Fatalf("card: %+v", card)
	}
	var overdue []issueDTO
	expect(t, a.do("GET", "/library/issues?status=overdue", tok, nil, &overdue), 200, "overdue list")
	if len(overdue) != 1 {
		t.Fatalf("overdue: %+v", overdue)
	}
	var back issueDTO
	expect(t, a.do("POST", "/library/returns", tok, map[string]any{"code": webCopy}, &back), 200, "return")
	if back.ReturnedAt == nil || back.FineMinor != 1500 || back.FineStatus != "invoiced" || back.FineInvoiceID == nil ||
		back.FineInvoiceNo == "" || back.HeldFor == "" {
		t.Fatalf("return: %+v", back)
	}
	expect(t, a.do("POST", "/library/returns", tok, map[string]any{"issue_id": back.ID}, nil), 409, "returned twice")
	var inv invoiceDTO
	expect(t, a.do("GET", "/invoices/"+back.FineInvoiceID.String(), tok, nil, &inv), 200, "fine invoice")
	if inv.NetMinor != 1500 || inv.StudentID != ali.ID || inv.Status != "issued" {
		t.Fatalf("invoice: %+v", inv)
	}
	expect(t, a.do("GET", "/library/borrowers/student/"+sara.ID.String(), tok, nil, &card), 200, "sara card")
	if len(card.Reservations) != 1 || card.Reservations[0].Status != "ready" || card.Reservations[0].CopyAccession == nil ||
		card.Reservations[0].ReadyUntil == nil {
		t.Fatalf("sara: %+v", card)
	}
	expectCode(t, a.do("POST", "/library/issues", tok, map[string]any{"code": webCopy, "student_id": ali.ID}, nil).Code, 409, "held for someone else")
	var saraLoan issueDTO
	expect(t, a.do("POST", "/library/issues", tok, map[string]any{"code": webCopy, "student_id": sara.ID}, &saraLoan), 201, "held copy to Sara")
	expect(t, a.do("GET", "/library/borrowers/student/"+sara.ID.String(), tok, nil, &card), 200, "sara card")
	if len(card.Reservations) != 0 || card.Open != 1 || card.Blocked != "limit" {
		t.Fatalf("fulfilled: %+v", card)
	}
	expect(t, a.do("POST", "/library/issues/"+saraLoan.ID.String()+"/renew", tok, nil, &saraLoan), 200, "renew")
	if saraLoan.Renewals != 1 {
		t.Fatalf("renewed: %+v", saraLoan)
	}
	expectCode(t, a.do("POST", "/library/issues/"+saraLoan.ID.String()+"/renew", tok, nil, nil).Code, 422, "renew limit")

	// A hold that's cancelled puts the copy back on the shelf.
	expect(t, a.do("POST", "/library/reservations", tok, map[string]any{"book_id": web.ID, "branch_id": branch, "student_id": ali.ID}, &res), 201, "ali reserves")
	expect(t, a.do("POST", "/library/returns", tok, map[string]any{"issue_id": saraLoan.ID}, &back), 200, "sara returns")
	if back.FineStatus != "none" || back.HeldFor == "" {
		t.Fatalf("sara return: %+v", back)
	}
	var active []reservationDTO
	expect(t, a.do("GET", "/library/reservations", tok, nil, &active), 200, "reservations")
	if len(active) != 1 || active[0].Status != "ready" {
		t.Fatalf("active: %+v", active)
	}
	expect(t, a.do("PUT", "/library/copies/"+web.CopyList[0].ID.String(), tok, map[string]any{"status": "lost"}, nil), 409, "held copy is the desk's")
	expect(t, a.do("PUT", "/library/copies/"+web.CopyList[0].ID.String(), tok, map[string]any{"status": "on_hold", "rack": "F-9"}, nil), 200, "held copy edit")
	expect(t, a.do("DELETE", "/library/reservations/"+res.ID.String(), tok, nil, nil), 204, "cancel")
	expect(t, a.do("DELETE", "/library/reservations/"+res.ID.String(), tok, nil, nil), 409, "cancel twice")

	// Staff: a lost book is charged at the copy price and left due at the desk.
	var empLoan issueDTO
	expect(t, a.do("POST", "/library/issues", tok, map[string]any{"code": tables.CopyList[0].AccessionNo, "employee_id": emp.ID}, &empLoan), 201, "staff issue")
	expect(t, a.do("POST", "/library/returns", tok, map[string]any{"issue_id": empLoan.ID, "condition": "lost"}, &back), 200, "lost")
	if back.ChargeMinor != 25000 || back.FineMinor != 0 || back.FineStatus != "due" {
		t.Fatalf("lost: %+v", back)
	}
	var fines []issueDTO
	expect(t, a.do("GET", "/library/issues?status=fines_due", tok, nil, &fines), 200, "fines due")
	if len(fines) != 1 {
		t.Fatalf("fines: %+v", fines)
	}
	var sum struct {
		Copies, Available, Issued, Lost int
		FinesDueMinor                   int64 `json:"fines_due_minor"`
	}
	expect(t, a.do("GET", "/library/summary", tok, nil, &sum), 200, "summary")
	if sum.Copies != 3 || sum.Available != 2 || sum.Lost != 1 || sum.FinesDueMinor != 25000 {
		t.Fatalf("summary: %+v", sum)
	}
	expect(t, a.do("POST", "/library/issues/"+back.ID.String()+"/fine", tok, map[string]any{"action": "collect"}, &back), 200, "collect")
	if back.FineStatus != "collected" {
		t.Fatalf("collected: %+v", back)
	}
	expect(t, a.do("POST", "/library/issues/"+back.ID.String()+"/fine", tok, map[string]any{"action": "waive"}, nil), 409, "nothing due")

	var popular []struct {
		Title  string
		Issues int
	}
	expect(t, a.do("GET", "/library/reports/popular", tok, nil, &popular), 200, "popular")
	if len(popular) != 2 || popular[0].Title != "Charlotte's Web" || popular[0].Issues != 2 {
		t.Fatalf("popular: %+v", popular)
	}
	expect(t, a.do("GET", "/library/reports/popular?from=2026-05-01&to=2026-04-01", tok, nil, nil), 400, "bad range")

	// Family portal.
	expect(t, a.do("POST", "/guardians/"+ali.Guardians[0].GuardianID.String()+"/portal-invite", tok, nil, nil), 200, "portal invite")
	var sess struct {
		AccessToken string `json:"access_token"`
	}
	expect(t, a.do("POST", "/auth/accept-invite", "", map[string]string{"token": a.mail.lastToken(t, "raza@circ.test"),
		"password": "parent-pass-1"}, &sess), 200, "accept")
	var mine struct {
		Issues  []issueDTO
		History []issueDTO
	}
	expect(t, a.do("GET", "/my/library?student_id="+ali.ID.String(), sess.AccessToken, nil, &mine), 200, "my library")
	if len(mine.Issues) != 0 || len(mine.History) != 1 || mine.History[0].FineStatus != "invoiced" {
		t.Fatalf("mine: %+v", mine)
	}
	expect(t, a.do("GET", "/my/library?student_id="+sara.ID.String(), sess.AccessToken, nil, nil), 404, "not my child")
}
