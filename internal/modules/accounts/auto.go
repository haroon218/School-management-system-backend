package accounts

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// AutoLine is one side of an automatic posting, addressed by system account key (KeyCash, KeyFeeIncome …).
type AutoLine struct {
	Key         string
	DebitMinor  int64
	CreditMinor int64
}

// AutoEntry is a posting made by another module inside its own transaction (D053).
// Give On (a school-local day) or At (an instant, turned into the school's local day).
type AutoEntry struct {
	BranchID   uuid.UUID
	On         time.Time
	At         *time.Time
	SourceType string
	SourceID   *uuid.UUID
	Memo       string
	Lines      []AutoLine
}

// PostAuto posts an automatic entry: lines on the same account and side are merged and empty ones dropped; a day in a
// locked month or closed year moves to the next open day; a day no fiscal year covers gets its fiscal year created.
// It never asks for approval. An entry that nets to nothing is skipped.
func (s *Service) PostAuto(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, by *uuid.UUID, e AutoEntry) error {
	q := sqlc.New(tx)
	if err := s.ensureSetup(ctx, q, tenantID, by); err != nil {
		return err
	}
	type side struct {
		key   string
		debit bool
	}
	sums := map[side]int64{}
	var order []side
	for _, l := range e.Lines {
		for _, x := range []struct {
			amt   int64
			debit bool
		}{{l.DebitMinor, true}, {l.CreditMinor, false}} {
			if x.amt == 0 {
				continue
			}
			k := side{l.Key, x.debit}
			if _, ok := sums[k]; !ok {
				order = append(order, k)
			}
			sums[k] += x.amt
		}
	}
	var lines []LineIn
	for _, k := range order {
		amt := sums[k]
		if amt <= 0 {
			continue
		}
		id, err := s.systemAccount(ctx, q, tenantID, k.key)
		if err != nil {
			return err
		}
		l := LineIn{AccountID: id}
		if k.debit {
			l.DebitMinor = amt
		} else {
			l.CreditMinor = amt
		}
		lines = append(lines, l)
	}
	if len(lines) == 0 {
		return nil
	}
	day := e.On
	if e.At != nil {
		day = s.localDay(ctx, q, tenantID, *e.At)
	}
	day, err := s.openDay(ctx, q, tenantID, by, day)
	if err != nil {
		return err
	}
	memo := e.Memo
	_, _, err = s.Post(ctx, tx, tenantID, by, entryIn{BranchID: e.BranchID, Date: day, SourceType: e.SourceType,
		SourceID: e.SourceID, Memo: &memo, Lines: lines})
	return err
}

// ReverseAuto mirrors the latest posted entry of a source (e.g. a payment) as a new entry of sourceType, and marks it
// reversed. Records posted before automatic posting existed have no entry; then nothing happens.
func (s *Service) ReverseAuto(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, by *uuid.UUID, origType string,
	sourceID uuid.UUID, sourceType string, at time.Time, memo string) error {
	q := sqlc.New(tx)
	cur, err := q.AcLatestPostedBySource(ctx, sqlc.AcLatestPostedBySourceParams{TenantID: tenantID, SourceType: origType,
		SourceID: &sourceID})
	if database.IsNoRows(err) {
		return nil
	} else if err != nil {
		return err
	}
	lines, err := storedLines(ctx, q, tenantID, cur.ID)
	if err != nil {
		return err
	}
	day, err := s.openDay(ctx, q, tenantID, by, s.localDay(ctx, q, tenantID, at))
	if err != nil {
		return err
	}
	rid, _, err := s.Post(ctx, tx, tenantID, by, entryIn{BranchID: cur.BranchID, Date: day, SourceType: sourceType,
		SourceID: &sourceID, Memo: &memo, Lines: Reverse(lines), ReversalOf: &cur.ID})
	if err != nil {
		return err
	}
	return q.AcMarkReversed(ctx, sqlc.AcMarkReversedParams{ReversedBy: &rid, TenantID: tenantID, ID: cur.ID})
}

// systemAccount finds a built-in account by key, adding it from the default chart if this tenant's chart predates it.
func (s *Service) systemAccount(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, key string) (uuid.UUID, error) {
	a, err := q.AcAccountByKey(ctx, sqlc.AcAccountByKeyParams{TenantID: tenantID, SystemKey: &key})
	if err == nil {
		return a.ID, nil
	} else if !database.IsNoRows(err) {
		return uuid.Nil, err
	}
	var seed *seedAccount
	for i := range defaultChart {
		if defaultChart[i].key == key {
			seed = &defaultChart[i]
		}
	}
	if seed == nil {
		return uuid.Nil, apperr.Internal(nil)
	}
	arg := sqlc.AcInsertAccountParams{ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, Code: seed.code, Name: seed.name,
		Type: seed.typ, SystemKey: &key}
	if parent, err := q.AcAccountByCode(ctx, sqlc.AcAccountByCodeParams{TenantID: tenantID, Code: seed.parent}); err == nil &&
		parent.IsGroup && parent.Type == seed.typ {
		arg.ParentID = &parent.ID
	}
	for i := 0; ; i++ {
		if _, err := q.AcAccountByCode(ctx, sqlc.AcAccountByCodeParams{TenantID: tenantID, Code: arg.Code}); database.IsNoRows(err) {
			break
		} else if err != nil {
			return uuid.Nil, err
		}
		arg.Code = seed.code + "-" + string(rune('A'+i))
	}
	return arg.ID, q.AcInsertAccount(ctx, arg)
}

// openDay is the first day on or after day that takes postings, creating the fiscal year when none covers it.
func (s *Service) openDay(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, by *uuid.UUID, day time.Time) (time.Time, error) {
	day = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC)
	for range 5 {
		fy, err := q.AcFiscalYearOn(ctx, sqlc.AcFiscalYearOnParams{TenantID: tenantID, OnDate: pgDate(day)})
		if database.IsNoRows(err) {
			start, end, name := FiscalYearFor(day, s.startMonth(ctx, q, tenantID))
			n, err := q.AcFiscalYearOverlaps(ctx, sqlc.AcFiscalYearOverlapsParams{TenantID: tenantID,
				StartDate: pgDate(start), EndDate: pgDate(end)})
			if err != nil {
				return day, err
			}
			if n {
				return day, apperr.Rule("no_fiscal_year", "No fiscal year covers "+day.Format("2 Jan 2006")+
					"; add one under Accounts → Fiscal years.")
			}
			return day, q.AcInsertFiscalYear(ctx, sqlc.AcInsertFiscalYearParams{ID: uuid.Must(uuid.NewV7()),
				TenantID: tenantID, Name: name, StartDate: pgDate(start), EndDate: pgDate(end), CreatedBy: by})
		} else if err != nil {
			return day, err
		}
		switch {
		case fy.Status == "closed":
			day = fy.EndDate.Time.AddDate(0, 0, 1)
		case fy.LockedThrough.Valid && !day.After(fy.LockedThrough.Time):
			day = fy.LockedThrough.Time.AddDate(0, 0, 1)
		default:
			return day, nil
		}
	}
	return day, apperr.Rule("period_locked", "The books are locked; unlock a month under Accounts → Fiscal years.")
}

// localDay is the school-local calendar day of an instant.
func (s *Service) localDay(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, at time.Time) time.Time {
	loc := time.UTC
	if tz, err := q.AcTenantZone(ctx, tenantID); err == nil {
		if l, err := time.LoadLocation(tz); err == nil {
			loc = l
		}
	}
	t := at.In(loc)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}
