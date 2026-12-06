package platform

import (
	"time"

	"github.com/google/uuid"
)

// TenantFilter is GET /platform/tenants?q=&status=&plan=.
type TenantFilter struct {
	Q      string
	Status string
	Plan   string
}

// Money is an amount in minor units of a currency.
type Money struct {
	AmountMinor int64  `json:"amount_minor"`
	Currency    string `json:"currency"`
}

// PlanRef names a plan.
type PlanRef struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

// Usage is what a school has in the product right now.
type Usage struct {
	Students int64 `json:"students"`
	Staff    int64 `json:"staff"`
	Branches int64 `json:"branches"`
	Users    int64 `json:"users"`
}

// TenantSummary is a row of the console's tenant table.
type TenantSummary struct {
	ID                 uuid.UUID  `json:"id"`
	Slug               string     `json:"slug"`
	Name               string     `json:"name"`
	Status             string     `json:"status"`
	Country            string     `json:"country"`
	Currency           string     `json:"currency"`
	Plan               PlanRef    `json:"plan"`
	BillingCycle       string     `json:"billing_cycle"`
	SubscriptionStatus string     `json:"subscription_status"`
	CurrentPeriodEnd   *string    `json:"current_period_end"`
	TrialEndsAt        *time.Time `json:"trial_ends_at"`
	MRR                Money      `json:"mrr"`
	Usage              Usage      `json:"usage"`
	LastActiveAt       *time.Time `json:"last_active_at"`
	CreatedAt          time.Time  `json:"created_at"`
}

// StatusEvent is one move in a school's lifecycle.
type StatusEvent struct {
	ID     uuid.UUID `json:"id"`
	From   *string   `json:"from_status"`
	To     string    `json:"to_status"`
	Reason *string   `json:"reason"`
	By     *string   `json:"changed_by"`
	At     time.Time `json:"created_at"`
}

// TenantDetail is GET /platform/tenants/{id}.
type TenantDetail struct {
	TenantSummary
	History      []StatusEvent `json:"history"`
	NextStatuses []string      `json:"next_statuses"`
	// Modules is every product module with whether the school can use it, and why (5.8, D084).
	Modules []ModuleState `json:"modules"`
	// Impersonations are the latest support sessions in the school (5.10, D086).
	Impersonations []ImpersonationEvent `json:"impersonations"`
}

// ModuleState is one product module for one school.
type ModuleState struct {
	Code    string `json:"code"`
	Name    string `json:"name"`
	Core    bool   `json:"core"`
	InPlan  bool   `json:"in_plan"`
	Enabled bool   `json:"enabled"`
	// Override is the console's per-school switch, or null when the plan decides.
	Override *ModuleOverride `json:"override"`
}

// ModuleOverride is a per-school switch set from the console.
type ModuleOverride struct {
	Enabled bool      `json:"enabled"`
	Reason  *string   `json:"reason"`
	By      *string   `json:"set_by"`
	At      time.Time `json:"updated_at"`
}

// ModuleRequest is PUT /platform/tenants/{id}/modules/{code}: enabled true/false overrides the plan,
// null hands the module back to the plan.
type ModuleRequest struct {
	Enabled *bool  `json:"enabled"`
	Reason  string `json:"reason" validate:"max=500"`
}

// StatusRequest is POST /platform/tenants/{id}/status.
type StatusRequest struct {
	Status string `json:"status" validate:"required,oneof=trial active past_due suspended cancelled"`
	Reason string `json:"reason" validate:"max=500"`
}

// PlanRequest is PUT /platform/tenants/{id}/plan.
type PlanRequest struct {
	PlanCode     string `json:"plan_code" validate:"required,max=40"`
	BillingCycle string `json:"billing_cycle" validate:"required,oneof=monthly yearly"`
}

// Plan is a subscription plan.
type Plan struct {
	Code              string `json:"code"`
	Name              string `json:"name"`
	PriceMonthlyMinor int64  `json:"price_monthly_minor"`
	PriceYearlyMinor  int64  `json:"price_yearly_minor"`
	Currency          string `json:"currency"`
	Public            bool   `json:"is_public"`
}

// PlanCount is how many live schools are on a plan.
type PlanCount struct {
	Code    string `json:"code"`
	Name    string `json:"name"`
	Tenants int    `json:"tenants"`
}

// MonthCount is sign-ups in a calendar month (YYYY-MM).
type MonthCount struct {
	Month string `json:"month"`
	Count int    `json:"count"`
}

// TrialEnding is a trial school whose trial ends soon.
type TrialEnding struct {
	ID           uuid.UUID  `json:"id"`
	Slug         string     `json:"slug"`
	Name         string     `json:"name"`
	TrialEndsAt  time.Time  `json:"trial_ends_at"`
	Students     int64      `json:"students"`
	LastActiveAt *time.Time `json:"last_active_at"`
}

// Churn is the last window's cancellations among paying schools, and trial conversions.
type Churn struct {
	WindowDays    int     `json:"window_days"`
	PayingAtStart int     `json:"paying_at_start"`
	Cancelled     int     `json:"cancelled"`
	RatePct       float64 `json:"rate_pct"`
	Conversions   int     `json:"conversions"`
}

// Analytics is GET /platform/analytics.
type Analytics struct {
	AsOf         time.Time      `json:"as_of"`
	Total        int            `json:"total"`
	Live         int            `json:"live"`
	Paying       int            `json:"paying"`
	Students     int64          `json:"students"`
	ByStatus     map[string]int `json:"by_status"`
	ByPlan       []PlanCount    `json:"by_plan"`
	MRR          []Money        `json:"mrr"`
	ARR          []Money        `json:"arr"`
	Signups      []MonthCount   `json:"signups"`
	Churn        Churn          `json:"churn"`
	TrialsEnding []TrialEnding  `json:"trials_ending"`
}
