package school

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

var errBranchCode = apperr.Conflict("branch_code_taken", "Another branch already uses this code.")

// ListBranches returns the branches the caller can see.
func (s *Service) ListBranches(ctx context.Context, p *auth.Principal) ([]BranchResponse, error) {
	out := []BranchResponse{}
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := sqlc.New(tx).ListBranches(ctx, sqlc.ListBranchesParams{TenantID: p.TenantID, Ids: scopeIDs(p)})
		for _, r := range rows {
			out = append(out, toBranch(sqlc.GetBranchRow(r)))
		}
		return err
	})
	return out, err
}

// GetBranch returns one branch.
func (s *Service) GetBranch(ctx context.Context, p *auth.Principal, id uuid.UUID) (BranchResponse, error) {
	var out BranchResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		out, err = loadBranch(ctx, sqlc.New(tx), p, id)
		return err
	})
	return out, err
}

func loadBranch(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (BranchResponse, error) {
	if !p.CanAccessBranch(id) {
		return BranchResponse{}, apperr.NotFound("Branch")
	}
	r, err := q.GetBranch(ctx, sqlc.GetBranchParams{TenantID: p.TenantID, ID: id})
	if err != nil {
		return BranchResponse{}, notFound(err, "Branch")
	}
	return toBranch(r), nil
}

// CreateBranch adds a campus (tenant-wide admins only), within the plan's branch limit,
// and gives it its own number sequences.
func (s *Service) CreateBranch(ctx context.Context, p *auth.Principal, in branchRequest, m audit.Meta) (BranchResponse, error) {
	if len(p.BranchIDs) > 0 {
		return BranchResponse{}, errBranchScope
	}
	var out BranchResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		prof, err := q.GetSchoolProfile(ctx, p.TenantID)
		if err != nil {
			return err
		}
		if limit := branchLimit(prof.PlanLimits); limit >= 0 {
			n, err := q.CountActiveBranches(ctx, p.TenantID)
			if err != nil {
				return err
			}
			if int(n) >= limit {
				return apperr.PlanLimit("branches")
			}
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.InsertBranch(ctx, sqlc.InsertBranchParams{
			ID: id, TenantID: p.TenantID, Name: strings.TrimSpace(in.Name), Code: strings.ToUpper(in.Code),
			Address: marshalJSON(in.Address), Phone: trimPtr(in.Phone), Email: trimPtr(in.Email), CreatedBy: &p.UserID,
		}); err != nil {
			if _, ok := database.IsUniqueViolation(err); ok {
				return errBranchCode
			}
			return err
		}
		if err := insertSequences(ctx, q, p.TenantID, id, strings.ToUpper(in.Code)); err != nil {
			return err
		}
		if err := setWeeklyOffs(ctx, q, p.TenantID, id, defaultWeeklyOffs); err != nil {
			return err
		}
		if out, err = loadBranch(ctx, q, p, id); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{
			TenantID: p.TenantID, ActorID: &p.UserID, Action: "school.branch.create", EntityType: "branch",
			EntityID: &id, BranchID: &id, After: out,
		}, m)
	})
	return out, err
}

// UpdateBranch patches a branch. The main branch can't be deactivated.
func (s *Service) UpdateBranch(ctx context.Context, p *auth.Principal, id uuid.UUID, in branchUpdateRequest, m audit.Meta) (BranchResponse, error) {
	var out BranchResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		before, err := loadBranch(ctx, q, p, id)
		if err != nil {
			return err
		}
		next := before
		if in.Name != nil {
			next.Name = strings.TrimSpace(*in.Name)
		}
		if in.Code != nil {
			next.Code = strings.ToUpper(*in.Code)
		}
		if in.Address != nil {
			next.Address = marshalJSON(in.Address)
		}
		if in.Phone != nil {
			next.Phone = trimPtr(in.Phone)
		}
		if in.Email != nil {
			next.Email = trimPtr(in.Email)
		}
		if in.Status != nil {
			if *in.Status == "inactive" && before.IsMain {
				return apperr.Rule("main_branch", "The main branch can't be deactivated.")
			}
			if *in.Status == "active" && before.Status == "inactive" {
				prof, err := q.GetSchoolProfile(ctx, p.TenantID)
				if err != nil {
					return err
				}
				if limit := branchLimit(prof.PlanLimits); limit >= 0 {
					n, err := q.CountActiveBranches(ctx, p.TenantID)
					if err != nil {
						return err
					}
					if int(n) >= limit {
						return apperr.PlanLimit("branches")
					}
				}
			}
			next.Status = *in.Status
		}
		if err := q.UpdateBranch(ctx, sqlc.UpdateBranchParams{
			Name: next.Name, Code: next.Code, Address: next.Address, Phone: next.Phone, Email: next.Email,
			Status: next.Status, UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: id,
		}); err != nil {
			if _, ok := database.IsUniqueViolation(err); ok {
				return errBranchCode
			}
			return err
		}
		out = next
		return audit.Write(ctx, tx, audit.Entry{
			TenantID: p.TenantID, ActorID: &p.UserID, Action: "school.branch.update", EntityType: "branch",
			EntityID: &id, BranchID: &id, Before: before, After: next,
		}, m)
	})
	return out, err
}

func toBranch(r sqlc.GetBranchRow) BranchResponse {
	return BranchResponse{
		ID: r.ID, Name: r.Name, Code: r.Code, Address: r.Address, Phone: r.Phone, Email: r.Email,
		IsMain: r.IsMain, Status: r.Status, CreatedAt: r.CreatedAt,
	}
}
