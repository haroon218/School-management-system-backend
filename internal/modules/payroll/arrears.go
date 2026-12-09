package payroll

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// runArrears works out, per employee in a run, the earlier months (up to ArrearsLookback back) that were approved
// on a salary that has since changed (D108).
func runArrears(ctx context.Context, q *sqlc.Queries, tenantID, runID uuid.UUID, start time.Time,
	emps []sqlc.PrRunEmployeesRow) (map[uuid.UUID][]MonthArrear, error) {
	out := map[uuid.UUID][]MonthArrear{}
	if len(emps) == 0 {
		return out, nil
	}
	ids := make([]uuid.UUID, len(emps))
	for i, e := range emps {
		ids[i] = e.ID
	}
	from := start.AddDate(0, -ArrearsLookback, 0)
	paid, err := q.ArPaidSlips(ctx, sqlc.ArPaidSlipsParams{TenantID: tenantID, EmployeeIds: ids,
		FromPeriod: pgDate(from), BeforePeriod: pgDate(start)})
	if err != nil || len(paid) == 0 {
		return out, err
	}
	months := map[uuid.UUID]map[time.Time][]Line{}
	for _, p := range paid {
		var lines []Line
		if err := json.Unmarshal(p.Lines, &lines); err != nil {
			return nil, err
		}
		if months[p.EmployeeID] == nil {
			months[p.EmployeeID] = map[time.Time][]Line{}
		}
		months[p.EmployeeID][p.Period.Time] = append(months[p.EmployeeID][p.Period.Time], lines...)
	}
	sals, err := q.ArSalaries(ctx, sqlc.ArSalariesParams{TenantID: tenantID, EmployeeIds: ids,
		PeriodStart: pgDate(from), PeriodEnd: pgDate(start.AddDate(0, 0, -1))})
	if err != nil {
		return nil, err
	}
	segs := map[uuid.UUID][]Segment{}
	for _, sl := range sals {
		var lines []Line
		_ = json.Unmarshal(sl.Lines, &lines)
		sg := Segment{From: sl.EffectiveFrom.Time, Lines: lines}
		for _, l := range lines {
			if l.Kind != "deduction" {
				sg.GrossMinor += l.AmountMinor
			}
		}
		if sl.EffectiveTo.Valid {
			t := sl.EffectiveTo.Time
			sg.To = &t
		}
		segs[sl.EmployeeID] = append(segs[sl.EmployeeID], sg)
	}
	settledRows, err := q.ArSettled(ctx, sqlc.ArSettledParams{TenantID: tenantID, EmployeeIds: ids, RunID: runID,
		FromPeriod: pgDate(from)})
	if err != nil {
		return nil, err
	}
	type key struct {
		emp uuid.UUID
		per time.Time
	}
	settled := map[key][2]int64{}
	for _, s := range settledRows {
		settled[key{s.EmployeeID, s.Period.Time}] = [2]int64{s.AmountMinor, s.TaxableMinor}
	}
	for _, e := range emps {
		var exit *time.Time
		if e.ExitDate.Valid {
			t := e.ExitDate.Time
			exit = &t
		}
		for per, lines := range months[e.ID] {
			dueEarn, dueTax := MonthDue(per, e.JoiningDate.Time, exit, segs[e.ID])
			st := settled[key{e.ID, per}]
			amt, tax := ArrearFor(lines, dueEarn, dueTax, st[0], st[1])
			if amt != 0 {
				out[e.ID] = append(out[e.ID], MonthArrear{Period: per, AmountMinor: amt, TaxableMinor: tax})
			}
		}
	}
	return out, nil
}
