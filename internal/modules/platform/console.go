package platform

import (
	"context"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/features"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Tenant lifecycle statuses (tenants.status).
const (
	StatusTrial     = "trial"
	StatusActive    = "active"
	StatusPastDue   = "past_due"
	StatusSuspended = "suspended"
	StatusCancelled = "cancelled"
)

// transitions is what the platform console may move a tenant to from each status. "purged" is the
// data-deletion job's alone (not an API move).
var transitions = map[string][]string{
	StatusTrial:     {StatusActive, StatusPastDue, StatusSuspended, StatusCancelled},
	StatusActive:    {StatusPastDue, StatusSuspended, StatusCancelled},
	StatusPastDue:   {StatusActive, StatusSuspended, StatusCancelled},
	StatusSuspended: {StatusActive, StatusCancelled},
	StatusCancelled: {StatusActive},
}

// subscriptionStatus mirrors a tenant status onto its subscription ("" = leave it as it is).
var subscriptionStatus = map[string]string{
	StatusTrial: "trialing", StatusActive: "active", StatusPastDue: "past_due", StatusCancelled: "cancelled",
}

// paying is whether a tenant in this status counts toward MRR.
func paying(status string) bool { return status == StatusActive || status == StatusPastDue }

// live is whether a tenant in this status is using the product (trial or paying).
func live(status string) bool { return status == StatusTrial || paying(status) }

// monthlyMinor is a plan's monthly recurring revenue for a billing cycle (yearly ÷ 12, rounded half up).
func monthlyMinor(cycle string, monthly, yearly int64) int64 {
	if cycle == "yearly" {
		return (yearly + 6) / 12
	}
	return monthly
}

func summarise(r sqlc.PlatformTenantsRow) TenantSummary {
	t := TenantSummary{
		ID: r.ID, Slug: r.Slug, Name: r.Name, Status: r.Status, Country: r.Country, Currency: r.Currency,
		TrialEndsAt: r.TrialEndsAt, CreatedAt: r.CreatedAt,
		Plan:         PlanRef{Code: r.PlanCode, Name: r.PlanName},
		BillingCycle: r.BillingCycle, SubscriptionStatus: r.SubscriptionStatus,
		MRR:   Money{Currency: r.PlanCurrency},
		Usage: Usage{Students: r.Students, Staff: r.Staff, Branches: r.Branches, Users: r.Users},
	}
	if r.CurrentPeriodEnd.Valid {
		d := r.CurrentPeriodEnd.Time.Format(time.DateOnly)
		t.CurrentPeriodEnd = &d
	}
	if r.LastActiveAt.Unix() > 0 {
		la := r.LastActiveAt
		t.LastActiveAt = &la
	}
	if paying(r.Status) {
		t.MRR.AmountMinor = monthlyMinor(r.BillingCycle, r.PriceMonthlyMinor, r.PriceYearlyMinor)
	}
	return t
}

// matches applies the console's list filters.
func (f TenantFilter) matches(t TenantSummary) bool {
	if f.Status != "" && t.Status != f.Status {
		return false
	}
	if f.Plan != "" && t.Plan.Code != f.Plan {
		return false
	}
	if q := strings.ToLower(strings.TrimSpace(f.Q)); q != "" &&
		!strings.Contains(strings.ToLower(t.Name), q) && !strings.Contains(strings.ToLower(t.Slug), q) {
		return false
	}
	return true
}

func (s *Service) tenants(ctx context.Context) ([]TenantSummary, error) {
	rows, err := sqlc.New(s.db).PlatformTenants(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]TenantSummary, len(rows))
	for i, r := range rows {
		out[i] = summarise(r)
	}
	return out, nil
}

// ListTenants is the console's tenant table: every school with plan, MRR and usage, filtered.
func (s *Service) ListTenants(ctx context.Context, f TenantFilter) ([]TenantSummary, error) {
	all, err := s.tenants(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]TenantSummary, 0, len(all))
	for _, t := range all {
		if f.matches(t) {
			out = append(out, t)
		}
	}
	return out, nil
}

// Tenant is one school with its status history and the moves the console can make.
func (s *Service) Tenant(ctx context.Context, id uuid.UUID) (TenantDetail, error) {
	all, err := s.tenants(ctx)
	if err != nil {
		return TenantDetail{}, err
	}
	i := slices.IndexFunc(all, func(t TenantSummary) bool { return t.ID == id })
	if i < 0 {
		return TenantDetail{}, apperr.NotFound("tenant")
	}
	events, err := sqlc.New(s.db).PlatformStatusEvents(ctx, id)
	if err != nil {
		return TenantDetail{}, err
	}
	d := TenantDetail{TenantSummary: all[i], History: make([]StatusEvent, len(events)), NextStatuses: []string{}}
	for j, e := range events {
		d.History[j] = StatusEvent{ID: e.ID, From: e.FromStatus, To: e.ToStatus, Reason: e.Reason, By: e.ChangedByName, At: e.CreatedAt}
	}
	if next, ok := transitions[d.Status]; ok {
		d.NextStatuses = next
	}
	if d.Modules, err = s.modules(ctx, id); err != nil {
		return TenantDetail{}, err
	}
	if d.Impersonations, err = s.impersonations(ctx, id); err != nil {
		return TenantDetail{}, err
	}
	return d, nil
}

// modules is every product module for one school: in its plan, overridden, and the result.
func (s *Service) modules(ctx context.Context, id uuid.UUID) ([]ModuleState, error) {
	var out []ModuleState
	err := database.WithTenantTx(ctx, s.db, id, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		plan, err := q.TenantPlanFeatures(ctx, id)
		if err != nil {
			return err
		}
		rows, err := q.TenantFeatureOverrides(ctx, id)
		if err != nil {
			return err
		}
		over := map[string]*ModuleOverride{}
		flags := map[string]bool{}
		for _, r := range rows {
			over[r.Module] = &ModuleOverride{Enabled: r.Enabled, Reason: r.Reason, By: r.SetByName, At: r.UpdatedAt}
			flags[r.Module] = r.Enabled
		}
		on := features.Effective(plan, flags)
		out = make([]ModuleState, len(features.Modules))
		for i, m := range features.Modules {
			out[i] = ModuleState{Code: m.Code, Name: m.Name, Core: m.Core, InPlan: m.Core || features.InPlan(plan, m.Code),
				Enabled: on[m.Code], Override: over[m.Code]}
		}
		return nil
	})
	return out, err
}

// SetModule switches a module on or off for one school, or (enabled nil) hands it back to the plan.
// Sessions pick the change up when their access token refreshes.
func (s *Service) SetModule(ctx context.Context, p *auth.Principal, id uuid.UUID, code string, req ModuleRequest, m audit.Meta) (TenantDetail, error) {
	mod, ok := features.ByCode(code)
	if !ok {
		return TenantDetail{}, apperr.NotFound("module")
	}
	if mod.Core {
		return TenantDetail{}, apperr.Rule("core_module", mod.Name+" is part of every plan and can't be switched off.")
	}
	reason := strings.TrimSpace(req.Reason)
	var why *string
	if reason != "" {
		why = &reason
	}
	err := database.WithTenantTx(ctx, s.db, id, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		if _, err := q.PlatformTenantStatus(ctx, id); database.IsNoRows(err) {
			return apperr.NotFound("tenant")
		} else if err != nil {
			return err
		}
		after := map[string]any{"module": code, "enabled": req.Enabled, "reason": why}
		if req.Enabled == nil {
			if _, err := q.DeleteTenantFeature(ctx, sqlc.DeleteTenantFeatureParams{TenantID: id, Module: code}); err != nil {
				return err
			}
		} else if err := q.UpsertTenantFeature(ctx, sqlc.UpsertTenantFeatureParams{
			TenantID: id, Module: code, Enabled: *req.Enabled, Reason: why, SetBy: &p.UserID,
		}); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{
			TenantID: id, ActorID: &p.UserID, Action: "platform.tenant.module", EntityType: "tenant", EntityID: &id, After: after,
		}, m)
	})
	if err != nil {
		return TenantDetail{}, err
	}
	return s.Tenant(ctx, id)
}

// ChangeStatus moves a tenant through its lifecycle, records the move and mirrors it on the subscription.
func (s *Service) ChangeStatus(ctx context.Context, p *auth.Principal, id uuid.UUID, req StatusRequest, m audit.Meta) (TenantDetail, error) {
	reason := strings.TrimSpace(req.Reason)
	if (req.Status == StatusSuspended || req.Status == StatusCancelled) && reason == "" {
		return TenantDetail{}, apperr.Validation([]apperr.FieldError{{Field: "reason", Code: "required",
			Message: "Say why the school is being suspended or cancelled."}})
	}
	if err := s.move(ctx, id, req.Status, reason, &p.UserID, m); err != nil {
		return TenantDetail{}, err
	}
	return s.Tenant(ctx, id)
}

// move changes one tenant's status in its own transaction: the allowed-move check, the tenant and
// subscription rows, the history event and the tenant's audit log. by is nil for system moves.
func (s *Service) move(ctx context.Context, id uuid.UUID, to, reason string, by *uuid.UUID, m audit.Meta) error {
	return database.WithTenantTx(ctx, s.db, id, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		from, err := q.PlatformTenantStatus(ctx, id)
		if database.IsNoRows(err) {
			return apperr.NotFound("tenant")
		} else if err != nil {
			return err
		}
		if from == to {
			return apperr.Conflict("no_change", "The school is already "+strings.ReplaceAll(from, "_", " ")+".")
		}
		if !slices.Contains(transitions[from], to) {
			return apperr.Rule("invalid_transition", "A "+strings.ReplaceAll(from, "_", " ")+" school can't be moved to "+strings.ReplaceAll(to, "_", " ")+".")
		}
		if err := q.PlatformSetTenantStatus(ctx, sqlc.PlatformSetTenantStatusParams{ID: id, Status: to}); err != nil {
			return err
		}
		if sub := subscriptionStatus[to]; sub != "" {
			if err := q.PlatformSetSubscriptionStatus(ctx, sqlc.PlatformSetSubscriptionStatusParams{TenantID: id, Status: sub}); err != nil {
				return err
			}
		}
		var why *string
		if reason != "" {
			why = &reason
		}
		if err := q.InsertTenantStatusEvent(ctx, sqlc.InsertTenantStatusEventParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: id, FromStatus: &from, ToStatus: to, Reason: why, ChangedBy: by,
		}); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{
			TenantID: id, ActorID: by, Action: "platform.tenant.status", EntityType: "tenant", EntityID: &id,
			Before: map[string]any{"status": from}, After: map[string]any{"status": to, "reason": why},
		}, m)
	})
}

// ChangePlan moves a tenant to another plan and/or billing cycle.
func (s *Service) ChangePlan(ctx context.Context, p *auth.Principal, id uuid.UUID, req PlanRequest, m audit.Meta) (TenantDetail, error) {
	err := database.WithTenantTx(ctx, s.db, id, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		if _, err := q.PlatformTenantStatus(ctx, id); database.IsNoRows(err) {
			return apperr.NotFound("tenant")
		} else if err != nil {
			return err
		}
		plan, err := q.PlatformPlanByCode(ctx, req.PlanCode)
		if database.IsNoRows(err) {
			return apperr.Validation([]apperr.FieldError{{Field: "plan_code", Code: "unknown", Message: "Unknown plan."}})
		} else if err != nil {
			return err
		}
		if err := q.PlatformSetTenantPlan(ctx, sqlc.PlatformSetTenantPlanParams{ID: id, PlanID: plan.ID}); err != nil {
			return err
		}
		if err := q.PlatformSetSubscriptionPlan(ctx, sqlc.PlatformSetSubscriptionPlanParams{
			TenantID: id, PlanID: plan.ID, BillingCycle: req.BillingCycle,
		}); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{
			TenantID: id, ActorID: &p.UserID, Action: "platform.tenant.plan", EntityType: "tenant", EntityID: &id,
			After: map[string]any{"plan": req.PlanCode, "billing_cycle": req.BillingCycle},
		}, m)
	})
	if err != nil {
		return TenantDetail{}, err
	}
	return s.Tenant(ctx, id)
}

// Plans lists the plans the console can put a school on.
func (s *Service) Plans(ctx context.Context) ([]Plan, error) {
	rows, err := sqlc.New(s.db).PlatformPlans(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Plan, len(rows))
	for i, r := range rows {
		out[i] = Plan{Code: r.Code, Name: r.Name, PriceMonthlyMinor: r.PriceMonthlyMinor, PriceYearlyMinor: r.PriceYearlyMinor,
			Currency: r.Currency, Public: r.IsPublic}
	}
	return out, nil
}

// Analytics windows.
const (
	churnWindow  = 30 * 24 * time.Hour
	trialHorizon = 14 * 24 * time.Hour
	signupMonths = 12
	trialsShown  = 10
)

// Analytics is the console's overview: tenants by status, MRR/ARR, sign-ups, churn and trials ending.
func (s *Service) Analytics(ctx context.Context) (Analytics, error) {
	now := s.clock.Now().UTC()
	all, err := s.tenants(ctx)
	if err != nil {
		return Analytics{}, err
	}
	since := now.Add(-churnWindow)
	q := sqlc.New(s.db)
	before, err := q.PlatformStatusAsOf(ctx, since)
	if err != nil {
		return Analytics{}, err
	}
	events, err := q.PlatformEventsSince(ctx, since)
	if err != nil {
		return Analytics{}, err
	}
	return analyse(now, all, before, events), nil
}

// analyse is Analytics' pure part.
func analyse(now time.Time, all []TenantSummary, before []sqlc.PlatformStatusAsOfRow, events []sqlc.PlatformEventsSinceRow) Analytics {
	a := Analytics{
		AsOf: now, ByStatus: map[string]int{}, ByPlan: []PlanCount{}, MRR: []Money{}, ARR: []Money{},
		Signups: make([]MonthCount, signupMonths), TrialsEnding: []TrialEnding{},
	}
	mrr := map[string]int64{}
	plans := map[string]*PlanCount{}
	first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -(signupMonths - 1), 0)
	for i := range a.Signups {
		a.Signups[i].Month = first.AddDate(0, i, 0).Format("2006-01")
	}
	for _, t := range all {
		a.Total++
		a.ByStatus[t.Status]++
		if live(t.Status) {
			a.Live++
			pc := plans[t.Plan.Code]
			if pc == nil {
				pc = &PlanCount{Code: t.Plan.Code, Name: t.Plan.Name}
				plans[t.Plan.Code] = pc
			}
			pc.Tenants++
			a.Students += t.Usage.Students
		}
		if paying(t.Status) {
			a.Paying++
			mrr[t.MRR.Currency] += t.MRR.AmountMinor
		}
		if t.Status == StatusTrial && t.TrialEndsAt != nil && t.TrialEndsAt.Before(now.Add(trialHorizon)) {
			a.TrialsEnding = append(a.TrialsEnding, TrialEnding{ID: t.ID, Slug: t.Slug, Name: t.Name, TrialEndsAt: *t.TrialEndsAt,
				Students: t.Usage.Students, LastActiveAt: t.LastActiveAt})
		}
		if m := monthsBetween(first, t.CreatedAt.UTC()); m >= 0 && m < signupMonths {
			a.Signups[m].Count++
		}
	}
	for cur, amt := range mrr {
		a.MRR = append(a.MRR, Money{AmountMinor: amt, Currency: cur})
		a.ARR = append(a.ARR, Money{AmountMinor: amt * 12, Currency: cur})
	}
	byAmount := func(x, y Money) int {
		if x.AmountMinor != y.AmountMinor {
			if x.AmountMinor > y.AmountMinor {
				return -1
			}
			return 1
		}
		return strings.Compare(x.Currency, y.Currency)
	}
	slices.SortFunc(a.MRR, byAmount)
	slices.SortFunc(a.ARR, byAmount)
	for _, pc := range plans {
		a.ByPlan = append(a.ByPlan, *pc)
	}
	sort.Slice(a.ByPlan, func(i, j int) bool {
		if a.ByPlan[i].Tenants != a.ByPlan[j].Tenants {
			return a.ByPlan[i].Tenants > a.ByPlan[j].Tenants
		}
		return a.ByPlan[i].Code < a.ByPlan[j].Code
	})
	slices.SortFunc(a.TrialsEnding, func(x, y TrialEnding) int { return x.TrialEndsAt.Compare(y.TrialEndsAt) })
	if len(a.TrialsEnding) > trialsShown {
		a.TrialsEnding = a.TrialsEnding[:trialsShown]
	}

	// Churn: of the schools paying at the start of the window, how many have cancelled since.
	payingThen := map[uuid.UUID]bool{}
	for _, b := range before {
		if paying(b.ToStatus) {
			payingThen[b.TenantID] = true
		}
	}
	churned := map[uuid.UUID]bool{}
	for _, e := range events {
		switch {
		case e.ToStatus == StatusCancelled && payingThen[e.TenantID]:
			churned[e.TenantID] = true
		case e.ToStatus == StatusActive && e.FromStatus != nil && *e.FromStatus == StatusTrial:
			a.Churn.Conversions++
		}
	}
	a.Churn.WindowDays = int(churnWindow / (24 * time.Hour))
	a.Churn.PayingAtStart = len(payingThen)
	a.Churn.Cancelled = len(churned)
	if a.Churn.PayingAtStart > 0 {
		a.Churn.RatePct = math.Round(float64(a.Churn.Cancelled)/float64(a.Churn.PayingAtStart)*1000) / 10
	}
	return a
}

// monthsBetween is the number of calendar months from from's month to t's month.
func monthsBetween(from, t time.Time) int {
	return (t.Year()-from.Year())*12 + int(t.Month()) - int(from.Month())
}
