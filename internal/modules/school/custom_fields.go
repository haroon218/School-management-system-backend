package school

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/customfields"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Custom field definitions (6.1, D093): the school describes extra fields for students, guardians and staff.

// CustomFieldResponse is one definition.
type CustomFieldResponse struct {
	ID        uuid.UUID `json:"id"`
	Entity    string    `json:"entity"`
	Key       string    `json:"key"`
	Label     string    `json:"label"`
	Type      string    `json:"type"`
	Options   []string  `json:"options"`
	Required  bool      `json:"required"`
	Help      string    `json:"help"`
	InList    bool      `json:"in_list"`
	SortOrder int32     `json:"sort_order"`
	IsActive  bool      `json:"is_active"`
}

type customFieldRequest struct {
	Entity   string   `json:"entity" validate:"required,oneof=student guardian employee"`
	Key      string   `json:"key" validate:"max=200"`
	Label    string   `json:"label" validate:"max=200"`
	Type     string   `json:"type" validate:"max=20"`
	Options  []string `json:"options" validate:"max=200"`
	Required bool     `json:"required"`
	Help     string   `json:"help" validate:"max=200"`
	InList   bool     `json:"in_list"`
	IsActive *bool    `json:"is_active"`
}

// The key, entity and type never change: stored values depend on them.
type customFieldUpdateRequest struct {
	Label    *string   `json:"label" validate:"omitempty,max=60"`
	Options  *[]string `json:"options" validate:"omitempty,max=200"`
	Required *bool     `json:"required"`
	Help     *string   `json:"help" validate:"omitempty,max=200"`
	InList   *bool     `json:"in_list"`
	IsActive *bool     `json:"is_active"`
}

type customFieldOrderRequest struct {
	Entity string      `json:"entity" validate:"required,oneof=student guardian employee"`
	IDs    []uuid.UUID `json:"ids" validate:"required,min=1,max=50"`
}

var errFieldScope = apperr.ForbiddenCode("branch_scope", "Only school-wide admins can change custom fields.")

func customFieldResponse(r sqlc.CustomFieldDef) CustomFieldResponse {
	out := CustomFieldResponse{ID: r.ID, Entity: r.Entity, Key: r.Key, Label: r.Label, Type: r.Type, Options: []string{},
		Required: r.Required, Help: r.Help, InList: r.InList, SortOrder: r.SortOrder, IsActive: r.IsActive}
	_ = json.Unmarshal(r.Options, &out.Options)
	return out
}

func fieldErrs(errs []apperr.FieldError) error {
	if len(errs) > 0 {
		return apperr.Validation(errs)
	}
	return nil
}

// ListCustomFields returns definitions, optionally for one entity. Inactive ones only for settings managers.
func (s *Service) ListCustomFields(ctx context.Context, p *auth.Principal, entity string, inactive bool) ([]CustomFieldResponse, error) {
	if entity != "" && !slices.Contains(customfields.Entities, entity) {
		return nil, apperr.Validation([]apperr.FieldError{{Field: "entity", Code: "invalid_option", Message: "Entity must be student, guardian or employee."}})
	}
	var ent *string
	if entity != "" {
		ent = &entity
	}
	out := []CustomFieldResponse{}
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := sqlc.New(tx).CfList(ctx, sqlc.CfListParams{TenantID: p.TenantID, Entity: ent,
			IncludeInactive: inactive && p.Can("school.settings.manage")})
		for _, r := range rows {
			out = append(out, customFieldResponse(r))
		}
		return err
	})
	return out, err
}

// CreateCustomField adds a definition at the end of its entity's list.
func (s *Service) CreateCustomField(ctx context.Context, p *auth.Principal, in customFieldRequest, m audit.Meta) (CustomFieldResponse, error) {
	if len(p.BranchIDs) > 0 {
		return CustomFieldResponse{}, errFieldScope
	}
	spec, errs := customfields.CheckSpec(customfields.Spec{Key: in.Key, Label: in.Label, Type: in.Type, Options: in.Options, Help: in.Help})
	if err := fieldErrs(errs); err != nil {
		return CustomFieldResponse{}, err
	}
	var out CustomFieldResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		c, err := q.CfCount(ctx, sqlc.CfCountParams{TenantID: p.TenantID, Entity: in.Entity})
		if err != nil {
			return err
		}
		if c.N >= customfields.MaxPerEntity {
			return apperr.Conflict("too_many_fields", fmt.Sprintf("A record type can have up to %d custom fields.", customfields.MaxPerEntity))
		}
		opts, _ := json.Marshal(spec.Options)
		active := in.IsActive == nil || *in.IsActive
		id := uuid.Must(uuid.NewV7())
		r, err := q.CfCreate(ctx, sqlc.CfCreateParams{ID: id, TenantID: p.TenantID, Entity: in.Entity, Key: spec.Key,
			Label: spec.Label, Type: spec.Type, Options: opts, Required: in.Required, Help: spec.Help, InList: in.InList,
			SortOrder: c.MaxOrder + 1, IsActive: active, CreatedBy: &p.UserID})
		if err != nil {
			if _, dup := database.IsUniqueViolation(err); dup {
				return apperr.Validation([]apperr.FieldError{{Field: "key", Code: "taken", Message: "Another field already uses this key."}})
			}
			return err
		}
		out = customFieldResponse(r)
		return s.audit(ctx, tx, p, "school.custom_field.create", "custom_field", id, nil, nil, out, m)
	})
	return out, err
}

// UpdateCustomField changes a definition's label, options, flags or help.
func (s *Service) UpdateCustomField(ctx context.Context, p *auth.Principal, id uuid.UUID, in customFieldUpdateRequest, m audit.Meta) (CustomFieldResponse, error) {
	if len(p.BranchIDs) > 0 {
		return CustomFieldResponse{}, errFieldScope
	}
	var out CustomFieldResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		cur, err := q.CfGet(ctx, sqlc.CfGetParams{TenantID: p.TenantID, ID: id})
		if err != nil {
			return notFound(err, "Custom field")
		}
		before := customFieldResponse(cur)
		spec := customfields.Spec{Key: cur.Key, Label: before.Label, Type: cur.Type, Options: before.Options, Help: before.Help}
		if in.Label != nil {
			spec.Label = *in.Label
		}
		if in.Options != nil {
			spec.Options = *in.Options
		}
		if in.Help != nil {
			spec.Help = *in.Help
		}
		spec, errs := customfields.CheckSpec(spec)
		if err := fieldErrs(errs); err != nil {
			return err
		}
		pick := func(v *bool, def bool) bool {
			if v != nil {
				return *v
			}
			return def
		}
		opts, _ := json.Marshal(spec.Options)
		r, err := q.CfUpdate(ctx, sqlc.CfUpdateParams{Label: spec.Label, Options: opts, Required: pick(in.Required, cur.Required),
			Help: spec.Help, InList: pick(in.InList, cur.InList), IsActive: pick(in.IsActive, cur.IsActive),
			UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: id})
		if err != nil {
			return err
		}
		out = customFieldResponse(r)
		return s.audit(ctx, tx, p, "school.custom_field.update", "custom_field", id, nil, before, out, m)
	})
	return out, err
}

// DeleteCustomField removes a definition nobody has filled in; otherwise it asks to deactivate instead.
func (s *Service) DeleteCustomField(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	if len(p.BranchIDs) > 0 {
		return errFieldScope
	}
	return database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		cur, err := q.CfGet(ctx, sqlc.CfGetParams{TenantID: p.TenantID, ID: id})
		if err != nil {
			return notFound(err, "Custom field")
		}
		n, err := q.CfInUse(ctx, sqlc.CfInUseParams{Entity: cur.Entity, TenantID: p.TenantID, Key: cur.Key})
		if err != nil {
			return err
		}
		if n > 0 {
			return apperr.Conflict("field_in_use", fmt.Sprintf("%d record(s) have a value for “%s”. Turn the field off instead, so their data is kept.", n, cur.Label))
		}
		if err := q.CfDelete(ctx, sqlc.CfDeleteParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "school.custom_field.delete", "custom_field", id, nil, customFieldResponse(cur), nil, m)
	})
}

// OrderCustomFields sets the display order of one entity's fields to the given ids.
func (s *Service) OrderCustomFields(ctx context.Context, p *auth.Principal, in customFieldOrderRequest, m audit.Meta) ([]CustomFieldResponse, error) {
	if len(p.BranchIDs) > 0 {
		return nil, errFieldScope
	}
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		for i, id := range in.IDs {
			if err := q.CfSetOrder(ctx, sqlc.CfSetOrderParams{SortOrder: int32(i + 1), TenantID: p.TenantID, ID: id, Entity: in.Entity}); err != nil {
				return err
			}
		}
		return s.audit(ctx, tx, p, "school.custom_field.order", "custom_field", in.IDs[0], nil, nil, in, m)
	})
	if err != nil {
		return nil, err
	}
	return s.ListCustomFields(ctx, p, in.Entity, true)
}

// ── handlers ──

func (h *handler) listCustomFields(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	out, err := h.svc.ListCustomFields(r.Context(), auth.MustPrincipal(r.Context()), q.Get("entity"), q.Get("include_inactive") == "true")
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) createCustomField(w http.ResponseWriter, r *http.Request) {
	var req customFieldRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.CreateCustomField(r.Context(), auth.MustPrincipal(r.Context()), req, audit.MetaFrom(r))
	respond(w, r, http.StatusCreated, out, err)
}

func (h *handler) updateCustomField(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Custom field")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req customFieldUpdateRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.UpdateCustomField(r.Context(), auth.MustPrincipal(r.Context()), id, req, audit.MetaFrom(r))
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) deleteCustomField(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Custom field")
	if err == nil {
		err = h.svc.DeleteCustomField(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	noContent(w, r, err)
}

func (h *handler) orderCustomFields(w http.ResponseWriter, r *http.Request) {
	var req customFieldOrderRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.OrderCustomFields(r.Context(), auth.MustPrincipal(r.Context()), req, audit.MetaFrom(r))
	respond(w, r, http.StatusOK, out, err)
}
