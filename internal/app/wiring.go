package app

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/modules/iam"
	"github.com/haroon218/school-management-system-backend/internal/modules/platform"
	"github.com/haroon218/school-management-system-backend/internal/modules/school"
)

// identityAdapter lets platform (sign-up) use IAM without importing it.
type identityAdapter struct{ *iam.Service }

func (a identityAdapter) BootstrapOwner(ctx context.Context, tx pgx.Tx, o platform.Owner) (uuid.UUID, error) {
	return a.Service.BootstrapOwner(ctx, tx, iam.OwnerInput(o))
}

var _ platform.Identity = identityAdapter{}

// setupAdapter lets platform (sign-up) bootstrap School Setup without importing it.
type setupAdapter struct{ *school.Service }

func (a setupAdapter) Bootstrap(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, now time.Time) (uuid.UUID, uuid.UUID, error) {
	r, err := a.Service.Bootstrap(ctx, tx, tenantID, now)
	return r.BranchID, r.AcademicYearID, err
}

var _ platform.Setup = setupAdapter{}
