package hr

import (
	"context"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/approval"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// SetApprovals hands HR the approval workflow gate (H1, D104). Without it leave keeps its single-step approval.
func (s *Service) SetApprovals(g approval.Gate) { s.approvals = g }

func daysText(halves int32) string {
	t := strconv.Itoa(int(halves / 2))
	if halves%2 == 1 {
		t += ".5"
	}
	if halves == 2 {
		return t + " day"
	}
	return t + " days"
}

// leaveSubject describes a leave request for approval workflows. The employee is the requester (the person who
// filed it when the employee has no login, see filedBy).
func leaveSubject(r LeaveRequest, employeeUser *uuid.UUID) approval.Subject {
	halves := int32(r.Days)
	eid, bid := r.EmployeeID, r.BranchID
	return approval.Subject{Type: approval.TypeLeave, ID: r.ID, BranchID: &bid,
		Title: r.TypeName + " · " + r.EmployeeName + " · " + daysText(halves), DaysHalves: &halves,
		RequesterUserID: employeeUser, RequesterEmployeeID: &eid, Link: "/leave/requests", ApprovePerm: permApprove}
}

func (s *Service) employeeUser(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) *uuid.UUID {
	r, err := q.LeaveGetRequest(ctx, sqlc.LeaveGetRequestParams{TenantID: p.TenantID, ID: id})
	if err != nil {
		return nil
	}
	return r.EmployeeUserID
}

// finishLeave approves (taking the days) or rejects a pending request and audits it.
func (s *Service) finishLeave(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, r LeaveRequest,
	approve bool, note *string, m audit.Meta) (LeaveRequest, error) {
	status := "rejected"
	if approve {
		status = "approved"
		if err := s.takeLeave(ctx, tx, q, p, r, 1); err != nil {
			return LeaveRequest{}, err
		}
	}
	now := s.clock.Now()
	if err := q.LeaveDecide(ctx, sqlc.LeaveDecideParams{Status: status, ApproverID: &p.UserID, DecidedAt: &now,
		DecisionNote: note, TenantID: p.TenantID, ID: r.ID}); err != nil {
		return LeaveRequest{}, err
	}
	out, err := fetchRequest(ctx, q, p, r.ID, false)
	if err != nil {
		return LeaveRequest{}, err
	}
	return out, s.leaveAudit(ctx, tx, p, "hr.leave."+strings.TrimSuffix(status, "d"), "leave_request", r.ID, &r.BranchID,
		map[string]any{"status": r.Status}, map[string]any{"status": out.Status, "note": out.DecisionNote}, m)
}

// FinishApproval completes a leave request decided through its workflow from the approvals inbox.
func (s *Service) FinishApproval(ctx context.Context, tx pgx.Tx, p *auth.Principal, _ string, id uuid.UUID, approve bool, note string) error {
	q := sqlc.New(tx)
	r, err := fetchRequest(ctx, q, p, id, true)
	if err != nil {
		return err
	}
	if r.Status != "pending" {
		return errNotPending
	}
	_, err = s.finishLeave(ctx, tx, q, p, r, approve, trimPtr(&note), audit.Meta{})
	return err
}

var _ approval.Finisher = (*Service)(nil)

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
