package comms

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/storage"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

var (
	errFile    = apperr.NotFound("File")
	errStorage = apperr.Unavailable("storage_unavailable", "File storage is not configured on this server.")
)

// LookupRole is a staff role a notice can target.
type LookupRole struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	Code string    `json:"code"`
}

// LookupSection is a section of the active year.
type LookupSection struct {
	ID         uuid.UUID `json:"id"`
	Name       string    `json:"name"`
	ClassID    uuid.UUID `json:"class_id"`
	ClassName  string    `json:"class_name"`
	BranchName string    `json:"branch_name"`
}

// Lookups is what the notice composer needs to pick an audience, without iam / academics permissions.
type Lookups struct {
	Roles      []LookupRole    `json:"roles"`
	Sections   []LookupSection `json:"sections"`
	SMSEnabled bool            `json:"sms_enabled"`
}

// AudienceCount previews how many people a notice would reach and on which channels.
type AudienceCount struct {
	People int `json:"people"`
	InApp  int `json:"in_app"`
	Email  int `json:"email"`
	SMS    int `json:"sms"`
}

func (s *Service) branchAllowed(p *auth.Principal, branchID *uuid.UUID) bool {
	return !(branchID == nil && len(p.BranchIDs) > 0 || branchID != nil && !p.CanAccessBranch(*branchID))
}

// Lookups returns roles and active-year sections (of branchID, or every branch).
func (s *Service) Lookups(ctx context.Context, p *auth.Principal, branchID *uuid.UUID) (Lookups, error) {
	out := Lookups{Roles: []LookupRole{}, Sections: []LookupSection{}, SMSEnabled: s.sms.Enabled()}
	if !s.branchAllowed(p, branchID) {
		return out, errBranchScope
	}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		roles, err := q.CommLookupRoles(ctx, p.TenantID)
		if err != nil {
			return err
		}
		for _, r := range roles {
			out.Roles = append(out.Roles, LookupRole(r))
		}
		secs, err := q.CommLookupSections(ctx, sqlc.CommLookupSectionsParams{TenantID: p.TenantID, BranchID: branchID})
		for _, r := range secs {
			out.Sections = append(out.Sections, LookupSection(r))
		}
		return err
	})
	return out, err
}

// CountAudience previews who an audience reaches, de-duplicated the way publishing does.
func (s *Service) CountAudience(ctx context.Context, p *auth.Principal, branchID *uuid.UUID, a Audience) (AudienceCount, error) {
	var out AudienceCount
	if !s.branchAllowed(p, branchID) {
		return out, errBranchScope
	}
	a.normalize()
	if a.empty() {
		return out, nil
	}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := s.audience(ctx, q, p.TenantID, Announcement{BranchID: branchID, Audience: a})
		users, emails, phones := map[uuid.UUID]bool{}, map[string]bool{}, map[string]bool{}
		for _, r := range rows {
			if r.UserID != uuid.Nil {
				users[r.UserID] = true
			}
			if r.Email != "" {
				emails[r.Email] = true
			}
			if r.Phone != "" {
				phones[r.Phone] = true
			}
		}
		out = AudienceCount{People: len(rows), InApp: len(users), Email: len(emails), SMS: len(phones)}
		if !s.sms.Enabled() {
			out.SMS = 0
		}
		return err
	})
	return out, err
}

// AttachmentLink is a short-lived download link for a notice attachment.
type AttachmentLink struct {
	FileName  string    `json:"file_name"`
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

const attachmentTTL = 5 * time.Minute

// Attachment lets a recipient download a file attached to a notice they received.
func (s *Service) Attachment(ctx context.Context, p *auth.Principal, noticeID, fileID uuid.UUID) (AttachmentLink, error) {
	var key, name string
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		item, err := q.CommFeedItem(ctx, sqlc.CommFeedItemParams{TenantID: p.TenantID, UserID: p.UserID, ID: noticeID})
		if database.IsNoRows(err) {
			return errAnnouncement
		} else if err != nil {
			return err
		}
		if !slices.Contains(item.Attachments, fileID) {
			return errFile
		}
		f, err := q.CommFileKey(ctx, sqlc.CommFileKeyParams{TenantID: p.TenantID, ID: fileID})
		if database.IsNoRows(err) {
			return errFile
		}
		key, name = f.BucketKey, f.FileName
		return err
	})
	if err != nil {
		return AttachmentLink{}, err
	}
	url, err := s.store.PresignGet(ctx, key, name, attachmentTTL)
	if errors.Is(err, storage.ErrDisabled) {
		return AttachmentLink{}, errStorage
	} else if err != nil {
		return AttachmentLink{}, err
	}
	return AttachmentLink{FileName: name, URL: url, ExpiresAt: s.clock.Now().UTC().Add(attachmentTTL)}, nil
}
