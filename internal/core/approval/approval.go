// Package approval is the contract between modules that have things to approve (leave, discounts, payroll runs,
// purchase orders, bills, vouchers) and the approvals module that runs multi-step workflows (H1, D104).
//
// A module calls the Gate inside its own transaction: Open when something is sent for approval, Decide when
// someone approves or rejects it through the module, Withdraw when it is cancelled. With no matching workflow,
// Decide reports Workflow=false and the module keeps its usual single-step rule. The approvals module calls a
// module's Finisher when the last step is approved (or any step rejects) from the approvals inbox.
package approval

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
)

// Request types.
const (
	TypeLeave         = "leave"
	TypeDiscount      = "discount"
	TypePayrollRun    = "payroll_run"
	TypePurchaseOrder = "purchase_order"
	TypeBill          = "bill"
	TypeJournal       = "journal"
	TypeClaim         = "claim"
)

// Types lists the request types in display order.
var Types = []string{TypeLeave, TypeDiscount, TypePayrollRun, TypePurchaseOrder, TypeBill, TypeJournal, TypeClaim}

// Subject is the thing to approve and the facts workflow conditions look at.
type Subject struct {
	Type     string
	ID       uuid.UUID
	BranchID *uuid.UUID
	Title    string // e.g. "Casual leave · Sara Khan · 3 days"
	// Facts (nil = unknown: a workflow with that condition doesn't match).
	AmountMinor  *int64
	DaysHalves   *int32
	DepartmentID *uuid.UUID
	// Who asked; they can never approve their own request.
	RequesterUserID     *uuid.UUID
	RequesterEmployeeID *uuid.UUID
	// Link is the web app path that opens the item.
	Link string
	// ApprovePerm: who approves when a step's approver can't be found (no manager, person gone).
	ApprovePerm string
}

// Outcome of a decision through the gate.
type Outcome struct {
	// Workflow: a workflow governs the subject; false = no workflow, apply the module's usual rule.
	Workflow bool
	// Final: the decision completes it (last step approved, or rejected); false = waits for the next step.
	Final bool
}

// Gate is what modules call. All methods run in the caller's transaction.
type Gate interface {
	// Open starts (or restarts, when the facts changed) the approval of a subject sent for approval. It reports
	// whether a workflow governs it.
	Open(ctx context.Context, tx pgx.Tx, p *auth.Principal, s Subject) (bool, error)
	// Decide records the caller's approval or rejection of the current step.
	Decide(ctx context.Context, tx pgx.Tx, p *auth.Principal, s Subject, approve bool, note string) (Outcome, error)
	// Withdraw ends a pending approval (the subject was cancelled, deleted or recomputed).
	Withdraw(ctx context.Context, tx pgx.Tx, p *auth.Principal, typ string, id uuid.UUID) error
	// Governed reports whether a pending approval exists for the subject.
	Governed(ctx context.Context, tx pgx.Tx, p *auth.Principal, typ string, id uuid.UUID) (bool, error)
}

// Finisher completes a subject in its owning module once the approval is decided from the inbox: approve=true
// after the last step, false when a step rejected. It skips permission checks (the workflow decided) but still
// checks the subject's state.
type Finisher interface {
	FinishApproval(ctx context.Context, tx pgx.Tx, p *auth.Principal, typ string, id uuid.UUID, approve bool, note string) error
}
