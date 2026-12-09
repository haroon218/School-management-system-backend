package rbac

import "strings"

// RoleTemplate is a system role cloned into every new tenant. Schools can edit the clones (not delete them).
type RoleTemplate struct {
	Code        string
	Name        string
	Description string
	Permissions []Permission
}

// Template role codes referenced from code.
const (
	RoleOwner        = "owner"
	RolePrincipal    = "principal"
	RoleBranchAdmin  = "branch_admin"
	RoleAccountant   = "accountant"
	RoleHRManager    = "hr_manager"
	RoleTeacher      = "teacher"
	RoleClassTeacher = "class_teacher"
	RoleParent       = "parent"
	RoleStudent      = "student"
	RoleReceptionist = "receptionist"
)

// tenantPermissions = every non-platform, non-deprecated permission.
func tenantPermissions(exclude ...Permission) []Permission {
	skip := map[Permission]bool{}
	for _, p := range exclude {
		skip[p] = true
	}
	out := make([]Permission, 0, len(Catalog))
	for _, d := range Catalog {
		if d.Deprecated || d.Module == "platform" || skip[d.Code] {
			continue
		}
		out = append(out, d.Code)
	}
	return out
}

// withPrefix returns all tenant permissions whose code starts with one of the prefixes.
func withPrefix(prefixes ...string) []Permission {
	var out []Permission
	for _, p := range tenantPermissions() {
		for _, pre := range prefixes {
			if strings.HasPrefix(string(p), pre) {
				out = append(out, p)
				break
			}
		}
	}
	return out
}

// RoleTemplates returns the system roles. Called at tenant sign-up.
// When you add permissions to the catalog, add them to the right templates here
// (existing tenants are updated by a migration or the roles UI, not automatically).
func RoleTemplates() []RoleTemplate {
	return []RoleTemplate{
		{RoleOwner, "Owner", "Full access to the school, including billing.", tenantPermissions()},
		{RolePrincipal, "Principal", "Runs the school; everything except subscription changes.",
			tenantPermissions("school.subscription.manage")},
		{RoleBranchAdmin, "Branch Admin", "Day-to-day administration of a branch.", append(
			withPrefix("students.", "academics.", "attendance.", "timetable.", "learning.", "library.", "transport.", "frontoffice.", "welfare.", "activities.", "hostel.", "inventory.", "hr.employee.view", "school.branch.view", "school.academic_year.view", "school.calendar."),
			"exams.exam.view", "exams.exam.manage", "exams.marks.enter", "exams.marks.approve",
			"exams.results.view", "exams.results.manage", "exams.results.remark", "exams.questions.manage",
			"comms.announcement.view", "comms.announcement.manage", "comms.delivery.view", "comms.message.send",
			"admissions.enquiry.manage", "admissions.application.view", "admissions.application.manage",
			"admissions.application.decide",
			"documents.certificate.view", "documents.certificate.issue",
			"fees.invoice.view", "reports.dashboard.view", "reports.dashboard.teacher", "iam.user.view", "hr.leave.apply", "hr.leave.approve",
			"payroll.payslip.own", "school.support.contact", "approvals.inbox")},
		{RoleAccountant, "Accountant", "Fees, payments and finance reports.", append(
			withPrefix("fees."), "payroll.setup.manage", "payroll.salary.view", "payroll.salary.manage",
			"payroll.run.view", "payroll.run.manage", "payroll.payslip.own", "payroll.loan.manage",
			"accounts.ledger.view", "accounts.setup.manage", "accounts.journal.create", "accounts.expense.manage", "inventory.view", "inventory.purchase", "inventory.sell", "inventory.assets", "students.student.view", "academics.structure.view", "reports.dashboard.view", "hr.leave.apply", "approvals.inbox")},
		{RoleHRManager, "HR Manager", "Staff records and HR.", append(
			withPrefix("hr.", "attendance.staff."), "reports.dashboard.view", "payroll.salary.view", "payroll.salary.manage",
			"payroll.run.view", "payroll.payslip.own", "approvals.inbox")},
		{RoleTeacher, "Teacher", "Teaches assigned sections and subjects.", []Permission{
			"students.student.view", "academics.structure.view", "attendance.student.view", "attendance.section.update", "timetable.timetable.view",
			"exams.exam.view", "exams.marks.enter", "exams.results.view", "exams.questions.manage", "comms.message.send", "hr.leave.apply", "payroll.payslip.own",
			"learning.homework.assign", "learning.content.assign", "learning.plan.assign", "library.catalog.view",
			"welfare.discipline.report", "welfare.behaviour.award", "activities.view", "activities.members.manage",
			"activities.houses.award", "reports.dashboard.teacher", "approvals.inbox"}},
		{RoleClassTeacher, "Class Teacher", "Teacher responsible for a section.", []Permission{
			"students.student.view", "students.student.update", "academics.structure.view",
			"attendance.student.view", "attendance.section.update", "timetable.timetable.view",
			"exams.exam.view", "exams.marks.enter", "exams.results.view", "exams.results.remark", "exams.questions.manage",
			"comms.announcement.view", "comms.message.send", "hr.leave.apply", "payroll.payslip.own",
			"learning.homework.assign", "learning.content.assign", "learning.plan.assign", "library.catalog.view",
			"welfare.health.view", "welfare.discipline.view", "welfare.discipline.report", "welfare.behaviour.award",
			"activities.view", "activities.members.manage", "activities.achievements.manage", "activities.houses.award",
			"reports.dashboard.teacher", "approvals.inbox"}},
		{RoleParent, "Parent", "Guardian portal access (own children only).", nil},
		{RoleStudent, "Student", "Student portal access (own records only).", nil},
		{RoleReceptionist, "Receptionist", "Front office: enquiries, visitors, basic student lookup.", []Permission{
			"students.student.view", "academics.structure.view", "admissions.enquiry.manage", "admissions.application.view", "admissions.application.manage",
			"documents.certificate.view", "documents.certificate.issue", "comms.message.send", "hr.leave.apply",
			"payroll.payslip.own", "frontoffice.view", "frontoffice.manage", "frontoffice.gatepass.issue",
			"frontoffice.complaint.view", "frontoffice.complaint.log", "approvals.inbox"}},
	}
}
