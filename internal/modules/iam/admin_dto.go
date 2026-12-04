package iam

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// ── Requests ─────────────────────────────────────────────────────────────

type assignmentRequest struct {
	RoleID   string  `json:"role_id" validate:"required,uuid"`
	BranchID *string `json:"branch_id" validate:"omitempty,uuid"`
}

type inviteRequest struct {
	FullName string              `json:"full_name" validate:"required,min=2,max=120"`
	Email    string              `json:"email" validate:"required,email,max=254"`
	Phone    *string             `json:"phone" validate:"omitempty,e164"`
	UserType string              `json:"user_type" validate:"required,oneof=staff guardian student"`
	Roles    []assignmentRequest `json:"roles" validate:"required,min=1,max=20,dive"`
}

type setRolesRequest struct {
	Roles []assignmentRequest `json:"roles" validate:"required,min=1,max=20,dive"`
}

type setStatusRequest struct {
	Status string `json:"status" validate:"required,oneof=active suspended"`
}

type roleRequest struct {
	Name        string   `json:"name" validate:"required,min=2,max=60"`
	Description *string  `json:"description" validate:"omitempty,max=300"`
	Permissions []string `json:"permissions" validate:"max=500,dive,max=80"`
}

type roleUpdateRequest struct {
	Name        *string   `json:"name" validate:"omitempty,min=2,max=60"`
	Description *string   `json:"description" validate:"omitempty,max=300"`
	Permissions *[]string `json:"permissions" validate:"omitempty,max=500,dive,max=80"`
}

type acceptInviteRequest struct {
	Token    string `json:"token" validate:"required,max=200"`
	Password string `json:"password" validate:"omitempty,min=8,max=128"`
}

func (a assignmentRequest) toAssignment() Assignment {
	out := Assignment{RoleID: uuid.MustParse(a.RoleID)}
	if a.BranchID != nil {
		id := uuid.MustParse(*a.BranchID)
		out.BranchID = &id
	}
	return out
}

func toAssignments(rs []assignmentRequest) []Assignment {
	out := make([]Assignment, len(rs))
	for i, r := range rs {
		out[i] = r.toAssignment()
	}
	return out
}

// ── Responses ────────────────────────────────────────────────────────────

// MemberResponse is a user's membership in the current school.
type MemberResponse struct {
	ID          uuid.UUID    `json:"id"` // membership id
	UserID      uuid.UUID    `json:"user_id"`
	FullName    string       `json:"full_name"`
	Email       *string      `json:"email"`
	Phone       *string      `json:"phone"`
	UserType    string       `json:"user_type"`
	Status      string       `json:"status"` // invited | active | suspended
	JoinedAt    *time.Time   `json:"joined_at"`
	LastLoginAt *time.Time   `json:"last_login_at"`
	CreatedAt   time.Time    `json:"created_at"`
	Roles       []MemberRole `json:"roles"`
}

// MemberRole is one role assignment.
type MemberRole struct {
	RoleID     uuid.UUID  `json:"role_id"`
	Name       string     `json:"name"`
	Code       string     `json:"code"`
	BranchID   *uuid.UUID `json:"branch_id"`   // null = all branches
	BranchName *string    `json:"branch_name"` // null = all branches
}

// RoleResponse is a role with its permissions.
type RoleResponse struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Code        string    `json:"code"`
	Description *string   `json:"description"`
	IsSystem    bool      `json:"is_system"`
	Locked      bool      `json:"locked"` // permissions can't be edited (Owner)
	MemberCount int       `json:"member_count"`
	Permissions []string  `json:"permissions"`
}

// PermissionGroup is the catalog grouped by module, for the role editor.
type PermissionGroup struct {
	Module      string           `json:"module"`
	Permissions []PermissionInfo `json:"permissions"`
}

// PermissionInfo describes one permission.
type PermissionInfo struct {
	Code        string `json:"code"`
	Description string `json:"description"`
}

// AuditLogResponse is one audit entry.
type AuditLogResponse struct {
	ID         uuid.UUID       `json:"id"`
	CreatedAt  time.Time       `json:"created_at"`
	ActorID    *uuid.UUID      `json:"actor_id"`
	ActorName  *string         `json:"actor_name"`
	Action     string          `json:"action"`
	EntityType string          `json:"entity_type"`
	EntityID   *uuid.UUID      `json:"entity_id"`
	BranchID   *uuid.UUID      `json:"branch_id"`
	IP         *string         `json:"ip"`
	Before     json.RawMessage `json:"before"`
	After      json.RawMessage `json:"after"`
	RequestID  *string         `json:"request_id"`
}

// InvitePreview is shown on the accept-invite page before the user sets a password.
type InvitePreview struct {
	SchoolName    string  `json:"school_name"`
	SchoolSlug    string  `json:"school_slug"`
	FullName      string  `json:"full_name"`
	Email         *string `json:"email"`
	NeedsPassword bool    `json:"needs_password"` // false for an existing account
}
