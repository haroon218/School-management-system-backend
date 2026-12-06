package school

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/clock"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/features"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Usage keys, in the order the subscription page shows them.
var usageKeys = []string{"students", "branches", "storage_mb", "sms_credits"}

// UsageMeter is one plan limit and how much of it the school uses. Limit -1 = unlimited.
type UsageMeter struct {
	Key   string `json:"key"`
	Used  int64  `json:"used"`
	Limit int64  `json:"limit"`
}

// PlanOffer is a public plan to compare against.
type PlanOffer struct {
	Code              string           `json:"code"`
	Name              string           `json:"name"`
	PriceMonthlyMinor int64            `json:"price_monthly_minor"`
	PriceYearlyMinor  int64            `json:"price_yearly_minor"`
	Currency          string           `json:"currency"`
	Limits            map[string]int64 `json:"limits"`
	Features          []string         `json:"features"`
}

// SubscriptionResponse is GET /school/subscription.
type SubscriptionResponse struct {
	Status             string       `json:"status"`
	TrialEndsAt        *time.Time   `json:"trial_ends_at"`
	Plan               PlanOffer    `json:"plan"`
	BillingCycle       string       `json:"billing_cycle"`
	SubscriptionStatus string       `json:"subscription_status"`
	CurrentPeriodEnd   *string      `json:"current_period_end"`
	Usage              []UsageMeter `json:"usage"`
	Staff              int64        `json:"staff"`
	Plans              []PlanOffer  `json:"plans"`
	// Modules is every product module: whether the plan includes it and whether the school can use it
	// (an enabled module outside the plan is an add-on switched on by Campus OS; D084).
	Modules []SchoolModule `json:"modules"`
}

// SchoolModule is one product module for this school.
type SchoolModule struct {
	Code    string `json:"code"`
	Name    string `json:"name"`
	Core    bool   `json:"core"`
	InPlan  bool   `json:"in_plan"`
	Enabled bool   `json:"enabled"`
}

// limits reads a plan's limits jsonb (missing keys = unlimited).
func limits(raw []byte) map[string]int64 {
	out := map[string]int64{}
	_ = json.Unmarshal(raw, &out)
	for _, k := range usageKeys {
		if _, ok := out[k]; !ok {
			out[k] = -1
		}
	}
	return out
}

// mbUp is bytes in megabytes, rounded up.
func mbUp(b int64) int64 { return (b + 1<<20 - 1) >> 20 }

// Subscription is the school's plan, billing and usage against the plan's limits (5.7), plus the public plans.
// SMS credits count this calendar month in the school's time zone.
func (s *Service) Subscription(ctx context.Context, p *auth.Principal) (SubscriptionResponse, error) {
	var out SubscriptionResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		sub, err := q.SchoolSubscription(ctx, p.TenantID)
		if err != nil {
			return err
		}
		today := clock.DateIn(s.clock.Now(), sub.Timezone)
		loc, err := time.LoadLocation(sub.Timezone)
		if err != nil {
			loc = time.UTC
		}
		monthStart := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, loc)
		use, err := q.SchoolUsage(ctx, sqlc.SchoolUsageParams{TenantID: p.TenantID, MonthStart: monthStart})
		if err != nil {
			return err
		}
		plans, err := q.SchoolPublicPlans(ctx)
		if err != nil {
			return err
		}
		lim := limits(sub.PlanLimits)
		used := map[string]int64{
			"students": use.Students, "branches": use.Branches,
			"storage_mb": mbUp(use.StorageBytes), "sms_credits": use.SmsThisMonth,
		}
		out = SubscriptionResponse{
			Status: sub.Status, TrialEndsAt: sub.TrialEndsAt, BillingCycle: sub.BillingCycle,
			SubscriptionStatus: sub.SubscriptionStatus, Staff: use.Staff,
			Plan: PlanOffer{Code: sub.PlanCode, Name: sub.PlanName, PriceMonthlyMinor: sub.PriceMonthlyMinor,
				PriceYearlyMinor: sub.PriceYearlyMinor, Currency: sub.PlanCurrency, Limits: lim, Features: sub.PlanFeatures},
			Usage: make([]UsageMeter, len(usageKeys)), Plans: make([]PlanOffer, len(plans)),
		}
		if sub.CurrentPeriodEnd.Valid {
			d := sub.CurrentPeriodEnd.Time.Format(time.DateOnly)
			out.CurrentPeriodEnd = &d
		}
		for i, k := range usageKeys {
			out.Usage[i] = UsageMeter{Key: k, Used: used[k], Limit: lim[k]}
		}
		on, err := features.Load(ctx, q, p.TenantID)
		if err != nil {
			return err
		}
		out.Modules = make([]SchoolModule, len(features.Modules))
		for i, m := range features.Modules {
			out.Modules[i] = SchoolModule{Code: m.Code, Name: m.Name, Core: m.Core,
				InPlan: m.Core || features.InPlan(sub.PlanFeatures, m.Code), Enabled: on[m.Code]}
		}
		for i, pl := range plans {
			out.Plans[i] = PlanOffer{Code: pl.Code, Name: pl.Name, PriceMonthlyMinor: pl.PriceMonthlyMinor,
				PriceYearlyMinor: pl.PriceYearlyMinor, Currency: pl.Currency, Limits: limits(pl.Limits), Features: pl.Features}
		}
		return nil
	})
	return out, err
}
