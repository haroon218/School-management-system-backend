package accounts

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/approval"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

var errSubmitFirst = apperr.Conflict("submit_first", "An approval workflow covers this; submit it so it goes through its steps.")

// SetApprovals hands Accounts the approval workflow gate for expense bills and journal vouchers (H1, D104).
func (s *Service) SetApprovals(g approval.Gate) { s.approvals = g }

func (s *Service) billSubject(ctx context.Context, q *sqlc.Queries, p *auth.Principal, b sqlc.ExpenseBill) approval.Subject {
	title := "Bill " + b.Number
	if b.VendorID != nil {
		if v, err := q.AxVendor(ctx, sqlc.AxVendorParams{TenantID: p.TenantID, ID: *b.VendorID}); err == nil {
			title += " · " + v.Name
		}
	}
	total, bid := b.TotalMinor, b.BranchID
	return approval.Subject{Type: approval.TypeBill, ID: b.ID, BranchID: &bid, Title: title, AmountMinor: &total,
		RequesterUserID: orNil(b.CreatedBy), Link: "/accounts/bills", ApprovePerm: permExpOK}
}

func journalSubject(e sqlc.JournalEntry) approval.Subject {
	title := "Voucher of " + e.Date.Time.Format("2 Jan 2006")
	if e.Memo != nil && strings.TrimSpace(*e.Memo) != "" {
		title += " · " + strings.TrimSpace(*e.Memo)
	}
	if r := []rune(title); len(r) > 120 {
		title = string(r[:119]) + "…"
	}
	total, bid := e.TotalMinor, e.BranchID
	return approval.Subject{Type: approval.TypeJournal, ID: e.ID, BranchID: &bid, Title: title, AmountMinor: &total,
		RequesterUserID: orNil(e.CreatedBy), Link: "/accounts/journals", ApprovePerm: permApprove}
}

// orNil keeps an unknown creator from being taken as the caller.
func orNil(id *uuid.UUID) *uuid.UUID {
	if id == nil {
		return &uuid.Nil
	}
	return id
}

func (s *Service) subject(ctx context.Context, q *sqlc.Queries, p *auth.Principal, typ string, id uuid.UUID) (approval.Subject, string, error) {
	if typ == approval.TypeBill {
		b, err := s.lockBill(ctx, q, p, id)
		if err != nil {
			return approval.Subject{}, "", err
		}
		return s.billSubject(ctx, q, p, b), b.Status, nil
	}
	e, err := s.lockJournal(ctx, q, p, id)
	if err != nil {
		return approval.Subject{}, "", err
	}
	return journalSubject(e), e.Status, nil
}

// syncApproval opens the approval of a bill or voucher that is now pending (restarting it if its amount changed)
// and withdraws it when the item went back to draft.
func (s *Service) syncApproval(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, typ string, id uuid.UUID) error {
	if s.approvals == nil {
		return nil
	}
	sub, status, err := s.subject(ctx, q, p, typ, id)
	if err != nil {
		return err
	}
	if status == "pending" {
		_, err = s.approvals.Open(ctx, tx, p, sub)
		return err
	}
	return s.approvals.Withdraw(ctx, tx, p, typ, id)
}

// gateDecision runs an approve or reject through the workflow; wait=true when more steps remain.
func (s *Service) gateDecision(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, typ string, id uuid.UUID,
	status string, approve bool, note string) (bool, error) {
	if s.approvals == nil {
		return false, nil
	}
	sub, _, err := s.subject(ctx, q, p, typ, id)
	if err != nil {
		return false, err
	}
	switch status {
	case "draft":
		if !approve {
			return false, nil
		}
		// Approving a draft directly skips the workflow; when one covers it, it must be submitted.
		governed, err := s.approvals.Open(ctx, tx, p, sub)
		if err != nil {
			return false, err
		}
		if governed {
			return false, errSubmitFirst
		}
		return false, nil
	case "pending":
		res, err := s.approvals.Decide(ctx, tx, p, sub, approve, note)
		return res.Workflow && !res.Final, err
	}
	return false, nil
}

// FinishApproval completes a bill or voucher decided through its workflow from the approvals inbox.
func (s *Service) FinishApproval(ctx context.Context, tx pgx.Tx, p *auth.Principal, typ string, id uuid.UUID, approve bool, note string) error {
	q := sqlc.New(tx)
	action := "reject"
	if approve {
		action = "approve"
	} else if strings.TrimSpace(note) == "" {
		note = "Rejected in the approval workflow."
	}
	var err error
	if typ == approval.TypeBill {
		_, err = s.billTransition(ctx, tx, q, p, id, action, note, audit.Meta{}, false)
	} else {
		_, err = s.journalTransition(ctx, tx, q, p, id, action, note, audit.Meta{}, false)
	}
	return err
}

var _ approval.Finisher = (*Service)(nil)
