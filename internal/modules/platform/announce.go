package platform

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Announcement states, computed from the window and archive time.
const (
	AnnScheduled = "scheduled"
	AnnLive      = "live"
	AnnEnded     = "ended"
	AnnArchived  = "archived"
)

// Announcement is one platform announcement as the console sees it.
type Announcement struct {
	ID         uuid.UUID  `json:"id"`
	Title      string     `json:"title"`
	Body       string     `json:"body"`
	Tone       string     `json:"tone"`
	Audience   string     `json:"audience"`
	StartsAt   time.Time  `json:"starts_at"`
	EndsAt     *time.Time `json:"ends_at"`
	State      string     `json:"state"`
	CreatedBy  *string    `json:"created_by"`
	CreatedAt  time.Time  `json:"created_at"`
	Dismissals int64      `json:"dismissals"`
}

// Notice is a live announcement as a school user sees it.
type Notice struct {
	ID          uuid.UUID  `json:"id"`
	Title       string     `json:"title"`
	Body        string     `json:"body"`
	Tone        string     `json:"tone"`
	StartsAt    time.Time  `json:"starts_at"`
	EndsAt      *time.Time `json:"ends_at"`
	Dismissible bool       `json:"dismissible"`
}

// AnnouncementRequest is POST /platform/announcements and PUT /platform/announcements/{id}.
type AnnouncementRequest struct {
	Title    string     `json:"title" validate:"required,max=120"`
	Body     string     `json:"body" validate:"required,max=2000"`
	Tone     string     `json:"tone" validate:"required,oneof=info warning critical"`
	Audience string     `json:"audience" validate:"required,oneof=staff admins"`
	StartsAt *time.Time `json:"starts_at"` // null = now
	EndsAt   *time.Time `json:"ends_at"`
}

// annState is where an announcement is in its life at now.
func annState(now time.Time, starts time.Time, ends, archived *time.Time) string {
	switch {
	case archived != nil:
		return AnnArchived
	case starts.After(now):
		return AnnScheduled
	case ends != nil && !ends.After(now):
		return AnnEnded
	default:
		return AnnLive
	}
}

// audiences are the announcement audiences a school session belongs to. Families see none: announcements
// are for the people who run the school.
func audiences(p *auth.Principal) []string {
	if p.TenantID == uuid.Nil || (p.UserType != "owner" && p.UserType != "staff") {
		return nil
	}
	if p.UserType == "owner" || p.Can("school.subscription.view") {
		return []string{"staff", "admins"}
	}
	return []string{"staff"}
}

// Announcements lists every announcement, newest first.
func (s *Service) Announcements(ctx context.Context) ([]Announcement, error) {
	rows, err := sqlc.New(s.db).PlatformAnnouncements(ctx)
	if err != nil {
		return nil, err
	}
	now := s.clock.Now()
	out := make([]Announcement, len(rows))
	for i, r := range rows {
		out[i] = Announcement{ID: r.ID, Title: r.Title, Body: r.Body, Tone: r.Tone, Audience: r.Audience,
			StartsAt: r.StartsAt, EndsAt: r.EndsAt, State: annState(now, r.StartsAt, r.EndsAt, r.ArchivedAt),
			CreatedBy: r.CreatedByName, CreatedAt: r.CreatedAt, Dismissals: r.Dismissals}
	}
	return out, nil
}

func (s *Service) announcement(ctx context.Context, id uuid.UUID) (Announcement, error) {
	all, err := s.Announcements(ctx)
	if err != nil {
		return Announcement{}, err
	}
	for _, a := range all {
		if a.ID == id {
			return a, nil
		}
	}
	return Announcement{}, apperr.NotFound("announcement")
}

// window checks and fills the announcement's start and end.
func (s *Service) window(req *AnnouncementRequest) (time.Time, error) {
	req.Title, req.Body = strings.TrimSpace(req.Title), strings.TrimSpace(req.Body)
	if req.Title == "" || req.Body == "" {
		return time.Time{}, apperr.Validation([]apperr.FieldError{{Field: "title", Code: "required", Message: "Give the announcement a title and a message."}})
	}
	start := s.clock.Now()
	if req.StartsAt != nil {
		start = *req.StartsAt
	}
	if req.EndsAt != nil && !req.EndsAt.After(start) {
		return time.Time{}, apperr.Validation([]apperr.FieldError{{Field: "ends_at", Code: "after_start", Message: "The end must be after the start."}})
	}
	return start, nil
}

// CreateAnnouncement posts a new announcement; it shows to schools from its start.
func (s *Service) CreateAnnouncement(ctx context.Context, p *auth.Principal, req AnnouncementRequest) (Announcement, error) {
	start, err := s.window(&req)
	if err != nil {
		return Announcement{}, err
	}
	id := uuid.Must(uuid.NewV7())
	if err := sqlc.New(s.db).InsertPlatformAnnouncement(ctx, sqlc.InsertPlatformAnnouncementParams{
		ID: id, Title: req.Title, Body: req.Body, Tone: req.Tone, Audience: req.Audience,
		StartsAt: start, EndsAt: req.EndsAt, CreatedBy: &p.UserID,
	}); err != nil {
		return Announcement{}, err
	}
	return s.announcement(ctx, id)
}

// UpdateAnnouncement edits an announcement that isn't archived. Users who dismissed it don't see it again.
func (s *Service) UpdateAnnouncement(ctx context.Context, id uuid.UUID, req AnnouncementRequest) (Announcement, error) {
	start, err := s.window(&req)
	if err != nil {
		return Announcement{}, err
	}
	n, err := sqlc.New(s.db).UpdatePlatformAnnouncement(ctx, sqlc.UpdatePlatformAnnouncementParams{
		ID: id, Title: req.Title, Body: req.Body, Tone: req.Tone, Audience: req.Audience, StartsAt: start, EndsAt: req.EndsAt,
	})
	if err != nil {
		return Announcement{}, err
	}
	if n == 0 {
		return Announcement{}, apperr.NotFound("announcement")
	}
	return s.announcement(ctx, id)
}

// ArchiveAnnouncement takes an announcement down for good.
func (s *Service) ArchiveAnnouncement(ctx context.Context, id uuid.UUID) (Announcement, error) {
	now := s.clock.Now()
	n, err := sqlc.New(s.db).ArchivePlatformAnnouncement(ctx, sqlc.ArchivePlatformAnnouncementParams{ID: id, At: &now})
	if err != nil {
		return Announcement{}, err
	}
	if n == 0 {
		return Announcement{}, apperr.NotFound("announcement")
	}
	return s.announcement(ctx, id)
}

// Notices are the live announcements for this user that they haven't dismissed.
func (s *Service) Notices(ctx context.Context, p *auth.Principal) ([]Notice, error) {
	aud := audiences(p)
	out := []Notice{}
	if len(aud) == 0 {
		return out, nil
	}
	rows, err := sqlc.New(s.db).LivePlatformAnnouncements(ctx, sqlc.LivePlatformAnnouncementsParams{
		Now: s.clock.Now(), Audiences: aud, UserID: p.UserID,
	})
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out = append(out, Notice{ID: r.ID, Title: r.Title, Body: r.Body, Tone: r.Tone, StartsAt: r.StartsAt,
			EndsAt: r.EndsAt, Dismissible: r.Tone != "critical"})
	}
	return out, nil
}

// DismissNotice hides an announcement for this user. Critical ones stay until they end.
func (s *Service) DismissNotice(ctx context.Context, p *auth.Principal, id uuid.UUID) error {
	q := sqlc.New(s.db)
	tone, err := q.PlatformAnnouncementTone(ctx, id)
	if err != nil {
		if database.IsNoRows(err) {
			return apperr.NotFound("announcement")
		}
		return err
	}
	if tone == "critical" {
		return apperr.Rule("not_dismissible", "Critical announcements stay until they end.")
	}
	return q.DismissPlatformAnnouncement(ctx, sqlc.DismissPlatformAnnouncementParams{AnnouncementID: id, UserID: p.UserID})
}
