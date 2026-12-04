package platform

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/clock"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Service implements sign-up.
type Service struct {
	db       *pgxpool.Pool
	identity Identity
	clock    clock.Clock
}

// SignupResult is the outcome of a successful sign-up.
type SignupResult struct {
	TenantID uuid.UUID
	Slug     string
	Name     string
	Session  auth.Session
}

// CheckSlug reports whether a slug can be used for a new school.
func (s *Service) CheckSlug(ctx context.Context, raw string) (SlugAvailability, error) {
	slug := normaliseSlug(raw)
	res := SlugAvailability{Slug: slug}
	switch {
	case !slugPattern.MatchString(slug):
		res.Reason = "invalid"
	case reservedSlugs[slug]:
		res.Reason = "reserved"
	default:
		taken, err := sqlc.New(s.db).SlugExists(ctx, slug)
		if err != nil {
			return res, err
		}
		if taken {
			res.Reason = "taken"
		} else {
			res.Available = true
		}
	}
	return res, nil
}

// Signup creates a school (tenant, trial subscription, main branch, academic year, number sequences,
// system roles, owner) in ONE transaction, then signs the owner in.
func (s *Service) Signup(ctx context.Context, req SignupRequest, m audit.Meta) (SignupResult, error) {
	slug := normaliseSlug(req.Slug)
	if !slugPattern.MatchString(slug) {
		return SignupResult{}, apperr.Validation([]apperr.FieldError{{Field: "slug", Code: "slug",
			Message: "Use 3–40 lowercase letters, numbers or hyphens; no hyphen at the start or end."}})
	}
	if reservedSlugs[slug] {
		return SignupResult{}, apperr.Conflict("slug_reserved", "This address is reserved. Please choose another.")
	}
	if taken, err := s.identity.EmailTaken(ctx, req.Email); err != nil {
		return SignupResult{}, err
	} else if taken {
		// Phase 1: one owner account per email. Existing users join more schools via invites (1.5).
		return SignupResult{}, apperr.Conflict("email_taken", "An account with this email already exists. Sign in instead.")
	}
	planCode := req.PlanCode
	if planCode == "" {
		planCode = defaultPlan
	}
	locale := req.Locale
	if locale == "" {
		locale = defaultLocale
	}

	now := s.clock.Now().UTC()
	trialEnds := now.AddDate(0, 0, trialDays)
	tenantID := uuid.Must(uuid.NewV7())
	name := strings.TrimSpace(req.SchoolName)
	var ownerID uuid.UUID

	err := database.WithTx(ctx, s.db, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		plan, err := q.GetPlanByCode(ctx, planCode)
		if database.IsNoRows(err) {
			return apperr.BadRequest("unknown_plan", "Unknown plan.")
		} else if err != nil {
			return err
		}
		if err := q.InsertTenant(ctx, sqlc.InsertTenantParams{
			ID: tenantID, Slug: slug, Name: name, PlanID: plan.ID, TrialEndsAt: &trialEnds,
			Country: strings.ToUpper(req.Country), Currency: strings.ToUpper(req.Currency),
			Timezone: req.Timezone, Locale: locale,
		}); err != nil {
			if _, ok := database.IsUniqueViolation(err); ok {
				return apperr.Conflict("slug_taken", "This address is already taken. Please choose another.")
			}
			return err
		}
		// From here on every write is a tenant table → RLS needs app.tenant_id.
		if err := database.SetTenant(ctx, tx, tenantID); err != nil {
			return err
		}
		if err := q.InsertSubscription(ctx, sqlc.InsertSubscriptionParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, PlanID: plan.ID,
			PeriodStart: date(now), PeriodEnd: date(trialEnds),
		}); err != nil {
			return err
		}
		branchID := uuid.Must(uuid.NewV7())
		if err := q.InsertBranch(ctx, sqlc.InsertBranchParams{
			ID: branchID, TenantID: tenantID, Name: mainBranchName, Code: mainBranchCode, IsMain: true,
		}); err != nil {
			return err
		}
		yearName, start, end := defaultAcademicYear(now)
		yearID := uuid.Must(uuid.NewV7())
		if err := q.InsertAcademicYear(ctx, sqlc.InsertAcademicYearParams{
			ID: yearID, TenantID: tenantID, BranchID: branchID, Name: yearName,
			StartDate: date(start), EndDate: date(end), Status: "active",
		}); err != nil {
			return err
		}
		for _, sq := range sequenceKinds {
			if err := q.InsertNumberSequence(ctx, sqlc.InsertNumberSequenceParams{
				ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, BranchID: &branchID,
				Kind: sq.kind, Prefix: sq.prefix, Padding: sequencePadding,
			}); err != nil {
				return fmt.Errorf("insert sequence %s: %w", sq.kind, err)
			}
		}
		ownerID, err = s.identity.BootstrapOwner(ctx, tx, Owner{
			TenantID: tenantID, FullName: req.OwnerName, Email: req.Email, Phone: req.Phone, Password: req.Password,
		})
		if err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{
			TenantID: tenantID, ActorID: &ownerID, Action: "platform.tenant.signup",
			EntityType: "tenant", EntityID: &tenantID,
			After: map[string]any{"slug": slug, "name": name, "plan": planCode, "branch_id": branchID, "academic_year_id": yearID},
		}, m)
	})
	if err != nil {
		return SignupResult{}, err
	}

	sess, err := s.identity.IssueSession(ctx, ownerID, tenantID, m)
	if err != nil {
		return SignupResult{}, err
	}
	return SignupResult{TenantID: tenantID, Slug: slug, Name: name, Session: sess}, nil
}

// defaultAcademicYear starts on the 1st of the current month and runs 12 months.
// The school edits it in Setup (M02); this only gives them a working default.
func defaultAcademicYear(now time.Time) (name string, start, end time.Time) {
	start = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	end = start.AddDate(1, 0, -1)
	if start.Year() == end.Year() {
		return fmt.Sprintf("%d", start.Year()), start, end
	}
	return fmt.Sprintf("%d-%02d", start.Year(), end.Year()%100), start, end
}

func normaliseSlug(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func date(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }
