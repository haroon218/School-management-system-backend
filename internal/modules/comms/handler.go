package comms

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

type handler struct{ svc *Service }

func reply[T any](w http.ResponseWriter, r *http.Request, code int, out T, err error) {
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, code, out)
}

func urlID(r *http.Request, what string) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return uuid.Nil, apperr.NotFound(what)
	}
	return id, nil
}

func optQuery(r *http.Request, key string) *string {
	if v := r.URL.Query().Get(key); v != "" {
		return &v
	}
	return nil
}

func optQueryID(r *http.Request, key string) (*uuid.UUID, error) {
	v := r.URL.Query().Get(key)
	if v == "" {
		return nil, nil
	}
	id, err := uuid.Parse(v)
	if err != nil {
		return nil, apperr.BadRequest("invalid_"+key, key+" must be a UUID.")
	}
	return &id, nil
}

func isTrue(r *http.Request, key string) bool {
	v := r.URL.Query().Get(key)
	return v == "1" || v == "true"
}

// ── Notices (admin) ──

type audienceRequest struct {
	AllStaff     bool     `json:"all_staff"`
	AllGuardians bool     `json:"all_guardians"`
	RoleIDs      []string `json:"role_ids" validate:"max=50,dive,uuid"`
	ClassIDs     []string `json:"class_ids" validate:"max=100,dive,uuid"`
	SectionIDs   []string `json:"section_ids" validate:"max=300,dive,uuid"`
	UserIDs      []string `json:"user_ids" validate:"max=500,dive,uuid"`
}

type announcementRequest struct {
	BranchID    *string         `json:"branch_id" validate:"omitempty,uuid"`
	Title       string          `json:"title" validate:"max=400"`
	Body        string          `json:"body" validate:"max=40000"`
	Audience    audienceRequest `json:"audience"`
	Channels    []string        `json:"channels" validate:"max=2"`
	Attachments []string        `json:"attachments" validate:"max=10,dive,uuid"`
	RequiresAck bool            `json:"requires_ack"`
	PublishAt   *time.Time      `json:"publish_at"`
	ExpiresAt   *time.Time      `json:"expires_at"`
}

func ids(in []string) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(in))
	for _, s := range in {
		out = append(out, uuid.MustParse(s))
	}
	return out
}

func (req announcementRequest) input() AnnouncementInput {
	in := AnnouncementInput{
		Title: req.Title, Body: req.Body, Channels: req.Channels, Attachments: ids(req.Attachments),
		RequiresAck: req.RequiresAck, PublishAt: req.PublishAt, ExpiresAt: req.ExpiresAt,
		Audience: Audience{
			AllStaff: req.Audience.AllStaff, AllGuardians: req.Audience.AllGuardians, RoleIDs: ids(req.Audience.RoleIDs),
			ClassIDs: ids(req.Audience.ClassIDs), SectionIDs: ids(req.Audience.SectionIDs), UserIDs: ids(req.Audience.UserIDs),
		},
	}
	if req.BranchID != nil && *req.BranchID != "" {
		id := uuid.MustParse(*req.BranchID)
		in.BranchID = &id
	}
	return in
}

func (h *handler) list(w http.ResponseWriter, r *http.Request) {
	branch, err := optQueryID(r, "branch_id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	page, err := httpx.ParsePage(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	f := AnnouncementFilter{BranchID: branch, Status: optQuery(r, "status"), Q: optQuery(r, "q")}
	items, meta, err := h.svc.List(r.Context(), auth.MustPrincipal(r.Context()), f, page)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.List(w, items, meta)
}

func (h *handler) create(w http.ResponseWriter, r *http.Request) {
	var req announcementRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.Create(r.Context(), auth.MustPrincipal(r.Context()), req.input(), audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) get(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "Notice")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.Get(r.Context(), auth.MustPrincipal(r.Context()), id)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) update(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "Notice")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req announcementRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.Update(r.Context(), auth.MustPrincipal(r.Context()), id, req.input(), audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) delete(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "Notice")
	if err == nil {
		err = h.svc.Delete(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (h *handler) publish(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "Notice")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.Publish(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) archive(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "Notice")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.Archive(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) receipts(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "Notice")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.Receipts(r.Context(), auth.MustPrincipal(r.Context()), id, isTrue(r, "pending"))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) lookups(w http.ResponseWriter, r *http.Request) {
	branch, err := optQueryID(r, "branch_id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.Lookups(r.Context(), auth.MustPrincipal(r.Context()), branch)
	reply(w, r, http.StatusOK, out, err)
}

type audienceCountRequest struct {
	BranchID *string         `json:"branch_id" validate:"omitempty,uuid"`
	Audience audienceRequest `json:"audience"`
}

func (h *handler) countAudience(w http.ResponseWriter, r *http.Request) {
	var req audienceCountRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	in := announcementRequest{BranchID: req.BranchID, Audience: req.Audience}.input()
	out, err := h.svc.CountAudience(r.Context(), auth.MustPrincipal(r.Context()), in.BranchID, in.Audience)
	reply(w, r, http.StatusOK, out, err)
}

// ── My notices & inbox ──

func (h *handler) feed(w http.ResponseWriter, r *http.Request) {
	page, err := httpx.ParsePage(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	items, meta, err := h.svc.Feed(r.Context(), auth.MustPrincipal(r.Context()), isTrue(r, "unread"), page)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.List(w, items, meta)
}

func (h *handler) feedItem(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "Notice")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.FeedItem(r.Context(), auth.MustPrincipal(r.Context()), id)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) acknowledge(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "Notice")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.Acknowledge(r.Context(), auth.MustPrincipal(r.Context()), id)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) attachment(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "Notice")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	fileID, err := uuid.Parse(chi.URLParam(r, "fileId"))
	if err != nil {
		httpx.Error(w, r, apperr.NotFound("File"))
		return
	}
	out, err := h.svc.Attachment(r.Context(), auth.MustPrincipal(r.Context()), id, fileID)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) inbox(w http.ResponseWriter, r *http.Request) {
	page, err := httpx.ParsePage(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	items, meta, err := h.svc.Inbox(r.Context(), auth.MustPrincipal(r.Context()), isTrue(r, "unread"), page)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.List(w, items, meta)
}

func (h *handler) unread(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.UnreadCounts(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) readNotification(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "Notification")
	if err == nil {
		err = h.svc.ReadNotification(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (h *handler) readAll(w http.ResponseWriter, r *http.Request) {
	n, err := h.svc.ReadAll(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, map[string]int64{"updated": n}, err)
}

// ── Templates & deliveries ──

type templateRequest struct {
	EventKey string `json:"event_key" validate:"required,max=60"`
	Channel  string `json:"channel" validate:"required,oneof=in_app email sms"`
	Subject  string `json:"subject" validate:"max=200"`
	Body     string `json:"body" validate:"max=4000"`
	IsActive bool   `json:"is_active"`
}

func (h *handler) templates(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Templates(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) saveTemplate(w http.ResponseWriter, r *http.Request) {
	var req templateRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.SaveTemplate(r.Context(), auth.MustPrincipal(r.Context()), TemplateInput(req), audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) resetTemplate(w http.ResponseWriter, r *http.Request) {
	ev, ch := r.URL.Query().Get("event_key"), r.URL.Query().Get("channel")
	if ev == "" || ch == "" {
		httpx.Error(w, r, apperr.BadRequest("missing_template", "event_key and channel are required."))
		return
	}
	out, err := h.svc.ResetTemplate(r.Context(), auth.MustPrincipal(r.Context()), ev, ch, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) deliveries(w http.ResponseWriter, r *http.Request) {
	ann, err := optQueryID(r, "announcement_id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	page, err := httpx.ParsePage(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	f := DeliveryFilter{Channel: optQuery(r, "channel"), Status: optQuery(r, "status"), EventKey: optQuery(r, "event_key"),
		AnnouncementID: ann, Q: optQuery(r, "q")}
	items, meta, err := h.svc.Deliveries(r.Context(), auth.MustPrincipal(r.Context()), f, page)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.List(w, items, meta)
}

func (h *handler) deliveryStats(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.DeliveryStats(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}

// ── Messaging (/my/threads) ──

func (h *handler) myThreads(w http.ResponseWriter, r *http.Request) {
	student, err := optQueryID(r, "student_id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	page, err := httpx.ParsePage(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	items, meta, err := h.svc.MyThreads(r.Context(), auth.MustPrincipal(r.Context()), student, page)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.List(w, items, meta)
}

func (h *handler) threadRecipients(w http.ResponseWriter, r *http.Request) {
	student, err := optQueryID(r, "student_id")
	if err == nil && student == nil {
		err = apperr.BadRequest("student_id_required", "student_id is required.")
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.ThreadRecipients(r.Context(), auth.MustPrincipal(r.Context()), *student)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) startThread(w http.ResponseWriter, r *http.Request) {
	var req startThreadRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.StartThread(r.Context(), auth.MustPrincipal(r.Context()), req)
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) getThread(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "Conversation")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.GetThread(r.Context(), auth.MustPrincipal(r.Context()), id)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) olderMessages(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "Conversation")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	page, err := httpx.ParsePage(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	items, meta, err := h.svc.OlderMessages(r.Context(), auth.MustPrincipal(r.Context()), id, page)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.List(w, items, meta)
}

func (h *handler) reply(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "Conversation")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req messageRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.Reply(r.Context(), auth.MustPrincipal(r.Context()), id, req)
	reply(w, r, http.StatusCreated, out, err)
}
