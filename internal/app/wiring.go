package app

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/modules/accounts"
	"github.com/haroon218/school-management-system-backend/internal/modules/activities"
	"github.com/haroon218/school-management-system-backend/internal/modules/admissions"
	"github.com/haroon218/school-management-system-backend/internal/modules/approvals"
	"github.com/haroon218/school-management-system-backend/internal/modules/attendance"
	"github.com/haroon218/school-management-system-backend/internal/modules/comms"
	"github.com/haroon218/school-management-system-backend/internal/modules/documents"
	"github.com/haroon218/school-management-system-backend/internal/modules/exams"
	"github.com/haroon218/school-management-system-backend/internal/modules/fees"
	"github.com/haroon218/school-management-system-backend/internal/modules/files"
	"github.com/haroon218/school-management-system-backend/internal/modules/frontoffice"
	"github.com/haroon218/school-management-system-backend/internal/modules/hostel"
	"github.com/haroon218/school-management-system-backend/internal/modules/hr"
	"github.com/haroon218/school-management-system-backend/internal/modules/iam"
	"github.com/haroon218/school-management-system-backend/internal/modules/inventory"
	"github.com/haroon218/school-management-system-backend/internal/modules/learning"
	"github.com/haroon218/school-management-system-backend/internal/modules/library"
	"github.com/haroon218/school-management-system-backend/internal/modules/payroll"
	"github.com/haroon218/school-management-system-backend/internal/modules/platform"
	"github.com/haroon218/school-management-system-backend/internal/modules/school"
	"github.com/haroon218/school-management-system-backend/internal/modules/students"
	"github.com/haroon218/school-management-system-backend/internal/modules/timetable"
	"github.com/haroon218/school-management-system-backend/internal/modules/welfare"
)

// identityAdapter lets platform (sign-up) use IAM without importing it.
type identityAdapter struct{ *iam.Service }

func (a identityAdapter) BootstrapOwner(ctx context.Context, tx pgx.Tx, o platform.Owner) (uuid.UUID, error) {
	return a.Service.BootstrapOwner(ctx, tx, iam.OwnerInput(o))
}

var _ platform.Identity = identityAdapter{}

// setupAdapter lets platform (sign-up) bootstrap School Setup without importing it.
type setupAdapter struct{ *school.Service }

func (a setupAdapter) Bootstrap(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, now time.Time) (uuid.UUID, uuid.UUID, error) {
	r, err := a.Service.Bootstrap(ctx, tx, tenantID, now)
	return r.BranchID, r.AcademicYearID, err
}

var _ platform.Setup = setupAdapter{}

// numbersAdapter gives modules School Setup's gap-free number sequences.
type numbersAdapter struct{ *school.Service }

func (a numbersAdapter) NextNumber(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, kind string, branchID *uuid.UUID) (string, error) {
	return a.Service.NextNumber(ctx, tx, school.NumberScope{TenantID: tenantID, Kind: kind, BranchID: branchID})
}

var _ hr.Numbers = numbersAdapter{}
var _ students.Numbers = numbersAdapter{}
var _ accounts.Numbers = numbersAdapter{}
var _ fees.Numbers = numbersAdapter{}
var _ admissions.Numbers = numbersAdapter{}
var _ documents.Numbers = numbersAdapter{}
var _ library.Numbers = numbersAdapter{}
var _ frontoffice.Numbers = numbersAdapter{}
var _ inventory.Numbers = numbersAdapter{}

// libraryFees bills library fines and replacement charges to a student's fee account (D060).
type libraryFees struct{ *fees.Service }

func (a libraryFees) ChargeStudent(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, by *uuid.UUID, c library.Charge) (uuid.UUID, string, bool, error) {
	id, no, err := a.Service.ChargeStudent(ctx, tx, tenantID, by, fees.Charge{StudentID: c.StudentID, HeadCode: "LIBRARY",
		HeadName: "Library fines", Description: c.Description, AmountMinor: c.AmountMinor, Label: c.Label,
		IssueDate: c.IssueDate, DueDays: 14})
	if errors.Is(err, fees.ErrNotEnrolled) {
		return uuid.Nil, "", false, nil
	}
	return id, no, err == nil, err
}

var _ library.Fees = libraryFees{}

// activityFees bills a club's one-time activity fee when a student joins (D067).
type activityFees struct{ *fees.Service }

func (a activityFees) ChargeStudent(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, by *uuid.UUID, c activities.Charge) (uuid.UUID, string, bool, error) {
	id, no, err := a.Service.ChargeStudent(ctx, tx, tenantID, by, fees.Charge{StudentID: c.StudentID, HeadCode: "ACTIVITY",
		HeadName: "Activity fees", Description: c.Description, AmountMinor: c.AmountMinor, Label: c.Label,
		IssueDate: c.IssueDate, DueDays: 14})
	if errors.Is(err, fees.ErrNotEnrolled) {
		return uuid.Nil, "", false, nil
	}
	return id, no, err == nil, err
}

var _ activities.Fees = activityFees{}

// examFees is Fees for Exams: overdue dues hold admit cards (E4) and recheck fees are billed (E9, D102).
type examFees struct{ *fees.Service }

func (a examFees) ChargeRecheck(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, by *uuid.UUID, c exams.RecheckCharge) (uuid.UUID, string, bool, error) {
	id, no, err := a.Service.ChargeStudent(ctx, tx, tenantID, by, fees.Charge{StudentID: c.StudentID, HeadCode: "RECHECK",
		HeadName: "Recheck fees", Description: c.Description, AmountMinor: c.AmountMinor, Label: c.Label,
		IssueDate: c.IssueDate, DueDays: 14})
	if errors.Is(err, fees.ErrNotEnrolled) {
		return uuid.Nil, "", false, nil
	}
	return id, no, err == nil, err
}

var _ exams.Dues = examFees{}
var _ admissions.Students = (*students.Service)(nil)

// calendarAdapter gives Attendance School Setup's closed days (weekly offs, holidays, vacations).
type calendarAdapter struct{ *school.Service }

func (a calendarAdapter) ClosedDays(ctx context.Context, tx pgx.Tx, tenantID, branchID uuid.UUID, from, to time.Time) (map[time.Time]string, error) {
	days, err := a.Service.ClosedDays(ctx, tx, tenantID, branchID, from, to)
	out := make(map[time.Time]string, len(days))
	for _, d := range days {
		out[d.Date.Time] = d.Reason
	}
	return out, err
}

var (
	_ attendance.Calendar = calendarAdapter{}
	_ timetable.Calendar  = calendarAdapter{}
	_ hr.Calendar         = calendarAdapter{}
	_ hr.StaffLeave       = (*attendance.Service)(nil)
	_ payroll.Calendar    = calendarAdapter{}
	_ payroll.Notifier    = notifyAdapter{}
)

// PayslipsReady tells staff logins their payslips are ready (in-app + email).
func (a notifyAdapter) PayslipsReady(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, notices []payroll.PayslipNotice) error {
	alerts := make([]comms.UserAlert, len(notices))
	for i, n := range notices {
		alerts[i] = comms.UserAlert{UserID: n.UserID, Name: n.Name, Email: n.Email, Ref: n.Ref, Link: "/payroll/my", Vars: n.Vars}
	}
	return a.Service.NotifyUsers(ctx, tx, tenantID, comms.EventPayslip, alerts)
}

// PayslipsEmailed emails payslips in full to each staff address (D110); email only, logins or not.
func (a notifyAdapter) PayslipsEmailed(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, notices []payroll.PayslipNotice) error {
	alerts := make([]comms.UserAlert, len(notices))
	for i, n := range notices {
		alerts[i] = comms.UserAlert{Name: n.Name, Email: n.Email, Ref: n.Ref, Vars: n.Vars}
	}
	return a.Service.NotifyUsers(ctx, tx, tenantID, comms.EventPayslipEmail, alerts)
}

// ClaimUpdated tells staff their expense claim was decided or paid (D111).
func (a notifyAdapter) ClaimUpdated(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, n payroll.PayslipNotice) error {
	return a.Service.NotifyUsers(ctx, tx, tenantID, comms.EventClaim, []comms.UserAlert{{UserID: n.UserID, Name: n.Name,
		Email: n.Email, Ref: n.Ref, Link: "/payroll/my-claims", Vars: n.Vars}})
}

// notifyAdapter lets Attendance and Exams raise guardian notifications through Communication.
type notifyAdapter struct{ *comms.Service }

// IncidentReported tells a student's guardians about a discipline incident (D066).
func (a notifyAdapter) IncidentReported(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, n welfare.IncidentNotice) error {
	return a.NotifyGuardians(ctx, tx, tenantID, comms.EventIncident, []comms.GuardianAlert{{StudentID: n.StudentID,
		Ref: n.IncidentID.String(), Link: "/behaviour/my", Vars: map[string]string{"incident.date": n.Date,
			"incident.category": n.Category, "incident.severity": n.Severity, "incident.summary": n.Summary}}})
}

// ConsentRequested asks the guardians of an event's students for consent (D068).
func (a notifyAdapter) ConsentRequested(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, n activities.ConsentNotice) error {
	due := "as soon as you can"
	if n.Due != "" {
		due = "by " + n.Due
	}
	alerts := make([]comms.GuardianAlert, len(n.StudentIDs))
	for i, sid := range n.StudentIDs {
		alerts[i] = comms.GuardianAlert{StudentID: sid, Ref: n.Ref, Link: "/events/my", Vars: map[string]string{
			"event.title": n.Title, "event.when": n.When, "event.venue": n.Venue, "consent.due": due, "consent.note": n.Note}}
	}
	return a.NotifyGuardians(ctx, tx, tenantID, comms.EventConsent, alerts)
}

// OutpassUpdate tells a boarder's guardians how their out-pass is going (D071).
func (a notifyAdapter) OutpassUpdate(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, n hostel.OutpassNotice) error {
	return a.NotifyGuardians(ctx, tx, tenantID, comms.EventOutpass, []comms.GuardianAlert{{StudentID: n.StudentID, Ref: n.Ref,
		Link: "/hostel/my", Vars: map[string]string{"outpass.update": n.Update, "outpass.when": n.When,
			"outpass.reason": n.Reason, "hostel.name": n.Hostel}}})
}

func (a notifyAdapter) StudentsAbsent(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, absences []attendance.AbsenceAlert) error {
	alerts := make([]comms.GuardianAlert, len(absences))
	for i, ab := range absences {
		alerts[i] = comms.GuardianAlert{StudentID: ab.StudentID, Ref: ab.Date.Format(time.DateOnly), Vars: map[string]string{
			"date": ab.Date.Format("Mon, 2 Jan 2006"), "section.name": ab.SectionName,
		}}
	}
	return a.NotifyGuardians(ctx, tx, tenantID, comms.EventAbsent, alerts)
}

func (a notifyAdapter) ResultsPublished(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, ref string, notices []exams.ResultNotice) error {
	alerts := make([]comms.GuardianAlert, len(notices))
	for i, n := range notices {
		alerts[i] = comms.GuardianAlert{StudentID: n.StudentID, Ref: ref, Vars: map[string]string{
			"exam.name": n.ExamName, "result.percentage": n.Percentage, "result.grade": n.Grade, "result.outcome": n.Outcome,
		}}
	}
	return a.NotifyGuardians(ctx, tx, tenantID, comms.EventResultsPublished, alerts)
}

func (a notifyAdapter) DateSheetPublished(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, ref string, notices []exams.DateSheetNotice) error {
	alerts := make([]comms.GuardianAlert, len(notices))
	for i, n := range notices {
		starts := n.StartsOn
		if starts == "" {
			starts = "soon"
		}
		alerts[i] = comms.GuardianAlert{StudentID: n.StudentID, Ref: ref, Vars: map[string]string{
			"exam.name": n.ExamName, "exam.starts_on": starts, "exam.papers": strconv.Itoa(n.Papers),
		}}
	}
	return a.NotifyGuardians(ctx, tx, tenantID, comms.EventDateSheet, alerts)
}

func (a notifyAdapter) RecheckDecided(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, ref string, notices []exams.RecheckNotice) error {
	alerts := make([]comms.GuardianAlert, len(notices))
	for i, n := range notices {
		alerts[i] = comms.GuardianAlert{StudentID: n.StudentID, Ref: ref, Vars: map[string]string{
			"exam.name": n.ExamName, "recheck.subject": n.Subject, "recheck.outcome": n.Outcome, "recheck.marks": n.Marks,
		}}
	}
	return a.NotifyGuardians(ctx, tx, tenantID, comms.EventRecheck, alerts)
}

func (a notifyAdapter) MarksDue(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, notices []exams.MarksDueNotice) error {
	alerts := make([]comms.UserAlert, len(notices))
	for i, n := range notices {
		alerts[i] = comms.UserAlert{UserID: n.UserID, Name: n.Name, Email: n.Email, Ref: n.Ref, Link: "/exams/mark-sheets",
			Vars: map[string]string{"exam.name": n.ExamName, "marks.due_on": n.DueOn, "marks.sheets": strings.Join(n.Sheets, "; "),
				"marks.count": strconv.Itoa(len(n.Sheets))}}
	}
	return a.NotifyUsers(ctx, tx, tenantID, comms.EventMarksDue, alerts)
}

func (a notifyAdapter) FeeReminders(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, kind, ref string, rs []fees.Reminder) error {
	event := comms.EventFeeDue
	if kind == fees.ReminderOverdue {
		event = comms.EventFeeOverdue
	}
	alerts := make([]comms.GuardianAlert, len(rs))
	for i, r := range rs {
		alerts[i] = comms.GuardianAlert{StudentID: r.StudentID, Ref: ref, Vars: map[string]string{
			"fees.amount": r.Amount, "fees.due_date": r.DueDate.Format("2 Jan 2006"),
			"fees.days_overdue": strconv.Itoa(r.DaysOverdue), "fees.invoices": r.Invoices,
		}}
	}
	return a.NotifyGuardians(ctx, tx, tenantID, event, alerts)
}

func (a notifyAdapter) NotifyApplicant(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, n admissions.ApplicantNotice) error {
	return a.NotifyContacts(ctx, tx, tenantID, "admissions."+n.Kind, []comms.ContactAlert{{
		Name: n.Name, Email: n.Email, Phone: n.Phone, Ref: n.Ref, Vars: n.Vars,
	}})
}

func approvalAlerts(ns []approvals.Notice, vars func(approvals.Notice) map[string]string) []comms.UserAlert {
	alerts := make([]comms.UserAlert, len(ns))
	for i, n := range ns {
		alerts[i] = comms.UserAlert{UserID: n.UserID, Name: n.Name, Email: n.Email, Ref: n.Ref, Link: n.Link, Vars: vars(n)}
	}
	return alerts
}

// ApprovalPending tells approvers a request waits for them (D104).
func (a notifyAdapter) ApprovalPending(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, ns []approvals.Notice) error {
	return a.NotifyUsers(ctx, tx, tenantID, comms.EventApprovalPending, approvalAlerts(ns, func(n approvals.Notice) map[string]string {
		reason, requester := "", n.Requester
		if n.Escalated {
			reason = " It has waited past the workflow's time, so it was escalated to you."
		}
		if requester == "" {
			requester = "the school"
		}
		return map[string]string{"approval.type": n.TypeLabel, "approval.title": n.Title, "approval.step": n.Step,
			"approval.requester": requester, "approval.reason": reason}
	}))
}

// ApprovalDecided tells the requester how their request ended (D104).
func (a notifyAdapter) ApprovalDecided(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, ns []approvals.Notice) error {
	return a.NotifyUsers(ctx, tx, tenantID, comms.EventApprovalDecided, approvalAlerts(ns, func(n approvals.Notice) map[string]string {
		note := ""
		if n.Note != "" {
			note = " Note: " + n.Note
		}
		return map[string]string{"approval.type": strings.ToLower(n.TypeLabel), "approval.title": n.Title,
			"approval.outcome": n.Outcome, "approval.note": note}
	}))
}

var (
	_ approvals.Notifier  = notifyAdapter{}
	_ admissions.Notifier = notifyAdapter{}
	_ attendance.Notifier = notifyAdapter{}
	_ exams.Notifier      = notifyAdapter{}
	_ fees.Notifier       = notifyAdapter{}
	_ welfare.Notifier    = notifyAdapter{}
	_ hostel.Notifier     = notifyAdapter{}
)

// portalAdapter lets Students give guardians parent-portal access through IAM.
type portalAdapter struct{ *iam.Service }

func (a portalAdapter) InviteGuardian(ctx context.Context, tenantID, actorID uuid.UUID, fullName, email string, m audit.Meta) (uuid.UUID, string, error) {
	r, err := a.InvitePortal(ctx, tenantID, actorID, iam.PortalInvite{FullName: fullName, Email: email, UserType: "guardian"}, m)
	return r.UserID, r.Status, err
}

var _ students.PortalInviter = portalAdapter{}

// staffLoginAdapter lets HR give a staff member a login through IAM's normal invite (D089).
type staffLoginAdapter struct{ *iam.Service }

func (a staffLoginAdapter) InviteStaff(ctx context.Context, p *auth.Principal, in hr.StaffInvite, m audit.Meta) (uuid.UUID, string, error) {
	branch := in.BranchID
	r, err := a.Invite(ctx, p, iam.InviteInput{FullName: in.FullName, Email: in.Email, Phone: in.Phone, UserType: "staff",
		Roles: []iam.Assignment{{RoleID: in.RoleID, BranchID: &branch}}}, m)
	return r.UserID, r.Status, err
}

var _ hr.StaffInviter = staffLoginAdapter{}

// filesAdapter lets Admissions take document uploads and hand them over to Students (D045, D046).
type filesAdapter struct{ *files.Service }

func (a filesAdapter) PublicUpload(ctx context.Context, tenantID uuid.UUID, fileName, mime string, size int64, m audit.Meta) (admissions.PublicUpload, error) {
	up, err := a.CreatePublicUpload(ctx, tenantID, "application_document", fileName, mime, size, m)
	if err != nil {
		return admissions.PublicUpload{}, err
	}
	return admissions.PublicUpload{FileID: up.File.ID, FileName: up.File.FileName, Method: up.Upload.Method, URL: up.Upload.URL,
		Headers: up.Upload.Headers, ExpiresAt: up.Upload.ExpiresAt}, nil
}

func (a filesAdapter) CompletePublic(ctx context.Context, tx pgx.Tx, tenantID, fileID uuid.UUID) error {
	return a.CompleteInTx(ctx, tx, tenantID, fileID, "application_document", uuid.Nil)
}

var _ admissions.Files = filesAdapter{}

// learningFiles lets Learning take homework handouts and work handed in by families (D056).
type learningFiles struct{ *files.Service }

func (a learningFiles) UploadFor(ctx context.Context, tenantID, uploader uuid.UUID, ownerType, fileName, mime string, size int64, m audit.Meta) (learning.Upload, error) {
	up, err := a.CreateUploadFor(ctx, tenantID, uploader, ownerType, fileName, mime, size, m)
	if err != nil {
		return learning.Upload{}, err
	}
	return learning.Upload{FileID: up.File.ID, FileName: up.File.FileName, Method: up.Upload.Method, URL: up.Upload.URL,
		Headers: up.Upload.Headers, ExpiresAt: up.Upload.ExpiresAt}, nil
}

func (a learningFiles) Link(ctx context.Context, tenantID, id uuid.UUID, ownerType string) (learning.Link, error) {
	d, err := a.Service.Link(ctx, tenantID, id, ownerType)
	if err != nil {
		return learning.Link{}, err
	}
	return learning.Link{FileName: d.File.FileName, URL: d.Download.URL, ExpiresAt: d.Download.ExpiresAt}, nil
}

var _ learning.Files = learningFiles{}

// payrollFiles lets Payroll take receipts on staff expense claims (P7, D111).
type payrollFiles struct{ *files.Service }

func (a payrollFiles) UploadFor(ctx context.Context, tenantID, uploader uuid.UUID, ownerType, fileName, mime string, size int64, m audit.Meta) (payroll.Upload, error) {
	up, err := a.CreateUploadFor(ctx, tenantID, uploader, ownerType, fileName, mime, size, m)
	if err != nil {
		return payroll.Upload{}, err
	}
	return payroll.Upload{FileID: up.File.ID, FileName: up.File.FileName, Method: up.Upload.Method, URL: up.Upload.URL,
		Headers: up.Upload.Headers, ExpiresAt: up.Upload.ExpiresAt}, nil
}

func (a payrollFiles) Link(ctx context.Context, tenantID, id uuid.UUID, ownerType string) (payroll.Link, error) {
	d, err := a.Service.Link(ctx, tenantID, id, ownerType)
	if err != nil {
		return payroll.Link{}, err
	}
	return payroll.Link{FileName: d.File.FileName, URL: d.Download.URL, ExpiresAt: d.Download.ExpiresAt}, nil
}

var _ payroll.Files = payrollFiles{}

// eventFiles lets Activities keep event gallery photos (D068).
type eventFiles struct{ *files.Service }

func (a eventFiles) UploadFor(ctx context.Context, tenantID, uploader uuid.UUID, ownerType, fileName, mime string, size int64) (activities.Upload, error) {
	up, err := a.CreateUploadFor(ctx, tenantID, uploader, ownerType, fileName, mime, size, audit.Meta{})
	if err != nil {
		return activities.Upload{}, err
	}
	return activities.Upload{FileID: up.File.ID, FileName: up.File.FileName, Method: up.Upload.Method, URL: up.Upload.URL,
		Headers: up.Upload.Headers, ExpiresAt: up.Upload.ExpiresAt}, nil
}

func (a eventFiles) Link(ctx context.Context, tenantID, id uuid.UUID, ownerType string) (activities.Link, error) {
	d, err := a.Service.Link(ctx, tenantID, id, ownerType)
	if err != nil {
		return activities.Link{}, err
	}
	return activities.Link{URL: d.Download.URL, ExpiresAt: d.Download.ExpiresAt}, nil
}

var _ activities.Files = eventFiles{}

// feesLedger and payrollLedger post fee and payroll events to the general ledger (D053).
type feesLedger struct{ *accounts.Service }

func (a feesLedger) PostFees(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, by *uuid.UUID, e fees.GLEntry) error {
	lines := make([]accounts.AutoLine, len(e.Lines))
	for i, l := range e.Lines {
		lines[i] = accounts.AutoLine(l)
	}
	return a.PostAuto(ctx, tx, tenantID, by, accounts.AutoEntry{BranchID: e.BranchID, On: e.On, At: e.At,
		SourceType: e.SourceType, SourceID: e.SourceID, Memo: e.Memo, Lines: lines})
}

func (a feesLedger) ReverseFees(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, by *uuid.UUID, origType string,
	sourceID uuid.UUID, sourceType string, at time.Time, memo string) error {
	return a.ReverseAuto(ctx, tx, tenantID, by, origType, sourceID, sourceType, at, memo)
}

type payrollLedger struct{ *accounts.Service }

func (a payrollLedger) PostPayroll(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, by *uuid.UUID, e payroll.GLEntry) error {
	lines := make([]accounts.AutoLine, len(e.Lines))
	for i, l := range e.Lines {
		lines[i] = accounts.AutoLine(l)
	}
	return a.PostAuto(ctx, tx, tenantID, by, accounts.AutoEntry{BranchID: e.BranchID, On: e.On, At: e.At,
		SourceType: e.SourceType, SourceID: e.SourceID, Memo: e.Memo, Lines: lines})
}

func (a payrollLedger) ReversePayroll(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, by *uuid.UUID, origType string,
	sourceID uuid.UUID, sourceType string, at time.Time, memo string) error {
	return a.ReverseAuto(ctx, tx, tenantID, by, origType, sourceID, sourceType, at, memo)
}

var (
	_ fees.GeneralLedger    = feesLedger{}
	_ payroll.GeneralLedger = payrollLedger{}
)

// purchaseBills raises the vendor bill for goods received against a purchase order, booked to Inventory (D073).
type purchaseBills struct{ *accounts.Service }

var _ inventory.Bills = purchaseBills{}

func (a purchaseBills) RaisePurchaseBill(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, by *uuid.UUID,
	b inventory.PurchaseBill) (uuid.UUID, string, error) {
	lines := make([]accounts.RaisedLine, len(b.Lines))
	for i, l := range b.Lines {
		lines[i] = accounts.RaisedLine{Key: accounts.KeyInventory, Description: l.Description, AmountMinor: l.AmountMinor}
	}
	return a.RaiseBill(ctx, tx, tenantID, by, accounts.RaisedBill{BranchID: b.BranchID, VendorID: b.VendorID, On: b.On,
		Reference: b.Reference, Memo: b.Memo, SourceType: "purchase_order", SourceID: b.OrderID, Lines: lines})
}

// storeFees invoices school store sales to the student's fee account (D074).
type storeFees struct{ *fees.Service }

var _ inventory.Fees = storeFees{}

func (a storeFees) ChargeStoreSale(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, by *uuid.UUID,
	c inventory.StoreCharge) (uuid.UUID, string, error) {
	return a.ChargeStudent(ctx, tx, tenantID, by, fees.Charge{StudentID: c.StudentID, HeadCode: "STORE",
		HeadName: "School store", Description: c.Description, AmountMinor: c.AmountMinor, Label: "Store " + c.SaleNo,
		IssueDate: c.On, DueDays: 14})
}

// storeLedger posts cash store sales: Dr Cash / Cr School store sales (D074), and asset depreciation.
type storeLedger struct{ *accounts.Service }

var _ inventory.Ledger = storeLedger{}

func (a storeLedger) PostCashSale(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, by *uuid.UUID, s inventory.CashSale) error {
	id := s.SaleID
	return a.PostAuto(ctx, tx, tenantID, by, accounts.AutoEntry{BranchID: s.BranchID, On: s.On, SourceType: "store_sale",
		SourceID: &id, Memo: s.Memo, Lines: []accounts.AutoLine{
			{Key: accounts.KeyCash, DebitMinor: s.AmountMinor},
			{Key: accounts.KeyStoreSales, CreditMinor: s.AmountMinor},
		}})
}

// PostDepreciation posts a month's depreciation for a branch on the month's last day: Dr Depreciation /
// Cr Accumulated depreciation (D075).
func (a storeLedger) PostDepreciation(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, by *uuid.UUID, d inventory.Depreciation) error {
	return a.PostAuto(ctx, tx, tenantID, by, accounts.AutoEntry{BranchID: d.BranchID, On: d.Month.AddDate(0, 1, -1),
		SourceType: "depreciation", Memo: "Depreciation " + d.Month.Format("January 2006"), Lines: []accounts.AutoLine{
			{Key: accounts.KeyDepreciation, DebitMinor: d.AmountMinor},
			{Key: accounts.KeyAccumDepreciation, CreditMinor: d.AmountMinor},
		}})
}
