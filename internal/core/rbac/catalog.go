package rbac

// Catalog is the ordered, APPEND-ONLY permission list. Add new permissions at the END only.
// Format: <module>.<resource>.<action>; actions: view|create|update|delete|approve|export|manage.
var Catalog = []Def{
	// M00 Platform (platform console only)
	{Code: "platform.tenant.view", Module: "platform", Description: "View tenants"},
	{Code: "platform.tenant.manage", Module: "platform", Description: "Create/suspend/update tenants"},
	{Code: "platform.plan.manage", Module: "platform", Description: "Manage subscription plans"},
	{Code: "platform.impersonate", Module: "platform", Description: "Log in as a tenant user (audited)"},

	// M00 Tenant-side subscription
	{Code: "school.subscription.view", Module: "school", Description: "View own subscription & usage"},
	{Code: "school.subscription.manage", Module: "school", Description: "Change plan / pay subscription"},

	// M01 IAM
	{Code: "iam.user.view", Module: "iam", Description: "View users"},
	{Code: "iam.user.create", Module: "iam", Description: "Invite users"},
	{Code: "iam.user.update", Module: "iam", Description: "Update / suspend users"},
	{Code: "iam.role.view", Module: "iam", Description: "View roles"},
	{Code: "iam.role.manage", Module: "iam", Description: "Create/edit roles and assign them"},
	{Code: "iam.audit.view", Module: "iam", Description: "View audit log"},

	// M02 School setup
	{Code: "school.profile.update", Module: "school", Description: "Edit school profile"},
	{Code: "school.branch.view", Module: "school", Description: "View branches"},
	{Code: "school.branch.manage", Module: "school", Description: "Create/edit branches"},
	{Code: "school.academic_year.view", Module: "school", Description: "View academic years & terms"},
	{Code: "school.academic_year.manage", Module: "school", Description: "Create/activate/close academic years"},
	{Code: "school.calendar.manage", Module: "school", Description: "Manage holidays & calendar"},
	{Code: "school.settings.manage", Module: "school", Description: "Manage settings & sequences"},
	{Code: "school.infrastructure.manage", Module: "school", Description: "Manage buildings, rooms, departments, designations"},

	// M03 Academics
	{Code: "academics.structure.view", Module: "academics", Description: "View classes, sections, subjects"},
	{Code: "academics.structure.manage", Module: "academics", Description: "Manage classes, sections, subjects"},
	{Code: "academics.assignment.manage", Module: "academics", Description: "Assign teachers to sections/subjects"},

	// M04 Students
	{Code: "students.student.view", Module: "students", Description: "View students"},
	{Code: "students.student.create", Module: "students", Description: "Add students"},
	{Code: "students.student.update", Module: "students", Description: "Edit students"},
	{Code: "students.student.delete", Module: "students", Description: "Archive students"},
	{Code: "students.student.export", Module: "students", Description: "Export / import students"},
	{Code: "students.guardian.manage", Module: "students", Description: "Manage guardians & relationships"},
	{Code: "students.promotion.manage", Module: "students", Description: "Promote / transfer / leave students"},

	// M06 HR (basic)
	{Code: "hr.employee.view", Module: "hr", Description: "View employees"},
	{Code: "hr.employee.manage", Module: "hr", Description: "Create/edit employees"},

	// M07 Fees
	{Code: "fees.setup.view", Module: "fees", Description: "View fee heads, structures, discounts"},
	{Code: "fees.setup.manage", Module: "fees", Description: "Manage fee heads, structures, discount types, fine rules"},
	{Code: "fees.discount.create", Module: "fees", Description: "Assign discounts to students"},
	{Code: "fees.discount.approve", Module: "fees", Description: "Approve student discounts"},
	{Code: "fees.invoice.view", Module: "fees", Description: "View invoices & ledgers"},
	{Code: "fees.invoice.create", Module: "fees", Description: "Generate invoices"},
	{Code: "fees.invoice.void", Module: "fees", Description: "Void invoices / issue credit notes"},
	{Code: "fees.payment.create", Module: "fees", Description: "Collect payments"},
	{Code: "fees.payment.reverse", Module: "fees", Description: "Reverse payments / approve refunds"},
	{Code: "fees.report.view", Module: "fees", Description: "Fee reports & defaulters"},

	// M23 Reports
	{Code: "reports.dashboard.view", Module: "reports", Description: "View admin dashboards"},

	// M08 Attendance
	{Code: "attendance.student.view", Module: "attendance", Description: "View student attendance, registers and summaries"},
	{Code: "attendance.student.manage", Module: "attendance", Description: "Mark student attendance for any section"},
	{Code: "attendance.section.update", Module: "attendance", Description: "Mark attendance for own sections (class or subject teacher)"},
	{Code: "attendance.override.manage", Module: "attendance", Description: "Edit attendance past the edit window, on closed days or in closed years"},
	{Code: "attendance.staff.view", Module: "attendance", Description: "View staff attendance"},
	{Code: "attendance.staff.manage", Module: "attendance", Description: "Mark staff attendance"},

	// M09 Timetable
	{Code: "timetable.timetable.view", Module: "timetable", Description: "View bell schedules and section, teacher and room timetables"},
	{Code: "timetable.timetable.manage", Module: "timetable", Description: "Manage bell schedules; edit and publish timetables"},
	{Code: "timetable.substitution.manage", Module: "timetable", Description: "Arrange substitute teachers"},

	// M10 Exams
	{Code: "exams.exam.view", Module: "exams", Description: "View exams, date sheets and marks progress"},
	{Code: "exams.exam.manage", Module: "exams", Description: "Create exams; edit date sheets, papers and invigilators"},
	{Code: "exams.setup.manage", Module: "exams", Description: "Manage grading scales and assessment types"},
	{Code: "exams.marks.enter", Module: "exams", Description: "Enter marks for the sections and subjects you teach"},
	{Code: "exams.marks.approve", Module: "exams", Description: "Approve, return and correct any mark sheet"},
	// M10 Results (2.4)
	{Code: "exams.results.view", Module: "exams", Description: "View computed results, ranks and analytics"},
	{Code: "exams.results.manage", Module: "exams", Description: "Compute, publish and lock results; manage weighted aggregations"},
	{Code: "exams.results.remark", Module: "exams", Description: "Write class-teacher remarks on results (principal remarks need results.manage)"},
	// M12 Communication (2.5)
	{Code: "comms.announcement.view", Module: "comms", Description: "View all notices and their read receipts"},
	{Code: "comms.announcement.manage", Module: "comms", Description: "Create, publish and archive notices"},
	{Code: "comms.template.manage", Module: "comms", Description: "Edit notification templates"},
	{Code: "comms.delivery.view", Module: "comms", Description: "View the email/SMS delivery log"},
	// M05 Admissions (2.6)
	{Code: "admissions.enquiry.manage", Module: "admissions", Description: "Log and follow up admission enquiries"},
	{Code: "admissions.application.view", Module: "admissions", Description: "View admission applications and seat availability"},
	{Code: "admissions.application.manage", Module: "admissions", Description: "Enter applications, schedule tests and record scores and fees"},
	{Code: "admissions.application.decide", Module: "admissions", Description: "Accept, waitlist or reject applications and enrol accepted applicants"},
	{Code: "admissions.setup.manage", Module: "admissions", Description: "Configure the online application form"},
	{Code: "documents.template.manage", Module: "documents", Description: "Design certificate templates"},
	{Code: "documents.certificate.view", Module: "documents", Description: "View the issued-certificate register and download certificates"},
	{Code: "documents.certificate.issue", Module: "documents", Description: "Issue certificates to students"},
	{Code: "documents.certificate.revoke", Module: "documents", Description: "Revoke issued certificates"},
	{Code: "fees.reminder.send", Module: "fees", Description: "Send fee due and overdue reminders to guardians"},
	{Code: "comms.message.send", Module: "comms", Description: "Start conversations with a student's guardians"},
	// M06 Leave (3.1)
	{Code: "hr.leave.apply", Module: "hr", Description: "Apply for your own leave"},
	{Code: "hr.leave.approve", Module: "hr", Description: "Approve or reject staff leave requests"},
	{Code: "hr.leave.manage", Module: "hr", Description: "Manage leave types and balances; apply for leave on behalf of staff"},
	// M13 Payroll setup (3.3)
	{Code: "payroll.setup.manage", Module: "payroll", Description: "Manage salary components and salary structures"},
	{Code: "payroll.salary.view", Module: "payroll", Description: "View staff salaries and their revision history"},
	{Code: "payroll.salary.manage", Module: "payroll", Description: "Assign and revise staff salaries"},
	// M13 Payroll runs (3.4)
	{Code: "payroll.run.view", Module: "payroll", Description: "View payroll runs and payslips"},
	{Code: "payroll.run.manage", Module: "payroll", Description: "Create and compute payroll runs, mark them paid, download bank files"},
	{Code: "payroll.run.approve", Module: "payroll", Description: "Approve or reopen computed payroll runs"},
	{Code: "payroll.payslip.own", Module: "payroll", Description: "See and download your own payslips"},
	// M13 Loans & tax (3.5)
	{Code: "payroll.loan.manage", Module: "payroll", Description: "Record and cancel staff loans and salary advances"},
	// M14 Accounting core (3.6)
	{Code: "accounts.ledger.view", Module: "accounts", Description: "View the chart of accounts, journals, ledgers and the trial balance"},
	{Code: "accounts.setup.manage", Module: "accounts", Description: "Manage the chart of accounts and fiscal years; lock months and close years"},
	{Code: "accounts.journal.create", Module: "accounts", Description: "Draft and submit manual journal vouchers"},
	{Code: "accounts.journal.approve", Module: "accounts", Description: "Approve, reject and reverse journal vouchers"},
	// M14 Expenses & income (3.8)
	{Code: "accounts.expense.manage", Module: "accounts", Description: "Record bills, vendors, bill payments and other income; manage bank and cash accounts"},
	{Code: "accounts.expense.approve", Module: "accounts", Description: "Approve, reject and void expense bills"},
	// M11 Homework (3.10)
	{Code: "learning.homework.view", Module: "learning", Description: "View all homework and submissions"},
	{Code: "learning.homework.assign", Module: "learning", Description: "Set, publish and grade homework for the sections and subjects you teach"},
	{Code: "learning.homework.manage", Module: "learning", Description: "Set, publish and grade homework for any section"},
	// M11 Study materials & quizzes (3.11)
	{Code: "learning.content.view", Module: "learning", Description: "View all study materials, quizzes and quiz results"},
	{Code: "learning.content.assign", Module: "learning", Description: "Add study materials and quizzes for the classes and subjects you teach"},
	{Code: "learning.content.manage", Module: "learning", Description: "Add study materials and quizzes for any class"},
	// M11 Lesson plans & syllabus (3.12)
	{Code: "learning.plan.view", Module: "learning", Description: "View all syllabi, lesson plans and syllabus coverage"},
	{Code: "learning.plan.assign", Module: "learning", Description: "Write lesson plans and syllabi for the sections and subjects you teach"},
	{Code: "learning.plan.manage", Module: "learning", Description: "Write lesson plans and syllabi for any class"},
	// M16 Library catalog (4.1)
	{Code: "library.catalog.view", Module: "library", Description: "Browse the library catalog and its copies"},
	{Code: "library.catalog.manage", Module: "library", Description: "Add and edit books and copies in the library catalog"},
	// M16 Library circulation (4.2)
	{Code: "library.circulation.manage", Module: "library", Description: "Issue, return and renew library books, take reservations and settle fines"},
	// M17 Transport setup (4.3)
	{Code: "transport.view", Module: "transport", Description: "See vehicles, crew, routes and stops"},
	{Code: "transport.manage", Module: "transport", Description: "Set up vehicles, crew, routes and stops"},
	// M17 Transport assignment and boarding (4.4)
	{Code: "transport.assign", Module: "transport", Description: "Assign students to routes and stops"},
	{Code: "transport.boarding.mark", Module: "transport", Description: "Mark who boarded the school transport"},
	// M20 Front office (4.5)
	{Code: "frontoffice.view", Module: "frontoffice", Description: "See the visitor, gate pass, postal and call logs"},
	{Code: "frontoffice.manage", Module: "frontoffice", Description: "Record visitors, post and calls"},
	{Code: "frontoffice.gatepass.issue", Module: "frontoffice", Description: "Let students leave early with a guardian allowed to pick them up"},
	{Code: "frontoffice.gatepass.override", Module: "frontoffice", Description: "Let a student leave with someone not on their pick-up list (with a reason)"},
	// M20 Complaints (4.6)
	{Code: "frontoffice.complaint.view", Module: "frontoffice", Description: "See complaints and grievances"},
	{Code: "frontoffice.complaint.log", Module: "frontoffice", Description: "Record a complaint on someone's behalf"},
	{Code: "frontoffice.complaint.manage", Module: "frontoffice", Description: "Assign, work on and resolve complaints"},
	// M21 Health (4.7)
	{Code: "welfare.health.view", Module: "welfare", Description: "See students' medical profiles, vaccinations and infirmary visits"},
	{Code: "welfare.health.manage", Module: "welfare", Description: "Edit medical profiles and vaccination records"},
	{Code: "welfare.infirmary.record", Module: "welfare", Description: "Record infirmary visits"},
	// M21 Discipline & behaviour (4.8)
	{Code: "welfare.discipline.view", Module: "welfare", Description: "See discipline incidents and the actions taken"},
	{Code: "welfare.discipline.report", Module: "welfare", Description: "Report a discipline incident"},
	{Code: "welfare.discipline.manage", Module: "welfare", Description: "Act on, resolve and tell guardians about discipline incidents"},
	{Code: "welfare.behaviour.award", Module: "welfare", Description: "Give students merit and demerit points"},
	// M15 Activities (4.9)
	{Code: "activities.view", Module: "activities", Description: "See clubs and activities and their members"},
	{Code: "activities.manage", Module: "activities", Description: "Set up clubs and activities and manage any activity's members"},
	{Code: "activities.members.manage", Module: "activities", Description: "Manage the members of the activities you are in charge of"},
	// M15 Events (4.10a)
	{Code: "activities.events.manage", Module: "activities", Description: "Plan school events: participants, consent, budget and photos"},
	// M15 Achievements and houses (4.10b)
	{Code: "activities.achievements.manage", Module: "activities", Description: "Record student achievements and competition results"},
	{Code: "activities.houses.award", Module: "activities", Description: "Give and take back house points"},
	// M18 Hostel (4.11a)
	{Code: "hostel.view", Module: "hostel", Description: "See hostels, rooms and who stays where"},
	{Code: "hostel.manage", Module: "hostel", Description: "Set up hostels and rooms"},
	{Code: "hostel.allocate", Module: "hostel", Description: "Place students in hostel rooms and beds"},
	// M18 Hostel life (4.11b)
	{Code: "hostel.visitor.log", Module: "hostel", Description: "Log hostel visitors in and out"},
	{Code: "hostel.outpass.manage", Module: "hostel", Description: "Issue and approve out-passes and record leaving and returning"},
	// M19 Inventory (4.12a)
	{Code: "inventory.view", Module: "inventory", Description: "See items, stores and stock"},
	{Code: "inventory.manage", Module: "inventory", Description: "Set up items, categories, units and stores"},
	{Code: "inventory.stock", Module: "inventory", Description: "Receive, issue, transfer and adjust stock"},
	{Code: "inventory.purchase", Module: "inventory", Description: "Raise, place, cancel and close purchase orders"},
	{Code: "inventory.sell", Module: "inventory", Description: "Sell store items to students for cash or on the fee account"},
	{Code: "inventory.assets", Module: "inventory", Description: "Register, move and dispose of fixed assets and run depreciation"},
	// M23 Teacher dashboard (5.3)
	{Code: "reports.dashboard.teacher", Module: "reports", Description: "See your own teaching day: lessons, registers, marks and homework to check"},
	// M00 Platform announcements (5.9)
	{Code: "platform.announcement.manage", Module: "platform", Description: "Post announcements to every school"},
	// M00 Support tickets (5.11)
	{Code: "school.support.contact", Module: "school", Description: "Contact EDVORA support and see the school's tickets"},
	{Code: "platform.support.manage", Module: "platform", Description: "Answer support tickets from every school"},
	// Exams question bank and papers (E8)
	{Code: "exams.questions.manage", Module: "exams", Description: "Keep the question bank and build question papers"},
	// Approval workflows (H1)
	{Code: "approvals.workflow.manage", Module: "approvals", Description: "Set up approval workflows and see every approval request"},
	{Code: "approvals.inbox", Module: "approvals", Description: "Act on approvals waiting for you and delegate them while away"},
	// Reimbursement claims (P7)
	{Code: "payroll.claim.own", Module: "payroll", Description: "Claim back what you spent for the school and follow your claims"},
	{Code: "payroll.claim.manage", Module: "payroll", Description: "See staff claims and their receipts, and pay approved claims"},
	{Code: "payroll.claim.approve", Module: "payroll", Description: "Approve or reject staff expense claims"},
}
