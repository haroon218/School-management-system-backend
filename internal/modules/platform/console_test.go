package platform

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

func TestMonthlyMinor(t *testing.T) {
	if got := monthlyMinor("monthly", 4900, 49000); got != 4900 {
		t.Fatalf("monthly: %d", got)
	}
	if got := monthlyMinor("yearly", 4900, 49000); got != 4083 { // 4083.33
		t.Fatalf("yearly: %d", got)
	}
	if got := monthlyMinor("yearly", 0, 18); got != 2 { // 1.5 rounds half up
		t.Fatalf("half up: %d", got)
	}
}

func TestAnalyse(t *testing.T) {
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	soon := now.Add(3 * 24 * time.Hour)
	later := now.Add(40 * 24 * time.Hour)
	a, b, c, d := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	usd := func(n int64) Money { return Money{AmountMinor: n, Currency: "USD"} }
	all := []TenantSummary{
		{ID: a, Status: "active", Plan: PlanRef{Code: "growth"}, MRR: usd(14900), CreatedAt: now.AddDate(0, -2, 0), Usage: Usage{Students: 300}},
		{ID: b, Status: "past_due", Plan: PlanRef{Code: "starter"}, MRR: Money{AmountMinor: 900000, Currency: "PKR"}, CreatedAt: now.AddDate(-2, 0, 0)},
		{ID: c, Status: "trial", Plan: PlanRef{Code: "trial"}, TrialEndsAt: &soon, CreatedAt: now, Usage: Usage{Students: 20}},
		{ID: d, Status: "trial", Plan: PlanRef{Code: "trial"}, TrialEndsAt: &later, CreatedAt: now},
		{ID: uuid.New(), Status: "cancelled", Plan: PlanRef{Code: "starter"}, CreatedAt: now.AddDate(0, -1, 0), Usage: Usage{Students: 99}},
	}
	paying := uuid.New()
	before := []sqlc.PlatformStatusAsOfRow{{TenantID: a, ToStatus: "active"}, {TenantID: b, ToStatus: "active"}, {TenantID: paying, ToStatus: "active"}, {TenantID: c, ToStatus: "trial"}}
	trial := "trial"
	events := []sqlc.PlatformEventsSinceRow{
		{TenantID: paying, ToStatus: "cancelled"},
		{TenantID: c, ToStatus: "cancelled"}, // was a trial: not churn
		{TenantID: a, FromStatus: &trial, ToStatus: "active"},
	}
	got := analyse(now, all, before, events)
	if got.Total != 5 || got.Live != 4 || got.Paying != 2 || got.Students != 320 {
		t.Fatalf("counts: %+v", got)
	}
	if len(got.MRR) != 2 || got.MRR[0] != (Money{AmountMinor: 900000, Currency: "PKR"}) || got.ARR[1] != usd(14900*12) {
		t.Fatalf("mrr: %+v / %+v", got.MRR, got.ARR)
	}
	if len(got.ByPlan) != 3 || got.ByPlan[0].Code != "trial" || got.ByPlan[0].Tenants != 2 {
		t.Fatalf("plans: %+v", got.ByPlan)
	}
	if len(got.TrialsEnding) != 1 || got.TrialsEnding[0].ID != c {
		t.Fatalf("trials: %+v", got.TrialsEnding)
	}
	if got.Signups[0].Month != "2026-01" || got.Signups[11].Month != "2026-12" || got.Signups[11].Count != 2 || got.Signups[9].Count != 1 || got.Signups[10].Count != 1 {
		t.Fatalf("signups: %+v", got.Signups)
	}
	if got.Churn.PayingAtStart != 3 || got.Churn.Cancelled != 1 || got.Churn.RatePct != 33.3 || got.Churn.Conversions != 1 {
		t.Fatalf("churn: %+v", got.Churn)
	}
}
