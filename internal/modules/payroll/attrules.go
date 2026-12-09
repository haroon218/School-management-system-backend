package payroll

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Attendance rules into pay (P2, D106): one rule set per school.

// attendanceRulesRequest is the body of PUT /payroll/attendance-rules.
type attendanceRulesRequest struct {
	LateCount            int     `json:"late_count" validate:"min=0,max=31"`
	LateHalves           int     `json:"late_halves" validate:"oneof=1 2"`
	EarlyCount           int     `json:"early_count" validate:"min=0,max=31"`
	EarlyHalves          int     `json:"early_halves" validate:"oneof=1 2"`
	OvertimeBasis        string  `json:"overtime_basis" validate:"required,oneof=off gross component hourly"`
	OvertimeComponentID  *string `json:"overtime_component_id" validate:"omitempty,uuid"`
	OvertimeHourlyMinor  *int64  `json:"overtime_hourly_minor" validate:"omitempty,min=1"`
	OvertimeMultiplierBp int     `json:"overtime_multiplier_bp" validate:"min=10000,max=40000"`
	WorkMinutes          int     `json:"work_minutes" validate:"min=60,max=960"`
	OvertimeTaxable      bool    `json:"overtime_taxable"`
}

func (in attendanceRulesRequest) rules() AttendanceRules {
	r := AttendanceRules{LateCount: in.LateCount, LateHalves: in.LateHalves, EarlyCount: in.EarlyCount,
		EarlyHalves: in.EarlyHalves, OvertimeBasis: in.OvertimeBasis, OvertimeMultiplierBp: in.OvertimeMultiplierBp,
		WorkMinutes: in.WorkMinutes, OvertimeTaxable: in.OvertimeTaxable}
	// Only the field the basis uses is kept, so switching basis never leaves a stale rate behind.
	if in.OvertimeBasis == OvertimeComponent && in.OvertimeComponentID != nil {
		id := uuid.MustParse(*in.OvertimeComponentID)
		r.OvertimeComponentID = &id
	}
	if in.OvertimeBasis == OvertimeHourly {
		r.OvertimeHourlyMinor = in.OvertimeHourlyMinor
	}
	return r
}

// attendanceRules loads the school's rules (the defaults when none are saved).
func attendanceRules(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) (AttendanceRules, error) {
	row, err := q.ParGet(ctx, tenantID)
	if database.IsNoRows(err) {
		return DefaultAttendanceRules(), nil
	}
	if err != nil {
		return AttendanceRules{}, err
	}
	return AttendanceRules{LateCount: int(row.LateCount), LateHalves: int(row.LateHalves), EarlyCount: int(row.EarlyCount),
		EarlyHalves: int(row.EarlyHalves), OvertimeBasis: row.OvertimeBasis, OvertimeComponentID: row.OvertimeComponentID,
		OvertimeHourlyMinor: row.OvertimeHourlyMinor, OvertimeMultiplierBp: int(row.OvertimeMultiplierBp),
		WorkMinutes: int(row.WorkMinutes), OvertimeTaxable: row.OvertimeTaxable}, nil
}

// AttendanceRules returns the school's attendance-into-pay rules.
func (s *Service) AttendanceRules(ctx context.Context, p *auth.Principal) (AttendanceRules, error) {
	var out AttendanceRules
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = attendanceRules(ctx, q, p.TenantID)
		return err
	})
	return out, err
}

// SetAttendanceRules saves the rules. They apply to runs computed from now on; computed runs keep their payslips
// until recomputed.
func (s *Service) SetAttendanceRules(ctx context.Context, p *auth.Principal, in attendanceRulesRequest, m audit.Meta) (AttendanceRules, error) {
	r := in.rules()
	if f, msg := ValidateAttendanceRules(r); f != "" {
		return AttendanceRules{}, fieldErr(f, "invalid", msg)
	}
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		if r.OvertimeComponentID != nil {
			c, err := q.ParComponent(ctx, sqlc.ParComponentParams{TenantID: p.TenantID, ID: *r.OvertimeComponentID})
			if database.IsNoRows(err) || (err == nil && (c.Kind != "earning" || !c.IsActive)) {
				return fieldErr("overtime_component_id", "invalid", "Choose an active earning component.")
			}
			if err != nil {
				return err
			}
		}
		before, err := attendanceRules(ctx, q, p.TenantID)
		if err != nil {
			return err
		}
		if err := q.ParUpsert(ctx, sqlc.ParUpsertParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID,
			LateCount: int16(r.LateCount), LateHalves: int16(r.LateHalves), //nolint:gosec // validated ≤ 31
			EarlyCount: int16(r.EarlyCount), EarlyHalves: int16(r.EarlyHalves), //nolint:gosec // validated ≤ 31
			OvertimeBasis: r.OvertimeBasis, OvertimeComponentID: r.OvertimeComponentID,
			OvertimeHourlyMinor: r.OvertimeHourlyMinor, OvertimeMultiplierBp: int32(r.OvertimeMultiplierBp), //nolint:gosec // validated
			WorkMinutes: int32(r.WorkMinutes), OvertimeTaxable: r.OvertimeTaxable, UpdatedBy: &p.UserID}); err != nil { //nolint:gosec // validated
			return err
		}
		return s.audit(ctx, tx, p, "payroll.attendance_rules.set", "tenant", p.TenantID, nil, before, r, m)
	})
	return r, err
}
