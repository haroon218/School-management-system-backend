package students

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/validate"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// ── API types ────────────────────────────────────────────────────────────

type importRequest struct {
	BranchID       string            `json:"branch_id" validate:"required,uuid"`
	AcademicYearID *string           `json:"academic_year_id" validate:"omitempty,uuid"` // needed when the file has a class column
	FileName       *string           `json:"file_name" validate:"omitempty,max=200"`
	CSV            string            `json:"csv" validate:"required"`
	Mapping        map[string]string `json:"mapping"` // CSV header → field, overrides automatic matching
}

type commitRequest struct {
	SkipInvalid bool `json:"skip_invalid"` // import the valid rows, leave the rest
}

// RowError is one problem found in an import row.
type RowError struct {
	Row     int    `json:"row"` // CSV line number (header = 1)
	Field   string `json:"field,omitempty"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ImportResponse is an import's state. Poll it while status is validating or committing.
type ImportResponse struct {
	ID             uuid.UUID           `json:"id"`
	Entity         string              `json:"entity"`
	BranchID       *uuid.UUID          `json:"branch_id"`
	AcademicYearID *uuid.UUID          `json:"academic_year_id"`
	FileName       *string             `json:"file_name"`
	Status         string              `json:"status"`
	TotalRows      int32               `json:"total_rows"`
	ErrorRows      int32               `json:"error_rows"`
	CommittedRows  int32               `json:"committed_rows"`
	Mapping        map[string]string   `json:"mapping"`
	IgnoredColumns []string            `json:"ignored_columns"`
	Errors         []RowError          `json:"errors"`
	Preview        []map[string]string `json:"preview,omitempty"`
	Failure        *string             `json:"failure"`
	CreatedBy      *uuid.UUID          `json:"created_by"`
	CreatedAt      time.Time           `json:"created_at"`
	FinishedAt     *time.Time          `json:"finished_at"`
}

type importOptions struct {
	Ignored []string `json:"ignored"`
	Lines   []int    `json:"lines"`
}

// importArgs is the River job that validates (dry run) or commits an import.
type importArgs struct {
	TenantID    uuid.UUID `json:"tenant_id"`
	ImportID    uuid.UUID `json:"import_id"`
	Commit      bool      `json:"commit"`
	SkipInvalid bool      `json:"skip_invalid"`
}

func (importArgs) Kind() string { return "students.import" }

const importAttempts = 3

var (
	errImportFound    = apperr.NotFound("Import")
	errImportNotReady = apperr.Conflict("import_not_ready", "The import isn't ready to commit (still validating, or already committed).")
	errImportErrors   = apperr.Rule("import_has_errors", "Fix the rows with errors, or commit with skip_invalid to leave them out.")
	errImportNothing  = apperr.Rule("import_empty", "No valid rows to import.")
)

// ── Service ──────────────────────────────────────────────────────────────

// CreateImport parses the CSV, stores it and queues validation. Validation is a dry run of the real admission
// (rolled back), so the preview shows exactly the errors a commit would hit.
func (s *Service) CreateImport(ctx context.Context, p *auth.Principal, in importRequest, m audit.Meta) (ImportResponse, error) {
	branchID, _ := uuid.Parse(in.BranchID)
	if !p.CanAccessBranch(branchID) {
		return ImportResponse{}, errBranchScope
	}
	yearID, err := optUUID("academic_year_id", in.AcademicYearID)
	if err != nil {
		return ImportResponse{}, err
	}
	t, err := parseCSV(in.CSV, in.Mapping)
	if err != nil {
		return ImportResponse{}, apperr.Validation([]apperr.FieldError{{Field: "csv", Code: "invalid_csv", Message: capitalise(err.Error()) + "."}})
	}
	if yearID == nil && slices.Contains(mapValues(t.mapping), "class") {
		return ImportResponse{}, fieldErr("academic_year_id", "required", "Choose the academic year to enroll the students in.")
	}
	rows, _ := json.Marshal(t.rows)
	mapping, _ := json.Marshal(t.mapping)
	opts, _ := json.Marshal(importOptions{Ignored: t.ignored, Lines: t.lines})
	id := uuid.Must(uuid.NewV7())
	var out ImportResponse
	err = database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		if ok, err := q.StudentsBranchExists(ctx, sqlc.StudentsBranchExistsParams{TenantID: p.TenantID, ID: branchID}); err != nil {
			return err
		} else if !ok {
			return fieldErr("branch_id", "exists", "Branch not found.")
		}
		if yearID != nil {
			y, err := q.StudentsYear(ctx, sqlc.StudentsYearParams{TenantID: p.TenantID, ID: *yearID})
			if database.IsNoRows(err) || (err == nil && y.BranchID != branchID) {
				return fieldErr("academic_year_id", "exists", "Academic year not found in this branch.")
			}
			if err != nil {
				return err
			}
		}
		if err := q.InsertImport(ctx, sqlc.InsertImportParams{
			ID: id, TenantID: p.TenantID, Entity: "students", BranchID: &branchID, AcademicYearID: yearID,
			FileName: trimPtr(in.FileName), Mapping: mapping, Options: opts, Rows: rows,
			TotalRows: int32(len(t.rows)), CreatedBy: &p.UserID, //nolint:gosec // ≤ maxImportRows
		}); err != nil {
			return err
		}
		if _, err := q.MoveImportStatus(ctx, sqlc.MoveImportStatusParams{
			ToStatus: "validating", TenantID: p.TenantID, ID: id, FromStatus: "uploaded",
		}); err != nil {
			return err
		}
		if err := s.jobs.InsertTx(ctx, tx, importArgs{TenantID: p.TenantID, ImportID: id},
			&river.InsertOpts{MaxAttempts: importAttempts}); err != nil {
			return err
		}
		if out, err = loadImport(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "students.import.upload", "import", id, &branchID, nil,
			map[string]any{"file_name": in.FileName, "total_rows": len(t.rows)}, m)
	})
	return out, err
}

func capitalise(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func mapValues(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

// GetImport returns an import with its errors and a preview of the first rows.
func (s *Service) GetImport(ctx context.Context, p *auth.Principal, id uuid.UUID) (ImportResponse, error) {
	var out ImportResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		out, err = loadImport(ctx, sqlc.New(tx), p, id)
		return err
	})
	return out, err
}

func loadImport(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (ImportResponse, error) {
	r, err := q.GetImport(ctx, sqlc.GetImportParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || (err == nil && (r.Entity != "students" || (r.BranchID != nil && !p.CanAccessBranch(*r.BranchID)))) {
		return ImportResponse{}, errImportFound
	}
	if err != nil {
		return ImportResponse{}, err
	}
	out := importResponse(sqlc.ListImportsRow(r))
	raw, err := q.GetImportRows(ctx, sqlc.GetImportRowsParams{TenantID: p.TenantID, ID: id})
	if err != nil {
		return out, err
	}
	var rows []map[string]string
	_ = json.Unmarshal(raw, &rows)
	out.Preview = rows[:min(len(rows), 10)]
	return out, nil
}

func importResponse(r sqlc.ListImportsRow) ImportResponse {
	out := ImportResponse{
		ID: r.ID, Entity: r.Entity, BranchID: r.BranchID, AcademicYearID: r.AcademicYearID, FileName: r.FileName,
		Status: r.Status, TotalRows: r.TotalRows, ErrorRows: r.ErrorRows, CommittedRows: r.CommittedRows,
		Failure: r.Failure, CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt, FinishedAt: r.FinishedAt,
		Mapping: map[string]string{}, Errors: []RowError{},
	}
	var o importOptions
	_ = json.Unmarshal(r.Options, &o)
	out.IgnoredColumns = append([]string{}, o.Ignored...)
	_ = json.Unmarshal(r.Mapping, &out.Mapping)
	_ = json.Unmarshal(r.Errors, &out.Errors)
	return out
}

// ListImports returns the 50 latest student imports.
func (s *Service) ListImports(ctx context.Context, p *auth.Principal) ([]ImportResponse, error) {
	out := []ImportResponse{}
	arg := sqlc.ListImportsParams{TenantID: p.TenantID, Entity: "students"}
	if len(p.BranchIDs) > 0 {
		arg.BranchIds = p.BranchIDs
	}
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := sqlc.New(tx).ListImports(ctx, arg)
		for _, r := range rows {
			out = append(out, importResponse(r))
		}
		return err
	})
	return out, err
}

// CommitImport queues the real import of a validated file.
func (s *Service) CommitImport(ctx context.Context, p *auth.Principal, id uuid.UUID, in commitRequest, m audit.Meta) (ImportResponse, error) {
	var out ImportResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		cur, err := loadImport(ctx, q, p, id)
		if err != nil {
			return err
		}
		if cur.Status != "validated" {
			return errImportNotReady
		}
		if cur.ErrorRows > 0 && !in.SkipInvalid {
			return errImportErrors
		}
		if cur.ErrorRows >= cur.TotalRows {
			return errImportNothing
		}
		n, err := q.MoveImportStatus(ctx, sqlc.MoveImportStatusParams{
			ToStatus: "committing", UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: id, FromStatus: "validated",
		})
		if err != nil {
			return err
		}
		if n == 0 {
			return errImportNotReady
		}
		if err := s.jobs.InsertTx(ctx, tx, importArgs{TenantID: p.TenantID, ImportID: id, Commit: true, SkipInvalid: in.SkipInvalid},
			&river.InsertOpts{MaxAttempts: importAttempts}); err != nil {
			return err
		}
		if out, err = loadImport(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "students.import.commit", "import", id, cur.BranchID, nil,
			map[string]any{"skip_invalid": in.SkipInvalid}, m)
	})
	return out, err
}

// ── Worker ───────────────────────────────────────────────────────────────

type importWorker struct {
	river.WorkerDefaults[importArgs]
	svc *Service
}

// Timeout allows large files (River's default is one minute).
func (w *importWorker) Timeout(*river.Job[importArgs]) time.Duration { return 10 * time.Minute }

func (w *importWorker) Work(ctx context.Context, job *river.Job[importArgs]) error {
	err := w.svc.runImport(ctx, job.Args)
	if err != nil && job.Attempt >= importAttempts {
		w.svc.failImport(ctx, job.Args, "The import stopped because of an internal error. Please try again.")
	}
	return err
}

func (s *Service) failImport(ctx context.Context, a importArgs, msg string) {
	now := s.clock.Now()
	_ = database.WithTenantTx(ctx, s.db, a.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		return sqlc.New(tx).FinishImportStep(ctx, sqlc.FinishImportStepParams{
			Status: "failed", Errors: []byte("[]"), Failure: &msg, FinishedAt: &now, TenantID: a.TenantID, ID: a.ImportID,
		})
	})
}

// errDryRun rolls back a validation pass.
var errDryRun = errors.New("dry run")

// runImport validates (dry run, rolled back) or commits (all-or-nothing) an import.
func (s *Service) runImport(ctx context.Context, a importArgs) error {
	var (
		imp     sqlc.GetImportRow
		rows    []map[string]string
		opts    importOptions
		rowErrs []RowError
		done    int
	)
	want := map[bool]string{false: "validating", true: "committing"}[a.Commit]
	err := database.WithTenantTx(ctx, s.db, a.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		var err error
		if imp, err = q.GetImport(ctx, sqlc.GetImportParams{TenantID: a.TenantID, ID: a.ImportID}); err != nil {
			return err
		}
		if imp.Status != want {
			return errStale
		}
		raw, err := q.GetImportRows(ctx, sqlc.GetImportRowsParams{TenantID: a.TenantID, ID: a.ImportID})
		if err != nil {
			return err
		}
		if err := json.Unmarshal(raw, &rows); err != nil {
			return err
		}
		_ = json.Unmarshal(imp.Options, &opts)
		skip := map[int]bool{}
		if a.SkipInvalid {
			var prev []RowError
			_ = json.Unmarshal(imp.Errors, &prev)
			for _, e := range prev {
				skip[e.Row] = true
			}
		}
		p := &auth.Principal{TenantID: a.TenantID}
		if imp.CreatedBy != nil {
			p.UserID = *imp.CreatedBy
		}
		r, err := s.newImportRun(ctx, q, p, imp)
		if err != nil {
			return err
		}
		for i, row := range rows {
			line := i + 2
			if i < len(opts.Lines) {
				line = opts.Lines[i]
			}
			if skip[line] {
				continue
			}
			errs, err := r.row(ctx, tx, line, row)
			if err != nil {
				return err
			}
			if len(errs) > 0 {
				rowErrs = append(rowErrs, errs...)
				if a.Commit { // all-or-nothing: the first failing row aborts the commit
					return errRowFailed
				}
				continue
			}
			done++
		}
		if !a.Commit {
			return errDryRun
		}
		now := s.clock.Now()
		if err := q.FinishImportStep(ctx, sqlc.FinishImportStepParams{
			Status: "done", ErrorRows: imp.ErrorRows, CommittedRows: int32(done), Errors: imp.Errors, //nolint:gosec // ≤ rows
			FinishedAt: &now, TenantID: a.TenantID, ID: a.ImportID,
		}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "students.import.done", "import", a.ImportID, imp.BranchID, nil,
			map[string]any{"committed_rows": done}, audit.Meta{})
	})
	switch {
	case errors.Is(err, errStale):
		return nil // already handled (retry after success, or cancelled)
	case errors.Is(err, errDryRun):
		return s.finishValidation(ctx, a, rowErrs)
	case errors.Is(err, errRowFailed):
		msg := fmt.Sprintf("Row %d failed; nothing was imported. Upload the file again after fixing it.", rowErrs[0].Row)
		now := s.clock.Now()
		errsJSON, _ := json.Marshal(rowErrs)
		return database.WithTenantTx(ctx, s.db, a.TenantID, func(ctx context.Context, tx pgx.Tx) error {
			return sqlc.New(tx).FinishImportStep(ctx, sqlc.FinishImportStepParams{
				Status: "failed", ErrorRows: imp.ErrorRows, Errors: errsJSON, Failure: &msg, FinishedAt: &now,
				TenantID: a.TenantID, ID: a.ImportID,
			})
		})
	}
	return err
}

var (
	errStale     = errors.New("import not in the expected status")
	errRowFailed = errors.New("row failed")
)

func (s *Service) finishValidation(ctx context.Context, a importArgs, rowErrs []RowError) error {
	if rowErrs == nil {
		rowErrs = []RowError{}
	}
	bad := map[int]bool{}
	for _, e := range rowErrs {
		bad[e.Row] = true
	}
	errsJSON, _ := json.Marshal(rowErrs)
	return database.WithTenantTx(ctx, s.db, a.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		n, err := q.MoveImportStatus(ctx, sqlc.MoveImportStatusParams{
			ToStatus: "validated", TenantID: a.TenantID, ID: a.ImportID, FromStatus: "validating",
		})
		if err != nil || n == 0 {
			return err
		}
		return q.FinishImportStep(ctx, sqlc.FinishImportStepParams{
			Status: "validated", ErrorRows: int32(len(bad)), Errors: errsJSON, //nolint:gosec // ≤ rows
			TenantID: a.TenantID, ID: a.ImportID,
		})
	})
}

// importRun holds per-import lookups and the guardians created so far (siblings share them).
type importRun struct {
	s         *Service
	p         *auth.Principal
	branchID  uuid.UUID
	yearID    *uuid.UUID
	classes   map[string]uuid.UUID            // lower(name) and lower(code) → id
	sections  map[uuid.UUID]map[string]string // class → lower(name) → id
	guardians map[string]uuid.UUID            // phone → id
}

func (s *Service) newImportRun(ctx context.Context, q *sqlc.Queries, p *auth.Principal, imp sqlc.GetImportRow) (*importRun, error) {
	r := &importRun{
		s: s, p: p, branchID: *imp.BranchID, yearID: imp.AcademicYearID, classes: map[string]uuid.UUID{},
		sections: map[uuid.UUID]map[string]string{}, guardians: map[string]uuid.UUID{},
	}
	cls, err := q.ImportClasses(ctx, sqlc.ImportClassesParams{TenantID: p.TenantID, BranchID: r.branchID})
	if err != nil {
		return nil, err
	}
	for _, c := range cls {
		r.classes[strings.ToLower(c.Name)], r.classes[strings.ToLower(c.Code)] = c.ID, c.ID
	}
	if r.yearID != nil {
		secs, err := q.ImportSections(ctx, sqlc.ImportSectionsParams{TenantID: p.TenantID, AcademicYearID: *r.yearID})
		if err != nil {
			return nil, err
		}
		for _, sc := range secs {
			if r.sections[sc.ClassID] == nil {
				r.sections[sc.ClassID] = map[string]string{}
			}
			r.sections[sc.ClassID][strings.ToLower(sc.Name)] = sc.ID.String()
		}
	}
	return r, nil
}

// row admits one CSV row inside a savepoint. Domain errors become RowErrors (the savepoint is rolled back);
// any other error aborts the run.
func (r *importRun) row(ctx context.Context, tx pgx.Tx, line int, row map[string]string) ([]RowError, error) {
	sp, err := tx.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = sp.Rollback(ctx) }()
	q := sqlc.New(sp)
	req, created, err := r.request(ctx, q, row)
	if err == nil {
		err = validate.Struct(req)
	}
	if err == nil {
		_, err = r.s.admit(ctx, sp, q, r.p, req)
	}
	if err != nil {
		var ae *apperr.Error
		if !errors.As(err, &ae) || ae.Kind == apperr.KindInternal {
			return nil, err
		}
		return rowErrors(line, ae), nil
	}
	if err := sp.Commit(ctx); err != nil {
		return nil, err
	}
	for phone, id := range created { // only now: a rolled-back row's guardians no longer exist
		r.guardians[phone] = id
	}
	return nil, nil
}

func rowErrors(line int, ae *apperr.Error) []RowError {
	if len(ae.Fields) == 0 {
		return []RowError{{Row: line, Code: ae.Code, Message: ae.Message}}
	}
	out := make([]RowError, 0, len(ae.Fields))
	for _, f := range ae.Fields {
		out = append(out, RowError{Row: line, Field: f.Field, Code: f.Code, Message: importMessage(f)})
	}
	return out
}

// importMessage rewrites generic validator messages into ones that make sense next to a CSV cell.
func importMessage(f apperr.FieldError) string {
	switch {
	case f.Code == "datetime":
		return "Use a real date, like 14/03/2017 (day first) or 2017-03-14."
	case f.Field == "gender" && f.Code == "oneof":
		return "Use male, female or other (M/F also work)."
	case f.Field == "blood_group" && f.Code == "oneof":
		return "Use a blood group like A+, O- or AB+."
	}
	return f.Message
}

// request turns a CSV row into an admission request. Guardians are matched by phone: within the file (siblings)
// and against existing guardians with exactly that phone; otherwise created.
func (r *importRun) request(ctx context.Context, q *sqlc.Queries, row map[string]string) (studentRequest, map[string]uuid.UUID, error) {
	opt := func(k string) *string {
		if v, ok := row[k]; ok {
			return &v
		}
		return nil
	}
	req := studentRequest{
		BranchID: r.branchID.String(), AdmissionNo: opt("admission_no"), FirstName: row["first_name"],
		LastName: row["last_name"], DOB: normDate(row["dob"]), Gender: normGender(row["gender"]),
		NationalID: opt("national_id"), Religion: opt("religion"), Category: opt("category"),
		PreviousSchool: opt("previous_school"), MedicalNotes: opt("medical_notes"),
	}
	if req.FirstName == "" && row["name"] != "" {
		req.FirstName, req.LastName = splitName(row["name"])
	}
	if v := opt("blood_group"); v != nil {
		b := strings.ToUpper(strings.ReplaceAll(*v, " ", ""))
		req.BloodGroup = &b
	}
	if v := opt("nationality"); v != nil {
		n := strings.ToUpper(*v)
		req.Nationality = &n
	}
	if v := opt("admission_date"); v != nil {
		d := normDate(*v)
		req.AdmissionDate = &d
	}
	if v := opt("address"); v != nil {
		req.Address, _ = json.Marshal(map[string]string{"line1": *v})
	}
	if c := row["class"]; c != "" {
		classID, ok := r.classes[strings.ToLower(c)]
		if !ok {
			return req, nil, fieldErr("class", "exists", fmt.Sprintf("Class %q not found in this branch.", c))
		}
		req.Enrollment = &enrollmentRequest{AcademicYearID: r.yearID.String(), ClassID: classID.String(), RollNo: opt("roll_no")}
		if sn := row["section"]; sn != "" {
			sid, ok := r.sections[classID][strings.ToLower(sn)]
			if !ok {
				return req, nil, fieldErr("section", "exists", fmt.Sprintf("Section %q not found in class %q for this year.", sn, c))
			}
			req.Enrollment.SectionID = &sid
		}
	} else if row["section"] != "" || row["roll_no"] != "" {
		return req, nil, fieldErr("class", "required", "A section or roll number needs a class.")
	}
	created := map[string]uuid.UUID{}
	for _, g := range []struct{ prefix, rel string }{{"father", "father"}, {"mother", "mother"}, {"guardian", ""}} {
		name, phone := row[g.prefix+"_name"], row[g.prefix+"_phone"]
		if name == "" && phone == "" {
			continue
		}
		if phone == "" {
			return req, nil, fieldErr(g.prefix+"_phone", "required", "A guardian needs a phone number.")
		}
		rel := g.rel
		if rel == "" {
			rel = strings.ToLower(row["guardian_relationship"])
			if rel == "" {
				rel = "guardian"
			}
		}
		link := studentGuardianRequest{linkFlags: linkFlags{Relationship: rel}}
		id, ok := r.guardians[phone]
		if !ok {
			id, ok = created[phone]
		}
		if !ok {
			found, err := q.ImportGuardiansByPhone(ctx, sqlc.ImportGuardiansByPhoneParams{TenantID: r.p.TenantID, Phones: []string{phone}})
			if err != nil {
				return req, nil, err
			}
			if len(found) == 1 {
				id, ok = found[0].ID, true
			}
		}
		if ok {
			s := id.String()
			link.GuardianID = &s
		} else {
			if name == "" {
				return req, nil, fieldErr(g.prefix+"_name", "required", "A new guardian needs a name.")
			}
			gid, err := insertGuardian(ctx, q, r.p, guardianDraft{
				name: name, phone: phone, email: lowerPtr(opt(g.prefix + "_email")),
				address: []byte("{}"), custom: []byte("{}"),
			})
			if err != nil {
				return req, nil, err
			}
			created[phone] = gid
			s := gid.String()
			link.GuardianID = &s
		}
		req.Guardians = append(req.Guardians, link)
	}
	return req, created, nil
}
