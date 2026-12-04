package iam

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/rbac"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// repository maps sqlc rows to domain types and DB errors to apperr. Methods accept a pool or a tx.
type repository struct{}

func (repository) userByLogin(ctx context.Context, db sqlc.DBTX, login string) (User, error) {
	q := sqlc.New(db)
	if strings.Contains(login, "@") {
		row, err := q.GetUserByEmail(ctx, &login)
		return User(row), notFound(err, "User")
	}
	row, err := q.GetUserByPhone(ctx, &login)
	return User(row), notFound(err, "User")
}

func (repository) userByID(ctx context.Context, db sqlc.DBTX, id uuid.UUID) (User, error) {
	row, err := sqlc.New(db).GetUserByID(ctx, id)
	return User(row), notFound(err, "User")
}

func (repository) recordLoginFailure(ctx context.Context, db sqlc.DBTX, id uuid.UUID, now time.Time) error {
	return sqlc.New(db).RecordLoginFailure(ctx, sqlc.RecordLoginFailureParams{
		MaxAttempts: maxLoginAttempts, LockUntil: now.Add(lockDuration), ID: id,
	})
}

// memberships needs app.user_id set on the transaction (self_access policy).
func (repository) memberships(ctx context.Context, db sqlc.DBTX, userID uuid.UUID) ([]Membership, error) {
	rows, err := sqlc.New(db).ListUserMemberships(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]Membership, len(rows))
	for i, r := range rows {
		out[i] = Membership(r)
	}
	return out, nil
}

func (repository) refreshToken(ctx context.Context, db sqlc.DBTX, hash []byte) (refreshToken, error) {
	row, err := sqlc.New(db).GetRefreshTokenByHash(ctx, hash)
	return refreshToken(row), err
}

func (repository) insertRefreshToken(ctx context.Context, db sqlc.DBTX, p sqlc.InsertRefreshTokenParams) error {
	return sqlc.New(db).InsertRefreshToken(ctx, p)
}

// insertUser maps unique violations to 409s.
func (repository) insertUser(ctx context.Context, db sqlc.DBTX, p sqlc.InsertUserParams) error {
	err := sqlc.New(db).InsertUser(ctx, p)
	if c, ok := database.IsUniqueViolation(err); ok {
		if strings.Contains(c, "phone") {
			return apperr.Conflict("phone_taken", "An account with this phone number already exists.")
		}
		return apperr.Conflict("email_taken", "An account with this email already exists.")
	}
	return err
}

// syncPermissions upserts the code catalog into the permissions table (FK target of role_permissions).
func (repository) syncPermissions(ctx context.Context, db sqlc.DBTX) error {
	p := sqlc.UpsertPermissionsParams{}
	for _, d := range rbac.Catalog {
		p.Codes = append(p.Codes, string(d.Code))
		p.Modules = append(p.Modules, d.Module)
		p.Descriptions = append(p.Descriptions, d.Description)
		p.Deprecated = append(p.Deprecated, d.Deprecated)
	}
	return sqlc.New(db).UpsertPermissions(ctx, p)
}

func notFound(err error, entity string) error {
	if database.IsNoRows(err) {
		return apperr.NotFound(entity)
	}
	return err
}
