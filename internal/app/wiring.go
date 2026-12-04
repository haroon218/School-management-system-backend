package app

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/modules/iam"
	"github.com/haroon218/school-management-system-backend/internal/modules/platform"
)

// identityAdapter lets platform (sign-up) use IAM without importing it.
type identityAdapter struct{ *iam.Service }

func (a identityAdapter) BootstrapOwner(ctx context.Context, tx pgx.Tx, o platform.Owner) (uuid.UUID, error) {
	return a.Service.BootstrapOwner(ctx, tx, iam.OwnerInput(o))
}

var _ platform.Identity = identityAdapter{}
