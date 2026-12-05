package frontoffice

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

func passOf(r sqlc.FoGatePassesRow) GatePass {
	return GatePass{ID: r.ID, BranchID: r.BranchID, PassNo: r.PassNo, StudentID: r.StudentID, StudentName: r.StudentName,
		AdmissionNo: r.AdmissionNo, ClassName: r.ClassName, GuardianID: r.GuardianID, PickedByName: r.PickedByName,
		PickedByRelation: r.PickedByRelation, PickedByPhone: r.PickedByPhone, PickedByIDNo: r.PickedByIDNo,
		Authorised: r.Authorised, OverrideReason: r.OverrideReason, Reason: r.Reason, OutAt: r.OutAt, ReturnedAt: r.ReturnedAt,
		IssuedByName: r.IssuedByName}
}

// GatePasses lists passes issued in the range.
func (s *Service) GatePasses(ctx context.Context, p *auth.Principal, r Range, studentID *uuid.UUID) ([]GatePass, error) {
	out := []GatePass{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		arg := sqlc.FoGatePassesParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, StudentID: studentID, Q: r.Q}
		if studentID == nil || r.From != nil || r.To != nil {
			arg.FromAt, arg.ToAt = s.instants(r, s.zone(ctx, q, p.TenantID))
		}
		rows, err := q.FoGatePasses(ctx, arg)
		for _, g := range rows {
			out = append(out, passOf(g))
		}
		return err
	})
	return out, err
}

func (s *Service) pass(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (GatePass, error) {
	rows, err := q.FoGatePasses(ctx, sqlc.FoGatePassesParams{TenantID: p.TenantID, ID: &id})
	if err != nil {
		return GatePass{}, err
	}
	if len(rows) == 0 || !p.CanAccessBranch(rows[0].BranchID) {
		return GatePass{}, errPass
	}
	return passOf(rows[0]), nil
}

// GatePass returns one pass (for printing).
func (s *Service) GatePass(ctx context.Context, p *auth.Principal, id uuid.UUID) (GatePass, error) {
	var out GatePass
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = s.pass(ctx, q, p, id)
		return err
	})
	return out, err
}

// card loads a student's pick-up list and any pass they're still out on (issued today, not returned).
func (s *Service) card(ctx context.Context, q *sqlc.Queries, p *auth.Principal, studentID uuid.UUID) (PickupCard, sqlc.FoStudentRow, error) {
	st, err := q.FoStudent(ctx, sqlc.FoStudentParams{TenantID: p.TenantID, ID: studentID})
	if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(st.BranchID) {
		return PickupCard{}, st, errStudent
	}
	if err != nil {
		return PickupCard{}, st, err
	}
	out := PickupCard{StudentID: st.ID, StudentName: st.FullName, AdmissionNo: st.AdmissionNo, ClassName: st.ClassName,
		Status: st.Status, Pickups: []Pickup{}}
	rows, err := q.FoPickups(ctx, sqlc.FoPickupsParams{TenantID: p.TenantID, StudentID: studentID})
	if err != nil {
		return out, st, err
	}
	for _, g := range rows {
		out.Pickups = append(out.Pickups, Pickup{GuardianID: g.ID, Name: g.FullName, Relationship: g.Relationship, Phone: g.Phone,
			NationalID: g.NationalID, PhotoFileID: g.PhotoFileID, CanPickup: g.CanPickup})
	}
	from, to := dayBounds(s.today(s.zone(ctx, q, p.TenantID)), s.zone(ctx, q, p.TenantID))
	passes, err := q.FoGatePasses(ctx, sqlc.FoGatePassesParams{TenantID: p.TenantID, StudentID: &studentID, FromAt: &from, ToAt: &to})
	for _, g := range passes {
		if g.ReturnedAt == nil {
			gp := passOf(g)
			out.OpenPass = &gp
			break
		}
	}
	return out, st, err
}

// Pickups is the desk's check: who may take the student out, and whether they're already out.
func (s *Service) Pickups(ctx context.Context, p *auth.Principal, studentID uuid.UUID) (PickupCard, error) {
	var out PickupCard
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, _, err = s.card(ctx, q, p, studentID)
		return err
	})
	return out, err
}

// IssueGatePass lets a student leave now with a guardian on their pick-up list; anyone else needs the override
// permission and a reason (D063).
func (s *Service) IssueGatePass(ctx context.Context, p *auth.Principal, in gatePassRequest, m audit.Meta) (GatePass, error) {
	var out GatePass
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		card, st, err := s.card(ctx, q, p, uuid.MustParse(in.StudentID))
		switch {
		case err != nil:
			return err
		case st.Status != "active":
			return errNotActive
		case card.OpenPass != nil:
			return errAlreadyOut
		}
		var gid *uuid.UUID
		if in.GuardianID != nil && *in.GuardianID != "" {
			id := uuid.MustParse(*in.GuardianID)
			gid = &id
		}
		pickup, authorised, err := pickupDecision(card.Pickups, gid)
		if err != nil {
			return err
		}
		name, relation, phone, idNo := trimPtr(in.PickedByName), trimPtr(in.PickedByRelation), trimPtr(in.PickedByPhone), trimPtr(in.PickedByIDNo)
		if pickup != nil {
			if name == nil {
				name = &pickup.Name
			}
			if relation == nil {
				relation = &pickup.Relationship
			}
			if phone == nil && pickup.Phone != "" {
				phone = &pickup.Phone
			}
			if idNo == nil && pickup.NationalID != "" {
				idNo = &pickup.NationalID
			}
		}
		if name == nil {
			return fieldErr("picked_by_name", "required", "Enter who is taking the student.")
		}
		if relation == nil {
			return fieldErr("picked_by_relation", "required", "Enter how they're related to the student.")
		}
		override := trimPtr(in.OverrideReason)
		if !authorised {
			if !p.Can(permOverride) {
				return errNeedsOverride
			}
			if override == nil {
				return fieldErr("override_reason", "required", "Say why the student may leave with someone not on their pick-up list.")
			}
		} else {
			override = nil
		}
		reason := squeeze(in.Reason)
		if reason == "" {
			return fieldErr("reason", "required", "Enter why the student is leaving early.")
		}
		no, err := s.numbers.NextNumber(ctx, tx, p.TenantID, "gate_pass", &st.BranchID)
		if err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.FoInsertGatePass(ctx, sqlc.FoInsertGatePassParams{ID: id, TenantID: p.TenantID, BranchID: st.BranchID, PassNo: no,
			StudentID: st.ID, GuardianID: gid, PickedByName: squeeze(*name), PickedByRelation: squeeze(*relation), PickedByPhone: phone,
			PickedByIDNo: idNo, Authorised: authorised, OverrideReason: override, Reason: reason, OutAt: s.clock.Now(),
			IssuedBy: &p.UserID}); err != nil {
			return err
		}
		if out, err = s.pass(ctx, q, p, id); err != nil {
			return err
		}
		action := "frontoffice.gatepass.issue"
		if !authorised {
			action = "frontoffice.gatepass.override"
		}
		return s.audit(ctx, tx, p, "gate_pass", action, id, &st.BranchID, nil, out, m)
	})
	return out, err
}

// ReturnGatePass records the student coming back to school.
func (s *Service) ReturnGatePass(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (GatePass, error) {
	var out GatePass
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.pass(ctx, q, p, id)
		if err != nil {
			return err
		}
		if before.ReturnedAt != nil {
			return errReturned
		}
		now := s.clock.Now()
		if err := q.FoReturnGatePass(ctx, sqlc.FoReturnGatePassParams{TenantID: p.TenantID, ID: id, ReturnedAt: &now}); err != nil {
			return err
		}
		if out, err = s.pass(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "gate_pass", "frontoffice.gatepass.return", id, &before.BranchID, nil, map[string]any{"returned_at": now}, m)
	})
	return out, err
}
