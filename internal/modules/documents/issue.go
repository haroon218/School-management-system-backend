package documents

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/clock"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/core/pdf"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// MaxBatch caps one issue or bulk download.
const MaxBatch = 200

func longDate(t time.Time) string { return t.Format("2 January 2006") }

func pgLong(d pgtype.Date) string {
	if !d.Valid {
		return ""
	}
	return longDate(d.Time)
}

func formatAddress(raw []byte) string {
	var a map[string]string
	if json.Unmarshal(raw, &a) != nil {
		return ""
	}
	var parts []string
	for _, k := range []string{"line1", "line2", "city", "state", "postal_code"} {
		if v := strings.TrimSpace(a[k]); v != "" {
			parts = append(parts, v)
		}
	}
	return strings.Join(parts, ", ")
}

func toHeader(h sqlc.DocHeaderRow) header {
	contact := []string{h.BranchName}
	for _, v := range []string{formatAddress(h.Address), h.Phone, h.Email} {
		if v != "" {
			contact = append(contact, v)
		}
	}
	return header{School: h.SchoolName, Affiliation: h.Affiliation, Motto: h.Motto, Contact: strings.Join(contact, " · ")}
}

// studentVars are a student's placeholder values.
func studentVars(h sqlc.DocHeaderRow, st sqlc.DocStudentsRow) map[string]string {
	pron := map[string][4]string{"male": {"he", "his", "him", "son"}, "female": {"she", "her", "her", "daughter"}}
	pr, ok := pron[st.Gender]
	if !ok {
		pr = [4]string{"they", "their", "them", "child"}
	}
	up := func(s string) string { return strings.ToUpper(s[:1]) + s[1:] }
	return map[string]string{
		"school.name": h.SchoolName, "school.affiliation": h.Affiliation, "branch.name": h.BranchName,
		"branch.address": formatAddress(h.Address),
		"student.name":   st.FullName, "student.first_name": st.FirstName, "student.last_name": st.LastName,
		"student.admission_no": st.AdmissionNo, "student.dob": pgLong(st.Dob), "student.gender": st.Gender,
		"student.admission_date": pgLong(st.AdmissionDate), "student.roll_no": st.RollNo, "student.left_on": pgLong(st.LeftOn),
		"student.he_she": pr[0], "student.He_She": up(pr[0]), "student.his_her": pr[1], "student.His_Her": up(pr[1]),
		"student.him_her": pr[2], "student.son_daughter": pr[3],
		"guardian.name": st.GuardianName, "guardian.relation": st.GuardianRelationship,
		"class.name": st.ClassName, "section.name": st.SectionName, "year.name": st.YearName,
	}
}

// fillPlain replaces placeholders without escaping (stored titles and names, never HTML).
func fillPlain(s string, vars map[string]string) string {
	return tokenRe.ReplaceAllStringFunc(s, func(tok string) string { return vars[tokenRe.FindStringSubmatch(tok)[1]] })
}

// customValues trims the values and checks every custom field of the template has one.
func customValues(fields []string, raw map[string]string) (map[string]string, error) {
	out := map[string]string{}
	var fe []apperr.FieldError
	for _, f := range fields {
		v := strings.TrimSpace(raw[f])
		switch {
		case v == "":
			fe = append(fe, apperr.FieldError{Field: "custom." + f, Code: "required", Message: "Fill in " + strings.ReplaceAll(f, "_", " ") + "."})
		case utf8.RuneCountInString(v) > 500:
			fe = append(fe, apperr.FieldError{Field: "custom." + f, Code: "length", Message: "Keep it under 500 characters."})
		}
		out["custom."+f] = v
	}
	if len(fe) > 0 {
		return nil, apperr.Validation(fe)
	}
	return out, nil
}

func (s *Service) verifyURL(slug, code string) string {
	return strings.TrimRight(s.appURL, "/") + "/verify/" + slug + "/" + code
}

func (s *Service) branchHeader(ctx context.Context, q *sqlc.Queries, p *auth.Principal, branchID uuid.UUID) (sqlc.DocHeaderRow, error) {
	if !p.CanAccessBranch(branchID) {
		return sqlc.DocHeaderRow{}, errBranchScope
	}
	h, err := q.DocHeader(ctx, sqlc.DocHeaderParams{TenantID: p.TenantID, BranchID: branchID})
	if database.IsNoRows(err) {
		return h, fieldErr("branch_id", "exists", "Pick one of your branches.")
	}
	return h, err
}

// students loads ids (deduplicated, in order) and checks they belong to the branch.
func students(ctx context.Context, q *sqlc.Queries, p *auth.Principal, branchID uuid.UUID, ids []uuid.UUID) ([]sqlc.DocStudentsRow, error) {
	rows, err := q.DocStudents(ctx, sqlc.DocStudentsParams{TenantID: p.TenantID, Ids: ids})
	if err != nil {
		return nil, err
	}
	out := make([]sqlc.DocStudentsRow, 0, len(ids))
	for _, id := range ids {
		i := slices.IndexFunc(rows, func(r sqlc.DocStudentsRow) bool { return r.ID == id })
		if i < 0 || rows[i].BranchID != branchID {
			return nil, fieldErr("student_ids", "exists", "Pick students of this branch.")
		}
		out = append(out, rows[i])
	}
	return out, nil
}

func dedupe(ids []uuid.UUID) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// ── Preview ──

type previewRequest struct {
	TemplateID *uuid.UUID        `json:"template_id"`
	Template   *templateRequest  `json:"template"`
	BranchID   uuid.UUID         `json:"branch_id"`
	StudentID  *uuid.UUID        `json:"student_id"`
	Custom     map[string]string `json:"custom"`
}

// Preview is a rendered sample page.
type Preview struct {
	HTML string `json:"html"`
}

// Preview renders a saved or unsaved template for a student, or with sample values.
func (s *Service) Preview(ctx context.Context, p *auth.Principal, in previewRequest) (Preview, error) {
	var out Preview
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var t templateRequest
		switch {
		case in.Template != nil:
			t = *in.Template
			if t.Name == "" {
				t.Name = "Preview"
			}
			if err := t.clean(); err != nil {
				return err
			}
		case in.TemplateID != nil:
			row, err := q.DocTemplate(ctx, sqlc.DocTemplateParams{TenantID: p.TenantID, ID: *in.TemplateID})
			if database.IsNoRows(err) {
				return errTemplate
			}
			if err != nil {
				return err
			}
			t = templateRequest{Title: row.Title, Body: row.Body, Signatory: row.Signatory, PageSize: row.PageSize, Orientation: row.Orientation}
		default:
			return fieldErr("template_id", "required", "Pick a template.")
		}
		h, err := s.branchHeader(ctx, q, p, in.BranchID)
		if err != nil {
			return err
		}
		vars := sampleVars()
		vars["school.name"], vars["branch.name"], vars["school.affiliation"] = h.SchoolName, h.BranchName, h.Affiliation
		vars["branch.address"] = formatAddress(h.Address)
		if in.StudentID != nil {
			sts, err := students(ctx, q, p, in.BranchID, []uuid.UUID{*in.StudentID})
			if err != nil {
				return err
			}
			vars = studentVars(h, sts[0])
			vars["certificate.serial_no"] = "CRT-PREVIEW"
		}
		vars["certificate.date"] = longDate(clock.DateIn(s.clock.Now(), h.Timezone))
		for _, f := range customFields(t.Title, t.Body) {
			v := strings.TrimSpace(in.Custom[f])
			if v == "" {
				v = "[" + strings.ReplaceAll(f, "_", " ") + "]"
			}
			vars["custom."+f] = v
		}
		pg := renderPage(page{Title: t.Title, Body: t.Body, Signatory: t.Signatory, PageSize: t.PageSize,
			Orientation: t.Orientation, Header: toHeader(h), Vars: vars, VerifyURL: s.verifyURL(h.Slug, "PREVIEW"), Code: "PREVIEW"})
		out.HTML = document([]string{pg}, nil)
		return nil
	})
	return out, err
}

// ── Issue ──

type issueRequest struct {
	TemplateID uuid.UUID         `json:"template_id"`
	BranchID   uuid.UUID         `json:"branch_id"`
	StudentIDs []uuid.UUID       `json:"student_ids"`
	Custom     map[string]string `json:"custom"`
	IssueDate  *string           `json:"issue_date"`
}

// Issued is an issued certificate in the register.
type Issued struct {
	ID               uuid.UUID  `json:"id"`
	BranchID         uuid.UUID  `json:"branch_id"`
	TemplateID       *uuid.UUID `json:"template_id"`
	Type             string     `json:"type"`
	Title            string     `json:"title"`
	SerialNo         string     `json:"serial_no"`
	StudentID        uuid.UUID  `json:"student_id"`
	StudentName      string     `json:"student_name"`
	AdmissionNo      string     `json:"admission_no"`
	VerificationCode string     `json:"verification_code"`
	IssuedAt         time.Time  `json:"issued_at"`
	IssuedByName     string     `json:"issued_by_name"`
	RevokedAt        *time.Time `json:"revoked_at"`
	RevokeReason     *string    `json:"revoke_reason"`
}

// IssuedDetail adds the printable page, the values used and the verification link.
type IssuedDetail struct {
	Issued
	VerifyURL string            `json:"verify_url"`
	Values    map[string]string `json:"values"`
	HTML      string            `json:"html"`
}

func fromRow(d sqlc.IssuedDocument, by string) Issued {
	return Issued{ID: d.ID, BranchID: d.BranchID, TemplateID: d.TemplateID, Type: d.Type, Title: d.Title,
		SerialNo: d.SerialNo, StudentID: d.SubjectID, StudentName: d.SubjectName, AdmissionNo: d.SubjectRef,
		VerificationCode: d.VerificationCode, IssuedAt: d.IssuedAt, IssuedByName: by, RevokedAt: d.RevokedAt,
		RevokeReason: d.RevokeReason}
}

// Issue issues the template to each student: one serial number, verification code and snapshot each.
func (s *Service) Issue(ctx context.Context, p *auth.Principal, in issueRequest, m audit.Meta) ([]Issued, error) {
	ids := dedupe(in.StudentIDs)
	if len(ids) == 0 || len(ids) > MaxBatch {
		return nil, fieldErr("student_ids", "length", "Pick between 1 and 200 students.")
	}
	out := []Issued{}
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		t, err := q.DocTemplate(ctx, sqlc.DocTemplateParams{TenantID: p.TenantID, ID: in.TemplateID})
		if database.IsNoRows(err) {
			return fieldErr("template_id", "exists", "Pick a template.")
		}
		if err != nil {
			return err
		}
		if !t.IsActive {
			return errInactive
		}
		custom, err := customValues(customFields(t.Title, t.Body), in.Custom)
		if err != nil {
			return err
		}
		h, err := s.branchHeader(ctx, q, p, in.BranchID)
		if err != nil {
			return err
		}
		date := clock.DateIn(s.clock.Now(), h.Timezone)
		if in.IssueDate != nil && strings.TrimSpace(*in.IssueDate) != "" {
			d, err := time.Parse(time.DateOnly, strings.TrimSpace(*in.IssueDate))
			if err != nil {
				return fieldErr("issue_date", "date", "Use a date like 2026-04-01.")
			}
			date = d
		}
		sts, err := students(ctx, q, p, in.BranchID, ids)
		if err != nil {
			return err
		}
		now := s.clock.Now()
		by := ""
		for _, st := range sts {
			serial, err := s.numbers.NextNumber(ctx, tx, p.TenantID, "certificate", &in.BranchID)
			if err != nil {
				return err
			}
			vars := studentVars(h, st)
			for k, v := range custom {
				vars[k] = v
			}
			vars["certificate.date"], vars["certificate.serial_no"] = longDate(date), serial
			code := verificationCode()
			html := renderPage(page{Title: t.Title, Body: t.Body, Signatory: t.Signatory, PageSize: t.PageSize,
				Orientation: t.Orientation, Header: toHeader(h), Vars: vars, VerifyURL: s.verifyURL(h.Slug, code), Code: code})
			d, err := q.DocInsertIssued(ctx, sqlc.DocInsertIssuedParams{ID: newID(), TenantID: p.TenantID, BranchID: in.BranchID,
				TemplateID: &t.ID, Type: t.Type, Title: fillPlain(t.Title, vars), SerialNo: serial, SubjectID: st.ID,
				SubjectName: st.FullName, SubjectRef: st.AdmissionNo, Vars: mustJSON(vars), Html: html,
				VerificationCode: code, IssuedBy: userPtr(p), IssuedAt: now})
			if err != nil {
				return err
			}
			item := fromRow(d, by)
			if err := s.audit(ctx, tx, p, "documents.certificate.issued", "issued_document", d.ID, &in.BranchID, nil, item, m); err != nil {
				return err
			}
			out = append(out, item)
		}
		return nil
	})
	return out, err
}

// ── Register ──

// IssuedFilter narrows the register.
type IssuedFilter struct {
	BranchID, StudentID *uuid.UUID
	Type, State, Q      *string
}

// ListIssued lists issued certificates, newest first.
func (s *Service) ListIssued(ctx context.Context, p *auth.Principal, f IssuedFilter, page httpx.PageParams) ([]Issued, httpx.ListMeta, error) {
	out := []Issued{}
	var meta httpx.ListMeta
	if f.BranchID != nil && !p.CanAccessBranch(*f.BranchID) {
		return nil, meta, errBranchScope
	}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		arg := sqlc.DocIssuedListParams{TenantID: p.TenantID, BranchID: f.BranchID, Type: f.Type, SubjectID: f.StudentID,
			State: f.State, Q: f.Q, Lim: int32(page.Limit + 1)}
		if len(p.BranchIDs) > 0 {
			arg.BranchIds = p.BranchIDs
		}
		if page.Cursor != nil {
			arg.CursorTs, arg.CursorID = &page.Cursor.T, &page.Cursor.ID
		}
		rows, err := q.DocIssuedList(ctx, arg)
		if err != nil {
			return err
		}
		if len(rows) > page.Limit {
			rows = rows[:page.Limit]
			last := rows[len(rows)-1]
			meta.HasMore, meta.NextCursor = true, httpx.Cursor{T: last.IssuedAt, ID: last.ID}.Encode()
		}
		for _, r := range rows {
			out = append(out, Issued{ID: r.ID, BranchID: r.BranchID, TemplateID: r.TemplateID, Type: r.Type, Title: r.Title,
				SerialNo: r.SerialNo, StudentID: r.SubjectID, StudentName: r.SubjectName, AdmissionNo: r.SubjectRef,
				VerificationCode: r.VerificationCode, IssuedAt: r.IssuedAt, IssuedByName: r.IssuedByName,
				RevokedAt: r.RevokedAt, RevokeReason: r.RevokeReason})
		}
		return nil
	})
	return out, meta, err
}

func (s *Service) issued(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.DocIssuedRow, error) {
	d, err := q.DocIssued(ctx, sqlc.DocIssuedParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(d.BranchID) {
		return d, errIssued
	}
	return d, err
}

func detailOf(d sqlc.DocIssuedRow, slug string, s *Service) IssuedDetail {
	row := sqlc.IssuedDocument{ID: d.ID, BranchID: d.BranchID, TemplateID: d.TemplateID, Type: d.Type, Title: d.Title,
		SerialNo: d.SerialNo, SubjectID: d.SubjectID, SubjectName: d.SubjectName, SubjectRef: d.SubjectRef,
		VerificationCode: d.VerificationCode, IssuedAt: d.IssuedAt, RevokedAt: d.RevokedAt, RevokeReason: d.RevokeReason}
	vals := map[string]string{}
	_ = json.Unmarshal(d.Vars, &vals)
	return IssuedDetail{Issued: fromRow(row, d.IssuedByName), VerifyURL: s.verifyURL(slug, d.VerificationCode), Values: vals,
		HTML: document([]string{d.Html}, []bool{d.RevokedAt != nil})}
}

// GetIssued returns one certificate with its printable page.
func (s *Service) GetIssued(ctx context.Context, p *auth.Principal, id uuid.UUID) (IssuedDetail, error) {
	var out IssuedDetail
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		d, err := s.issued(ctx, q, p, id)
		if err != nil {
			return err
		}
		h, err := q.DocHeader(ctx, sqlc.DocHeaderParams{TenantID: p.TenantID, BranchID: d.BranchID})
		if err != nil {
			return err
		}
		out = detailOf(d, h.Slug, s)
		return nil
	})
	return out, err
}

type revokeRequest struct {
	Reason string `json:"reason"`
}

// Revoke marks a certificate revoked; verification then reports it as revoked.
func (s *Service) Revoke(ctx context.Context, p *auth.Principal, id uuid.UUID, in revokeRequest, m audit.Meta) (Issued, error) {
	reason := strings.TrimSpace(in.Reason)
	if n := utf8.RuneCountInString(reason); n == 0 || n > 500 {
		return Issued{}, fieldErr("reason", "length", "Say why the certificate is revoked (up to 500 characters).")
	}
	var out Issued
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		cur, err := s.issued(ctx, q, p, id)
		if err != nil {
			return err
		}
		if cur.RevokedAt != nil {
			return errRevoked
		}
		now := s.clock.Now()
		d, err := q.DocRevoke(ctx, sqlc.DocRevokeParams{TenantID: p.TenantID, ID: id, RevokedAt: &now, RevokedBy: userPtr(p), RevokeReason: &reason})
		if database.IsNoRows(err) {
			return errRevoked
		}
		if err != nil {
			return err
		}
		out = fromRow(d, cur.IssuedByName)
		return s.audit(ctx, tx, p, "documents.certificate.revoked", "issued_document", id, &d.BranchID,
			map[string]any{"revoked": false}, map[string]any{"revoked": true, "reason": reason}, m)
	})
	return out, err
}

// ── PDF ──

func (s *Service) renderPDF(ctx context.Context, html string) ([]byte, error) {
	b, err := s.pdf.HTML(ctx, []byte(html))
	if errors.Is(err, pdf.ErrDisabled) {
		return nil, errPDFOff
	}
	return b, err
}

// PDF renders one certificate.
func (s *Service) PDF(ctx context.Context, p *auth.Principal, id uuid.UUID) ([]byte, string, error) {
	d, err := s.GetIssued(ctx, p, id)
	if err != nil {
		return nil, "", err
	}
	b, err := s.renderPDF(ctx, d.HTML)
	return b, fileName(d.Title, d.StudentName), err
}

type bulkRequest struct {
	IDs []uuid.UUID `json:"ids"`
}

// BulkPDF renders several certificates into one PDF, one page each.
func (s *Service) BulkPDF(ctx context.Context, p *auth.Principal, in bulkRequest) ([]byte, string, error) {
	ids := dedupe(in.IDs)
	if len(ids) == 0 || len(ids) > MaxBatch {
		return nil, "", fieldErr("ids", "length", "Pick between 1 and 200 certificates.")
	}
	var pages []string
	var revoked []bool
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.DocIssuedMany(ctx, sqlc.DocIssuedManyParams{TenantID: p.TenantID, Ids: ids})
		if err != nil {
			return err
		}
		if len(rows) != len(ids) {
			return errIssued
		}
		for _, r := range rows {
			if !p.CanAccessBranch(r.BranchID) {
				return errIssued
			}
			pages, revoked = append(pages, r.Html), append(revoked, r.RevokedAt != nil)
		}
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	b, err := s.renderPDF(ctx, document(pages, revoked))
	return b, "Certificates.pdf", err
}

func fileName(parts ...string) string {
	name := strings.Join(parts, " - ")
	name = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`"\/:*?<>|`, r) {
			return '-'
		}
		return r
	}, name)
	return strings.TrimSpace(name) + ".pdf"
}

// ── Public verification ──

// Verification is what anyone holding a certificate code may see.
type Verification struct {
	SchoolName  string     `json:"school_name"`
	BranchName  string     `json:"branch_name"`
	Status      string     `json:"status"` // valid | revoked
	Type        string     `json:"type"`
	Title       string     `json:"title"`
	SerialNo    string     `json:"serial_no"`
	StudentName string     `json:"student_name"`
	IssuedAt    time.Time  `json:"issued_at"`
	RevokedAt   *time.Time `json:"revoked_at"`
}

// Verify looks a certificate up by school slug and verification code.
func (s *Service) Verify(ctx context.Context, slug, code string) (Verification, error) {
	var out Verification
	code = strings.ToUpper(strings.TrimSpace(code))
	if len(code) != 10 {
		return out, errIssued
	}
	t, err := sqlc.New(s.db).DocPublicTenant(ctx, slug)
	if database.IsNoRows(err) {
		return out, errIssued
	}
	if err != nil {
		return out, err
	}
	err = database.WithTenantTx(ctx, s.db, t.ID, func(ctx context.Context, tx pgx.Tx) error {
		d, err := sqlc.New(tx).DocVerify(ctx, sqlc.DocVerifyParams{TenantID: t.ID, Code: code})
		if database.IsNoRows(err) {
			return errIssued
		}
		if err != nil {
			return err
		}
		out = Verification{SchoolName: t.Name, BranchName: d.BranchName, Status: "valid", Type: d.Type, Title: d.Title,
			SerialNo: d.SerialNo, StudentName: d.SubjectName, IssuedAt: d.IssuedAt, RevokedAt: d.RevokedAt}
		if d.RevokedAt != nil {
			out.Status = "revoked"
		}
		return nil
	})
	return out, err
}
