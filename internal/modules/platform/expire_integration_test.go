//go:build integration

package platform

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/clock"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
	"github.com/haroon218/school-management-system-backend/internal/testutil/testdb"
)

// trialTenant inserts a trial school (tenant, subscription and first event) whose trial ends at ends.
func trialTenant(t *testing.T, db *testdb.DB, slug string, ends time.Time) uuid.UUID {
	t.Helper()
	ctx := t.Context()
	id := uuid.Must(uuid.NewV7())
	err := database.WithTx(ctx, db.Pool, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		plan, err := q.GetPlanByCode(ctx, "trial")
		if err != nil {
			return err
		}
		if err := q.InsertTenant(ctx, sqlc.InsertTenantParams{ID: id, Slug: slug, Name: slug, PlanID: plan.ID, TrialEndsAt: &ends,
			Country: "PK", Currency: "PKR", Timezone: "Asia/Karachi", Locale: "en"}); err != nil {
			return err
		}
		if err := q.InsertTenantStatusEvent(ctx, sqlc.InsertTenantStatusEventParams{ID: uuid.Must(uuid.NewV7()), TenantID: id, ToStatus: StatusTrial}); err != nil {
			return err
		}
		if err := database.SetTenant(ctx, tx, id); err != nil {
			return err
		}
		return q.InsertSubscription(ctx, sqlc.InsertSubscriptionParams{ID: uuid.Must(uuid.NewV7()), TenantID: id, PlanID: plan.ID,
			PeriodStart: date(ends.AddDate(0, 0, -30)), PeriodEnd: date(ends)})
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestExpireTrials(t *testing.T) {
	db := testdb.New(t)
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	svc := &Service{db: db.Pool, clock: clock.Fixed{T: now}}
	ended := trialTenant(t, db, "trial-over", now.Add(-time.Hour))
	running := trialTenant(t, db, "trial-on", now.Add(48*time.Hour))

	n, err := svc.ExpireTrials(t.Context())
	if err != nil || n != 1 {
		t.Fatalf("expire: %d %v", n, err)
	}
	d, err := svc.Tenant(t.Context(), ended)
	if err != nil {
		t.Fatal(err)
	}
	if d.Status != StatusPastDue || d.SubscriptionStatus != "past_due" || len(d.History) != 2 ||
		d.History[0].Reason == nil || *d.History[0].Reason != trialEndedReason || d.History[0].By != nil {
		t.Fatalf("ended trial: %+v", d)
	}
	if d, _ := svc.Tenant(t.Context(), running); d.Status != StatusTrial {
		t.Fatalf("running trial moved: %s", d.Status)
	}

	// Re-running is a no-op.
	if n, err := svc.ExpireTrials(t.Context()); err != nil || n != 0 {
		t.Fatalf("second run: %d %v", n, err)
	}
}
