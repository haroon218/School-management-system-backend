package approvals

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/approval"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

func ptr[T any](v T) *T { return &v }

func fields(err error) map[string]bool {
	out := map[string]bool{}
	var e *apperr.Error
	if errors.As(err, &e) {
		for _, f := range e.Fields {
			out[f.Field] = true
		}
	}
	return out
}

func TestValidateWorkflow(t *testing.T) {
	role := uuid.New()
	ok := WorkflowInput{RequestType: approval.TypeLeave, Name: " Long leave ", Steps: []Step{
		{Approver: ApproverManager, RoleID: &role}, {Approver: ApproverRole, RoleID: &role, UserID: ptr(uuid.New())}},
		Conditions: Conditions{MinDays: ptr(3.5)}}
	if err := validateWorkflow(&ok); err != nil {
		t.Fatalf("valid workflow: %v", err)
	}
	if ok.Name != "Long leave" || ok.Steps[0].RoleID != nil || ok.Steps[1].UserID != nil {
		t.Fatalf("not normalised: %+v", ok)
	}

	cases := []struct {
		name  string
		in    WorkflowInput
		field string
	}{
		{"type", WorkflowInput{RequestType: "x", Name: "a", Steps: []Step{{Approver: ApproverManager}}}, "request_type"},
		{"name", WorkflowInput{RequestType: approval.TypeBill, Name: " ", Steps: []Step{{Approver: ApproverManager}}}, "name"},
		{"no steps", WorkflowInput{RequestType: approval.TypeBill, Name: "a"}, "steps"},
		{"too many steps", WorkflowInput{RequestType: approval.TypeBill, Name: "a", Steps: make([]Step, 6)}, "steps"},
		{"role missing", WorkflowInput{RequestType: approval.TypeBill, Name: "a", Steps: []Step{{Approver: ApproverRole}}}, "steps.0.role_id"},
		{"person missing", WorkflowInput{RequestType: approval.TypeBill, Name: "a", Steps: []Step{{Approver: ApproverManager}, {Approver: ApproverPerson}}}, "steps.1.user_id"},
		{"days on bill", WorkflowInput{RequestType: approval.TypeBill, Name: "a", Steps: []Step{{Approver: ApproverManager}},
			Conditions: Conditions{MinDays: ptr(2.0)}}, "conditions.min_days"},
		{"amount on leave", WorkflowInput{RequestType: approval.TypeLeave, Name: "a", Steps: []Step{{Approver: ApproverManager}},
			Conditions: Conditions{MinAmountMinor: ptr(int64(5))}}, "conditions.min_amount_minor"},
		{"amount order", WorkflowInput{RequestType: approval.TypeBill, Name: "a", Steps: []Step{{Approver: ApproverManager}},
			Conditions: Conditions{MinAmountMinor: ptr(int64(9)), MaxAmountMinor: ptr(int64(5))}}, "conditions.max_amount_minor"},
		{"quarter day", WorkflowInput{RequestType: approval.TypeLeave, Name: "a", Steps: []Step{{Approver: ApproverManager}},
			Conditions: Conditions{MaxDays: ptr(1.25)}}, "conditions.min_days"},
		{"escalation days", WorkflowInput{RequestType: approval.TypeBill, Name: "a", Steps: []Step{{Approver: ApproverManager}},
			EscalateAfterDays: ptr(int32(61))}, "escalate_after_days"},
	}
	for _, c := range cases {
		if f := fields(validateWorkflow(&c.in)); !f[c.field] {
			t.Errorf("%s: want error on %s, got %v", c.name, c.field, f)
		}
	}

	noEsc := WorkflowInput{RequestType: approval.TypeBill, Name: "a", Steps: []Step{{Approver: ApproverManager}}, EscalateRoleID: &role}
	if err := validateWorkflow(&noEsc); err != nil || noEsc.EscalateRoleID != nil {
		t.Fatalf("escalation role without days should be dropped: %v %v", err, noEsc.EscalateRoleID)
	}
}

func TestMatches(t *testing.T) {
	b1, b2, dep := uuid.New(), uuid.New(), uuid.New()
	sub := approval.Subject{AmountMinor: ptr(int64(50_000)), BranchID: &b1, DaysHalves: ptr(int32(7))}
	cases := []struct {
		name string
		c    Conditions
		want bool
	}{
		{"empty", Conditions{}, true},
		{"amount in range", Conditions{MinAmountMinor: ptr(int64(10_000)), MaxAmountMinor: ptr(int64(50_000))}, true},
		{"amount below", Conditions{MinAmountMinor: ptr(int64(50_001))}, false},
		{"amount above", Conditions{MaxAmountMinor: ptr(int64(49_999))}, false},
		{"days 3.5 ≥ 3", Conditions{MinDays: ptr(3.0)}, true},
		{"days 3.5 ≤ 3", Conditions{MaxDays: ptr(3.0)}, false},
		{"branch", Conditions{BranchIDs: []uuid.UUID{b2, b1}}, true},
		{"other branch", Conditions{BranchIDs: []uuid.UUID{b2}}, false},
		{"department unknown", Conditions{DepartmentIDs: []uuid.UUID{dep}}, false},
	}
	for _, c := range cases {
		if got := matches(c.c, sub); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
	if matches(Conditions{MinAmountMinor: ptr(int64(1))}, approval.Subject{}) {
		t.Error("an amount condition must not match a subject without an amount")
	}
	if !matches(Conditions{DepartmentIDs: []uuid.UUID{dep}}, approval.Subject{DepartmentID: &dep}) {
		t.Error("department should match")
	}
}

func TestSameFacts(t *testing.T) {
	b := uuid.New()
	sub := approval.Subject{AmountMinor: ptr(int64(5)), BranchID: &b}
	if !sameFacts(ptr(int64(5)), nil, &b, sub) {
		t.Error("same facts")
	}
	if sameFacts(ptr(int64(6)), nil, &b, sub) || sameFacts(ptr(int64(5)), ptr(int32(2)), &b, sub) ||
		sameFacts(ptr(int64(5)), nil, nil, sub) {
		t.Error("changed facts should restart")
	}
}

func TestEscalation(t *testing.T) {
	start := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	if escalatesAt(start, nil) != nil {
		t.Fatal("no escalation without days")
	}
	at := escalatesAt(start, ptr(int32(2)))
	if !at.Equal(start.Add(48 * time.Hour)) {
		t.Fatalf("escalates at %v", at)
	}
	req := sqlc.ApprovalRequest{StepStartedAt: start, EscalateAfterDays: ptr(int32(2))}
	if escalated(req, start.Add(47*time.Hour)) || !escalated(req, start.Add(48*time.Hour)) {
		t.Fatal("escalated boundary")
	}
}

func TestStepHelpers(t *testing.T) {
	role := uuid.New()
	raw := []byte(`[{"approver":"role","role_id":"` + role.String() + `"},{"approver":"manager"}]`)
	st := stepsOf(raw)
	if len(st) != 2 || *st[0].RoleID != role || st[1].Approver != ApproverManager {
		t.Fatalf("steps %+v", st)
	}
	if got := stepText(sqlc.ApprovalRequest{Steps: raw, CurrentStep: 1}); got != "step 2 of 2" {
		t.Fatalf("step text %q", got)
	}
	me, other := uuid.New(), uuid.New()
	us := []user{{ID: me}, {ID: other}}
	if w := without(us, &me); len(w) != 1 || w[0].ID != other || len(us) != 2 {
		t.Fatal("without must not change its input")
	}
	if stepLabel(Step{Approver: ApproverRole, RoleID: &role}, map[uuid.UUID]string{role: "Principal"}, nil) != "Principal" ||
		stepLabel(Step{Approver: ApproverManager}, nil, nil) != "Reporting manager" ||
		stepLabel(Step{Approver: ApproverPerson, UserID: &me}, nil, nil) != "A person who has left" {
		t.Fatal("labels")
	}
}
