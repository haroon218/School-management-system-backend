package iam

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

var (
	errInvalidInvite  = apperr.Rule("invalid_invite", "This invite link is invalid, expired or was cancelled.")
	errPasswordNeeded = apperr.Validation([]apperr.FieldError{{Field: "password", Code: "required", Message: "choose a password"}})
)

type inviteMeta struct {
	TenantID uuid.UUID `json:"tenant_id"`
}

// PreviewInvite describes a pending invite (school, person, whether a password must be set).
func (s *Service) PreviewInvite(ctx context.Context, token string) (InvitePreview, error) {
	row, err := sqlc.New(s.db).GetInviteToken(ctx, hashToken(token))
	if database.IsNoRows(err) {
		return InvitePreview{}, errInvalidInvite
	} else if err != nil {
		return InvitePreview{}, err
	}
	var meta inviteMeta
	if json.Unmarshal(row.Meta, &meta) != nil || meta.TenantID == uuid.Nil {
		return InvitePreview{}, errInvalidInvite
	}
	u, err := s.repo.userByID(ctx, s.db, row.UserID)
	if err != nil {
		return InvitePreview{}, errInvalidInvite
	}
	t, err := sqlc.New(s.db).GetTenantSummary(ctx, meta.TenantID)
	if err != nil {
		return InvitePreview{}, errInvalidInvite
	}
	return InvitePreview{SchoolName: t.Name, SchoolSlug: t.Slug, FullName: u.FullName, Email: u.Email, NeedsPassword: u.PasswordHash == nil}, nil
}

// AcceptInvite activates the membership (setting a password for new accounts) and signs the user in.
func (s *Service) AcceptInvite(ctx context.Context, token, password string, m audit.Meta) (auth.Session, error) {
	var hash *string
	if password != "" {
		h, err := auth.HashPassword(password)
		if err != nil {
			return auth.Session{}, err
		}
		hash = &h
	}
	var userID, tenantID uuid.UUID
	err := database.WithTx(ctx, s.db, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		row, err := q.ConsumeInviteToken(ctx, hashToken(token))
		if database.IsNoRows(err) {
			return errInvalidInvite
		} else if err != nil {
			return err
		}
		var meta inviteMeta
		if json.Unmarshal(row.Meta, &meta) != nil || meta.TenantID == uuid.Nil {
			return errInvalidInvite
		}
		userID, tenantID = row.UserID, meta.TenantID
		u, err := s.repo.userByID(ctx, tx, userID)
		if err != nil {
			return errInvalidInvite
		}
		if u.Status == UserDisabled {
			return errAccountDisabled
		}
		if u.PasswordHash == nil {
			if hash == nil {
				return errPasswordNeeded // rolls back, so the token stays usable
			}
			if err := q.UpdateUserPassword(ctx, sqlc.UpdateUserPasswordParams{PasswordHash: hash, ID: userID}); err != nil {
				return err
			}
		}
		if err := database.SetTenant(ctx, tx, tenantID); err != nil {
			return err
		}
		membershipID, err := q.ActivateInvitedMembership(ctx, sqlc.ActivateInvitedMembershipParams{TenantID: tenantID, UserID: userID})
		if database.IsNoRows(err) {
			return errInvalidInvite
		} else if err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{TenantID: tenantID, ActorID: &userID, Action: "iam.user.invite_accept",
			EntityType: "membership", EntityID: &membershipID}, m)
	})
	if err != nil {
		return auth.Session{}, err
	}
	return s.openSession(ctx, userID, &tenantID, m)
}
