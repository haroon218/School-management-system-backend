package hr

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

// StaffInviter sends a staff member the usual login invite with one role (implemented by IAM, wired in
// internal/app). It applies IAM's checks for the actor, including that they may grant the role.
type StaffInviter interface {
	InviteStaff(ctx context.Context, p *auth.Principal, in StaffInvite, m audit.Meta) (userID uuid.UUID, status string, err error)
}

// StaffInvite is who to invite and with which role.
type StaffInvite struct {
	FullName string
	Email    string
	Phone    *string
	RoleID   uuid.UUID
	BranchID uuid.UUID
}

type loginRequest struct {
	RoleID string `json:"role_id" validate:"required,uuid"`
}

var (
	errLoginEmail   = apperr.Rule("employee_email_required", "Add the staff member's email address first; the invite is sent there.")
	errHasLogin     = apperr.Conflict("employee_has_login", "This staff member already has a login.")
	errNoStaffLogin = apperr.Rule("login_unavailable", "Staff logins aren't available.")
)

// InviteLogin emails a staff member an invite to sign in, with the given role for their branch, and links the
// new login to their staff record so My day, timetable, leave and payslips work as soon as they accept (D089).
func (s *Service) InviteLogin(ctx context.Context, p *auth.Principal, id uuid.UUID, in loginRequest, m audit.Meta) (EmployeeResponse, error) {
	if s.logins == nil {
		return EmployeeResponse{}, errNoStaffLogin
	}
	roleID, err := uuid.Parse(in.RoleID)
	if err != nil {
		return EmployeeResponse{}, fieldErr("role_id", "uuid", "Choose a role.")
	}
	var e EmployeeResponse
	if err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		e, err = load(ctx, sqlc.New(tx), p, id)
		return err
	}); err != nil {
		return EmployeeResponse{}, err
	}
	switch {
	case e.UserID != nil:
		return EmployeeResponse{}, errHasLogin
	case e.Email == nil || *e.Email == "":
		return EmployeeResponse{}, errLoginEmail
	}
	userID, status, err := s.logins.InviteStaff(ctx, p, StaffInvite{FullName: e.FullName, Email: *e.Email, Phone: e.Phone,
		RoleID: roleID, BranchID: e.BranchID}, m)
	if err != nil {
		return EmployeeResponse{}, err
	}
	var out EmployeeResponse
	err = database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		n, err := q.HRLinkUser(ctx, sqlc.HRLinkUserParams{UserID: &userID, UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: id})
		if err != nil {
			return uniqueErr(err)
		}
		if n == 0 {
			return errHasLogin
		}
		if out, err = load(ctx, q, p, id); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{TenantID: p.TenantID, ActorID: &p.UserID, Action: "hr.employee.invite_login",
			EntityType: "employee", EntityID: &id, BranchID: &e.BranchID,
			After: map[string]any{"user_id": userID, "role_id": roleID, "status": status}}, m)
	})
	return out, err
}
