package school

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// GetProfile returns the caller's school profile (any member may read it: it drives the app header).
func (s *Service) GetProfile(ctx context.Context, p *auth.Principal) (ProfileResponse, error) {
	var out ProfileResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		out, err = loadProfile(ctx, sqlc.New(tx), p)
		return err
	})
	return out, err
}

func loadProfile(ctx context.Context, q *sqlc.Queries, p *auth.Principal) (ProfileResponse, error) {
	r, err := q.GetSchoolProfile(ctx, p.TenantID)
	if err != nil {
		return ProfileResponse{}, notFound(err, "School")
	}
	return ProfileResponse{
		ID: r.ID, Slug: r.Slug, Name: r.Name, LegalName: r.LegalName, Status: r.Status, Country: r.Country,
		Currency: r.Currency, Timezone: r.Timezone, Locale: r.Locale, BrandHue: r.BrandHue, LogoFileID: r.LogoFileID,
		RegistrationNo: r.RegistrationNo, Affiliation: r.Affiliation, Motto: r.Motto, Contact: r.Contact,
		TrialEndsAt: r.TrialEndsAt, Plan: PlanInfo{Code: r.PlanCode, Name: r.PlanName, Limits: r.PlanLimits},
	}, nil
}

// UpdateProfile patches the profile. Country and currency are fixed after sign-up (money is stored in
// the currency's minor units); slug changes are a platform operation.
func (s *Service) UpdateProfile(ctx context.Context, p *auth.Principal, in profileUpdateRequest, m audit.Meta) (ProfileResponse, error) {
	if in.Timezone != nil {
		if _, err := time.LoadLocation(*in.Timezone); err != nil || *in.Timezone == "" || *in.Timezone == "Local" {
			return ProfileResponse{}, apperr.Validation([]apperr.FieldError{{Field: "timezone", Code: "timezone", Message: "Unknown time zone."}})
		}
	}
	var out ProfileResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		before, err := loadProfile(ctx, q, p)
		if err != nil {
			return err
		}
		next := before
		if in.Name != nil {
			next.Name = strings.TrimSpace(*in.Name)
		}
		if in.LegalName != nil {
			next.LegalName = trimPtr(in.LegalName)
		}
		if in.Timezone != nil {
			next.Timezone = *in.Timezone
		}
		if in.Locale != nil {
			next.Locale = *in.Locale
		}
		if in.BrandHue != nil {
			next.BrandHue = in.BrandHue
		}
		if in.RegistrationNo != nil {
			next.RegistrationNo = trimPtr(in.RegistrationNo)
		}
		if in.Affiliation != nil {
			next.Affiliation = trimPtr(in.Affiliation)
		}
		if in.Motto != nil {
			next.Motto = trimPtr(in.Motto)
		}
		if in.Contact != nil {
			next.Contact = json.RawMessage(marshalJSON(in.Contact))
		}
		if in.LogoFileID != nil {
			logo, err := logoFile(ctx, q, p.TenantID, *in.LogoFileID)
			if err != nil {
				return err
			}
			next.LogoFileID = logo
		}
		if err := q.UpdateSchoolProfile(ctx, sqlc.UpdateSchoolProfileParams{
			Name: next.Name, LegalName: next.LegalName, Timezone: next.Timezone, Locale: next.Locale,
			BrandHue: next.BrandHue, LogoFileID: next.LogoFileID, RegistrationNo: next.RegistrationNo,
			Affiliation: next.Affiliation, Motto: next.Motto, Contact: next.Contact, ID: p.TenantID,
		}); err != nil {
			return err
		}
		out = next
		return audit.Write(ctx, tx, audit.Entry{
			TenantID: p.TenantID, ActorID: &p.UserID, Action: "school.profile.update", EntityType: "tenant",
			EntityID: &p.TenantID, Before: before, After: next,
		}, m)
	})
	return out, err
}

// logoFile checks that id is a finished school_logo upload of this school ("" clears the logo).
func logoFile(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, id string) (*uuid.UUID, error) {
	if id == "" {
		return nil, nil
	}
	fid, err := uuid.Parse(id)
	if err != nil {
		return nil, logoErr("uuid", "Must be a UUID.")
	}
	f, err := q.GetFile(ctx, sqlc.GetFileParams{TenantID: tenantID, ID: fid})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, logoErr("not_found", "Upload the logo first.")
	}
	if err != nil {
		return nil, err
	}
	if f.OwnerType != "school_logo" || f.Status != "ready" {
		return nil, logoErr("invalid_file", "This file is not a finished logo upload.")
	}
	return &fid, nil
}

func logoErr(code, msg string) error {
	return apperr.Validation([]apperr.FieldError{{Field: "logo_file_id", Code: code, Message: msg}})
}

// branchLimit reads plan.limits.branches (-1 or missing = unlimited).
func branchLimit(limits json.RawMessage) int {
	var l struct {
		Branches *int `json:"branches"`
	}
	if json.Unmarshal(limits, &l) != nil || l.Branches == nil {
		return -1
	}
	return *l.Branches
}
