package students

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// PortalInviter gives a guardian portal access (implemented by IAM, wired in internal/app). It returns the account
// and its status (invited | active) and is safe to call again.
type PortalInviter interface {
	InviteGuardian(ctx context.Context, tenantID, actorID uuid.UUID, fullName, email string, m audit.Meta) (uuid.UUID, string, error)
}

var (
	errGuardianEmail  = apperr.Rule("guardian_email_required", "Add the guardian's email address first; the invite is sent there.")
	errAccountLinked  = apperr.Conflict("account_linked_elsewhere", "This email's account is already linked to another guardian.")
	errNoPortalInvite = apperr.Rule("portal_unavailable", "Portal invites aren't available.")
)

// InviteGuardianPortal emails the guardian a link to the parent portal and links the account to the guardian, so
// they can read notices and messages about their children. Re-sending is allowed until they join.
func (s *Service) InviteGuardianPortal(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (GuardianResponse, error) {
	if s.portal == nil {
		return GuardianResponse{}, errNoPortalInvite
	}
	var g GuardianResponse
	if err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		g, err = loadGuardian(ctx, sqlc.New(tx), p, id)
		return err
	}); err != nil {
		return GuardianResponse{}, err
	}
	if g.Email == nil || *g.Email == "" {
		return GuardianResponse{}, errGuardianEmail
	}
	if g.PortalStatus == "suspended" {
		return GuardianResponse{}, apperr.Rule("membership_suspended", "This guardian's portal access is suspended; reactivate it under Users.")
	}
	userID, status, err := s.portal.InviteGuardian(ctx, p.TenantID, p.UserID, g.FullName, *g.Email, m)
	if err != nil {
		return GuardianResponse{}, err
	}
	var out GuardianResponse
	err = database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		other, err := q.GuardianByUser(ctx, sqlc.GuardianByUserParams{TenantID: p.TenantID, UserID: &userID})
		switch {
		case err == nil && other != id:
			return errAccountLinked
		case err != nil && !database.IsNoRows(err):
			return err
		}
		if err := q.LinkGuardianUser(ctx, sqlc.LinkGuardianUserParams{UserID: &userID, TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		if out, err = loadGuardian(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "students.guardian.portal_invite", "guardian", id, nil, nil,
			map[string]any{"user_id": userID, "status": status}, m)
	})
	return out, err
}
