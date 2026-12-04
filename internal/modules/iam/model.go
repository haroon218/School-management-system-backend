// Package iam implements M01 Identity & Access: login, sessions, password reset, /me,
// and the tenant-owner bootstrap used by sign-up.
package iam

import (
	"time"

	"github.com/google/uuid"
)

// User statuses.
const (
	UserActive   = "active"
	UserLocked   = "locked"
	UserDisabled = "disabled"
)

// Auth-token purposes (auth_tokens.purpose).
const purposePasswordReset = "password_reset"

// Security parameters.
const (
	maxLoginAttempts = 10
	lockDuration     = 15 * time.Minute
	resetTokenTTL    = time.Hour
)

// User is a global login identity (field order mirrors the sqlc rows so they convert directly).
type User struct {
	ID               uuid.UUID
	Email            *string
	Phone            *string
	PasswordHash     *string
	FullName         string
	AvatarFileID     *uuid.UUID
	Status           string
	FailedLoginCount int32
	LockedUntil      *time.Time
}

// Membership is a user's active link to a tenant.
type Membership struct {
	ID       uuid.UUID
	TenantID uuid.UUID
	UserType string
	Slug     string
	Name     string
}

// OwnerInput creates the first (owner) user of a new tenant. Called inside the sign-up transaction.
type OwnerInput struct {
	TenantID uuid.UUID
	FullName string
	Email    string
	Phone    *string
	Password string
}

// refreshToken is a stored refresh token (hash only).
type refreshToken struct {
	ID        uuid.UUID
	UserID    uuid.UUID
	TenantID  *uuid.UUID
	FamilyID  uuid.UUID
	ExpiresAt time.Time
	RevokedAt *time.Time
}
