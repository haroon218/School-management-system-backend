package iam

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/rbac"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// PortalInvite asks for portal access for a guardian (or student) with the school's system role for that user type.
type PortalInvite struct {
	FullName string
	Email    string
	Phone    *string
	UserType string // guardian | student
}

// PortalAccess is the account a portal invite resolved to.
type PortalAccess struct {
	UserID uuid.UUID
	Status string // invited | active
}

// InvitePortal gives someone portal access with the Parent (or Student) system role. Other modules call it for
// records they own (a guardian), so it doesn't apply the role-escalation check that staff invites do. It is
// idempotent: an active member is returned as is, a pending invite gets a fresh link, otherwise the user (new or
// existing account) is invited. A staff membership is never turned into a portal one.
func (s *Service) InvitePortal(ctx context.Context, tenantID, actorID uuid.UUID, in PortalInvite, m audit.Meta) (PortalAccess, error) {
	email := normaliseLogin(in.Email)
	role := rbac.RoleParent
	if in.UserType == "student" {
		role = rbac.RoleStudent
	}
	var (
		out      PortalAccess
		raw      string
		existing bool
		school   string
		name     = strings.TrimSpace(in.FullName)
	)
	err := database.WithTenantTx(ctx, s.db, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		roleID, err := q.IamSystemRoleID(ctx, sqlc.IamSystemRoleIDParams{TenantID: tenantID, Code: role})
		if err != nil {
			return err
		}
		userID := uuid.Must(uuid.NewV7())
		u, err := s.repo.userByLogin(ctx, tx, email)
		switch {
		case err == nil:
			existing, userID = true, u.ID
			if u.Status == UserDisabled {
				return apperr.Rule("account_disabled", "This person's account is disabled.")
			}
			name = u.FullName
			mb, err := q.GetMembershipByUser(ctx, sqlc.GetMembershipByUserParams{TenantID: tenantID, UserID: u.ID})
			switch {
			case err == nil && mb.Status == "active":
				out = PortalAccess{UserID: u.ID, Status: "active"}
				return nil
			case err == nil && mb.Status == "invited":
				if err := q.ExpireInviteTokens(ctx, sqlc.ExpireInviteTokensParams{UserID: u.ID, TenantID: tenantID.String()}); err != nil {
					return err
				}
				out = PortalAccess{UserID: u.ID, Status: "invited"}
				if raw, err = s.newInviteToken(ctx, q, u.ID, tenantID); err != nil {
					return err
				}
				existing = u.PasswordHash != nil
				return s.schoolName(ctx, q, tenantID, &school)
			case err == nil:
				return apperr.Rule("membership_suspended", "This person's access to your school is suspended.")
			case !database.IsNoRows(err):
				return err
			}
		case apperr.As(err).Kind == apperr.KindNotFound:
			if err := s.repo.insertUser(ctx, tx, sqlc.InsertUserParams{ID: userID, Email: &email, Phone: in.Phone, FullName: name}); err != nil {
				return err
			}
		default:
			return err
		}
		membershipID := uuid.Must(uuid.NewV7())
		if err := q.InsertInvitedMembership(ctx, sqlc.InsertInvitedMembershipParams{
			ID: membershipID, TenantID: tenantID, UserID: userID, UserType: in.UserType, InvitedBy: &actorID,
		}); err != nil {
			return err
		}
		if err := insertAssignments(ctx, q, tenantID, membershipID, []Assignment{{RoleID: roleID}}); err != nil {
			return err
		}
		if raw, err = s.newInviteToken(ctx, q, userID, tenantID); err != nil {
			return err
		}
		out = PortalAccess{UserID: userID, Status: "invited"}
		if err := s.schoolName(ctx, q, tenantID, &school); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{
			TenantID: tenantID, ActorID: &actorID, Action: "iam.user.invite", EntityType: "membership", EntityID: &membershipID,
			After: map[string]any{"email": email, "user_type": in.UserType, "roles": []string{role}, "existing_account": existing},
		}, m)
	})
	if err != nil {
		return PortalAccess{}, err
	}
	if raw != "" {
		s.sendInvite(ctx, email, name, school, raw, existing)
	}
	return out, nil
}

func (s *Service) schoolName(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, out *string) error {
	t, err := q.GetTenantSummary(ctx, tenantID)
	if err != nil {
		return err
	}
	*out = t.Name
	return nil
}
