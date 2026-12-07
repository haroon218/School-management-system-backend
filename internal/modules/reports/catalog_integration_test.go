//go:build integration

package reports

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
	"github.com/haroon218/school-management-system-backend/internal/testutil/testdb"
)

// TestCatalogQueriesRun executes every report against a migrated database with every filter set, so a broken
// query (type, ambiguity, missing column) fails here rather than for a school.
func TestCatalogQueriesRun(t *testing.T) {
	db := testdb.New(t)
	tenant := uuid.Must(uuid.NewV7())
	day := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	for _, d := range catalog {
		if d.run == nil {
			continue
		}
		t.Run(d.ID, func(t *testing.T) {
			q := url.Values{}
			for _, p := range d.Params {
				switch p.Kind {
				case PDateRange, PDate, PMonth:
				case PSelect:
					q.Set(p.Key, p.Options[0].Value)
				case PNumber:
					q.Set(p.Key, "5")
				case PBool:
					q.Set(p.Key, "true")
				default:
					q.Set(p.Key, uuid.NewString())
				}
			}
			v, errs := d.parse(q, day, nil)
			if len(errs) > 0 {
				t.Fatalf("parse: %+v", errs)
			}
			in := runInput{tenant: tenant, branches: []uuid.UUID{uuid.New()}, tz: "Asia/Karachi", today: day, v: v, lim: 10,
				year: &yearInfo{ID: uuid.New(), BranchID: uuid.New(), Start: day.AddDate(0, -4, 0), End: day.AddDate(0, 8, 0)}}
			err := database.WithTenantTx(t.Context(), db.Pool, tenant, func(ctx context.Context, tx pgx.Tx) error {
				raw, err := d.run(ctx, sqlc.New(tx), in)
				if err != nil {
					return err
				}
				_, err = toRows(raw)
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
