package fees

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/approval"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// SetApprovals hands Fees the approval workflow gate (H1, D104). Without it a concession keeps its single
// fees.discount.approve step.
func (s *Service) SetApprovals(g approval.Gate) { s.approvals = g }

// discountSubject describes a concession for approval workflows. Only fixed-amount concessions have an amount
// fact; a percentage concession never matches an amount condition.
func discountSubject(d StudentDiscount) approval.Subject {
	bid := d.BranchID
	sub := approval.Subject{Type: approval.TypeDiscount, ID: d.ID, BranchID: &bid,
		Title: d.DiscountName + " · " + d.StudentName, RequesterUserID: d.RequestedBy, Link: "/fees/discounts",
		ApprovePerm: "fees.discount.approve"}
	if d.Kind == "fixed" && d.AmountMinor != nil {
		a := *d.AmountMinor
		sub.AmountMinor = &a
	}
	return sub
}

// decideDiscount moves a concession along transitions[action] and audits it.
func (s *Service) decideDiscount(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, before StudentDiscount,
	action string, note *string, m audit.Meta) (StudentDiscount, error) {
	tr := transitions[action]
	if !containsStr(tr.from, before.Status) {
		return StudentDiscount{}, errDecided
	}
	now := s.clock.Now()
	n, err := q.DecideStudentDiscount(ctx, sqlc.DecideStudentDiscountParams{
		ToStatus: tr.to, DecidedBy: &p.UserID, DecidedAt: &now, DecisionNote: note,
		TenantID: p.TenantID, ID: before.ID, FromStatus: before.Status,
	})
	if err != nil {
		return StudentDiscount{}, err
	}
	if n == 0 {
		return StudentDiscount{}, errDecided
	}
	out, err := loadStudentDiscount(ctx, q, p, before.ID)
	if err != nil {
		return StudentDiscount{}, err
	}
	return out, s.audit(ctx, tx, p, "fees.discount."+action, "student_discount", before.ID, &before.BranchID, before, out, m)
}

// FinishApproval completes a concession decided through its workflow from the approvals inbox.
func (s *Service) FinishApproval(ctx context.Context, tx pgx.Tx, p *auth.Principal, _ string, id uuid.UUID, approve bool, note string) error {
	q := sqlc.New(tx)
	d, err := loadStudentDiscount(ctx, q, p, id)
	if err != nil {
		return err
	}
	action := "reject"
	if approve {
		action = "approve"
	}
	var n *string
	if t := strings.TrimSpace(note); t != "" {
		n = &t
	}
	_, err = s.decideDiscount(ctx, tx, q, p, d, action, n, audit.Meta{})
	return err
}

var _ approval.Finisher = (*Service)(nil)

func noteOf(s *string) string {
	if s == nil {
		return ""
	}
	return strings.TrimSpace(*s)
}
