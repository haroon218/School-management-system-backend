package platform

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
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

// codeTTL is how long a console's one-time impersonation code can be redeemed.
const codeTTL = 2 * time.Minute

// Member is a staff member or owner the console may view a school as.
type Member struct {
	MembershipID uuid.UUID `json:"membership_id"`
	Name         string    `json:"name"`
	Email        *string   `json:"email"`
	UserType     string    `json:"user_type"`
}

// ImpersonateRequest is POST /platform/tenants/{id}/impersonate. No membership = the school's owner.
type ImpersonateRequest struct {
	MembershipID *uuid.UUID `json:"membership_id"`
	Reason       string     `json:"reason" validate:"required,max=500"`
	Minutes      int        `json:"minutes" validate:"omitempty,min=5,max=60"`
}

// ImpersonateCode is what the console opens a new tab with. The code is single-use.
type ImpersonateCode struct {
	Code          string    `json:"code"`
	CodeExpiresAt time.Time `json:"code_expires_at"`
	UserName      string    `json:"user_name"`
	Minutes       int       `json:"minutes"`
}

// RedeemRequest is POST /impersonation/redeem.
type RedeemRequest struct {
	Code string `json:"code" validate:"required,max=100"`
}

// ImpersonationToken is the time-boxed, read-only access token (no refresh token).
type ImpersonationToken struct {
	AccessToken string    `json:"access_token"`
	TokenType   string    `json:"token_type"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// ImpersonationEvent is one session in a school's history on the console.
type ImpersonationEvent struct {
	ID        uuid.UUID  `json:"id"`
	By        string     `json:"by"`
	As        string     `json:"as"`
	Reason    string     `json:"reason"`
	Minutes   int        `json:"minutes"`
	StartedAt *time.Time `json:"started_at"`
	ExpiresAt *time.Time `json:"expires_at"`
	EndedAt   *time.Time `json:"ended_at"`
	CreatedAt time.Time  `json:"created_at"`
}

func codeHash(code string) []byte {
	h := sha256.Sum256([]byte(code))
	return h[:]
}

// Members lists who the console may view a school as: active owners and staff.
func (s *Service) Members(ctx context.Context, tenantID uuid.UUID) ([]Member, error) {
	out := []Member{}
	err := database.WithTenantTx(ctx, s.db, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := sqlc.New(tx).PlatformTenantMembers(ctx, tenantID)
		for _, r := range rows {
			out = append(out, Member{MembershipID: r.ID, Name: r.FullName, Email: r.Email, UserType: r.UserType})
		}
		return err
	})
	return out, err
}

// StartImpersonation records the session in the school's audit log and returns a one-time code.
func (s *Service) StartImpersonation(ctx context.Context, p *auth.Principal, tenantID uuid.UUID, req ImpersonateRequest, m audit.Meta) (ImpersonateCode, error) {
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		return ImpersonateCode{}, apperr.Validation([]apperr.FieldError{{Field: "reason", Code: "required", Message: "Say why you need to view the school."}})
	}
	minutes := req.Minutes
	if minutes == 0 {
		minutes = 30
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return ImpersonateCode{}, err
	}
	code := base64.RawURLEncoding.EncodeToString(raw)
	now := s.clock.Now()
	out := ImpersonateCode{Code: code, CodeExpiresAt: now.Add(codeTTL), Minutes: minutes}
	err := database.WithTenantTx(ctx, s.db, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		status, err := q.PlatformTenantStatus(ctx, tenantID)
		if database.IsNoRows(err) {
			return apperr.NotFound("tenant")
		} else if err != nil {
			return err
		}
		if status == StatusCancelled || status == "purged" {
			return apperr.Rule("tenant_inactive", "A cancelled school can't be viewed.")
		}
		members, err := q.PlatformTenantMembers(ctx, tenantID)
		if err != nil {
			return err
		}
		var pick *sqlc.PlatformTenantMembersRow
		for i := range members {
			if (req.MembershipID == nil && members[i].UserType == "owner") || (req.MembershipID != nil && members[i].ID == *req.MembershipID) {
				pick = &members[i]
				break
			}
		}
		if pick == nil {
			return apperr.Validation([]apperr.FieldError{{Field: "membership_id", Code: "unknown", Message: "Pick an active staff member of this school."}})
		}
		out.UserName = pick.FullName
		id := uuid.Must(uuid.NewV7())
		if err := q.InsertImpersonation(ctx, sqlc.InsertImpersonationParams{
			ID: id, AdminUserID: p.UserID, TenantID: tenantID, MembershipID: pick.ID, UserID: pick.UserID,
			Reason: reason, Minutes: int32(minutes), CodeHash: codeHash(code), CodeExpiresAt: out.CodeExpiresAt,
		}); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{
			TenantID: tenantID, ActorID: &p.UserID, Action: "platform.impersonate", EntityType: "user", EntityID: &pick.UserID,
			After: map[string]any{"session": id, "as": pick.FullName, "reason": reason, "minutes": minutes},
		}, m)
	})
	if err != nil {
		return ImpersonateCode{}, err
	}
	return out, nil
}

// Redeem exchanges a one-time code for a read-only access token that ends with the session. No refresh token.
func (s *Service) Redeem(ctx context.Context, code string) (ImpersonationToken, error) {
	invalid := apperr.Unauthenticated("invalid_code", "This link has expired or was already used. Start again from the console.")
	now := s.clock.Now()
	var row sqlc.ImpersonationByCodeRow
	err := database.WithTx(ctx, s.db, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		var err error
		row, err = q.ImpersonationByCode(ctx, sqlc.ImpersonationByCodeParams{CodeHash: codeHash(code), Now: now})
		if database.IsNoRows(err) {
			return invalid
		} else if err != nil {
			return err
		}
		until := now.Add(time.Duration(row.Minutes) * time.Minute)
		return q.StartImpersonation(ctx, sqlc.StartImpersonationParams{ID: row.ID, StartedAt: &now, ExpiresAt: &until})
	})
	if err != nil {
		return ImpersonationToken{}, err
	}
	p, err := s.identity.Principal(ctx, row.UserID, row.TenantID)
	if err != nil {
		return ImpersonationToken{}, err
	}
	until := now.Add(time.Duration(row.Minutes) * time.Minute)
	p.Impersonator = &auth.Impersonator{SessionID: row.ID, Name: row.AdminName, Until: until}
	p.ReadOnly = true
	tok, exp, err := s.tokens.IssueUntil(p, now, until)
	if err != nil {
		return ImpersonationToken{}, err
	}
	return ImpersonationToken{AccessToken: tok, TokenType: "Bearer", ExpiresAt: exp}, nil
}

// EndImpersonation records that the session ended early; the tab drops its token.
func (s *Service) EndImpersonation(ctx context.Context, p *auth.Principal) error {
	if p.Impersonator == nil {
		return apperr.Rule("not_impersonating", "This session isn't an impersonation.")
	}
	now := s.clock.Now()
	_, err := sqlc.New(s.db).EndImpersonation(ctx, sqlc.EndImpersonationParams{ID: p.Impersonator.SessionID, At: &now})
	return err
}

// impersonations is a school's recent sessions, newest first.
func (s *Service) impersonations(ctx context.Context, tenantID uuid.UUID) ([]ImpersonationEvent, error) {
	rows, err := sqlc.New(s.db).TenantImpersonations(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	out := make([]ImpersonationEvent, len(rows))
	for i, r := range rows {
		out[i] = ImpersonationEvent{ID: r.ID, By: r.AdminName, As: r.UserName, Reason: r.Reason, Minutes: int(r.Minutes),
			StartedAt: r.StartedAt, ExpiresAt: r.ExpiresAt, EndedAt: r.EndedAt, CreatedAt: r.CreatedAt}
	}
	return out, nil
}
