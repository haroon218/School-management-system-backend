package approvals

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/approval"
	"github.com/haroon218/school-management-system-backend/internal/core/rbac"
)

const (
	permManage rbac.Permission = "approvals.workflow.manage"
	permInbox  rbac.Permission = "approvals.inbox"
)

// Approver kinds of a workflow step.
const (
	ApproverRole    = "role"
	ApproverManager = "manager"
	ApproverPerson  = "person"
)

// Limits.
const (
	maxWorkflows = 60
	maxSteps     = 5
	maxNote      = 500
)

var (
	errWorkflow    = apperr.NotFound("approval workflow")
	errRequest     = apperr.NotFound("approval request")
	errDelegation  = apperr.NotFound("delegation")
	errNotYourStep = apperr.ForbiddenCode("not_your_step", "This is waiting for someone else's approval.")
	errOwnRequest  = apperr.ForbiddenCode("own_request", "You can't approve your own request.")
	errDecided     = apperr.Conflict("approval_decided", "This approval is already decided.")
	errNoFinisher  = apperr.Conflict("approval_unsupported", "This kind of request can't be decided here yet.")
	errTooMany     = apperr.Conflict("too_many_workflows", "A school can keep up to 60 approval workflows.")
	errOverlap     = apperr.Conflict("delegation_overlap", "There is already a delegation for these dates.")
)

// TypeLabels names the request types for screens and notifications.
var TypeLabels = map[string]string{
	approval.TypeLeave:         "Staff leave",
	approval.TypeDiscount:      "Fee concession",
	approval.TypePayrollRun:    "Payroll run",
	approval.TypePurchaseOrder: "Purchase order",
	approval.TypeBill:          "Expense bill",
	approval.TypeJournal:       "Journal voucher",
	approval.TypeClaim:         "Expense claim",
}

// amountTypes have an amount fact; daysTypes have a days fact.
var (
	amountTypes = []string{approval.TypeDiscount, approval.TypePayrollRun, approval.TypePurchaseOrder, approval.TypeBill,
		approval.TypeJournal, approval.TypeClaim}
	daysTypes = []string{approval.TypeLeave}
)

// Conditions decide whether a workflow applies; empty = always.
type Conditions struct {
	MinAmountMinor *int64      `json:"min_amount_minor,omitempty"`
	MaxAmountMinor *int64      `json:"max_amount_minor,omitempty"`
	MinDays        *float64    `json:"min_days,omitempty"`
	MaxDays        *float64    `json:"max_days,omitempty"`
	BranchIDs      []uuid.UUID `json:"branch_ids,omitempty"`
	DepartmentIDs  []uuid.UUID `json:"department_ids,omitempty"`
}

// Step is one approval step.
type Step struct {
	Approver string     `json:"approver"` // role | manager | person
	RoleID   *uuid.UUID `json:"role_id,omitempty"`
	UserID   *uuid.UUID `json:"user_id,omitempty"`
}

// Workflow is a school's approval chain for a request type.
type Workflow struct {
	ID                uuid.UUID  `json:"id"`
	RequestType       string     `json:"request_type"`
	Name              string     `json:"name"`
	Position          int32      `json:"position"`
	IsActive          bool       `json:"is_active"`
	Conditions        Conditions `json:"conditions"`
	Steps             []StepOut  `json:"steps"`
	EscalateAfterDays *int32     `json:"escalate_after_days"`
	EscalateRoleID    *uuid.UUID `json:"escalate_role_id"`
	EscalateRoleName  string     `json:"escalate_role_name"`
	UpdatedAt         time.Time  `json:"updated_at"`
}

// StepOut is a step with a readable label.
type StepOut struct {
	Step
	Label string `json:"label"`
}

// WorkflowInput creates or replaces a workflow.
type WorkflowInput struct {
	RequestType       string     `json:"request_type"`
	Name              string     `json:"name"`
	Position          *int32     `json:"position"`
	IsActive          *bool      `json:"is_active"`
	Conditions        Conditions `json:"conditions"`
	Steps             []Step     `json:"steps"`
	EscalateAfterDays *int32     `json:"escalate_after_days"`
	EscalateRoleID    *uuid.UUID `json:"escalate_role_id"`
}

// Person is someone who can approve.
type Person struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// StepView is a step of a request: who approves and what happened.
type StepView struct {
	Index     int        `json:"index"`
	Label     string     `json:"label"`
	Approvers []Person   `json:"approvers"`
	Status    string     `json:"status"` // done | current | waiting | rejected | withdrawn
	ActedBy   string     `json:"acted_by"`
	OnBehalf  string     `json:"on_behalf_of"`
	Via       string     `json:"via"`
	ActedAt   *time.Time `json:"acted_at"`
	Note      string     `json:"note"`
}

// Request is an item going through a workflow.
type Request struct {
	ID            uuid.UUID  `json:"id"`
	RequestType   string     `json:"request_type"`
	TypeLabel     string     `json:"type_label"`
	SubjectID     uuid.UUID  `json:"subject_id"`
	Title         string     `json:"title"`
	BranchID      *uuid.UUID `json:"branch_id"`
	BranchName    string     `json:"branch_name"`
	WorkflowName  string     `json:"workflow_name"`
	AmountMinor   *int64     `json:"amount_minor"`
	Days          *float64   `json:"days"`
	RequestedBy   *uuid.UUID `json:"requested_by"`
	RequesterName string     `json:"requester_name"`
	Link          string     `json:"link"`
	Status        string     `json:"status"` // pending | approved | rejected | withdrawn
	CurrentStep   int        `json:"current_step"`
	StepCount     int        `json:"step_count"`
	Steps         []StepView `json:"steps"`
	Escalated     bool       `json:"escalated"`
	EscalatesAt   *time.Time `json:"escalates_at"`
	WaitingSince  time.Time  `json:"waiting_since"`
	CreatedAt     time.Time  `json:"created_at"`
	DecidedAt     *time.Time `json:"decided_at"`
	CanAct        bool       `json:"can_act"`
	ActVia        string     `json:"act_via"` // direct | delegate | escalation (when can_act)
	Mine          bool       `json:"mine"`
}

// Inbox is what waits for the caller, plus their own pending requests.
type Inbox struct {
	Waiting []Request `json:"waiting"`
	Mine    []Request `json:"mine"`
}

// Delegation hands someone's approvals to another person for a date range.
type Delegation struct {
	ID           uuid.UUID `json:"id"`
	UserID       uuid.UUID `json:"user_id"`
	UserName     string    `json:"user_name"`
	DelegateID   uuid.UUID `json:"delegate_id"`
	DelegateName string    `json:"delegate_name"`
	StartsOn     string    `json:"starts_on"`
	EndsOn       string    `json:"ends_on"`
	Note         string    `json:"note"`
	Active       bool      `json:"active"`
}

// DelegationInput creates a delegation; UserID only for workflow managers (default: the caller).
type DelegationInput struct {
	UserID     *uuid.UUID `json:"user_id"`
	DelegateID uuid.UUID  `json:"delegate_id"`
	StartsOn   string     `json:"starts_on"`
	EndsOn     string     `json:"ends_on"`
	Note       string     `json:"note"`
}

// DecisionInput approves or rejects from the inbox.
type DecisionInput struct {
	Note string `json:"note"`
}

// Setup is what the workflow screen needs: types, roles, staff.
type Setup struct {
	Types []TypeInfo `json:"types"`
	Roles []Person   `json:"roles"`
	Staff []Person   `json:"staff"`
}

// TypeInfo describes a request type and which conditions apply to it.
type TypeInfo struct {
	Type      string `json:"type"`
	Label     string `json:"label"`
	HasAmount bool   `json:"has_amount"`
	HasDays   bool   `json:"has_days"`
}

func fieldErr(field, code, msg string) error {
	return apperr.Validation([]apperr.FieldError{{Field: field, Code: code, Message: msg}})
}

// isHalf reports whether d is a whole or half number of days in 0..366.
func isHalf(d float64) bool {
	return d >= 0 && d <= 366 && d*2 == float64(int(d*2))
}

// validateWorkflow checks the shape of a workflow (references are checked against the database separately).
func validateWorkflow(in *WorkflowInput) error {
	var errs []apperr.FieldError
	add := func(f, c, m string) { errs = append(errs, apperr.FieldError{Field: f, Code: c, Message: m}) }
	in.Name = strings.TrimSpace(in.Name)
	if !slices.Contains(approval.Types, in.RequestType) {
		add("request_type", "oneof", "Pick what the workflow approves.")
	}
	if in.Name == "" || len([]rune(in.Name)) > 80 {
		add("name", "length", "Give the workflow a name of up to 80 characters.")
	}
	if in.Position != nil && (*in.Position < 0 || *in.Position > 1000) {
		add("position", "range", "Order must be between 0 and 1000.")
	}
	c := &in.Conditions
	if c.MinAmountMinor != nil || c.MaxAmountMinor != nil {
		if !slices.Contains(amountTypes, in.RequestType) {
			add("conditions.min_amount_minor", "type", "This kind of request has no amount.")
		}
		if c.MinAmountMinor != nil && *c.MinAmountMinor < 0 || c.MaxAmountMinor != nil && *c.MaxAmountMinor < 0 {
			add("conditions.min_amount_minor", "min", "Amounts can't be negative.")
		}
		if c.MinAmountMinor != nil && c.MaxAmountMinor != nil && *c.MinAmountMinor > *c.MaxAmountMinor {
			add("conditions.max_amount_minor", "gte", "The upper amount must be at least the lower one.")
		}
	}
	if c.MinDays != nil || c.MaxDays != nil {
		if !slices.Contains(daysTypes, in.RequestType) {
			add("conditions.min_days", "type", "Only leave has a number of days.")
		}
		if c.MinDays != nil && !isHalf(*c.MinDays) || c.MaxDays != nil && !isHalf(*c.MaxDays) {
			add("conditions.min_days", "half", "Days are whole or half days, up to 366.")
		}
		if c.MinDays != nil && c.MaxDays != nil && *c.MinDays > *c.MaxDays {
			add("conditions.max_days", "gte", "The upper number of days must be at least the lower one.")
		}
	}
	if len(c.BranchIDs) > 50 || len(c.DepartmentIDs) > 50 {
		add("conditions.branch_ids", "max", "Pick up to 50.")
	}
	if len(in.Steps) == 0 || len(in.Steps) > maxSteps {
		add("steps", "length", "A workflow has 1 to 5 steps.")
	}
	for i, s := range in.Steps {
		f := "steps." + strconv.Itoa(i)
		switch s.Approver {
		case ApproverRole:
			if s.RoleID == nil {
				add(f+".role_id", "required", "Pick the role that approves this step.")
			}
			in.Steps[i].UserID = nil
		case ApproverPerson:
			if s.UserID == nil {
				add(f+".user_id", "required", "Pick who approves this step.")
			}
			in.Steps[i].RoleID = nil
		case ApproverManager:
			in.Steps[i].RoleID, in.Steps[i].UserID = nil, nil
		default:
			add(f+".approver", "oneof", "A step is approved by a role, the reporting manager or a named person.")
		}
	}
	if in.EscalateAfterDays != nil && (*in.EscalateAfterDays < 1 || *in.EscalateAfterDays > 60) {
		add("escalate_after_days", "range", "Escalate after 1 to 60 days.")
	}
	if in.EscalateAfterDays == nil {
		in.EscalateRoleID = nil
	}
	if len(errs) > 0 {
		return apperr.Validation(errs)
	}
	return nil
}

// matches reports whether a workflow's conditions cover the subject. A condition on a fact the subject doesn't
// have (no amount, no department) doesn't match.
func matches(c Conditions, s approval.Subject) bool {
	if c.MinAmountMinor != nil || c.MaxAmountMinor != nil {
		if s.AmountMinor == nil {
			return false
		}
		if c.MinAmountMinor != nil && *s.AmountMinor < *c.MinAmountMinor ||
			c.MaxAmountMinor != nil && *s.AmountMinor > *c.MaxAmountMinor {
			return false
		}
	}
	if c.MinDays != nil || c.MaxDays != nil {
		if s.DaysHalves == nil {
			return false
		}
		d := float64(*s.DaysHalves) / 2
		if c.MinDays != nil && d < *c.MinDays || c.MaxDays != nil && d > *c.MaxDays {
			return false
		}
	}
	if len(c.BranchIDs) > 0 && (s.BranchID == nil || !slices.Contains(c.BranchIDs, *s.BranchID)) {
		return false
	}
	if len(c.DepartmentIDs) > 0 && (s.DepartmentID == nil || !slices.Contains(c.DepartmentIDs, *s.DepartmentID)) {
		return false
	}
	return true
}

// sameFacts reports whether a pending request still describes the subject (else it restarts).
func sameFacts(amount *int64, halves *int32, branch *uuid.UUID, s approval.Subject) bool {
	eq64 := func(a, b *int64) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }
	eq32 := func(a, b *int32) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }
	eqID := func(a, b *uuid.UUID) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }
	return eq64(amount, s.AmountMinor) && eq32(halves, s.DaysHalves) && eqID(branch, s.BranchID)
}

// escalatesAt is when a step that started at start escalates; nil when the workflow doesn't escalate.
func escalatesAt(start time.Time, days *int32) *time.Time {
	if days == nil {
		return nil
	}
	t := start.Add(time.Duration(*days) * 24 * time.Hour)
	return &t
}
