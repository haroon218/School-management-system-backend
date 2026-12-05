package school

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/clock"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Service implements M02.
type Service struct {
	db    *pgxpool.Pool
	clock clock.Clock
}

var errBranchScope = apperr.ForbiddenCode("branch_scope", "You can only manage your own branches.")

func notFound(err error, entity string) error {
	if database.IsNoRows(err) {
		return apperr.NotFound(entity)
	}
	return err
}

// ── Bootstrap (called by sign-up inside its transaction) ────────────────

// Bootstrap creates the main branch, a default active academic year, number sequences, a Sunday weekly off
// and starter departments/designations for a new school. tx must already have app.tenant_id set.
func (s *Service) Bootstrap(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, now time.Time) (BootstrapResult, error) {
	q := sqlc.New(tx)
	branchID := uuid.Must(uuid.NewV7())
	if err := q.InsertBranch(ctx, sqlc.InsertBranchParams{
		ID: branchID, TenantID: tenantID, Name: mainBranchName, Code: mainBranchCode, Address: []byte("{}"), IsMain: true,
	}); err != nil {
		return BootstrapResult{}, err
	}
	yearName, start, end := defaultAcademicYear(now)
	yearID := uuid.Must(uuid.NewV7())
	if err := q.InsertAcademicYear(ctx, sqlc.InsertAcademicYearParams{
		ID: yearID, TenantID: tenantID, BranchID: branchID, Name: yearName,
		StartDate: pgDate(start), EndDate: pgDate(end), Status: "active",
	}); err != nil {
		return BootstrapResult{}, err
	}
	if err := insertSequences(ctx, q, tenantID, branchID, ""); err != nil {
		return BootstrapResult{}, err
	}
	if err := setWeeklyOffs(ctx, q, tenantID, branchID, defaultWeeklyOffs); err != nil {
		return BootstrapResult{}, err
	}
	for _, d := range defaultDepartments {
		if err := q.InsertDepartment(ctx, sqlc.InsertDepartmentParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, Name: d.name, Code: d.code,
		}); err != nil {
			return BootstrapResult{}, err
		}
	}
	for _, d := range defaultDesignations {
		if err := q.InsertDesignation(ctx, sqlc.InsertDesignationParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, Name: d.name, Code: d.code, IsTeaching: d.teaching,
		}); err != nil {
			return BootstrapResult{}, err
		}
	}
	return BootstrapResult{BranchID: branchID, AcademicYearID: yearID}, nil
}

// insertSequences gives a branch its number sequences. Numbers are unique per school, so branches after the
// main one carry their code in the prefix (INV-NORTH-00001).
func insertSequences(ctx context.Context, q *sqlc.Queries, tenantID, branchID uuid.UUID, branchCode string) error {
	for _, sq := range sequenceKinds {
		prefix := sq.prefix
		if branchCode != "" {
			prefix += branchCode + "-"
		}
		if err := q.InsertNumberSequence(ctx, sqlc.InsertNumberSequenceParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, BranchID: &branchID,
			Kind: sq.kind, Prefix: prefix, Padding: sequencePadding,
		}); err != nil {
			return fmt.Errorf("insert sequence %s: %w", sq.kind, err)
		}
	}
	return nil
}

// ── Number sequences ────────────────────────────────────────────────────

// NextNumber takes the next number from the most specific matching sequence, formatted with its prefix.
// It must run inside the caller's business transaction (app.tenant_id set): the row lock serialises
// concurrent callers and a rollback gives the number back, so numbers are gap-free.
func (s *Service) NextNumber(ctx context.Context, tx pgx.Tx, sc NumberScope) (string, error) {
	if !validKind(sc.Kind) {
		return "", fmt.Errorf("next number: unknown kind %q", sc.Kind)
	}
	row, err := sqlc.New(tx).NextNumber(ctx, sqlc.NextNumberParams{
		TenantID: sc.TenantID, Kind: sc.Kind, BranchID: sc.BranchID, AcademicYearID: sc.AcademicYearID,
	})
	if database.IsNoRows(err) {
		return "", apperr.Rule("sequence_missing", "No number sequence is configured for "+sc.Kind+". Set one up in Settings.")
	} else if err != nil {
		return "", err
	}
	return formatNumber(row.Prefix, row.Value, row.Padding), nil
}

// ListSequences returns the sequences the caller can see (branch-scoped users: their branches only).
func (s *Service) ListSequences(ctx context.Context, p *auth.Principal) ([]SequenceResponse, error) {
	out := []SequenceResponse{}
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := sqlc.New(tx).ListNumberSequences(ctx, sqlc.ListNumberSequencesParams{TenantID: p.TenantID, BranchIds: scopeIDs(p)})
		for _, r := range rows {
			out = append(out, toSequence(sqlc.GetNumberSequenceRow(r)))
		}
		return err
	})
	return out, err
}

// UpdateSequence changes prefix/padding and may move next_value FORWARD only (moving it back would
// re-issue numbers that already exist).
func (s *Service) UpdateSequence(ctx context.Context, p *auth.Principal, id uuid.UUID, in sequenceUpdateRequest, m audit.Meta) (SequenceResponse, error) {
	var out SequenceResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		cur, err := q.GetNumberSequence(ctx, sqlc.GetNumberSequenceParams{TenantID: p.TenantID, ID: id})
		if err != nil {
			return notFound(err, "Number sequence")
		}
		if !canAccess(p, cur.BranchID) {
			return errBranchScope
		}
		next := cur
		if in.Prefix != nil {
			next.Prefix = strings.TrimSpace(*in.Prefix)
		}
		if in.Padding != nil {
			next.Padding = *in.Padding
		}
		if in.NextValue != nil {
			if *in.NextValue < cur.NextValue {
				return apperr.Rule("sequence_backwards", "The next number can only be moved forward; earlier numbers may already be in use.")
			}
			next.NextValue = *in.NextValue
		}
		if err := q.UpdateNumberSequence(ctx, sqlc.UpdateNumberSequenceParams{
			Prefix: next.Prefix, Padding: next.Padding, NextValue: next.NextValue, TenantID: p.TenantID, ID: id,
		}); err != nil {
			return err
		}
		out = toSequence(next)
		return audit.Write(ctx, tx, audit.Entry{
			TenantID: p.TenantID, ActorID: &p.UserID, Action: "school.sequence.update", EntityType: "number_sequence",
			EntityID: &id, BranchID: cur.BranchID, Before: toSequence(cur), After: out,
		}, m)
	})
	return out, err
}

func toSequence(r sqlc.GetNumberSequenceRow) SequenceResponse {
	return SequenceResponse{
		ID: r.ID, BranchID: r.BranchID, AcademicYearID: r.AcademicYearID, Kind: r.Kind, Prefix: r.Prefix,
		NextValue: r.NextValue, Padding: r.Padding, Preview: formatNumber(r.Prefix, r.NextValue, r.Padding),
	}
}

// ── Branch scope helpers ────────────────────────────────────────────────

// scopeIDs returns nil for tenant-wide principals, else their branch IDs (used as an SQL filter).
func scopeIDs(p *auth.Principal) []uuid.UUID {
	if len(p.BranchIDs) == 0 {
		return nil
	}
	return p.BranchIDs
}

// canAccess: tenant-wide records (branch nil) are only manageable by tenant-wide principals.
func canAccess(p *auth.Principal, branchID *uuid.UUID) bool {
	if branchID == nil {
		return len(p.BranchIDs) == 0
	}
	return p.CanAccessBranch(*branchID)
}

func marshalJSON(v any) []byte {
	if v == nil {
		return []byte("{}")
	}
	b, err := json.Marshal(v)
	if err != nil {
		return []byte("{}")
	}
	return b
}

func trimPtr(s *string) *string {
	if s == nil {
		return nil
	}
	t := strings.TrimSpace(*s)
	if t == "" {
		return nil
	}
	return &t
}
