package fees

import (
	"context"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Hostel on invoices (D070): a student placed in a hostel room pays the room's monthly fee under the HOSTEL head
// (created by Hostel on the first allocation), billed exactly like transport (D062): in full for any month a stay
// covers on monthly invoices, the year's total split by the plan's shares on installment invoices.

func (s *Service) stays(ctx context.Context, q *sqlc.Queries, tenantID, studentID, yearID uuid.UUID) (uuid.UUID, []ride, error) {
	head, err := q.FeesHeadByCode(ctx, sqlc.FeesHeadByCodeParams{TenantID: tenantID, Code: "HOSTEL"})
	if database.IsNoRows(err) {
		return uuid.Nil, nil, nil
	}
	if err != nil {
		return uuid.Nil, nil, err
	}
	rows, err := q.FeesHostelSpans(ctx, sqlc.FeesHostelSpansParams{TenantID: tenantID, StudentID: studentID, AcademicYearID: yearID})
	out := make([]ride, 0, len(rows))
	for _, r := range rows {
		out = append(out, ride{from: r.FromDate.Time, to: r.ToDate.Time, fee: r.FeeMinor, route: r.HostelName, stop: "Room " + r.RoomNo})
	}
	return head, out, err
}

// monthlyHostel is the hostel line for a monthly invoice, if the student stays that month.
func (s *Service) monthlyHostel(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, bc *billingContext,
	studentID uuid.UUID, pd period) (*ChargeLine, error) {
	head, stays, err := s.stays(ctx, q, tenantID, studentID, bc.yearID)
	if err != nil || head == uuid.Nil {
		return nil, err
	}
	r := rideForMonth(stays, pd.month)
	if r == nil || r.fee == 0 {
		return nil, nil
	}
	return &ChargeLine{FeeHeadID: head, GrossMinor: r.fee,
		Description: "Hostel (" + r.route + ", " + r.stop + ") — " + pd.month.Format("Jan 2006")}, nil
}

// installmentHostel is the hostel share of an installment invoice.
func (s *Service) installmentHostel(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, bc *billingContext,
	studentID uuid.UUID, seq int, shares []int64, label string) (*ChargeLine, error) {
	head, stays, err := s.stays(ctx, q, tenantID, studentID, bc.yearID)
	if err != nil || head == uuid.Nil || len(stays) == 0 {
		return nil, err
	}
	amt := split(yearTransport(stays, bc.year.StartDate.Time, bc.year.EndDate.Time), shares)[seq-1]
	if amt == 0 {
		return nil, nil
	}
	return &ChargeLine{FeeHeadID: head, GrossMinor: amt, Description: "Hostel — " + label}, nil
}
