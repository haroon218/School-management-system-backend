// Package documents implements M22 Documents & certificates (2.7, D040): certificate templates with
// placeholders, bulk issuing with serial numbers and a verification QR, the issued register, PDFs,
// revocation and public verification.
package documents

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/clock"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/pdf"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Numbers draws gap-free numbers from School Setup's sequences inside tx (kind "certificate").
type Numbers interface {
	NextNumber(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, kind string, branchID *uuid.UUID) (string, error)
}

// Service implements M22.
type Service struct {
	db      *pgxpool.Pool
	clock   clock.Clock
	pdf     pdf.Renderer
	numbers Numbers
	appURL  string
}

var (
	errTemplate    = apperr.NotFound("Template")
	errIssued      = apperr.NotFound("Certificate")
	errBranchScope = apperr.ForbiddenCode("branch_scope", "You can only issue and view certificates of your own branches.")
	errInactive    = apperr.Conflict("template_inactive", "This template is switched off; turn it on to issue from it.")
	errNameTaken   = apperr.Conflict("template_name_taken", "Another template already has this name.")
	errRevoked     = apperr.Conflict("already_revoked", "This certificate is already revoked.")
	errPDFOff      = apperr.Unavailable("pdf_unavailable", "PDF downloads aren't set up on this server.")
)

var (
	types        = []string{"bonafide", "character", "leaving", "custom"}
	pageSizes    = []string{"A4", "A5", "Letter"}
	orientations = []string{"portrait", "landscape"}
)

func newID() uuid.UUID { return uuid.Must(uuid.NewV7()) }

func (s *Service) tx(ctx context.Context, p *auth.Principal, fn func(context.Context, pgx.Tx, *sqlc.Queries) error) error {
	return database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		return fn(ctx, tx, sqlc.New(tx))
	})
}

func (s *Service) audit(ctx context.Context, tx pgx.Tx, p *auth.Principal, action, entity string, id uuid.UUID,
	branchID *uuid.UUID, before, after any, m audit.Meta) error {
	return audit.Write(ctx, tx, audit.Entry{
		TenantID: p.TenantID, ActorID: userPtr(p), Action: action, EntityType: entity, EntityID: &id,
		BranchID: branchID, Before: before, After: after,
	}, m)
}

func userPtr(p *auth.Principal) *uuid.UUID {
	if p.UserID == uuid.Nil {
		return nil
	}
	id := p.UserID
	return &id
}

func fieldErr(field, code, msg string) error {
	return apperr.Validation([]apperr.FieldError{{Field: field, Code: code, Message: msg}})
}

// verificationCode is 10 characters from an alphabet without look-alikes (0/O, 1/I/L).
func verificationCode() string {
	const alphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"
	b := make([]byte, 10)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}

// ── Templates ──

// Template is a certificate design.
type Template struct {
	ID           uuid.UUID `json:"id"`
	Type         string    `json:"type"`
	Name         string    `json:"name"`
	Title        string    `json:"title"`
	Body         string    `json:"body"`
	Signatory    string    `json:"signatory"`
	PageSize     string    `json:"page_size"`
	Orientation  string    `json:"orientation"`
	IsActive     bool      `json:"is_active"`
	CustomFields []string  `json:"custom_fields"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func toTemplate(t sqlc.DocumentTemplate) Template {
	return Template{ID: t.ID, Type: t.Type, Name: t.Name, Title: t.Title, Body: t.Body, Signatory: t.Signatory,
		PageSize: t.PageSize, Orientation: t.Orientation, IsActive: t.IsActive,
		CustomFields: customFields(t.Title, t.Body), UpdatedAt: t.UpdatedAt}
}

type templateRequest struct {
	Type        string `json:"type"`
	Name        string `json:"name"`
	Title       string `json:"title"`
	Body        string `json:"body"`
	Signatory   string `json:"signatory"`
	PageSize    string `json:"page_size"`
	Orientation string `json:"orientation"`
	IsActive    *bool  `json:"is_active"`
}

// clean normalises and validates a template request.
func (in *templateRequest) clean() error {
	in.Name, in.Title, in.Signatory = strings.TrimSpace(in.Name), strings.TrimSpace(in.Title), strings.TrimSpace(in.Signatory)
	in.Body = strings.TrimSpace(strings.ReplaceAll(in.Body, "\r\n", "\n"))
	if in.PageSize == "" {
		in.PageSize = "A4"
	}
	if in.Orientation == "" {
		in.Orientation = "portrait"
	}
	if in.Signatory == "" {
		in.Signatory = "Principal"
	}
	var fe []apperr.FieldError
	add := func(f, c, m string) { fe = append(fe, apperr.FieldError{Field: f, Code: c, Message: m}) }
	if !slices.Contains(types, in.Type) {
		add("type", "enum", "Pick bonafide, character, leaving or custom.")
	}
	if n := utf8.RuneCountInString(in.Name); n == 0 || n > 120 {
		add("name", "length", "Give the template a name (up to 120 characters).")
	}
	if n := utf8.RuneCountInString(in.Title); n == 0 || n > 200 {
		add("title", "length", "Give the certificate a heading (up to 200 characters).")
	}
	if n := utf8.RuneCountInString(in.Body); n == 0 || n > 10000 {
		add("body", "length", "Write the certificate text (up to 10,000 characters).")
	}
	if utf8.RuneCountInString(in.Signatory) > 80 {
		add("signatory", "length", "Keep the signatory under 80 characters.")
	}
	if !slices.Contains(pageSizes, in.PageSize) {
		add("page_size", "enum", "Pick A4, A5 or Letter.")
	}
	if !slices.Contains(orientations, in.Orientation) {
		add("orientation", "enum", "Pick portrait or landscape.")
	}
	for _, f := range []struct{ field, text string }{{"title", in.Title}, {"body", in.Body}} {
		if _, bad := placeholders(f.text); len(bad) > 0 {
			msg := "Unknown placeholder {{" + bad[0] + "}}; pick one from the list or use {{custom.your_field}}."
			if bad[0] == "{{" {
				msg = "A placeholder isn't closed; write it as {{student.name}}."
			}
			add(f.field, "placeholder", msg)
		}
	}
	if len(fe) > 0 {
		return apperr.Validation(fe)
	}
	return nil
}

// ListTemplates lists templates (active only unless all).
func (s *Service) ListTemplates(ctx context.Context, p *auth.Principal, all bool) ([]Template, error) {
	out := []Template{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.DocTemplates(ctx, sqlc.DocTemplatesParams{TenantID: p.TenantID, IncludeInactive: all})
		for _, r := range rows {
			out = append(out, toTemplate(r))
		}
		return err
	})
	return out, err
}

// GetTemplate returns one template.
func (s *Service) GetTemplate(ctx context.Context, p *auth.Principal, id uuid.UUID) (Template, error) {
	var out Template
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		t, err := q.DocTemplate(ctx, sqlc.DocTemplateParams{TenantID: p.TenantID, ID: id})
		if database.IsNoRows(err) {
			return errTemplate
		}
		out = toTemplate(t)
		return err
	})
	return out, err
}

func nameErr(err error) error {
	if _, ok := database.IsUniqueViolation(err); ok {
		return errNameTaken
	}
	return err
}

// CreateTemplate adds a template.
func (s *Service) CreateTemplate(ctx context.Context, p *auth.Principal, in templateRequest, m audit.Meta) (Template, error) {
	if err := in.clean(); err != nil {
		return Template{}, err
	}
	var out Template
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		t, err := q.DocCreateTemplate(ctx, sqlc.DocCreateTemplateParams{ID: newID(), TenantID: p.TenantID, Type: in.Type,
			Name: in.Name, Title: in.Title, Body: in.Body, Signatory: in.Signatory, PageSize: in.PageSize,
			Orientation: in.Orientation, IsActive: in.IsActive == nil || *in.IsActive, Actor: userPtr(p)})
		if err != nil {
			return nameErr(err)
		}
		out = toTemplate(t)
		return s.audit(ctx, tx, p, "documents.template.created", "document_template", t.ID, nil, nil, out, m)
	})
	return out, err
}

// UpdateTemplate replaces a template; certificates already issued keep their snapshot.
func (s *Service) UpdateTemplate(ctx context.Context, p *auth.Principal, id uuid.UUID, in templateRequest, m audit.Meta) (Template, error) {
	if err := in.clean(); err != nil {
		return Template{}, err
	}
	var out Template
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		cur, err := q.DocTemplate(ctx, sqlc.DocTemplateParams{TenantID: p.TenantID, ID: id})
		if database.IsNoRows(err) {
			return errTemplate
		}
		if err != nil {
			return err
		}
		active := cur.IsActive
		if in.IsActive != nil {
			active = *in.IsActive
		}
		t, err := q.DocUpdateTemplate(ctx, sqlc.DocUpdateTemplateParams{TenantID: p.TenantID, ID: id, Type: in.Type,
			Name: in.Name, Title: in.Title, Body: in.Body, Signatory: in.Signatory, PageSize: in.PageSize,
			Orientation: in.Orientation, IsActive: active, Actor: userPtr(p)})
		if err != nil {
			return nameErr(err)
		}
		out = toTemplate(t)
		return s.audit(ctx, tx, p, "documents.template.updated", "document_template", id, nil, toTemplate(cur), out, m)
	})
	return out, err
}

// DeleteTemplate removes a template; issued certificates keep their snapshot.
func (s *Service) DeleteTemplate(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		cur, err := q.DocTemplate(ctx, sqlc.DocTemplateParams{TenantID: p.TenantID, ID: id})
		if database.IsNoRows(err) {
			return errTemplate
		}
		if err != nil {
			return err
		}
		if _, err := q.DocDeleteTemplate(ctx, sqlc.DocDeleteTemplateParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "documents.template.deleted", "document_template", id, nil, toTemplate(cur), nil, m)
	})
}

// starters are the templates "Add starter templates" installs.
var starters = []templateRequest{
	{Type: "bonafide", Name: "Bonafide certificate", Title: "Bonafide Certificate", Signatory: "Principal",
		Body: "This is to certify that {{student.name}}, {{student.son_daughter}} of {{guardian.name}}, admission number " +
			"{{student.admission_no}}, is a bonafide student of {{school.name}}, {{branch.name}}, enrolled in {{class.name}} " +
			"(section {{section.name}}) for the academic year {{year.name}}.\n\n{{student.His_Her}} date of birth as per " +
			"school records is {{student.dob}}.\n\nThis certificate is issued on request for {{custom.purpose}}."},
	{Type: "character", Name: "Character certificate", Title: "Character Certificate", Signatory: "Principal",
		Body: "This is to certify that {{student.name}}, {{student.son_daughter}} of {{guardian.name}}, has been a student of " +
			"this school since {{student.admission_date}} under admission number {{student.admission_no}} and is " +
			"presently in {{class.name}}.\n\nDuring this period {{student.his_her}} conduct and character have been " +
			"{{custom.conduct}}. We wish {{student.him_her}} every success in life."},
	{Type: "leaving", Name: "School leaving certificate", Title: "School Leaving Certificate", Signatory: "Principal",
		Body: "This is to certify that {{student.name}}, {{student.son_daughter}} of {{guardian.name}}, born on " +
			"{{student.dob}}, was admitted to this school on {{student.admission_date}} under admission number " +
			"{{student.admission_no}}.\n\n{{student.He_She}} left the school on {{custom.leaving_date}} while studying in " +
			"{{class.name}}. Reason for leaving: {{custom.reason}}.\n\nAll dues have been cleared. {{student.His_Her}} " +
			"conduct during the stay was {{custom.conduct}}."},
}

// InstallStarters adds the starter templates whose names aren't taken yet; returns every template.
func (s *Service) InstallStarters(ctx context.Context, p *auth.Principal, m audit.Meta) ([]Template, error) {
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		names, err := q.DocTemplateNames(ctx, p.TenantID)
		if err != nil {
			return err
		}
		for _, st := range starters {
			if slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, st.Name) }) {
				continue
			}
			in := st
			if err := in.clean(); err != nil {
				return err
			}
			t, err := q.DocCreateTemplate(ctx, sqlc.DocCreateTemplateParams{ID: newID(), TenantID: p.TenantID, Type: in.Type,
				Name: in.Name, Title: in.Title, Body: in.Body, Signatory: in.Signatory, PageSize: in.PageSize,
				Orientation: in.Orientation, IsActive: true, Actor: userPtr(p)})
			if err != nil {
				return err
			}
			if err := s.audit(ctx, tx, p, "documents.template.created", "document_template", t.ID, nil, nil, toTemplate(t), m); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.ListTemplates(ctx, p, true)
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}
