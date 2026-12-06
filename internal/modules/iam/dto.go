package iam

import (
	"time"

	"github.com/google/uuid"
)

type loginRequest struct {
	Login      string `json:"login" validate:"required,max=254"`
	Password   string `json:"password" validate:"required,max=128"`
	TenantSlug string `json:"tenant_slug" validate:"omitempty,max=40"`
}

// refreshRequest is only read from mobile clients (web clients use the cookie).
type refreshRequest struct {
	RefreshToken string `json:"refresh_token" validate:"omitempty,max=200"`
}

type switchTenantRequest struct {
	TenantID     string `json:"tenant_id" validate:"required,uuid"`
	RefreshToken string `json:"refresh_token" validate:"omitempty,max=200"`
}

type forgotPasswordRequest struct {
	Email string `json:"email" validate:"required,email,max=254"`
}

type resetPasswordRequest struct {
	Token    string `json:"token" validate:"required,max=200"`
	Password string `json:"password" validate:"required,min=8,max=128"`
}

// MeResponse mirrors the frontend `Me` model (core/auth/auth.models.ts).
type MeResponse struct {
	ID            uuid.UUID             `json:"id"`
	FullName      string                `json:"full_name"`
	Email         *string               `json:"email"`
	Phone         *string               `json:"phone"`
	AvatarURL     *string               `json:"avatar_url"`
	UserType      string                `json:"user_type"`
	Tenant        *TenantSummary        `json:"tenant"` // null for platform-console sessions
	Tenants       []TenantRef           `json:"tenants"`
	Permissions   []string              `json:"permissions"`
	Branches      []BranchSummary       `json:"branches"`
	AcademicYears []AcademicYearSummary `json:"academic_years"`
	// Impersonation is set when Campus OS support is viewing the school as this user (D086).
	Impersonation *ImpersonationInfo `json:"impersonation"`
}

// ImpersonationInfo describes a read-only support session.
type ImpersonationInfo struct {
	By     string    `json:"by"`
	EndsAt time.Time `json:"ends_at"`
}

// TenantSummary is the active school.
type TenantSummary struct {
	ID       uuid.UUID `json:"id"`
	Slug     string    `json:"slug"`
	Name     string    `json:"name"`
	Currency string    `json:"currency"`
	Locale   string    `json:"locale"`
	Timezone string    `json:"timezone"`
	BrandHue *int      `json:"brand_hue"`
	Status   string    `json:"status"`
	// TrialEndsAt is set while the school is on a trial (and kept after), for the trial banner.
	TrialEndsAt *time.Time `json:"trial_ends_at"`
	// Modules are the product modules the school's plan enables (M00–M24), for hiding the rest (D084).
	Modules []string `json:"modules"`
}

// TenantRef is a school the user can switch to.
type TenantRef struct {
	ID   uuid.UUID `json:"id"`
	Slug string    `json:"slug"`
	Name string    `json:"name"`
}

// BranchSummary is a branch the caller can access.
type BranchSummary struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	Code   string    `json:"code"`
	IsMain bool      `json:"is_main"`
}

// AcademicYearSummary is an academic year of an accessible branch.
type AcademicYearSummary struct {
	ID        uuid.UUID `json:"id"`
	BranchID  uuid.UUID `json:"branch_id"`
	Name      string    `json:"name"`
	Status    string    `json:"status"`
	StartDate string    `json:"start_date"` // YYYY-MM-DD
	EndDate   string    `json:"end_date"`
}
