package inventory

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/approval"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// SetApprovals hands Inventory the approval workflow gate (H1, D104). With a matching workflow, placing an order
// keeps it a draft until its last step approves; without one it is placed at once.
func (s *Service) SetApprovals(g approval.Gate) { s.approvals = g }

func poSubject(o PurchaseOrder) approval.Subject {
	total, bid := o.TotalMinor, o.BranchID
	return approval.Subject{Type: approval.TypePurchaseOrder, ID: o.ID, BranchID: &bid,
		Title: "PO " + o.PONo + " · " + o.VendorName, AmountMinor: &total, Link: "/inventory/purchase-orders/" + o.ID.String()}
}

// placePO places a draft, or sends it for approval when a workflow covers it (governed=true, it stays a draft).
func (s *Service) placePO(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (bool, error) {
	if s.approvals != nil {
		o, err := s.order(ctx, q, p, id)
		if err != nil {
			return false, err
		}
		governed, err := s.approvals.Open(ctx, tx, p, poSubject(o))
		if err != nil || governed {
			return governed, err
		}
	}
	return false, q.PoSetStatus(ctx, sqlc.PoSetStatusParams{Status: POOrdered, TenantID: p.TenantID, ID: id})
}

// refreshApproval restarts a draft's pending approval when its total or branch changed.
func (s *Service) refreshApproval(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) error {
	if s.approvals == nil {
		return nil
	}
	governed, err := s.approvals.Governed(ctx, tx, p, approval.TypePurchaseOrder, id)
	if err != nil || !governed {
		return err
	}
	o, err := s.order(ctx, q, p, id)
	if err != nil {
		return err
	}
	_, err = s.approvals.Open(ctx, tx, p, poSubject(o))
	return err
}

func (s *Service) withdrawPO(ctx context.Context, tx pgx.Tx, p *auth.Principal, id uuid.UUID) error {
	if s.approvals == nil {
		return nil
	}
	return s.approvals.Withdraw(ctx, tx, p, approval.TypePurchaseOrder, id)
}

// FinishApproval places an order approved through its workflow; a rejected one stays a draft.
func (s *Service) FinishApproval(ctx context.Context, tx pgx.Tx, p *auth.Principal, _ string, id uuid.UUID, approve bool, _ string) error {
	q := sqlc.New(tx)
	o, err := q.PoLock(ctx, sqlc.PoLockParams{TenantID: p.TenantID, ID: id})
	if err != nil {
		return err
	}
	if !approve {
		return nil
	}
	if o.Status != PODraft {
		return errPOState
	}
	if err := q.PoSetStatus(ctx, sqlc.PoSetStatusParams{Status: POOrdered, TenantID: p.TenantID, ID: id}); err != nil {
		return err
	}
	return s.audit(ctx, tx, p, "purchase_order", "inventory.po.place", id, &o.BranchID,
		map[string]any{"status": o.Status}, map[string]any{"status": POOrdered, "via": "approval"}, audit.Meta{})
}

var _ approval.Finisher = (*Service)(nil)
