package iam

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/core/mailer"
	"github.com/haroon218/school-management-system-backend/internal/core/rbac"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

const inviteTTL = 7 * 24 * time.Hour

const purposeInvite = "invite"

// MemberFilter filters the users list.
type MemberFilter struct {
	Q        string
	Status   string
	UserType string
	RoleID   *uuid.UUID
}

// ListMembers lists the school's users (branch-scoped admins see members with a role in their branches).
func (s *Service) ListMembers(ctx context.Context, p *auth.Principal, f MemberFilter, page httpx.PageParams) ([]MemberResponse, httpx.ListMeta, error) {
	arg := sqlc.ListMembersParams{TenantID: p.TenantID, RoleID: f.RoleID, Lim: int32(page.Limit + 1)} //nolint:gosec // limit ≤ 100
	if f.Q != "" {
		q := escapeLike(strings.TrimSpace(f.Q))
		arg.Q = &q
	}
	if f.Status != "" {
		arg.Status = &f.Status
	}
	if f.UserType != "" {
		arg.UserType = &f.UserType
	}
	if len(p.BranchIDs) > 0 {
		arg.BranchIds = p.BranchIDs
	}
	if page.Cursor != nil {
		arg.CursorTs, arg.CursorID = &page.Cursor.T, &page.Cursor.ID
	}
	var out []MemberResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		rows, err := q.ListMembers(ctx, arg)
		if err != nil {
			return err
		}
		out = make([]MemberResponse, len(rows))
		for i, r := range rows {
			out[i] = MemberResponse{ID: r.ID, UserID: r.UserID, FullName: r.FullName, Email: r.Email, Phone: r.Phone,
				UserType: r.UserType, Status: r.Status, JoinedAt: r.JoinedAt, LastLoginAt: r.LastLoginAt, CreatedAt: r.CreatedAt}
		}
		return attachRoles(ctx, q, p.TenantID, out)
	})
	if err != nil {
		return nil, httpx.ListMeta{}, err
	}
	meta := httpx.ListMeta{Limit: page.Limit}
	if len(out) > page.Limit {
		out = out[:page.Limit]
		last := out[len(out)-1]
		meta.HasMore, meta.NextCursor = true, httpx.Cursor{T: last.CreatedAt, ID: last.ID}.Encode()
	}
	return out, meta, nil
}

// GetMember returns one member.
func (s *Service) GetMember(ctx context.Context, p *auth.Principal, id uuid.UUID) (MemberResponse, error) {
	var m MemberResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		m, err = loadMember(ctx, sqlc.New(tx), p, id)
		return err
	})
	return m, err
}

func loadMember(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (MemberResponse, error) {
	r, err := q.GetMember(ctx, sqlc.GetMemberParams{TenantID: p.TenantID, ID: id})
	if err != nil {
		return MemberResponse{}, notFound(err, "User")
	}
	m := []MemberResponse{{ID: r.ID, UserID: r.UserID, FullName: r.FullName, Email: r.Email, Phone: r.Phone,
		UserType: r.UserType, Status: r.Status, JoinedAt: r.JoinedAt, LastLoginAt: r.LastLoginAt, CreatedAt: r.CreatedAt}}
	if err := attachRoles(ctx, q, p.TenantID, m); err != nil {
		return MemberResponse{}, err
	}
	// Branch-scoped admins only see members who have a role in one of their branches.
	if len(p.BranchIDs) > 0 && !visibleTo(p, m[0].Roles) {
		return MemberResponse{}, apperr.NotFound("User")
	}
	return m[0], nil
}

func visibleTo(p *auth.Principal, roles []MemberRole) bool {
	for _, r := range roles {
		if r.BranchID != nil && p.CanAccessBranch(*r.BranchID) {
			return true
		}
	}
	return false
}

func attachRoles(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, ms []MemberResponse) error {
	if len(ms) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(ms))
	idx := make(map[uuid.UUID]int, len(ms))
	for i, m := range ms {
		ids[i], idx[m.ID] = m.ID, i
		ms[i].Roles = []MemberRole{}
	}
	rows, err := q.ListMemberRoles(ctx, sqlc.ListMemberRolesParams{TenantID: tenantID, MembershipIds: ids})
	if err != nil {
		return err
	}
	for _, r := range rows {
		mr := MemberRole{RoleID: r.RoleID, Name: r.Name, Code: r.Code, BranchID: r.BranchID}
		if r.BranchID != nil {
			name := r.BranchName
			mr.BranchName = &name
		}
		i := idx[r.MembershipID]
		ms[i].Roles = append(ms[i].Roles, mr)
	}
	return nil
}

// InviteInput invites a person (new or existing account) to the school.
type InviteInput struct {
	FullName string
	Email    string
	Phone    *string
	UserType string
	Roles    []Assignment
}

// Invite creates (or reuses) the user, an invited membership with roles, and emails a 7-day link.
func (s *Service) Invite(ctx context.Context, p *auth.Principal, in InviteInput, m audit.Meta) (MemberResponse, error) {
	email := normaliseLogin(in.Email)
	var (
		member   MemberResponse
		rawToken string
		existing bool
		school   string
	)
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		roles, _, err := validateAssignments(ctx, q, p, in.Roles)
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
			if mb, err := q.GetMembershipByUser(ctx, sqlc.GetMembershipByUserParams{TenantID: p.TenantID, UserID: u.ID}); err == nil {
				if mb.Status == "invited" {
					return apperr.Conflict("already_invited", "This person already has a pending invite. Resend it instead.")
				}
				return apperr.Conflict("already_member", "This person is already a member of your school.")
			} else if !database.IsNoRows(err) {
				return err
			}
		case apperr.As(err).Kind == apperr.KindNotFound:
			if err := s.repo.insertUser(ctx, tx, sqlc.InsertUserParams{
				ID: userID, Email: &email, Phone: in.Phone, FullName: strings.TrimSpace(in.FullName),
			}); err != nil {
				return err
			}
		default:
			return err
		}

		membershipID := uuid.Must(uuid.NewV7())
		if err := q.InsertInvitedMembership(ctx, sqlc.InsertInvitedMembershipParams{
			ID: membershipID, TenantID: p.TenantID, UserID: userID, UserType: in.UserType, InvitedBy: &p.UserID,
		}); err != nil {
			return err
		}
		if err := insertAssignments(ctx, q, p.TenantID, membershipID, roles); err != nil {
			return err
		}
		if rawToken, err = s.newInviteToken(ctx, q, userID, p.TenantID); err != nil {
			return err
		}
		t, err := q.GetTenantSummary(ctx, p.TenantID)
		if err != nil {
			return err
		}
		school = t.Name
		if member, err = loadMember(ctx, q, &auth.Principal{TenantID: p.TenantID}, membershipID); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{
			TenantID: p.TenantID, ActorID: &p.UserID, Action: "iam.user.invite", EntityType: "membership", EntityID: &membershipID,
			After: map[string]any{"email": email, "user_type": in.UserType, "roles": member.Roles, "existing_account": existing},
		}, m)
	})
	if err != nil {
		return MemberResponse{}, err
	}
	s.sendInvite(ctx, email, member.FullName, school, rawToken, existing)
	return member, nil
}

// ResendInvite issues a fresh link (older links stop working).
func (s *Service) ResendInvite(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	var (
		member MemberResponse
		raw    string
		school string
		hasPw  bool
	)
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		var err error
		if member, err = s.manageable(ctx, q, p, id); err != nil {
			return err
		}
		if member.Status != "invited" {
			return apperr.Rule("not_invited", "This person has already joined.")
		}
		if err := q.ExpireInviteTokens(ctx, sqlc.ExpireInviteTokensParams{UserID: member.UserID, TenantID: p.TenantID.String()}); err != nil {
			return err
		}
		if raw, err = s.newInviteToken(ctx, q, member.UserID, p.TenantID); err != nil {
			return err
		}
		u, err := s.repo.userByID(ctx, tx, member.UserID)
		if err != nil {
			return err
		}
		hasPw = u.PasswordHash != nil
		t, err := q.GetTenantSummary(ctx, p.TenantID)
		if err != nil {
			return err
		}
		school = t.Name
		return audit.Write(ctx, tx, audit.Entry{TenantID: p.TenantID, ActorID: &p.UserID, Action: "iam.user.invite_resend",
			EntityType: "membership", EntityID: &id}, m)
	})
	if err != nil {
		return err
	}
	if member.Email != nil {
		s.sendInvite(ctx, *member.Email, member.FullName, school, raw, hasPw)
	}
	return nil
}

// CancelInvite removes a pending invite (the account itself is kept; it may belong to other schools).
func (s *Service) CancelInvite(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		member, err := s.manageable(ctx, q, p, id)
		if err != nil {
			return err
		}
		if member.Status != "invited" {
			return apperr.Rule("not_invited", "This person has already joined. Suspend them instead.")
		}
		if err := q.ExpireInviteTokens(ctx, sqlc.ExpireInviteTokensParams{UserID: member.UserID, TenantID: p.TenantID.String()}); err != nil {
			return err
		}
		if _, err := q.DeleteInvitedMembership(ctx, sqlc.DeleteInvitedMembershipParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{TenantID: p.TenantID, ActorID: &p.UserID, Action: "iam.user.invite_cancel",
			EntityType: "membership", EntityID: &id, Before: member}, m)
	})
}

// SetMemberRoles replaces a member's role assignments.
func (s *Service) SetMemberRoles(ctx context.Context, p *auth.Principal, id uuid.UUID, as []Assignment, m audit.Meta) (MemberResponse, error) {
	var after MemberResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		before, err := s.manageable(ctx, q, p, id)
		if err != nil {
			return err
		}
		roles, codes, err := validateAssignments(ctx, q, p, as)
		if err != nil {
			return err
		}
		if hasOwnerRole(before.Roles) && !hasCode(roles, codes, rbac.RoleOwner) && before.Status == "active" {
			if err := s.ensureAnotherOwner(ctx, q, p.TenantID, id); err != nil {
				return err
			}
		}
		if err := q.DeleteMemberRoles(ctx, sqlc.DeleteMemberRolesParams{TenantID: p.TenantID, MembershipID: id}); err != nil {
			return err
		}
		if err := insertAssignments(ctx, q, p.TenantID, id, roles); err != nil {
			return err
		}
		if after, err = loadMember(ctx, q, &auth.Principal{TenantID: p.TenantID}, id); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{TenantID: p.TenantID, ActorID: &p.UserID, Action: "iam.user.roles_change",
			EntityType: "membership", EntityID: &id, Before: before.Roles, After: after.Roles}, m)
	})
	return after, err
}

// SetMemberStatus suspends or reactivates a member. Suspension ends their sessions in this school.
func (s *Service) SetMemberStatus(ctx context.Context, p *auth.Principal, id uuid.UUID, status string, m audit.Meta) (MemberResponse, error) {
	var after MemberResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		before, err := s.manageable(ctx, q, p, id)
		if err != nil {
			return err
		}
		if before.UserID == p.UserID {
			return apperr.Rule("cannot_change_self", "You can't change your own status.")
		}
		if before.Status == "invited" {
			return apperr.Rule("not_joined", "This person hasn't joined yet. Cancel the invite instead.")
		}
		if before.Status == status {
			after = before
			return nil
		}
		if status == "suspended" && hasOwnerRole(before.Roles) {
			if err := s.ensureAnotherOwner(ctx, q, p.TenantID, id); err != nil {
				return err
			}
		}
		if _, err := q.UpdateMembershipStatus(ctx, sqlc.UpdateMembershipStatusParams{Status: status, TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		if status == "suspended" {
			if err := q.RevokeUserTenantRefreshTokens(ctx, sqlc.RevokeUserTenantRefreshTokensParams{UserID: before.UserID, TenantID: &p.TenantID}); err != nil {
				return err
			}
		}
		if after, err = loadMember(ctx, q, &auth.Principal{TenantID: p.TenantID}, id); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{TenantID: p.TenantID, ActorID: &p.UserID, Action: "iam.user." + statusAction(status),
			EntityType: "membership", EntityID: &id, Before: map[string]string{"status": before.Status},
			After: map[string]string{"status": status}}, m)
	})
	return after, err
}

func statusAction(status string) string {
	if status == "suspended" {
		return "suspend"
	}
	return "reactivate"
}

// manageable loads a member the actor is allowed to change.
func (s *Service) manageable(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (MemberResponse, error) {
	mb, err := loadMember(ctx, q, p, id)
	if err != nil {
		return MemberResponse{}, err
	}
	current := make([]sqlc.ListMemberRolesRow, len(mb.Roles))
	for i, r := range mb.Roles {
		current[i] = sqlc.ListMemberRolesRow{MembershipID: id, RoleID: r.RoleID, BranchID: r.BranchID}
	}
	if err := ensureCanManage(ctx, q, p, current); err != nil {
		return MemberResponse{}, err
	}
	return mb, nil
}

func (s *Service) ensureAnotherOwner(ctx context.Context, q *sqlc.Queries, tenantID, excludeMembership uuid.UUID) error {
	n, err := q.CountActiveOwners(ctx, sqlc.CountActiveOwnersParams{TenantID: tenantID, ExcludeID: &excludeMembership})
	if err != nil {
		return err
	}
	if n == 0 {
		return errLastOwner
	}
	return nil
}

func hasOwnerRole(rs []MemberRole) bool {
	for _, r := range rs {
		if r.Code == rbac.RoleOwner {
			return true
		}
	}
	return false
}

func hasCode(as []Assignment, codes map[uuid.UUID]string, code string) bool {
	for _, a := range as {
		if codes[a.RoleID] == code {
			return true
		}
	}
	return false
}

func insertAssignments(ctx context.Context, q *sqlc.Queries, tenantID, membershipID uuid.UUID, as []Assignment) error {
	for _, a := range as {
		if err := q.InsertUserRole(ctx, sqlc.InsertUserRoleParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, MembershipID: membershipID, RoleID: a.RoleID, BranchID: a.BranchID,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) newInviteToken(ctx context.Context, q *sqlc.Queries, userID, tenantID uuid.UUID) (string, error) {
	raw, hash := newOpaqueToken()
	meta, _ := json.Marshal(map[string]string{"tenant_id": tenantID.String()})
	err := q.InsertAuthToken(ctx, sqlc.InsertAuthTokenParams{
		ID: uuid.Must(uuid.NewV7()), UserID: userID, Purpose: purposeInvite, TokenHash: hash, Meta: meta,
		ExpiresAt: s.clock.Now().Add(inviteTTL),
	})
	return raw, err
}

// sendInvite emails the link. Failures are logged, not returned: the invite exists and can be resent.
func (s *Service) sendInvite(ctx context.Context, email, name, school, token string, existingAccount bool) {
	link := fmt.Sprintf("%s/accept-invite?token=%s", strings.TrimRight(s.appBaseURL, "/"), token)
	action := "set your password and join"
	if existingAccount {
		action = "join with your existing account"
	}
	err := s.mail.Send(ctx, mailer.Message{
		To:      email,
		Subject: "You're invited to " + school,
		Text: fmt.Sprintf("Hi %s,\n\n%s has invited you to Campus OS. Open this link to %s (valid for 7 days):\n%s\n",
			name, school, action, link),
	})
	if err != nil {
		s.log.ErrorContext(ctx, "send invite email", "err", err)
	}
}
