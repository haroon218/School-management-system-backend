package fees

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/approval"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/clock"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/jobs"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Service implements M07.
type Service struct {
	db      *pgxpool.Pool
	clock   clock.Clock
	numbers Numbers
	jobs    *jobs.Queue
	notify  Notifier
	ledger  GeneralLedger
	// approvals runs concession workflows (H1); nil = single-step approval.
	approvals approval.Gate
}

var (
	errHeadFound      = apperr.NotFound("Fee head")
	errHeadCode       = apperr.Conflict("fee_head_code_taken", "Another fee head already uses this code.")
	errHeadInUse      = apperr.Conflict("fee_head_in_use", "This fee head is used by fee structures; remove it from them first.")
	errTenantWide     = apperr.ForbiddenCode("tenant_wide_only", "Fee heads are shared by all branches; only school-wide admins can change them.")
	errStructureFound = apperr.NotFound("Fee structure")
	errStructureDup   = apperr.Conflict("fee_structure_exists", "This class already has a fee structure for this year and category.")
	errBranchScope    = apperr.ForbiddenCode("branch_scope", "You can only manage fees of your own branches.")
	errYearClosed     = apperr.Rule("year_closed", "This academic year is closed; its fee setup can't change.")
	errPlanFound      = apperr.NotFound("Installment plan")
	errPlanName       = apperr.Conflict("installment_plan_exists", "This structure already has a plan with this name.")
)

func (s *Service) audit(ctx context.Context, tx pgx.Tx, p *auth.Principal, action, entity string, id uuid.UUID,
	branchID *uuid.UUID, before, after any, m audit.Meta) error {
	return audit.Write(ctx, tx, audit.Entry{
		TenantID: p.TenantID, ActorID: &p.UserID, Action: action, EntityType: entity, EntityID: &id,
		BranchID: branchID, Before: before, After: after,
	}, m)
}

func (s *Service) tx(ctx context.Context, p *auth.Principal, fn func(context.Context, pgx.Tx, *sqlc.Queries) error) error {
	return database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		return fn(ctx, tx, sqlc.New(tx))
	})
}

// ── Fee heads ────────────────────────────────────────────────────────────

func headOut(r sqlc.GetFeeHeadRow) FeeHead {
	return FeeHead{
		ID: r.ID, Name: r.Name, Code: r.Code, Frequency: r.Frequency, IsRefundable: r.IsRefundable, IsTaxable: r.IsTaxable,
		GLAccountID: r.GlAccountID, Sort: r.Sort, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

// ListHeads returns all fee heads.
func (s *Service) ListHeads(ctx context.Context, p *auth.Principal) ([]FeeHead, error) {
	out := []FeeHead{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.ListFeeHeads(ctx, p.TenantID)
		for _, r := range rows {
			out = append(out, headOut(sqlc.GetFeeHeadRow(r)))
		}
		return err
	})
	return out, err
}

func loadHead(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (FeeHead, error) {
	r, err := q.GetFeeHead(ctx, sqlc.GetFeeHeadParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) {
		return FeeHead{}, errHeadFound
	}
	return headOut(r), err
}

// SaveHead creates (id == nil) or patches a fee head. Tenant-wide admins only.
func (s *Service) SaveHead(ctx context.Context, p *auth.Principal, id *uuid.UUID, in feeHeadRequest, m audit.Meta) (FeeHead, error) {
	if len(p.BranchIDs) > 0 {
		return FeeHead{}, errTenantWide
	}
	var out FeeHead
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		cur := FeeHead{Frequency: "monthly"}
		var before any
		if id != nil {
			var err error
			if cur, err = loadHead(ctx, q, p, *id); err != nil {
				return err
			}
			before = cur
		} else if in.Name == nil || in.Code == nil || in.Frequency == nil {
			return apperr.Validation([]apperr.FieldError{{Field: "name", Code: "required", Message: "Name, code and frequency are required."}})
		}
		if in.Name != nil {
			cur.Name = strings.TrimSpace(*in.Name)
		}
		if in.Code != nil {
			cur.Code = normCode(*in.Code)
		}
		if in.Frequency != nil {
			cur.Frequency = *in.Frequency
		}
		if in.IsRefundable != nil {
			cur.IsRefundable = *in.IsRefundable
		}
		if in.IsTaxable != nil {
			cur.IsTaxable = *in.IsTaxable
		}
		if in.Sort != nil {
			cur.Sort = *in.Sort
		}
		if in.GLAccountID != nil {
			var err error
			if cur.GLAccountID, err = optUUID("gl_account_id", in.GLAccountID); err != nil {
				return err
			}
		}
		if cur.Name == "" || cur.Code == "" {
			return fieldErr("name", "required", "Name and code can't be empty.")
		}
		var err error
		if id == nil {
			nid := uuid.Must(uuid.NewV7())
			id = &nid
			err = q.InsertFeeHead(ctx, sqlc.InsertFeeHeadParams{
				ID: nid, TenantID: p.TenantID, Name: cur.Name, Code: cur.Code, Frequency: cur.Frequency,
				IsRefundable: cur.IsRefundable, IsTaxable: cur.IsTaxable, GlAccountID: cur.GLAccountID, Sort: cur.Sort,
				CreatedBy: &p.UserID,
			})
		} else {
			err = q.UpdateFeeHead(ctx, sqlc.UpdateFeeHeadParams{
				Name: cur.Name, Code: cur.Code, Frequency: cur.Frequency, IsRefundable: cur.IsRefundable,
				IsTaxable: cur.IsTaxable, GlAccountID: cur.GLAccountID, Sort: cur.Sort, UpdatedBy: &p.UserID,
				TenantID: p.TenantID, ID: *id,
			})
		}
		if _, dup := database.IsUniqueViolation(err); dup {
			return errHeadCode
		}
		if err != nil {
			return err
		}
		if out, err = loadHead(ctx, q, p, *id); err != nil {
			return err
		}
		action := "fees.head.update"
		if before == nil {
			action = "fees.head.create"
		}
		return s.audit(ctx, tx, p, action, "fee_head", *id, nil, before, out, m)
	})
	return out, err
}

// DeleteHead archives a fee head that no structure uses.
func (s *Service) DeleteHead(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	if len(p.BranchIDs) > 0 {
		return errTenantWide
	}
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		cur, err := loadHead(ctx, q, p, id)
		if err != nil {
			return err
		}
		if used, err := q.FeeHeadInUse(ctx, sqlc.FeeHeadInUseParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		} else if used {
			return errHeadInUse
		}
		if err := q.DeleteFeeHead(ctx, sqlc.DeleteFeeHeadParams{UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "fees.head.delete", "fee_head", id, nil, cur, nil, m)
	})
}

// SeedDefaultHeads adds the standard fee heads that don't exist yet (by code). Idempotent.
func (s *Service) SeedDefaultHeads(ctx context.Context, p *auth.Principal, m audit.Meta) ([]FeeHead, error) {
	if len(p.BranchIDs) > 0 {
		return nil, errTenantWide
	}
	out := []FeeHead{}
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.ListFeeHeads(ctx, p.TenantID)
		if err != nil {
			return err
		}
		have := map[string]bool{}
		for _, r := range rows {
			have[r.Code] = true
		}
		added := []string{}
		for i, h := range defaultHeads {
			if have[h.code] {
				continue
			}
			if err := q.InsertFeeHead(ctx, sqlc.InsertFeeHeadParams{
				ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID, Name: h.name, Code: h.code, Frequency: h.freq,
				IsRefundable: h.code == "SECURITY", Sort: int32((i + 1) * 10), CreatedBy: &p.UserID, //nolint:gosec // small
			}); err != nil {
				return err
			}
			added = append(added, h.code)
		}
		if rows, err = q.ListFeeHeads(ctx, p.TenantID); err != nil {
			return err
		}
		for _, r := range rows {
			out = append(out, headOut(sqlc.GetFeeHeadRow(r)))
		}
		if len(added) == 0 {
			return nil
		}
		return s.audit(ctx, tx, p, "fees.head.seed", "fee_head", uuid.Nil, nil, nil, map[string]any{"codes": added}, m)
	})
	return out, err
}

// today is the current date in the school's time zone (UTC midnight, how dates are stored), so a school east of
// UTC doesn't default to yesterday. Falls back to UTC if the lookup fails.
func (s *Service) today(ctx context.Context, tenantID uuid.UUID) time.Time {
	var tz string
	_ = database.WithTenantTx(ctx, s.db, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		tz, err = sqlc.New(tx).FeesTenantTimezone(ctx, tenantID)
		return err
	})
	return clock.DateIn(s.clock.Now(), tz)
}
