package admissions

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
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

// FormField is an extra question on the online application form.
type FormField struct {
	Key      string   `json:"key"`
	Label    string   `json:"label"`
	Type     string   `json:"type"` // text | textarea | number | date | select | checkbox
	Required bool     `json:"required"`
	Options  []string `json:"options,omitempty"`
}

// Form is a branch's online application form.
type Form struct {
	BranchID            uuid.UUID   `json:"branch_id"`
	BranchCode          string      `json:"branch_code"`
	AcademicYearID      *uuid.UUID  `json:"academic_year_id"`
	IsOpen              bool        `json:"is_open"`
	ClassIDs            []uuid.UUID `json:"class_ids"`
	Intro               string      `json:"intro"`
	ApplicationFeeMinor int64       `json:"application_fee_minor"`
	Fields              []FormField `json:"fields"`
	ClosesOn            *string     `json:"closes_on"`
	UpdatedAt           *time.Time  `json:"updated_at"`
}

type formRequest struct {
	AcademicYearID      *string     `json:"academic_year_id" validate:"omitempty,uuid"`
	IsOpen              bool        `json:"is_open"`
	ClassIDs            []string    `json:"class_ids" validate:"max=100,dive,uuid"`
	Intro               string      `json:"intro" validate:"max=4000"`
	ApplicationFeeMinor int64       `json:"application_fee_minor" validate:"min=0"`
	Fields              []FormField `json:"fields" validate:"max=20"`
	ClosesOn            *string     `json:"closes_on" validate:"omitempty,datetime=2006-01-02"`
}

var (
	keyRe      = regexp.MustCompile(`^[a-z0-9_]{1,40}$`)
	fieldTypes = []string{"text", "textarea", "number", "date", "select", "checkbox"}
)

// checkFields validates the form's extra questions.
func checkFields(fs []FormField) error {
	seen := map[string]bool{}
	for i, f := range fs {
		at := fmt.Sprintf("fields[%d]", i)
		switch {
		case !keyRe.MatchString(f.Key):
			return fieldErr(at+".key", "format", "Use lower-case letters, digits and _ (up to 40).")
		case seen[f.Key]:
			return fieldErr(at+".key", "unique", "Each question needs its own key.")
		case strings.TrimSpace(f.Label) == "" || len(f.Label) > 200:
			return fieldErr(at+".label", "required", "Give the question a label (up to 200 characters).")
		case !slices.Contains(fieldTypes, f.Type):
			return fieldErr(at+".type", "oneof", "Pick a question type.")
		case f.Type == "select" && (len(f.Options) == 0 || len(f.Options) > 50):
			return fieldErr(at+".options", "required", "A choice question needs 1 to 50 options.")
		}
		for _, o := range f.Options {
			if strings.TrimSpace(o) == "" || len(o) > 120 {
				return fieldErr(at+".options", "format", "Options can't be blank or longer than 120 characters.")
			}
		}
		seen[f.Key] = true
	}
	return nil
}

func parseFields(b []byte) []FormField {
	var fs []FormField
	if json.Unmarshal(b, &fs) != nil || fs == nil {
		return []FormField{}
	}
	return fs
}

// cleanAnswers keeps the answers to known questions, checks their types and (strict: online form) required ones.
func cleanAnswers(fields []FormField, raw json.RawMessage, strict bool) ([]byte, error) {
	in := map[string]json.RawMessage{}
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, fieldErr("answers", "object", "Answers must be an object.")
		}
	}
	out := map[string]any{}
	for _, f := range fields {
		at := "answers." + f.Key
		v, ok := in[f.Key]
		if ok && string(v) == "null" {
			ok = false
		}
		var val any
		if ok {
			switch f.Type {
			case "number":
				var n json.Number
				d := json.NewDecoder(bytes.NewReader(v))
				d.UseNumber()
				if d.Decode(&n) != nil {
					return nil, fieldErr(at, "number", f.Label+": enter a number.")
				}
				val = n
			case "checkbox":
				var b bool
				if json.Unmarshal(v, &b) != nil {
					return nil, fieldErr(at, "boolean", f.Label+": tick or untick the box.")
				}
				if b {
					val = true
				}
			default:
				var s string
				if json.Unmarshal(v, &s) != nil {
					return nil, fieldErr(at, "string", f.Label+": enter text.")
				}
				s = strings.TrimSpace(s)
				limit := 500
				if f.Type == "textarea" {
					limit = 4000
				}
				switch {
				case s == "":
				case len(s) > limit:
					return nil, fieldErr(at, "max", fmt.Sprintf("%s: keep it under %d characters.", f.Label, limit))
				case f.Type == "select" && !slices.Contains(f.Options, s):
					return nil, fieldErr(at, "oneof", f.Label+": pick one of the options.")
				case f.Type == "date":
					if _, err := time.Parse(time.DateOnly, s); err != nil {
						return nil, fieldErr(at, "date", f.Label+": use a date like 2026-04-01.")
					}
					val = s
				default:
					val = s
				}
			}
		}
		if val == nil {
			if strict && f.Required {
				return nil, fieldErr(at, "required", f.Label+" is required.")
			}
			continue
		}
		out[f.Key] = val
	}
	return json.Marshal(out)
}

func formOf(c sqlc.AdmissionFormConfig, code string) Form {
	f := Form{BranchID: c.BranchID, BranchCode: code, AcademicYearID: c.AcademicYearID, IsOpen: c.IsOpen,
		ClassIDs: c.ClassIds, Intro: c.Intro, ApplicationFeeMinor: c.ApplicationFeeMinor, Fields: parseFields(c.Fields),
		ClosesOn: datePtr(c.ClosesOn)}
	if f.ClassIDs == nil {
		f.ClassIDs = []uuid.UUID{}
	}
	if !c.UpdatedAt.IsZero() {
		t := c.UpdatedAt
		f.UpdatedAt = &t
	}
	return f
}

func (s *Service) branch(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.AdmBranchRow, error) {
	if !p.CanAccessBranch(id) {
		return sqlc.AdmBranchRow{}, errBranchScope
	}
	b, err := q.AdmBranch(ctx, sqlc.AdmBranchParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) {
		return b, apperr.NotFound("Branch")
	}
	return b, err
}

// getForm returns the stored form, or a closed default for the branch's active year.
func getForm(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, b sqlc.AdmBranchRow) (Form, error) {
	c, err := q.AdmGetForm(ctx, sqlc.AdmGetFormParams{TenantID: tenantID, BranchID: b.ID})
	if database.IsNoRows(err) {
		c = sqlc.AdmissionFormConfig{BranchID: b.ID}
		if y, err := q.AdmActiveYear(ctx, sqlc.AdmActiveYearParams{TenantID: tenantID, BranchID: b.ID}); err == nil {
			c.AcademicYearID = &y.ID
		}
	} else if err != nil {
		return Form{}, err
	}
	return formOf(c, b.Code), nil
}

// GetForm returns a branch's online form settings.
func (s *Service) GetForm(ctx context.Context, p *auth.Principal, branchID uuid.UUID) (Form, error) {
	var out Form
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		b, err := s.branch(ctx, q, p, branchID)
		if err != nil {
			return err
		}
		out, err = getForm(ctx, q, p.TenantID, b)
		return err
	})
	return out, err
}

// SaveForm stores a branch's online form; opening it needs an open year and at least one class.
func (s *Service) SaveForm(ctx context.Context, p *auth.Principal, branchID uuid.UUID, in formRequest, m audit.Meta) (Form, error) {
	var out Form
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		b, err := s.branch(ctx, q, p, branchID)
		if err != nil {
			return err
		}
		before, err := getForm(ctx, q, p.TenantID, b)
		if err != nil {
			return err
		}
		yearID, err := optUUID("academic_year_id", in.AcademicYearID)
		if err != nil {
			return err
		}
		if yearID == nil { // default: the branch's active year
			yearID = before.AcademicYearID
		}
		if yearID != nil {
			y, err := q.AdmYear(ctx, sqlc.AdmYearParams{TenantID: p.TenantID, ID: *yearID})
			if database.IsNoRows(err) || err == nil && y.BranchID != b.ID {
				return fieldErr("academic_year_id", "exists", "That academic year isn't in this branch.")
			} else if err != nil {
				return err
			}
			if y.Status == "closed" {
				return fieldErr("academic_year_id", "closed", "That academic year is closed.")
			}
		}
		classIDs := make([]uuid.UUID, 0, len(in.ClassIDs))
		for _, raw := range in.ClassIDs {
			id := uuid.MustParse(raw)
			if slices.Contains(classIDs, id) {
				continue
			}
			if _, err := classIn(ctx, q, p.TenantID, b.ID, id); err != nil {
				return fieldErr("class_ids", "exists", "Every class must be in this branch.")
			}
			classIDs = append(classIDs, id)
		}
		fields := in.Fields
		if fields == nil {
			fields = []FormField{}
		}
		for i := range fields {
			fields[i].Key, fields[i].Label = strings.TrimSpace(fields[i].Key), strings.TrimSpace(fields[i].Label)
			if fields[i].Type != "select" {
				fields[i].Options = nil
			}
		}
		if err := checkFields(fields); err != nil {
			return err
		}
		closes, err := parseDate("closes_on", in.ClosesOn)
		if err != nil {
			return err
		}
		if in.IsOpen && yearID == nil {
			return fieldErr("academic_year_id", "required", "Pick the academic year applications are for.")
		}
		if in.IsOpen && len(classIDs) == 0 {
			return fieldErr("class_ids", "required", "Pick at least one class that takes applications.")
		}
		fb, _ := json.Marshal(fields)
		if err := q.AdmUpsertForm(ctx, sqlc.AdmUpsertFormParams{
			ID: newID(), TenantID: p.TenantID, BranchID: b.ID, AcademicYearID: yearID, IsOpen: in.IsOpen,
			ClassIds: classIDs, Intro: strings.TrimSpace(in.Intro), ApplicationFeeMinor: in.ApplicationFeeMinor,
			Fields: fb, ClosesOn: pgDate(closes), UpdatedBy: userPtr(p),
		}); err != nil {
			return err
		}
		if out, err = getForm(ctx, q, p.TenantID, b); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "admissions.form.update", "admission_form", b.ID, b.ID, before, out, m)
	})
	return out, err
}

// ── Public form ──

// PublicForm is what an applicant sees before applying online.
type PublicForm struct {
	School struct {
		Name     string `json:"name"`
		Currency string `json:"currency"`
		BrandHue *int16 `json:"brand_hue"`
	} `json:"school"`
	Branch struct {
		Name string `json:"name"`
		Code string `json:"code"`
	} `json:"branch"`
	AcademicYear        *Named      `json:"academic_year"`
	Open                bool        `json:"open"`
	ClosesOn            *string     `json:"closes_on"`
	Intro               string      `json:"intro"`
	ApplicationFeeMinor int64       `json:"application_fee_minor"`
	Classes             []Named     `json:"classes"`
	Fields              []FormField `json:"fields"`
}

// Named is an id with a display name.
type Named struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// PublicReceipt confirms an online application.
type PublicReceipt struct {
	ApplicationNo       string `json:"application_no"`
	ApplicationFeeMinor int64  `json:"application_fee_minor"`
	Currency            string `json:"currency"`
}

var liveTenant = []string{"trial", "active", "past_due"}

// public runs fn in the tenant of school slug with the branch's form loaded.
func (s *Service) public(ctx context.Context, slug, code string,
	fn func(context.Context, pgx.Tx, *sqlc.Queries, *auth.Principal, PublicForm, sqlc.AdmBranchRow, sqlc.AdmissionFormConfig) error) error {
	t, err := sqlc.New(s.db).AdmPublicTenant(ctx, slug)
	if database.IsNoRows(err) || err == nil && !slices.Contains(liveTenant, t.Status) {
		return errSchool
	} else if err != nil {
		return err
	}
	p := &auth.Principal{TenantID: t.ID}
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		b, err := q.AdmBranchByCode(ctx, sqlc.AdmBranchByCodeParams{TenantID: t.ID, Code: code})
		if database.IsNoRows(err) {
			return errSchool
		} else if err != nil {
			return err
		}
		var out PublicForm
		out.School.Name, out.School.Currency, out.School.BrandHue = t.Name, t.Currency, t.BrandHue
		out.Branch.Name, out.Branch.Code = b.Name, b.Code
		out.Classes, out.Fields = []Named{}, []FormField{}
		c, err := q.AdmGetForm(ctx, sqlc.AdmGetFormParams{TenantID: t.ID, BranchID: b.ID})
		if database.IsNoRows(err) {
			return fn(ctx, tx, q, p, out, sqlc.AdmBranchRow(b), c)
		} else if err != nil {
			return err
		}
		out.Intro, out.ApplicationFeeMinor, out.Fields, out.ClosesOn = c.Intro, c.ApplicationFeeMinor, parseFields(c.Fields), datePtr(c.ClosesOn)
		open := c.IsOpen && c.AcademicYearID != nil
		if c.AcademicYearID != nil {
			y, err := q.AdmYear(ctx, sqlc.AdmYearParams{TenantID: t.ID, ID: *c.AcademicYearID})
			if err != nil {
				return err
			}
			out.AcademicYear = &Named{ID: y.ID, Name: y.Name}
			open = open && y.Status != "closed"
		}
		if c.ClosesOn.Valid {
			open = open && !clockDate(s, t.Timezone).After(c.ClosesOn.Time)
		}
		classes, err := q.AdmClasses(ctx, sqlc.AdmClassesParams{TenantID: t.ID, BranchID: b.ID})
		if err != nil {
			return err
		}
		for _, cl := range classes {
			if slices.Contains(c.ClassIds, cl.ID) {
				out.Classes = append(out.Classes, Named{ID: cl.ID, Name: cl.Name})
			}
		}
		out.Open = open && len(out.Classes) > 0
		return fn(ctx, tx, q, p, out, sqlc.AdmBranchRow(b), c)
	})
}

// PublicForm returns a branch's online form for applicants.
func (s *Service) PublicForm(ctx context.Context, slug, code string) (PublicForm, error) {
	var out PublicForm
	err := s.public(ctx, slug, code, func(_ context.Context, _ pgx.Tx, _ *sqlc.Queries, _ *auth.Principal, f PublicForm, _ sqlc.AdmBranchRow, _ sqlc.AdmissionFormConfig) error {
		out = f
		if !f.Open {
			out.Classes, out.Fields = []Named{}, []FormField{}
		}
		return nil
	})
	return out, err
}

// PublicApply files an online application.
func (s *Service) PublicApply(ctx context.Context, slug, code string, in applicationRequest, m audit.Meta) (PublicReceipt, error) {
	var out PublicReceipt
	err := s.public(ctx, slug, code, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, f PublicForm, b sqlc.AdmBranchRow, c sqlc.AdmissionFormConfig) error {
		if !f.Open {
			return errFormClosed
		}
		classID, err := uuid.Parse(in.ClassID)
		if err != nil || !slices.ContainsFunc(f.Classes, func(n Named) bool { return n.ID == classID }) {
			return fieldErr("class_id", "oneof", "Pick a class that takes applications.")
		}
		answers, err := cleanAnswers(f.Fields, in.Answers, true)
		if err != nil {
			return err
		}
		v, err := applicantValues(in)
		if err != nil {
			return err
		}
		v.classID, v.answers = classID, answers
		_, no, err := s.insertApplication(ctx, tx, q, p, b.ID, *c.AcademicYearID, nil, "online", c.ApplicationFeeMinor, v, m)
		if apperr.As(err) != nil && apperr.As(err).Code == "duplicate_application" {
			return apperr.Conflict("duplicate_application", "An application for this child is already on file. Please contact the school.")
		}
		out = PublicReceipt{ApplicationNo: no, ApplicationFeeMinor: c.ApplicationFeeMinor, Currency: f.School.Currency}
		return err
	})
	return out, err
}
