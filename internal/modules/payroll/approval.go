package payroll

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/approval"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// SetApprovals hands Payroll the approval workflow gate (H1, D104). Without it a computed run is approved in one
// step by payroll.run.approve.
func (s *Service) SetApprovals(g approval.Gate) { s.approvals = g }

// runSubject describes a computed run for approval workflows; the amount is its net pay.
func (s *Service) runSubject(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID, requester *uuid.UUID) (approval.Subject, error) {
	r, err := q.PrGetRun(ctx, sqlc.PrGetRunParams{TenantID: p.TenantID, ID: id})
	if err != nil {
		return approval.Subject{}, err
	}
	net, bid := r.NetMinor, r.BranchID
	return approval.Subject{Type: approval.TypePayrollRun, ID: id, BranchID: &bid,
		Title: "Payroll " + r.Period.Time.Format("January 2006") + " · " + r.BranchName, AmountMinor: &net,
		RequesterUserID: requester, Link: "/payroll/runs/" + id.String(), ApprovePerm: permRunApprove}, nil
}

// openRun sends a freshly computed run for approval (a recompute that changed the net restarts it).
func (s *Service) openRun(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) error {
	if s.approvals == nil {
		return nil
	}
	sub, err := s.runSubject(ctx, q, p, id, nil)
	if err != nil {
		return err
	}
	_, err = s.approvals.Open(ctx, tx, p, sub)
	return err
}

// approveRun approves a computed run: status, salary accrual and audit.
func (s *Service) approveRun(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, r sqlc.PayrollRun, m audit.Meta) error {
	if r.Status != "computed" {
		return errStatus("approved", r.Status)
	}
	if r.Employees == 0 {
		return errEmptyRun
	}
	if err := q.PrSetApproved(ctx, sqlc.PrSetApprovedParams{ApprovedBy: &p.UserID, TenantID: p.TenantID, ID: r.ID}); err != nil {
		return err
	}
	if err := s.postTransition(ctx, tx, q, p, r, "approve"); err != nil {
		return err
	}
	return s.audit(ctx, tx, p, "payroll.run.approve", "payroll_run", r.ID, &r.BranchID,
		map[string]any{"status": r.Status}, map[string]any{"status": "approved"}, m)
}

// FinishApproval completes a run decided through its workflow from the approvals inbox. A rejected run stays
// computed so it can be corrected and recomputed.
func (s *Service) FinishApproval(ctx context.Context, tx pgx.Tx, p *auth.Principal, typ string, id uuid.UUID, approve bool, note string) error {
	if typ == approval.TypeClaim {
		return s.finishClaimApproval(ctx, tx, p, id, approve, note)
	}
	q := sqlc.New(tx)
	r, err := q.PrLockRun(ctx, sqlc.PrLockRunParams{TenantID: p.TenantID, ID: id})
	if err != nil {
		return err
	}
	if !approve {
		return nil
	}
	return s.approveRun(ctx, tx, q, p, r, audit.Meta{})
}

var _ approval.Finisher = (*Service)(nil)
