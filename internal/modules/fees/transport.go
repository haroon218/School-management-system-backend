package fees

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Transport on invoices (D062): a student assigned to a stop pays the stop's monthly fee under the TRANSPORT
// head (created by Transport on the first assignment). Monthly invoices charge it in full for any month the ride
// covers (no proration); installment invoices split the year's total (fee × months covered) by the plan's shares.

// ride is a transport assignment's date span and monthly fee.
type ride struct {
	from, to    time.Time // to: the assignment's end, or the year's end
	fee         int64
	route, stop string
}

func monthIndex(t time.Time) int { return t.Year()*12 + int(t.Month()) - 1 }

// rideForMonth is the ride billed for a month: the latest one that covers any day of it.
func rideForMonth(rides []ride, month time.Time) *ride {
	var out *ride
	m := monthIndex(month)
	for i := range rides {
		if monthIndex(rides[i].from) <= m && monthIndex(rides[i].to) >= m {
			out = &rides[i]
		}
	}
	return out
}

// yearTransport is the year's transport total: each ride's fee for every calendar month it covers within the year.
func yearTransport(rides []ride, start, end time.Time) int64 {
	var total int64
	for _, r := range rides {
		from, to := r.from, r.to
		if from.Before(start) {
			from = start
		}
		if to.After(end) {
			to = end
		}
		if n := monthIndex(to) - monthIndex(from) + 1; n > 0 {
			total += int64(n) * r.fee
		}
	}
	return total
}

func (s *Service) rides(ctx context.Context, q *sqlc.Queries, tenantID, studentID, yearID uuid.UUID) (uuid.UUID, []ride, error) {
	head, err := q.FeesHeadByCode(ctx, sqlc.FeesHeadByCodeParams{TenantID: tenantID, Code: "TRANSPORT"})
	if database.IsNoRows(err) {
		return uuid.Nil, nil, nil
	}
	if err != nil {
		return uuid.Nil, nil, err
	}
	rows, err := q.FeesTransportSpans(ctx, sqlc.FeesTransportSpansParams{TenantID: tenantID, StudentID: studentID, AcademicYearID: yearID})
	out := make([]ride, 0, len(rows))
	for _, r := range rows {
		out = append(out, ride{from: r.FromDate.Time, to: r.ToDate.Time, fee: r.FeeMinor, route: r.RouteName, stop: r.StopName})
	}
	return head, out, err
}

// monthlyTransport is the transport line for a monthly invoice, if the student rides that month.
func (s *Service) monthlyTransport(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, bc *billingContext,
	studentID uuid.UUID, pd period) (*ChargeLine, error) {
	head, rides, err := s.rides(ctx, q, tenantID, studentID, bc.yearID)
	if err != nil || head == uuid.Nil {
		return nil, err
	}
	r := rideForMonth(rides, pd.month)
	if r == nil || r.fee == 0 {
		return nil, nil
	}
	return &ChargeLine{FeeHeadID: head, GrossMinor: r.fee,
		Description: "Transport (" + r.route + ", " + r.stop + ") — " + pd.month.Format("Jan 2006")}, nil
}

// installmentTransport is the transport share of an installment invoice.
func (s *Service) installmentTransport(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, bc *billingContext,
	studentID uuid.UUID, seq int, shares []int64, label string) (*ChargeLine, error) {
	head, rides, err := s.rides(ctx, q, tenantID, studentID, bc.yearID)
	if err != nil || head == uuid.Nil || len(rides) == 0 {
		return nil, err
	}
	total := yearTransport(rides, bc.year.StartDate.Time, bc.year.EndDate.Time)
	amt := split(total, shares)[seq-1]
	if amt == 0 {
		return nil, nil
	}
	return &ChargeLine{FeeHeadID: head, GrossMinor: amt, Description: "Transport — " + label}, nil
}
