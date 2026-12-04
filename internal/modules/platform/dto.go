package platform

import "github.com/haroon218/school-management-system-backend/internal/core/auth"

// SignupRequest is POST /public/signup.
type SignupRequest struct {
	SchoolName string  `json:"school_name" validate:"required,min=2,max=120"`
	Slug       string  `json:"slug" validate:"required,min=3,max=40"`
	OwnerName  string  `json:"owner_name" validate:"required,min=2,max=120"`
	Email      string  `json:"email" validate:"required,email,max=254"`
	Phone      *string `json:"phone" validate:"omitempty,e164"`
	Password   string  `json:"password" validate:"required,min=8,max=128"`
	Country    string  `json:"country" validate:"required,iso3166_1_alpha2"`
	Currency   string  `json:"currency" validate:"required,iso4217"`
	Timezone   string  `json:"timezone" validate:"required,timezone"`
	Locale     string  `json:"locale" validate:"omitempty,bcp47_language_tag"`
	PlanCode   string  `json:"plan_code" validate:"omitempty,oneof=trial starter growth"`
}

// SignupResponse is the session for the new owner plus the school created.
type SignupResponse struct {
	auth.TokenResponse
	Tenant TenantRef `json:"tenant"`
}

// TenantRef identifies the new school.
type TenantRef struct {
	ID   string `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// SlugAvailability is GET /public/slug-available.
type SlugAvailability struct {
	Slug      string `json:"slug"`
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"` // invalid | reserved | taken
}
