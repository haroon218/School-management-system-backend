package comms

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Event keys that send notifications.
const (
	EventAnnouncement     = "announcement.published"
	EventAbsent           = "attendance.absent"
	EventResultsPublished = "exams.results_published"
	EventFeeDue           = "fees.due"
	EventFeeOverdue       = "fees.overdue"
	EventMessage          = "comms.message"
	EventAdmReceived      = "admissions.received"
	EventAdmTest          = "admissions.test_scheduled"
	EventAdmAccepted      = "admissions.accepted"
	EventAdmWaitlisted    = "admissions.waitlisted"
	EventAdmRejected      = "admissions.rejected"
	EventPayslip          = "payroll.payslip"
	EventPayslipEmail     = "payroll.payslip_email"
	EventClaim            = "payroll.claim"
	EventIncident         = "welfare.incident"
	EventConsent          = "activities.consent"
	EventOutpass          = "hostel.outpass"
	EventMarksDue         = "exams.marks_due"
	EventDateSheet        = "exams.date_sheet"
	EventRecheck          = "exams.recheck"
	EventApprovalPending  = "approvals.pending"
	EventApprovalDecided  = "approvals.decided"
)

// Channels a template can be written for. in_app goes to the inbox; the rest go through the outbox.
const (
	ChannelInApp = "in_app"
	ChannelEmail = "email"
	ChannelSMS   = "sms"
)

var channels = []string{ChannelInApp, ChannelEmail, ChannelSMS}

// EventDef describes an event for the templates screen.
type EventDef struct {
	Key         string   `json:"key"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Variables   []string `json:"variables"`
}

// Events lists the events with templates, in display order.
var Events = []EventDef{
	{EventAnnouncement, "Notice published", "Sent to everyone a notice reaches.",
		[]string{"school.name", "recipient.name", "announcement.title", "announcement.body", "announcement.excerpt"}},
	{EventAbsent, "Student absent", "Sent to guardians when a student is marked absent in today's daily register.",
		[]string{"school.name", "guardian.name", "student.name", "section.name", "date"}},
	{EventResultsPublished, "Results published", "Sent to guardians when an exam's or a combined result is published.",
		[]string{"school.name", "guardian.name", "student.name", "exam.name", "result.percentage", "result.grade", "result.outcome"}},
	{EventFeeDue, "Fee due soon", "Sent to guardians when staff send due-soon reminders for invoices falling due.",
		[]string{"school.name", "guardian.name", "student.name", "fees.amount", "fees.due_date", "fees.invoices"}},
	{EventFeeOverdue, "Fee overdue", "Sent to guardians when staff send reminders for overdue invoices.",
		[]string{"school.name", "guardian.name", "student.name", "fees.amount", "fees.due_date", "fees.days_overdue", "fees.invoices"}},
	{EventMessage, "New message", "Sent in-app to the other people in a conversation when someone writes.",
		[]string{"school.name", "recipient.name", "sender.name", "student.name", "message.excerpt"}},
	{EventAdmReceived, "Application received", "Sent to the applicant's guardian when an admission application is entered or submitted online.",
		[]string{"school.name", "guardian.name", "applicant.name", "application.number", "class.name", "branch.name", "year.name"}},
	{EventAdmTest, "Entrance test scheduled", "Sent to the applicant's guardian when the entrance test is scheduled or moved.",
		[]string{"school.name", "guardian.name", "applicant.name", "application.number", "class.name", "branch.name", "year.name", "test.date", "test.venue"}},
	{EventAdmAccepted, "Admission offered", "Sent to the applicant's guardian when the application is accepted.",
		[]string{"school.name", "guardian.name", "applicant.name", "application.number", "class.name", "branch.name", "year.name", "offer.expires_on", "decision.note"}},
	{EventAdmWaitlisted, "Application waitlisted", "Sent to the applicant's guardian when the application is waitlisted.",
		[]string{"school.name", "guardian.name", "applicant.name", "application.number", "class.name", "branch.name", "year.name", "decision.note"}},
	{EventAdmRejected, "Application not successful", "Sent to the applicant's guardian when the application is rejected.",
		[]string{"school.name", "guardian.name", "applicant.name", "application.number", "class.name", "branch.name", "year.name", "decision.note"}},
	{EventDateSheet, "Date sheet published", "Sent to guardians when an exam is scheduled (and when staff re-send its date sheet).",
		[]string{"school.name", "guardian.name", "student.name", "exam.name", "exam.starts_on", "exam.papers"}},
	{EventRecheck, "Recheck decided", "Sent to guardians when the school decides a paper recheck they asked for.",
		[]string{"school.name", "guardian.name", "student.name", "exam.name", "recheck.subject", "recheck.outcome", "recheck.marks"}},
	{EventApprovalPending, "Approval waiting", "Sent to the staff who approve the current step of an approval workflow (and to the escalation role when it waits too long).",
		[]string{"school.name", "recipient.name", "approval.type", "approval.title", "approval.step", "approval.requester", "approval.reason"}},
	{EventApprovalDecided, "Approval decided", "Sent to the requester when their request is approved or rejected through a workflow.",
		[]string{"school.name", "recipient.name", "approval.type", "approval.title", "approval.outcome", "approval.note"}},
	{EventMarksDue, "Marks entry reminder", "Sent to subject teachers whose mark sheets are still drafts as the exam's marks deadline nears or passes.",
		[]string{"school.name", "recipient.name", "exam.name", "marks.due_on", "marks.sheets", "marks.count"}},
	{EventPayslip, "Payslip ready", "Sent to staff with a login when their month's payroll is marked paid.",
		[]string{"school.name", "recipient.name", "payslip.period", "payslip.net", "payslip.paid_on"}},
	{EventPayslipEmail, "Payslip by email", "The payslip itself, emailed to staff when a run is locked (if the school turns it on) or from the run page.",
		[]string{"school.name", "recipient.name", "payslip.period", "payslip.net", "payslip.paid_on", "payslip.text"}},
	{EventClaim, "Expense claim update", "Sent to staff when their expense claim is approved, rejected or paid from Accounts.",
		[]string{"school.name", "recipient.name", "claim.title", "claim.amount", "claim.outcome"}},
	{EventIncident, "Behaviour incident", "Sent to guardians when staff choose to tell them about a discipline incident.",
		[]string{"school.name", "guardian.name", "student.name", "incident.date", "incident.category", "incident.severity",
			"incident.summary"}},
	{EventConsent, "Event consent", "Sent to guardians when an event asks for their consent (and as a reminder).",
		[]string{"school.name", "guardian.name", "student.name", "event.title", "event.when", "event.venue", "consent.due",
			"consent.note"}},
	{EventOutpass, "Hostel out-pass", "Sent to guardians when a boarder's out-pass is given, decided, used or closed by their return.",
		[]string{"school.name", "guardian.name", "student.name", "outpass.update", "outpass.when", "outpass.reason",
			"hostel.name"}},
}

// Template is one event × channel message, either built in or the school's own version.
type Template struct {
	EventKey  string `json:"event_key"`
	Channel   string `json:"channel"`
	Locale    string `json:"locale"`
	Subject   string `json:"subject"` // email subject / in-app title; unused for SMS
	Body      string `json:"body"`
	IsActive  bool   `json:"is_active"`
	IsDefault bool   `json:"is_default"` // true when the school hasn't changed it
}

// defaults are the built-in templates (locale "en").
var defaults = []Template{
	{EventKey: EventAnnouncement, Channel: ChannelInApp, Subject: "{{announcement.title}}", Body: "{{announcement.excerpt}}"},
	{EventKey: EventAnnouncement, Channel: ChannelEmail, Subject: "{{school.name}}: {{announcement.title}}",
		Body: "Dear {{recipient.name}},\n\n{{announcement.body}}\n\n— {{school.name}}"},
	{EventKey: EventAnnouncement, Channel: ChannelSMS, Body: "{{school.name}}: {{announcement.title}}. {{announcement.excerpt}}"},

	{EventKey: EventAbsent, Channel: ChannelInApp, Subject: "{{student.name}} is absent today",
		Body: "{{student.name}} was marked absent in {{section.name}} on {{date}}."},
	{EventKey: EventAbsent, Channel: ChannelEmail, Subject: "{{student.name}} was absent on {{date}}",
		Body: "Dear {{guardian.name}},\n\n{{student.name}} was marked absent in {{section.name}} on {{date}}. " +
			"If you weren't expecting this, please contact the school.\n\n— {{school.name}}"},
	{EventKey: EventAbsent, Channel: ChannelSMS, Body: "{{school.name}}: {{student.name}} was absent from school on {{date}}."},

	{EventKey: EventResultsPublished, Channel: ChannelInApp, Subject: "{{exam.name}} results are out",
		Body: "{{student.name}} scored {{result.percentage}}% ({{result.outcome}})."},
	{EventKey: EventResultsPublished, Channel: ChannelEmail, Subject: "{{exam.name}} results for {{student.name}}",
		Body: "Dear {{guardian.name}},\n\n{{student.name}}'s {{exam.name}} results are published: {{result.percentage}}%, " +
			"grade {{result.grade}} ({{result.outcome}}). Sign in to the parent portal to see the report card.\n\n— {{school.name}}"},
	{EventKey: EventResultsPublished, Channel: ChannelSMS,
		Body: "{{school.name}}: {{student.name}}'s {{exam.name}} result: {{result.percentage}}% ({{result.outcome}})."},

	{EventKey: EventFeeDue, Channel: ChannelInApp, Subject: "Fees due on {{fees.due_date}}",
		Body: "{{fees.amount}} is due for {{student.name}} on {{fees.due_date}}."},
	{EventKey: EventFeeDue, Channel: ChannelEmail, Subject: "{{school.name}}: fees due on {{fees.due_date}}",
		Body: "Dear {{guardian.name}},\n\nA reminder that {{fees.amount}} is due for {{student.name}} on {{fees.due_date}} " +
			"(invoice {{fees.invoices}}). Please pay by the due date to avoid a late fee.\n\n— {{school.name}}"},
	{EventKey: EventFeeDue, Channel: ChannelSMS,
		Body: "{{school.name}}: {{fees.amount}} for {{student.name}} is due on {{fees.due_date}}. Please pay on time."},

	{EventKey: EventFeeOverdue, Channel: ChannelInApp, Subject: "Fees overdue for {{student.name}}",
		Body: "{{fees.amount}} has been overdue since {{fees.due_date}}."},
	{EventKey: EventFeeOverdue, Channel: ChannelEmail, Subject: "{{school.name}}: overdue fees for {{student.name}}",
		Body: "Dear {{guardian.name}},\n\n{{fees.amount}} for {{student.name}} has been overdue since {{fees.due_date}} " +
			"({{fees.days_overdue}} days; invoice {{fees.invoices}}). Please clear the balance or contact the accounts office." +
			"\n\n— {{school.name}}"},
	{EventKey: EventFeeOverdue, Channel: ChannelSMS,
		Body: "{{school.name}}: {{fees.amount}} for {{student.name}} is overdue since {{fees.due_date}}. Please pay or contact the office."},

	{EventKey: EventMessage, Channel: ChannelInApp, Subject: "{{sender.name}} · {{student.name}}", Body: "{{message.excerpt}}"},
	{EventKey: EventDateSheet, Channel: ChannelInApp, Subject: "{{exam.name}} date sheet",
		Body: "{{student.name}} sits {{exam.papers}} paper(s) from {{exam.starts_on}}. See the dates, times and seat."},
	{EventKey: EventDateSheet, Channel: ChannelEmail, Subject: "{{exam.name}} date sheet for {{student.name}}",
		Body: "Dear {{guardian.name}},\n\nThe {{exam.name}} date sheet is out. {{student.name}} sits {{exam.papers}} paper(s) " +
			"starting {{exam.starts_on}}. Sign in to the parent portal to see each paper's date, time and room.\n\n— {{school.name}}"},
	{EventKey: EventDateSheet, Channel: ChannelSMS,
		Body: "{{school.name}}: {{exam.name}} for {{student.name}} starts {{exam.starts_on}}. Date sheet in the parent portal."},
	{EventKey: EventRecheck, Channel: ChannelInApp, Subject: "Recheck: {{exam.name}} {{recheck.subject}}",
		Body: "{{student.name}}'s {{recheck.subject}} recheck: {{recheck.outcome}}. Marks now {{recheck.marks}}."},
	{EventKey: EventRecheck, Channel: ChannelEmail, Subject: "{{school.name}}: recheck of {{recheck.subject}} for {{student.name}}",
		Body: "Dear {{guardian.name}},\n\nThe recheck of {{student.name}}'s {{recheck.subject}} paper in {{exam.name}} is done: " +
			"{{recheck.outcome}}. Marks now: {{recheck.marks}}.\n\nSign in to the parent portal to see the updated result.\n\n— {{school.name}}"},
	{EventKey: EventApprovalPending, Channel: ChannelInApp, Subject: "Waiting for you: {{approval.title}}",
		Body: "{{approval.type}} from {{approval.requester}} needs your approval ({{approval.step}}).{{approval.reason}}"},
	{EventKey: EventApprovalPending, Channel: ChannelEmail, Subject: "{{school.name}}: approval needed for {{approval.title}}",
		Body: "Dear {{recipient.name}},\n\n{{approval.type}} \"{{approval.title}}\" from {{approval.requester}} is waiting for your " +
			"approval ({{approval.step}}).{{approval.reason}}\n\nSign in to the school portal and open Approvals.\n\n— {{school.name}}"},
	{EventKey: EventApprovalDecided, Channel: ChannelInApp, Subject: "{{approval.title}}: {{approval.outcome}}",
		Body: "Your {{approval.type}} request was {{approval.outcome}}.{{approval.note}}"},
	{EventKey: EventApprovalDecided, Channel: ChannelEmail, Subject: "{{school.name}}: {{approval.title}} {{approval.outcome}}",
		Body: "Dear {{recipient.name}},\n\nYour {{approval.type}} request \"{{approval.title}}\" was {{approval.outcome}}.{{approval.note}}" +
			"\n\n— {{school.name}}"},
	{EventKey: EventMarksDue, Channel: ChannelInApp, Subject: "Marks due: {{exam.name}}",
		Body: "{{marks.count}} mark sheet(s) to finish by {{marks.due_on}}: {{marks.sheets}}."},
	{EventKey: EventMarksDue, Channel: ChannelEmail, Subject: "{{school.name}}: marks due for {{exam.name}}",
		Body: "Dear {{recipient.name}},\n\nPlease enter and submit marks for {{exam.name}} by {{marks.due_on}}. Still to do ({{marks.count}}): " +
			"{{marks.sheets}}.\n\nSign in to the school portal and open Mark sheets.\n\n— {{school.name}}"},
	{EventKey: EventPayslip, Channel: ChannelInApp, Subject: "Payslip for {{payslip.period}}",
		Body: "Your salary of {{payslip.net}} was paid on {{payslip.paid_on}}. Open the payslip to download it."},
	{EventKey: EventPayslip, Channel: ChannelEmail, Subject: "{{school.name}}: payslip for {{payslip.period}}",
		Body: "Dear {{recipient.name}},\n\nYour salary for {{payslip.period}} ({{payslip.net}} net) was paid on {{payslip.paid_on}}. " +
			"Sign in to the school portal to see and download your payslip.\n\n— {{school.name}}"},
	{EventKey: EventPayslipEmail, Channel: ChannelEmail, Subject: "{{school.name}}: your payslip for {{payslip.period}}",
		Body: "Dear {{recipient.name}},\n\nHere is your payslip for {{payslip.period}}.\n\n{{payslip.text}}\n\n" +
			"This payslip was sent by {{school.name}}. If anything looks wrong, please contact the accounts office.\n\n— {{school.name}}"},
	{EventKey: EventClaim, Channel: ChannelInApp, Subject: "Expense claim: {{claim.title}}",
		Body: "Your claim for {{claim.title}} ({{claim.amount}}) {{claim.outcome}}"},
	{EventKey: EventClaim, Channel: ChannelEmail, Subject: "{{school.name}}: your expense claim",
		Body: "Dear {{recipient.name}},\n\nYour claim for {{claim.title}} ({{claim.amount}}) {{claim.outcome}}\n\n— {{school.name}}"},

	{EventKey: EventIncident, Channel: ChannelInApp, Subject: "Behaviour: {{student.name}}",
		Body: "{{incident.category}} on {{incident.date}}: {{incident.summary}}"},
	{EventKey: EventIncident, Channel: ChannelEmail, Subject: "{{school.name}}: a behaviour incident involving {{student.name}}",
		Body: "Dear {{guardian.name}},\n\nWe'd like to let you know about an incident involving {{student.name}} on {{incident.date}} " +
			"({{incident.category}}, {{incident.severity}}):\n\n{{incident.summary}}\n\nSign in to the parent portal to see what " +
			"the school is doing about it, or contact the school to talk it through.\n\n— {{school.name}}"},

	{EventKey: EventConsent, Channel: ChannelInApp, Subject: "Consent needed: {{event.title}}",
		Body: "{{student.name}} is taking part in {{event.title}} on {{event.when}}. Please give or decline consent {{consent.due}}."},
	{EventKey: EventConsent, Channel: ChannelEmail, Subject: "{{school.name}}: consent for {{event.title}}",
		Body: "Dear {{guardian.name}},\n\n{{student.name}} is taking part in {{event.title}} on {{event.when}} at {{event.venue}}.\n\n" +
			"{{consent.note}}\n\nPlease sign in to the parent portal to give or decline consent {{consent.due}}.\n\n— {{school.name}}"},

	{EventKey: EventOutpass, Channel: ChannelInApp, Subject: "Out-pass: {{student.name}}",
		Body: "{{outpass.update}} ({{outpass.when}}): {{outpass.reason}}"},
	{EventKey: EventOutpass, Channel: ChannelEmail, Subject: "{{school.name}}: {{student.name}}'s out-pass",
		Body: "Dear {{guardian.name}},\n\n{{student.name}} ({{hostel.name}}): {{outpass.update}}, {{outpass.when}}.\n\n" +
			"Reason: {{outpass.reason}}\n\nSign in to the parent portal to see the out-pass, or call the warden if this " +
			"isn't what you expected.\n\n— {{school.name}}"},

	{EventKey: EventAdmReceived, Channel: ChannelEmail, Subject: "{{school.name}}: application {{application.number}} received",
		Body: "Dear {{guardian.name}},\n\nThank you for applying for {{applicant.name}} to {{class.name}} at {{branch.name}} " +
			"({{year.name}}). Your application number is {{application.number}}; please quote it when you contact us. " +
			"We'll be in touch about the next steps.\n\n— {{school.name}}"},
	{EventKey: EventAdmReceived, Channel: ChannelSMS,
		Body: "{{school.name}}: application {{application.number}} for {{applicant.name}} ({{class.name}}) received. We'll be in touch."},
	{EventKey: EventAdmTest, Channel: ChannelEmail, Subject: "{{school.name}}: entrance test for {{applicant.name}}",
		Body: "Dear {{guardian.name}},\n\n{{applicant.name}}'s entrance test for {{class.name}} is on {{test.date}} " +
			"at {{test.venue}}. Please arrive 15 minutes early (application {{application.number}}).\n\n— {{school.name}}"},
	{EventKey: EventAdmTest, Channel: ChannelSMS,
		Body: "{{school.name}}: {{applicant.name}}'s entrance test is on {{test.date}} at {{test.venue}}."},
	{EventKey: EventAdmAccepted, Channel: ChannelEmail, Subject: "{{school.name}}: admission offered to {{applicant.name}}",
		Body: "Dear {{guardian.name}},\n\nWe're pleased to offer {{applicant.name}} a place in {{class.name}} at {{branch.name}} " +
			"for {{year.name}}. Please confirm by {{offer.expires_on}} to secure the seat.\n\n{{decision.note}}\n\n— {{school.name}}"},
	{EventKey: EventAdmAccepted, Channel: ChannelSMS,
		Body: "{{school.name}}: {{applicant.name}} has been offered a place in {{class.name}}. Please confirm by {{offer.expires_on}}."},
	{EventKey: EventAdmWaitlisted, Channel: ChannelEmail, Subject: "{{school.name}}: application {{application.number}} waitlisted",
		Body: "Dear {{guardian.name}},\n\n{{applicant.name}}'s application for {{class.name}} is on our waiting list. " +
			"We'll contact you as soon as a seat opens.\n\n{{decision.note}}\n\n— {{school.name}}"},
	{EventKey: EventAdmWaitlisted, Channel: ChannelSMS,
		Body: "{{school.name}}: {{applicant.name}}'s application ({{class.name}}) is waitlisted. We'll contact you when a seat opens."},
	{EventKey: EventAdmRejected, Channel: ChannelEmail, Subject: "{{school.name}}: application {{application.number}}",
		Body: "Dear {{guardian.name}},\n\nThank you for your interest in {{school.name}}. We're sorry that we can't offer " +
			"{{applicant.name}} a place in {{class.name}} this time.\n\n{{decision.note}}\n\n— {{school.name}}"},
	{EventKey: EventAdmRejected, Channel: ChannelSMS,
		Body: "{{school.name}}: we're sorry, we can't offer {{applicant.name}} a place in {{class.name}} this time."},
}

func init() {
	for i := range defaults {
		defaults[i].Locale, defaults[i].IsActive, defaults[i].IsDefault = "en", true, true
	}
}

type tplKey struct{ event, channel string }

// templateSet is the defaults overlaid with the school's versions.
type templateSet map[tplKey]Template

func (s *Service) templates(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) (templateSet, error) {
	set := templateSet{}
	for _, t := range defaults {
		set[tplKey{t.EventKey, t.Channel}] = t
	}
	rows, err := q.CommTemplates(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if r.Locale != "en" {
			continue
		}
		k := tplKey{r.EventKey, r.Channel}
		if _, known := set[k]; !known {
			continue
		}
		set[k] = Template{EventKey: r.EventKey, Channel: r.Channel, Locale: r.Locale, Subject: r.Subject, Body: r.Body, IsActive: r.IsActive}
	}
	return set, nil
}

// active returns the template for event × channel when it is switched on.
func (t templateSet) active(event, channel string) (Template, bool) {
	tpl, ok := t[tplKey{event, channel}]
	return tpl, ok && tpl.IsActive
}

var varRe = regexp.MustCompile(`\{\{\s*([a-z_.]+)\s*\}\}`)

// render replaces {{name}} with vars[name]; unknown names become "".
func render(tpl string, vars map[string]string) string {
	return varRe.ReplaceAllStringFunc(tpl, func(m string) string {
		return vars[varRe.FindStringSubmatch(m)[1]]
	})
}

// unknownVars lists the {{names}} in text that the event doesn't offer.
func unknownVars(event, text string) []string {
	var known []string
	for _, e := range Events {
		if e.Key == event {
			known = e.Variables
		}
	}
	var out []string
	for _, m := range varRe.FindAllStringSubmatch(text, -1) {
		if !slices.Contains(known, m[1]) && !slices.Contains(out, m[1]) {
			out = append(out, m[1])
		}
	}
	return out
}

// excerpt is the first ~140 characters of text on one line.
func excerpt(text string, n int) string {
	t := strings.Join(strings.Fields(text), " ")
	r := []rune(t)
	if len(r) <= n {
		return t
	}
	cut := string(r[:n])
	if i := strings.LastIndex(cut, " "); i > n/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,.;:") + "…"
}

// ── Templates API ──

// TemplateList is the templates screen: the events and every channel's template.
type TemplateList struct {
	Events    []EventDef `json:"events"`
	Templates []Template `json:"templates"`
	// SMSEnabled says whether an SMS provider is configured (SMS templates only send when it is).
	SMSEnabled bool `json:"sms_enabled"`
}

// TemplateInput changes one template.
type TemplateInput struct {
	EventKey string
	Channel  string
	Subject  string
	Body     string
	IsActive bool
}

func (s *Service) templateList(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) (TemplateList, error) {
	set, err := s.templates(ctx, q, tenantID)
	if err != nil {
		return TemplateList{}, err
	}
	out := TemplateList{Events: Events, Templates: make([]Template, 0, len(defaults)), SMSEnabled: s.sms.Enabled()}
	for _, d := range defaults {
		out.Templates = append(out.Templates, set[tplKey{d.EventKey, d.Channel}])
	}
	return out, nil
}

// Templates lists every event's templates (the school's version where it has one).
func (s *Service) Templates(ctx context.Context, p *auth.Principal) (TemplateList, error) {
	var out TemplateList
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = s.templateList(ctx, q, p.TenantID)
		return err
	})
	return out, err
}

// SaveTemplate stores the school's version of a template.
func (s *Service) SaveTemplate(ctx context.Context, p *auth.Principal, in TemplateInput, m audit.Meta) (TemplateList, error) {
	known := false
	for _, d := range defaults {
		known = known || (d.EventKey == in.EventKey && d.Channel == in.Channel)
	}
	if !known {
		return TemplateList{}, errTemplate
	}
	in.Subject, in.Body = strings.TrimSpace(in.Subject), strings.TrimSpace(in.Body)
	var fe []fieldError
	if in.Body == "" {
		fe = append(fe, fieldError{"body", "required", "Write the message."})
	}
	if in.Channel == ChannelSMS && len([]rune(in.Body)) > 480 {
		fe = append(fe, fieldError{"body", "too_long", "SMS messages can be at most 480 characters (3 parts)."})
	}
	if in.Channel != ChannelSMS && in.Subject == "" {
		fe = append(fe, fieldError{"subject", "required", "Write a subject."})
	}
	for _, f := range []struct{ name, text string }{{"subject", in.Subject}, {"body", in.Body}} {
		if bad := unknownVars(in.EventKey, f.text); len(bad) > 0 {
			fe = append(fe, fieldError{f.name, "unknown_variable", "Unknown variable {{" + bad[0] + "}}."})
		}
	}
	if len(fe) > 0 {
		return TemplateList{}, validation(fe)
	}
	if in.Channel == ChannelSMS {
		in.Subject = ""
	}
	var out TemplateList
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		if err := q.CommUpsertTemplate(ctx, sqlc.CommUpsertTemplateParams{
			ID: newID(), TenantID: p.TenantID, EventKey: in.EventKey, Channel: in.Channel, Locale: "en",
			Subject: in.Subject, Body: in.Body, IsActive: in.IsActive, UpdatedBy: &p.UserID,
		}); err != nil {
			return err
		}
		var err error
		if out, err = s.templateList(ctx, q, p.TenantID); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "comms.template.update", "notification_template", nil, nil, nil, in, m)
	})
	return out, err
}

// ResetTemplate goes back to the built-in template.
func (s *Service) ResetTemplate(ctx context.Context, p *auth.Principal, event, channel string, m audit.Meta) (TemplateList, error) {
	var out TemplateList
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		n, err := q.CommDeleteTemplate(ctx, sqlc.CommDeleteTemplateParams{TenantID: p.TenantID, EventKey: event, Channel: channel, Locale: "en"})
		if err != nil {
			return err
		}
		if out, err = s.templateList(ctx, q, p.TenantID); err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
		return s.audit(ctx, tx, p, "comms.template.reset", "notification_template", nil, nil, nil,
			map[string]string{"event_key": event, "channel": channel}, m)
	})
	return out, err
}
