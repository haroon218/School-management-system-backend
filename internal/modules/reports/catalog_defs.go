package reports

import (
	"context"

	"github.com/haroon218/school-management-system-backend/internal/core/rbac"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Report categories, in the order the catalog shows them.
const (
	catStudents   = "Students"
	catAttendance = "Attendance"
	catFees       = "Fees"
	catExams      = "Exams & results"
	catStaff      = "Staff & payroll"
	catAdmissions = "Admissions"
	catFinance    = "Finance"
	catServices   = "Library, transport & hostel"
	catInventory  = "Inventory"
)

func perms(codes ...string) []rbac.Permission {
	out := make([]rbac.Permission, len(codes))
	for i, c := range codes {
		out[i] = rbac.Permission(c)
	}
	return out
}

// Reusable filters.
var (
	pClass   = Param{Key: "class_id", Label: "Class", Kind: PClass}
	pSection = Param{Key: "section_id", Label: "Section", Kind: PSection, DependsOn: "class_id"}
	pExam    = Param{Key: "exam_id", Label: "Exam", Kind: PExam, Required: true}
	pDept    = Param{Key: "department_id", Label: "Department", Kind: PDepartment}
	pGender  = Param{Key: "gender", Label: "Gender", Kind: PSelect, Options: []Option{
		{Value: "male", Label: "Male"}, {Value: "female", Label: "Female"}, {Value: "other", Label: "Other"}}}
	pPeriod   = Param{Key: "period", Label: "Period", Kind: PDateRange, Required: true, MaxDays: 366}
	pAsOf     = Param{Key: "as_of", Label: "As of", Kind: PDate, Required: true, Default: "today"}
	payModes  = []Option{{Value: "cash", Label: "Cash"}, {Value: "cheque", Label: "Cheque"}, {Value: "bank_deposit", Label: "Bank deposit"}, {Value: "bank_transfer", Label: "Bank transfer"}, {Value: "card", Label: "Card"}, {Value: "online", Label: "Online"}, {Value: "wallet", Label: "Wallet"}}
	viewStud  = perms("students.student.view")
	viewAtt   = perms("attendance.student.view", "attendance.student.manage")
	viewFees  = perms("fees.report.view", "fees.invoice.view")
	viewExams = perms("exams.results.view", "exams.results.manage")
	viewStaff = perms("hr.employee.view", "hr.employee.manage")
	viewAdm   = perms("admissions.application.view", "admissions.application.manage", "admissions.enquiry.manage")
)

// catalog is every report, in display order within its category.
var catalog = []Definition{
	// ── Students ──
	{
		ID: "students.register", Category: catStudents, Title: "Student register",
		Description: "Every enrolled student with class, roll number, guardian and contact.",
		Permissions: viewStud, Year: true, Custom: "student",
		Params: []Param{pClass, pSection,
			{Key: "status", Label: "Enrolment status", Kind: PSelect, Default: "active", Options: []Option{
				{Value: "active", Label: "Active"}, {Value: "promoted", Label: "Promoted"}, {Value: "detained", Label: "Detained"},
				{Value: "transferred", Label: "Transferred"}, {Value: "left", Label: "Left"}, {Value: "graduated", Label: "Graduated"}, {Value: "suspended", Label: "Suspended"}}},
			pGender},
		Columns: []Column{{Key: "admission_no", Label: "Adm. no", Type: CText}, {Key: "student", Label: "Student", Type: CText},
			{Key: "class", Label: "Class", Type: CText}, {Key: "section", Label: "Section", Type: CText}, {Key: "roll_no", Label: "Roll", Type: CText},
			{Key: "gender", Label: "Gender", Type: CBadge}, {Key: "dob", Label: "Date of birth", Type: CDate},
			{Key: "guardian", Label: "Guardian", Type: CText}, {Key: "phone", Label: "Phone", Type: CText},
			{Key: "admitted_on", Label: "Admitted", Type: CDate, Hidden: true}, {Key: "status", Label: "Status", Type: CBadge}},
		run: func(ctx context.Context, q *sqlc.Queries, in runInput) (any, error) {
			return q.RcStudentRegister(ctx, sqlc.RcStudentRegisterParams{TenantID: in.tenant, AcademicYearID: in.yearID(),
				ClassID: in.v.uuid("class_id"), SectionID: in.v.uuid("section_id"), Status: in.v.str("status"), Gender: in.v.str("gender"), Lim: in.lim})
		},
	},
	{
		ID: "students.strength", Category: catStudents, Title: "Class strength",
		Description: "Boys, girls and total per class against seats available.",
		Permissions: viewStud, Year: true,
		Columns: []Column{{Key: "class", Label: "Class", Type: CText}, {Key: "sections", Label: "Sections", Type: CNumber, Total: true},
			{Key: "boys", Label: "Boys", Type: CNumber, Total: true}, {Key: "girls", Label: "Girls", Type: CNumber, Total: true},
			{Key: "other", Label: "Other", Type: CNumber, Total: true, Hidden: true}, {Key: "total", Label: "Total", Type: CNumber, Total: true},
			{Key: "capacity", Label: "Seats", Type: CNumber, Total: true}},
		Chart: &Chart{Type: "bar", X: "class", Y: []string{"boys", "girls"}},
		run: func(ctx context.Context, q *sqlc.Queries, in runInput) (any, error) {
			return q.RcClassStrength(ctx, sqlc.RcClassStrengthParams{TenantID: in.tenant, AcademicYearID: in.yearID()})
		},
	},
	{
		ID: "students.admissions", Category: catStudents, Title: "New admissions",
		Description: "Students admitted in a period, with guardian contact.",
		Permissions: viewStud, Year: true,
		Params: []Param{{Key: "period", Label: "Admitted between", Kind: PDateRange, Required: true, MaxDays: 400}, pClass},
		Columns: []Column{{Key: "admitted_on", Label: "Admitted", Type: CDate}, {Key: "admission_no", Label: "Adm. no", Type: CText},
			{Key: "student", Label: "Student", Type: CText}, {Key: "class", Label: "Class", Type: CText}, {Key: "section", Label: "Section", Type: CText},
			{Key: "gender", Label: "Gender", Type: CBadge}, {Key: "guardian", Label: "Guardian", Type: CText}, {Key: "phone", Label: "Phone", Type: CText}},
		run: func(ctx context.Context, q *sqlc.Queries, in runInput) (any, error) {
			return q.RcNewAdmissions(ctx, sqlc.RcNewAdmissionsParams{TenantID: in.tenant, AcademicYearID: in.yearID(),
				FromDate: pgDate(in.v.date("period_from")), ToDate: pgDate(in.v.date("period_to")), ClassID: in.v.uuid("class_id"), Lim: in.lim})
		},
	},

	// ── Attendance ──
	{
		ID: "attendance.students", Category: catAttendance, Title: "Student attendance summary",
		Description: "Days present, absent, late and on leave per student, with the attendance percentage.",
		Permissions: viewAtt, Year: true,
		Params: []Param{pPeriod, pClass, pSection,
			{Key: "below", Label: "Only below %", Kind: PNumber, Min: intp(1), Max: intp(100), Help: "Show only students under this attendance percentage."}},
		Columns: []Column{{Key: "admission_no", Label: "Adm. no", Type: CText}, {Key: "student", Label: "Student", Type: CText},
			{Key: "class", Label: "Class", Type: CText}, {Key: "section", Label: "Section", Type: CText},
			{Key: "days", Label: "Days", Type: CNumber}, {Key: "present", Label: "Present", Type: CNumber}, {Key: "absent", Label: "Absent", Type: CNumber},
			{Key: "late", Label: "Late", Type: CNumber}, {Key: "half_day", Label: "Half day", Type: CNumber, Hidden: true},
			{Key: "leave", Label: "Leave", Type: CNumber}, {Key: "percent", Label: "Attendance", Type: CPercent}},
		run: func(ctx context.Context, q *sqlc.Queries, in runInput) (any, error) {
			rows, err := q.RcStudentAttendance(ctx, sqlc.RcStudentAttendanceParams{TenantID: in.tenant, AcademicYearID: in.yearID(),
				FromDate: pgDate(in.v.date("period_from")), ToDate: pgDate(in.v.date("period_to")),
				ClassID: in.v.uuid("class_id"), SectionID: in.v.uuid("section_id"), Lim: in.lim})
			if below := in.v.num("below"); below > 0 && err == nil {
				kept := rows[:0]
				for _, r := range rows {
					if r.Days > 0 && r.Percent < float64(below) {
						kept = append(kept, r)
					}
				}
				rows = kept
			}
			return rows, err
		},
	},
	{
		ID: "attendance.daily", Category: catAttendance, Title: "Daily attendance by section",
		Description: "For one day: which registers are marked and how many were present in each section.",
		Permissions: viewAtt, Year: true,
		Params: []Param{{Key: "on", Label: "Date", Kind: PDate, Required: true, Default: "today"}, pClass},
		Columns: []Column{{Key: "class", Label: "Class", Type: CText}, {Key: "section", Label: "Section", Type: CText},
			{Key: "strength", Label: "Students", Type: CNumber, Total: true}, {Key: "marked", Label: "Marked", Type: CBool},
			{Key: "present", Label: "Present", Type: CNumber, Total: true}, {Key: "absent", Label: "Absent", Type: CNumber, Total: true},
			{Key: "late", Label: "Late", Type: CNumber, Total: true}, {Key: "other", Label: "Leave / other", Type: CNumber, Total: true},
			{Key: "percent", Label: "Attendance", Type: CPercent}},
		run: func(ctx context.Context, q *sqlc.Queries, in runInput) (any, error) {
			return q.RcDailyAttendance(ctx, sqlc.RcDailyAttendanceParams{TenantID: in.tenant, AcademicYearID: in.yearID(),
				OnDate: pgDate(in.v.date("on")), ClassID: in.v.uuid("class_id")})
		},
	},
	{
		ID: "attendance.staff", Category: catAttendance, Title: "Staff attendance summary",
		Description: "Days present, late, absent and on leave per staff member.",
		Permissions: perms("attendance.staff.view", "attendance.staff.manage"),
		Params:      []Param{pPeriod, pDept},
		Columns: []Column{{Key: "code", Label: "Code", Type: CText}, {Key: "staff", Label: "Staff", Type: CText},
			{Key: "department", Label: "Department", Type: CText}, {Key: "designation", Label: "Designation", Type: CText, Hidden: true},
			{Key: "days", Label: "Days", Type: CNumber}, {Key: "present", Label: "Present", Type: CNumber}, {Key: "late", Label: "Late", Type: CNumber},
			{Key: "half_day", Label: "Half day", Type: CNumber, Hidden: true}, {Key: "absent", Label: "Absent", Type: CNumber},
			{Key: "leave", Label: "Leave", Type: CNumber}, {Key: "percent", Label: "Attendance", Type: CPercent}},
		run: func(ctx context.Context, q *sqlc.Queries, in runInput) (any, error) {
			return q.RcStaffAttendance(ctx, sqlc.RcStaffAttendanceParams{TenantID: in.tenant, BranchIds: in.branches,
				FromDate: pgDate(in.v.date("period_from")), ToDate: pgDate(in.v.date("period_to")), DepartmentID: in.v.uuid("department_id"), Lim: in.lim})
		},
	},

	// ── Fees ──
	{
		ID: "fees.collections", Category: catFees, Title: "Fee collection register",
		Description: "Every receipt in a period with student, mode and amount.",
		Permissions: viewFees,
		Params:      []Param{pPeriod, {Key: "mode", Label: "Payment mode", Kind: PSelect, Options: payModes}},
		Columns: []Column{{Key: "paid_at", Label: "Paid", Type: CDateTime}, {Key: "receipt_no", Label: "Receipt", Type: CText},
			{Key: "student", Label: "Student", Type: CText}, {Key: "admission_no", Label: "Adm. no", Type: CText}, {Key: "class", Label: "Class", Type: CText},
			{Key: "mode", Label: "Mode", Type: CBadge}, {Key: "reference", Label: "Reference", Type: CText, Hidden: true},
			{Key: "amount", Label: "Amount", Type: CMoney, Total: true}},
		run: func(ctx context.Context, q *sqlc.Queries, in runInput) (any, error) {
			from, to := in.span("period")
			return q.RcCollections(ctx, sqlc.RcCollectionsParams{TenantID: in.tenant, BranchIds: in.branches, FromTs: from, ToTs: to, Mode: in.v.str("mode"), Lim: in.lim})
		},
	},
	{
		ID: "fees.daily", Category: catFees, Title: "Daily collection summary",
		Description: "Money received per day, split by cash, bank, cheque and other.",
		Permissions: viewFees,
		Params:      []Param{pPeriod},
		Columns: []Column{{Key: "day", Label: "Date", Type: CDate}, {Key: "payments", Label: "Receipts", Type: CNumber, Total: true},
			{Key: "cash", Label: "Cash", Type: CMoney, Total: true}, {Key: "bank", Label: "Bank", Type: CMoney, Total: true},
			{Key: "cheque", Label: "Cheque", Type: CMoney, Total: true}, {Key: "other", Label: "Other", Type: CMoney, Total: true},
			{Key: "total", Label: "Total", Type: CMoney, Total: true}},
		Chart: &Chart{Type: "line", X: "day", Y: []string{"total"}},
		run: func(ctx context.Context, q *sqlc.Queries, in runInput) (any, error) {
			from, to := in.span("period")
			return q.RcDailyCollection(ctx, sqlc.RcDailyCollectionParams{TenantID: in.tenant, BranchIds: in.branches, FromTs: from, ToTs: to, Tz: in.tz})
		},
	},
	{
		ID: "fees.outstanding", Category: catFees, Title: "Outstanding dues",
		Description: "Students with unpaid fees: billed, paid, balance, overdue and how long.",
		Permissions: viewFees, Year: true,
		Params: []Param{pAsOf, pClass, pSection,
			{Key: "min_balance", Label: "Minimum balance", Kind: PNumber, Min: intp(0), Max: intp(100_000_000), Help: "In whole currency units."}},
		Columns: []Column{{Key: "admission_no", Label: "Adm. no", Type: CText}, {Key: "student", Label: "Student", Type: CText},
			{Key: "class", Label: "Class", Type: CText}, {Key: "section", Label: "Section", Type: CText},
			{Key: "guardian", Label: "Guardian", Type: CText, Hidden: true}, {Key: "phone", Label: "Phone", Type: CText},
			{Key: "invoices", Label: "Invoices", Type: CNumber, Hidden: true}, {Key: "billed", Label: "Billed", Type: CMoney, Total: true},
			{Key: "paid", Label: "Paid", Type: CMoney, Total: true}, {Key: "balance", Label: "Balance", Type: CMoney, Total: true},
			{Key: "overdue", Label: "Overdue", Type: CMoney, Total: true}, {Key: "oldest_due", Label: "Oldest due", Type: CDate},
			{Key: "days_overdue", Label: "Days late", Type: CNumber}},
		run: func(ctx context.Context, q *sqlc.Queries, in runInput) (any, error) {
			return q.RcOutstanding(ctx, sqlc.RcOutstandingParams{TenantID: in.tenant, AcademicYearID: in.yearID(), AsOf: pgDate(in.v.date("as_of")),
				ClassID: in.v.uuid("class_id"), SectionID: in.v.uuid("section_id"), MinBalance: int64(in.v.num("min_balance")) * 100, Lim: in.lim})
		},
	},
	{
		ID: "fees.heads", Category: catFees, Title: "Billing by fee head",
		Description: "What was invoiced per fee head: gross, discounts and net.",
		Permissions: viewFees, Year: true,
		Params: []Param{{Key: "period", Label: "Issued between", Kind: PDateRange, Required: true, MaxDays: 400}},
		Columns: []Column{{Key: "fee_head", Label: "Fee head", Type: CText}, {Key: "invoices", Label: "Invoices", Type: CNumber},
			{Key: "gross", Label: "Gross", Type: CMoney, Total: true}, {Key: "discount", Label: "Discounts", Type: CMoney, Total: true},
			{Key: "net", Label: "Net billed", Type: CMoney, Total: true}},
		Chart: &Chart{Type: "bar", X: "fee_head", Y: []string{"net"}},
		run: func(ctx context.Context, q *sqlc.Queries, in runInput) (any, error) {
			return q.RcFeeHeads(ctx, sqlc.RcFeeHeadsParams{TenantID: in.tenant, AcademicYearID: in.yearID(),
				FromDate: pgDate(in.v.date("period_from")), ToDate: pgDate(in.v.date("period_to"))})
		},
	},
	{
		ID: "fees.discounts", Category: catFees, Title: "Concessions register",
		Description: "Discounts and scholarships granted to students this year.",
		Permissions: viewFees, Year: true,
		Params: []Param{{Key: "status", Label: "Status", Kind: PSelect, Default: "approved", Options: []Option{
			{Value: "pending", Label: "Pending"}, {Value: "approved", Label: "Approved"}, {Value: "rejected", Label: "Rejected"}, {Value: "void", Label: "Void"}}}},
		Columns: []Column{{Key: "admission_no", Label: "Adm. no", Type: CText}, {Key: "student", Label: "Student", Type: CText},
			{Key: "class", Label: "Class", Type: CText}, {Key: "discount", Label: "Discount", Type: CText}, {Key: "rate", Label: "Rate", Type: CText},
			{Key: "amount", Label: "Fixed amount", Type: CMoney}, {Key: "valid_from", Label: "From", Type: CDate}, {Key: "valid_to", Label: "To", Type: CDate},
			{Key: "status", Label: "Status", Type: CBadge}, {Key: "reason", Label: "Reason", Type: CText, Hidden: true}},
		run: func(ctx context.Context, q *sqlc.Queries, in runInput) (any, error) {
			return q.RcDiscounts(ctx, sqlc.RcDiscountsParams{TenantID: in.tenant, AcademicYearID: in.yearID(), Status: in.v.str("status"), Lim: in.lim})
		},
	},

	// ── Exams ──
	{
		ID: "exams.summary", Category: catExams, Title: "Result summary by section",
		Description: "Pass rate, average, highest and lowest percentage per section for one exam.",
		Permissions: viewExams, Year: true,
		Params: []Param{pExam, pClass},
		Columns: []Column{{Key: "class", Label: "Class", Type: CText}, {Key: "section", Label: "Section", Type: CText},
			{Key: "students", Label: "Students", Type: CNumber, Total: true}, {Key: "passed", Label: "Passed", Type: CNumber, Total: true},
			{Key: "failed", Label: "Failed", Type: CNumber, Total: true}, {Key: "pass_rate", Label: "Pass rate", Type: CPercent},
			{Key: "average", Label: "Average", Type: CPercent}, {Key: "highest", Label: "Highest", Type: CPercent}, {Key: "lowest", Label: "Lowest", Type: CPercent}},
		Chart: &Chart{Type: "bar", X: "section", Y: []string{"pass_rate", "average"}},
		run: func(ctx context.Context, q *sqlc.Queries, in runInput) (any, error) {
			return q.RcExamSummary(ctx, sqlc.RcExamSummaryParams{TenantID: in.tenant, ExamID: in.v.uuid("exam_id"), ClassID: in.v.uuid("class_id")})
		},
	},
	{
		ID: "exams.subjects", Category: catExams, Title: "Subject performance",
		Description: "Average, range and pass rate per subject and class for one exam.",
		Permissions: viewExams, Year: true,
		Params: []Param{pExam, pClass},
		Columns: []Column{{Key: "class", Label: "Class", Type: CText}, {Key: "subject", Label: "Subject", Type: CText},
			{Key: "students", Label: "Students", Type: CNumber}, {Key: "average", Label: "Average", Type: CPercent},
			{Key: "highest", Label: "Highest", Type: CPercent}, {Key: "lowest", Label: "Lowest", Type: CPercent},
			{Key: "passed", Label: "Passed", Type: CNumber}, {Key: "failed", Label: "Failed", Type: CNumber}, {Key: "pass_rate", Label: "Pass rate", Type: CPercent}},
		Chart: &Chart{Type: "bar", X: "subject", Y: []string{"average"}},
		run: func(ctx context.Context, q *sqlc.Queries, in runInput) (any, error) {
			return q.RcSubjectPerformance(ctx, sqlc.RcSubjectPerformanceParams{TenantID: in.tenant, ExamID: in.v.uuid("exam_id"), ClassID: in.v.uuid("class_id")})
		},
	},
	{
		ID: "exams.merit", Category: catExams, Title: "Merit list",
		Description: "Top students of each class for one exam.",
		Permissions: viewExams, Year: true,
		Params: []Param{pExam, pClass, {Key: "top", Label: "Top", Kind: PNumber, Default: "10", Required: true, Min: intp(1), Max: intp(200)}},
		Columns: []Column{{Key: "class", Label: "Class", Type: CText}, {Key: "position", Label: "Position", Type: CNumber},
			{Key: "student", Label: "Student", Type: CText}, {Key: "admission_no", Label: "Adm. no", Type: CText}, {Key: "section", Label: "Section", Type: CText},
			{Key: "percentage", Label: "Percentage", Type: CPercent}, {Key: "grade", Label: "Grade", Type: CText}, {Key: "result", Label: "Result", Type: CBadge}},
		run: func(ctx context.Context, q *sqlc.Queries, in runInput) (any, error) {
			return q.RcMeritList(ctx, sqlc.RcMeritListParams{TenantID: in.tenant, ExamID: in.v.uuid("exam_id"), ClassID: in.v.uuid("class_id"), Top: int32(in.v.num("top"))})
		},
	},
	{
		ID: "exams.grades", Category: catExams, Title: "Grade distribution",
		Description: "How many students got each overall grade, per class, for one exam.",
		Permissions: viewExams, Year: true,
		Params: []Param{pExam, pClass},
		Columns: []Column{{Key: "class", Label: "Class", Type: CText}, {Key: "grade", Label: "Grade", Type: CBadge},
			{Key: "students", Label: "Students", Type: CNumber, Total: true}, {Key: "share", Label: "Share of class", Type: CPercent}},
		Chart: &Chart{Type: "bar", X: "grade", Y: []string{"students"}},
		run: func(ctx context.Context, q *sqlc.Queries, in runInput) (any, error) {
			return q.RcGradeDistribution(ctx, sqlc.RcGradeDistributionParams{TenantID: in.tenant, ExamID: in.v.uuid("exam_id"), ClassID: in.v.uuid("class_id")})
		},
	},
	{
		ID: "exams.subject_toppers", Category: catExams, Title: "Subject toppers",
		Description: "The best students in each subject and class for one exam; ties share a position.",
		Permissions: viewExams, Year: true,
		Params: []Param{pExam, pClass, {Key: "top", Label: "Top", Kind: PNumber, Default: "3", Required: true, Min: intp(1), Max: intp(20)}},
		Columns: []Column{{Key: "class", Label: "Class", Type: CText}, {Key: "subject", Label: "Subject", Type: CText},
			{Key: "position", Label: "Position", Type: CNumber}, {Key: "student", Label: "Student", Type: CText},
			{Key: "admission_no", Label: "Adm. no", Type: CText, Hidden: true}, {Key: "section", Label: "Section", Type: CText},
			{Key: "percentage", Label: "Percentage", Type: CPercent}, {Key: "grade", Label: "Grade", Type: CText}},
		run: func(ctx context.Context, q *sqlc.Queries, in runInput) (any, error) {
			return q.RcSubjectToppers(ctx, sqlc.RcSubjectToppersParams{TenantID: in.tenant, ExamID: in.v.uuid("exam_id"), ClassID: in.v.uuid("class_id"), Top: int32(in.v.num("top"))})
		},
	},
	{
		ID: "exams.teachers", Category: catExams, Title: "Results by teacher",
		Description: "Average and pass rate of each teacher's classes and subjects for one exam (the section's subject teacher).",
		Permissions: viewExams, Year: true,
		Params: []Param{pExam, pClass},
		Columns: []Column{{Key: "teacher", Label: "Teacher", Type: CText}, {Key: "class", Label: "Class", Type: CText},
			{Key: "section", Label: "Section", Type: CText}, {Key: "subject", Label: "Subject", Type: CText},
			{Key: "students", Label: "Students", Type: CNumber}, {Key: "average", Label: "Average", Type: CPercent},
			{Key: "passed", Label: "Passed", Type: CNumber}, {Key: "pass_rate", Label: "Pass rate", Type: CPercent}},
		run: func(ctx context.Context, q *sqlc.Queries, in runInput) (any, error) {
			return q.RcTeacherResults(ctx, sqlc.RcTeacherResultsParams{TenantID: in.tenant, ExamID: in.v.uuid("exam_id"), ClassID: in.v.uuid("class_id")})
		},
	},
	{
		ID: "exams.weak", Category: catExams, Title: "Students needing support",
		Description: "Students who failed, got a compartment, or scored under a percentage in one exam, weakest first.",
		Permissions: viewExams, Year: true,
		Params: []Param{pExam, pClass, {Key: "below", Label: "Below %", Kind: PNumber, Default: "40", Required: true, Min: intp(1), Max: intp(100)}},
		Columns: []Column{{Key: "student", Label: "Student", Type: CText}, {Key: "admission_no", Label: "Adm. no", Type: CText},
			{Key: "class", Label: "Class", Type: CText}, {Key: "section", Label: "Section", Type: CText},
			{Key: "percentage", Label: "Percentage", Type: CPercent}, {Key: "result", Label: "Result", Type: CBadge},
			{Key: "failed_subjects", Label: "Failed subjects", Type: CText}, {Key: "attendance", Label: "Attendance", Type: CText}},
		run: func(ctx context.Context, q *sqlc.Queries, in runInput) (any, error) {
			return q.RcWeakStudents(ctx, sqlc.RcWeakStudentsParams{TenantID: in.tenant, ExamID: in.v.uuid("exam_id"), ClassID: in.v.uuid("class_id"),
				Below: int32(in.v.num("below")), Lim: in.lim})
		},
	},

	// ── Staff & payroll ──
	{
		ID: "hr.staff", Category: catStaff, Title: "Staff directory",
		Description: "Staff with department, designation, contact and joining date.",
		Permissions: viewStaff, Custom: "employee",
		Params: []Param{pDept,
			{Key: "status", Label: "Status", Kind: PSelect, Default: "active", Options: []Option{
				{Value: "active", Label: "Active"}, {Value: "on_leave", Label: "On leave"}, {Value: "resigned", Label: "Resigned"}, {Value: "terminated", Label: "Terminated"}}},
			{Key: "teaching", Label: "Teaching staff", Kind: PSelect, Options: []Option{{Value: "true", Label: "Teaching"}, {Value: "false", Label: "Non-teaching"}}}},
		Columns: []Column{{Key: "code", Label: "Code", Type: CText}, {Key: "staff", Label: "Name", Type: CText},
			{Key: "department", Label: "Department", Type: CText}, {Key: "designation", Label: "Designation", Type: CText},
			{Key: "employment_type", Label: "Type", Type: CBadge, Hidden: true}, {Key: "teaching", Label: "Teaching", Type: CBool},
			{Key: "gender", Label: "Gender", Type: CBadge, Hidden: true}, {Key: "phone", Label: "Phone", Type: CText}, {Key: "email", Label: "Email", Type: CText, Hidden: true},
			{Key: "joined", Label: "Joined", Type: CDate}, {Key: "status", Label: "Status", Type: CBadge}},
		run: func(ctx context.Context, q *sqlc.Queries, in runInput) (any, error) {
			var teaching *bool
			if s := in.v.str("teaching"); s != nil {
				b := *s == "true"
				teaching = &b
			}
			return q.RcStaffDirectory(ctx, sqlc.RcStaffDirectoryParams{TenantID: in.tenant, BranchIds: in.branches,
				DepartmentID: in.v.uuid("department_id"), Status: in.v.str("status"), Teaching: teaching, Lim: in.lim})
		},
	},
	{
		ID: "hr.leave", Category: catStaff, Title: "Leave summary",
		Description: "Leave taken and pending per staff member and leave type.",
		Permissions: perms("hr.leave.manage", "hr.leave.approve"),
		Params:      []Param{pPeriod, {Key: "leave_type_id", Label: "Leave type", Kind: PLeaveType}},
		Columns: []Column{{Key: "code", Label: "Code", Type: CText}, {Key: "staff", Label: "Staff", Type: CText},
			{Key: "department", Label: "Department", Type: CText}, {Key: "leave_type", Label: "Leave type", Type: CText},
			{Key: "requests", Label: "Requests", Type: CNumber, Total: true}, {Key: "approved_days", Label: "Approved days", Type: CNumber, Total: true},
			{Key: "pending", Label: "Pending", Type: CNumber, Total: true}},
		run: func(ctx context.Context, q *sqlc.Queries, in runInput) (any, error) {
			return q.RcLeaveSummary(ctx, sqlc.RcLeaveSummaryParams{TenantID: in.tenant, BranchIds: in.branches,
				FromDate: pgDate(in.v.date("period_from")), ToDate: pgDate(in.v.date("period_to")), LeaveTypeID: in.v.uuid("leave_type_id"), Lim: in.lim})
		},
	},
	{
		ID: "payroll.register", Category: catStaff, Title: "Payroll register",
		Description: "Gross, deductions and net pay per staff member for a month's payroll.",
		Permissions: perms("payroll.run.view", "payroll.run.manage", "payroll.run.approve"),
		Params:      []Param{{Key: "month", Label: "Month", Kind: PMonth, Required: true, Default: "last_month"}},
		Columns: []Column{{Key: "code", Label: "Code", Type: CText}, {Key: "staff", Label: "Staff", Type: CText},
			{Key: "designation", Label: "Designation", Type: CText}, {Key: "payable_days", Label: "Paid days", Type: CNumber},
			{Key: "gross", Label: "Gross", Type: CMoney, Total: true}, {Key: "deductions", Label: "Deductions", Type: CMoney, Total: true},
			{Key: "net", Label: "Net pay", Type: CMoney, Total: true}, {Key: "pay_mode", Label: "Paid by", Type: CBadge},
			{Key: "bank", Label: "Bank", Type: CText, Hidden: true}, {Key: "run_status", Label: "Run", Type: CBadge}},
		run: func(ctx context.Context, q *sqlc.Queries, in runInput) (any, error) {
			return q.RcPayrollRegister(ctx, sqlc.RcPayrollRegisterParams{TenantID: in.tenant, BranchIds: in.branches, Period: pgDate(in.v.month("month")), Lim: in.lim})
		},
	},

	// ── Admissions ──
	{
		ID: "admissions.funnel", Category: catAdmissions, Title: "Admissions funnel by class",
		Description: "Enquiries, applications, offers and enrolments per class.",
		Permissions: viewAdm, Year: true,
		Columns: []Column{{Key: "class", Label: "Class", Type: CText}, {Key: "enquiries", Label: "Enquiries", Type: CNumber, Total: true},
			{Key: "applications", Label: "Applications", Type: CNumber, Total: true}, {Key: "accepted", Label: "Accepted", Type: CNumber, Total: true},
			{Key: "enrolled", Label: "Enrolled", Type: CNumber, Total: true}, {Key: "waitlisted", Label: "Waitlisted", Type: CNumber, Total: true},
			{Key: "rejected", Label: "Rejected", Type: CNumber, Total: true}, {Key: "conversion", Label: "Enrolled / applied", Type: CPercent}},
		Chart: &Chart{Type: "bar", X: "class", Y: []string{"applications", "enrolled"}},
		run: func(ctx context.Context, q *sqlc.Queries, in runInput) (any, error) {
			y := in.yearID()
			return q.RcAdmissionFunnel(ctx, sqlc.RcAdmissionFunnelParams{TenantID: in.tenant, AcademicYearID: &y})
		},
	},
	{
		ID: "admissions.sources", Category: catAdmissions, Title: "Enquiries by source",
		Description: "Where enquiries came from and how many turned into applications.",
		Permissions: viewAdm,
		Params:      []Param{pPeriod},
		Columns: []Column{{Key: "source", Label: "Source", Type: CBadge}, {Key: "enquiries", Label: "Enquiries", Type: CNumber, Total: true},
			{Key: "applied", Label: "Applied", Type: CNumber, Total: true}, {Key: "lost", Label: "Lost", Type: CNumber, Total: true},
			{Key: "open", Label: "Open", Type: CNumber, Total: true}, {Key: "conversion", Label: "Conversion", Type: CPercent}},
		Chart: &Chart{Type: "bar", X: "source", Y: []string{"enquiries", "applied"}},
		run: func(ctx context.Context, q *sqlc.Queries, in runInput) (any, error) {
			from, to := in.span("period")
			return q.RcEnquirySources(ctx, sqlc.RcEnquirySourcesParams{TenantID: in.tenant, BranchIds: in.branches, FromTs: from, ToTs: to})
		},
	},

	// ── Finance statements (their own screens) ──
	{ID: "accounts.profit_loss", Category: catFinance, Title: "Profit & loss", Description: "Income and expenses for a period.",
		Permissions: perms("accounts.ledger.view"), Link: "/accounts/reports?tab=pl"},
	{ID: "accounts.balance_sheet", Category: catFinance, Title: "Balance sheet", Description: "Assets, liabilities and equity on a date.",
		Permissions: perms("accounts.ledger.view"), Link: "/accounts/reports?tab=bs"},
	{ID: "accounts.cash_flow", Category: catFinance, Title: "Cash flow", Description: "Cash in and out by source.",
		Permissions: perms("accounts.ledger.view"), Link: "/accounts/reports?tab=cf"},
	{ID: "accounts.trial_balance", Category: catFinance, Title: "Trial balance", Description: "Debits and credits of every account.",
		Permissions: perms("accounts.ledger.view"), Link: "/accounts/trial-balance"},
	{ID: "accounts.day_book", Category: catFinance, Title: "Day book", Description: "Every posting on a day.",
		Permissions: perms("accounts.ledger.view"), Link: "/accounts/reports?tab=db"},

	// ── Library, transport, hostel ──
	{
		ID: "library.overdue", Category: catServices, Title: "Overdue books",
		Description: "Books not returned by their due date, with the borrower.",
		Permissions: perms("library.circulation.manage"),
		Params:      []Param{pAsOf},
		Columns: []Column{{Key: "borrower", Label: "Borrower", Type: CText}, {Key: "borrower_type", Label: "Type", Type: CBadge},
			{Key: "borrower_no", Label: "Adm./staff no", Type: CText}, {Key: "title", Label: "Title", Type: CText},
			{Key: "accession_no", Label: "Accession", Type: CText}, {Key: "issued_on", Label: "Issued", Type: CDate},
			{Key: "due_on", Label: "Due", Type: CDate}, {Key: "days_overdue", Label: "Days late", Type: CNumber}},
		run: func(ctx context.Context, q *sqlc.Queries, in runInput) (any, error) {
			return q.RcOverdueBooks(ctx, sqlc.RcOverdueBooksParams{TenantID: in.tenant, BranchIds: in.branches, AsOf: pgDate(in.v.date("as_of")), Tz: in.tz, Lim: in.lim})
		},
	},
	{
		ID: "transport.riders", Category: catServices, Title: "Transport riders",
		Description: "Students on each route and stop, with pick-up time and contact.",
		Permissions: perms("transport.view", "transport.manage", "transport.assign"), Year: true,
		Params: []Param{{Key: "route_id", Label: "Route", Kind: PRoute}, pAsOf},
		Columns: []Column{{Key: "route", Label: "Route", Type: CText}, {Key: "stop", Label: "Stop", Type: CText},
			{Key: "pickup_time", Label: "Pick-up", Type: CText}, {Key: "student", Label: "Student", Type: CText},
			{Key: "admission_no", Label: "Adm. no", Type: CText}, {Key: "class", Label: "Class", Type: CText}, {Key: "section", Label: "Section", Type: CText},
			{Key: "direction", Label: "Direction", Type: CBadge}, {Key: "phone", Label: "Phone", Type: CText}},
		run: func(ctx context.Context, q *sqlc.Queries, in runInput) (any, error) {
			return q.RcRiders(ctx, sqlc.RcRidersParams{TenantID: in.tenant, AcademicYearID: in.yearID(), RouteID: in.v.uuid("route_id"), AsOf: pgDate(in.v.date("as_of")), Lim: in.lim})
		},
	},
	{
		ID: "hostel.occupancy", Category: catServices, Title: "Hostel occupancy",
		Description: "Rooms, beds and how many are taken in each hostel.",
		Permissions: perms("hostel.view", "hostel.manage", "hostel.allocate"),
		Params:      []Param{pAsOf},
		Columns: []Column{{Key: "hostel", Label: "Hostel", Type: CText}, {Key: "type", Label: "Type", Type: CBadge},
			{Key: "rooms", Label: "Rooms", Type: CNumber, Total: true}, {Key: "beds", Label: "Beds", Type: CNumber, Total: true},
			{Key: "occupied", Label: "Occupied", Type: CNumber, Total: true}},
		Chart: &Chart{Type: "bar", X: "hostel", Y: []string{"beds", "occupied"}},
		run: func(ctx context.Context, q *sqlc.Queries, in runInput) (any, error) {
			return q.RcHostelOccupancy(ctx, sqlc.RcHostelOccupancyParams{TenantID: in.tenant, BranchIds: in.branches, AsOf: pgDate(in.v.date("as_of"))})
		},
	},

	// ── Inventory ──
	{
		ID: "inventory.stock", Category: catInventory, Title: "Stock levels",
		Description: "Quantity and value of every item per store, flagging low stock.",
		Permissions: perms("inventory.view", "inventory.manage", "inventory.stock"),
		Params:      []Param{{Key: "store_id", Label: "Store", Kind: PStore}, {Key: "low_only", Label: "Only low or out of stock", Kind: PBool}},
		Columns: []Column{{Key: "item", Label: "Item", Type: CText}, {Key: "sku", Label: "SKU", Type: CText, Hidden: true},
			{Key: "category", Label: "Category", Type: CText}, {Key: "store", Label: "Store", Type: CText},
			{Key: "qty", Label: "Quantity", Type: CNumber}, {Key: "unit", Label: "Unit", Type: CText},
			{Key: "reorder_level", Label: "Reorder at", Type: CNumber}, {Key: "value", Label: "Value", Type: CMoney, Total: true},
			{Key: "stock_status", Label: "Stock", Type: CBadge}},
		run: func(ctx context.Context, q *sqlc.Queries, in runInput) (any, error) {
			low := in.v.boolean("low_only")
			return q.RcStock(ctx, sqlc.RcStockParams{TenantID: in.tenant, BranchIds: in.branches, StoreID: in.v.uuid("store_id"), LowOnly: low != nil && *low, Lim: in.lim})
		},
	},
}
