package features

import (
	"context"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Load returns a school's enabled modules. q must run inside the school's tenant transaction (the overrides
// are tenant rows under RLS).
func Load(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) (Set, error) {
	plan, err := q.TenantPlanFeatures(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	rows, err := q.TenantFeatureOverrides(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	over := make(map[string]bool, len(rows))
	for _, r := range rows {
		over[r.Module] = r.Enabled
	}
	return Effective(plan, over), nil
}
