package reports

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/clock"
	"github.com/haroon218/school-management-system-backend/internal/core/customfields"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// RunLimit is how many rows the screen shows; ExportLimit how many an export may hold.
const (
	RunLimit    = 2000
	ExportLimit = 20000
	maxViews    = 50
)

// yearInfo is the academic year a report reads.
type yearInfo struct {
	ID, BranchID uuid.UUID
	Name         string
	Start, End   time.Time
}

// runInput is everything a report query needs, already validated and scoped.
type runInput struct {
	tenant   uuid.UUID
	branches []uuid.UUID // nil = every branch (the caller may see all)
	year     *yearInfo
	tz       string
	currency string
	today    time.Time
	v        values
	lim      int32
}

// at is the instant a school date starts, in the school's time zone.
func (in runInput) at(d time.Time) time.Time {
	loc, err := time.LoadLocation(in.tz)
	if err != nil || in.tz == "" {
		loc = time.UTC
	}
	return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, loc)
}

// span is a date range as [start of from, start of the day after to) instants.
func (in runInput) span(key string) (time.Time, time.Time) {
	return in.at(in.v.date(key + "_from")), in.at(in.v.date(key+"_to")).AddDate(0, 0, 1)
}

func (in runInput) yearID() uuid.UUID {
	if in.year == nil {
		return uuid.Nil
	}
	return in.year.ID
}

type runner func(ctx context.Context, q *sqlc.Queries, in runInput) (any, error)

// ── Public shapes ─────────────────────────────────────────────────────────────

// CatalogEntry is a report in the list.
type CatalogEntry struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Category    string `json:"category"`
	Link        string `json:"link,omitempty"`
}

// Described is a definition with the options of its entity parameters for the chosen branch and year.
type Described struct {
	Definition
	Values map[string]string `json:"values"`
	Year   *YearRef          `json:"year,omitempty"`
}

// YearRef names the academic year a report read.
type YearRef struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// Result is a report run.
type Result struct {
	ReportID    string            `json:"report_id"`
	Title       string            `json:"title"`
	Columns     []Column          `json:"columns"`
	Rows        []map[string]any  `json:"rows"`
	Totals      map[string]any    `json:"totals,omitempty"`
	RowCount    int               `json:"row_count"`
	Truncated   bool              `json:"truncated"`
	Values      map[string]string `json:"values"`
	Year        *YearRef          `json:"year,omitempty"`
	Currency    string            `json:"currency"`
	Timezone    string            `json:"timezone"`
	GeneratedAt time.Time         `json:"generated_at"`
}

// View is a saved filter set.
type View struct {
	ID        uuid.UUID         `json:"id"`
	ReportID  string            `json:"report_id"`
	Name      string            `json:"name"`
	Params    map[string]string `json:"params"`
	Shared    bool              `json:"shared"`
	Mine      bool              `json:"mine"`
	OwnerName string            `json:"owner_name"`
	CreatedAt time.Time         `json:"created_at"`
}

// SaveView is the body of POST …/views.
type SaveView struct {
	Name   string            `json:"name" validate:"required,max=80"`
	Params map[string]string `json:"params" validate:"max=30"`
	Shared bool              `json:"shared"`
}

var (
	errNoReport  = apperr.NotFound("report")
	errNoView    = apperr.NotFound("saved view")
	errNotYours  = apperr.ForbiddenCode("not_owner", "Only the person who saved this view can delete it.")
	errLinkOnly  = apperr.Rule("dedicated_screen", "This report has its own screen.")
	errViewLimit = apperr.Rule("too_many_views", fmt.Sprintf("You can save up to %d views. Delete one first.", maxViews))
)

// definition finds a report the caller may run.
func definition(p *auth.Principal, id string) (*Definition, error) {
	for i := range catalog {
		if catalog[i].ID == id {
			if !catalog[i].allowed(p) {
				return nil, apperr.Forbidden()
			}
			return &catalog[i], nil
		}
	}
	return nil, errNoReport
}

// Catalog lists the reports the caller may run.
func (s *Service) Catalog(p *auth.Principal) []CatalogEntry {
	out := []CatalogEntry{}
	for _, d := range catalog {
		if d.allowed(p) {
			out = append(out, CatalogEntry{d.ID, d.Title, d.Description, d.Category, d.Link})
		}
	}
	return out
}

// prepare validates the query and resolves the branch scope, year, time zone and defaults.
func (s *Service) prepare(ctx context.Context, q *sqlc.Queries, p *auth.Principal, d *Definition, query url.Values) (runInput, error) {
	in := runInput{tenant: p.TenantID}
	t, err := q.ReportsTenantTimezone(ctx, p.TenantID)
	if err != nil {
		return in, err
	}
	in.tz, in.currency = t.Timezone, strings.TrimSpace(t.Currency)
	in.today = clock.DateIn(s.clock.Now(), in.tz)

	var fields []apperr.FieldError
	bad := func(f, code, msg string) {
		fields = append(fields, apperr.FieldError{Field: f, Code: code, Message: msg})
	}

	var branch *uuid.UUID
	if raw := query.Get("branch_id"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			bad("branch_id", "invalid_id", "Choose a campus from the list.")
		} else {
			branch = &id
		}
	}
	if branch != nil {
		if in.branches, err = scope(p, branch); err != nil {
			return in, err
		}
	} else {
		in.branches, _ = scope(p, nil)
	}

	if d.Year {
		in.year, err = s.resolveYear(ctx, q, p, query.Get("academic_year_id"), branch, in.today, bad)
		if err != nil {
			return in, err
		}
		if in.year != nil {
			in.branches = []uuid.UUID{in.year.BranchID}
		}
	}

	v, perrs := d.parse(query, in.today, in.year)
	fields = append(fields, perrs...)
	in.v = v
	if len(fields) == 0 {
		fields = append(fields, s.checkEntities(ctx, q, in, d)...)
	}
	if len(fields) > 0 {
		return in, apperr.Validation(fields)
	}
	return in, nil
}

func (s *Service) resolveYear(ctx context.Context, q *sqlc.Queries, p *auth.Principal, raw string, branch *uuid.UUID,
	today time.Time, bad func(string, string, string)) (*yearInfo, error) {
	var id uuid.UUID
	switch {
	case raw != "":
		x, err := uuid.Parse(raw)
		if err != nil {
			bad("academic_year_id", "invalid_id", "Choose an academic year from the list.")
			return nil, nil
		}
		id = x
	default:
		var b uuid.UUID
		switch {
		case branch != nil:
			b = *branch
		case len(p.BranchIDs) == 1:
			b = p.BranchIDs[0]
		default: // a school with a single campus needs no choice
			ids, err := q.RcBranches(ctx, p.TenantID)
			if err != nil {
				return nil, err
			}
			if len(ids) != 1 {
				bad("academic_year_id", "required", "Choose a campus and academic year.")
				return nil, nil
			}
			b = ids[0]
		}
		x, err := q.RcBranchCurrentYear(ctx, sqlc.RcBranchCurrentYearParams{TenantID: p.TenantID, BranchID: b, Today: pgDate(today)})
		if errors.Is(err, pgx.ErrNoRows) {
			bad("academic_year_id", "no_year", "This campus has no academic year yet.")
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		id = x
	}
	y, err := q.RcYear(ctx, sqlc.RcYearParams{TenantID: p.TenantID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		bad("academic_year_id", "not_found", "That academic year doesn't exist.")
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !p.CanAccessBranch(y.BranchID) || (branch != nil && *branch != y.BranchID) {
		if branch != nil && *branch != y.BranchID {
			bad("academic_year_id", "wrong_branch", "That academic year belongs to another campus.")
			return nil, nil
		}
		return nil, errBranchScope
	}
	return &yearInfo{ID: y.ID, BranchID: y.BranchID, Name: y.Name, Start: y.StartDate.Time, End: y.EndDate.Time}, nil
}

// checkEntities confirms every chosen id belongs to this school (and year).
func (s *Service) checkEntities(ctx context.Context, q *sqlc.Queries, in runInput, d *Definition) []apperr.FieldError {
	var out []apperr.FieldError
	for _, p := range d.Params {
		id := in.v.uuid(p.Key)
		if id == nil {
			continue
		}
		args := struct{ t, i, y uuid.UUID }{in.tenant, *id, in.yearID()}
		var ok bool
		var err error
		switch p.Kind {
		case PClass:
			ok, err = q.RcClassInYear(ctx, sqlc.RcClassInYearParams{TenantID: args.t, ID: args.i, AcademicYearID: args.y})
		case PSection:
			var class *uuid.UUID
			if p.DependsOn != "" {
				class = in.v.uuid(p.DependsOn)
			}
			ok, err = q.RcSectionInYear(ctx, sqlc.RcSectionInYearParams{TenantID: args.t, ID: args.i, AcademicYearID: args.y, ClassID: class})
		case PExam:
			ok, err = q.RcExamInYear(ctx, sqlc.RcExamInYearParams{TenantID: args.t, ID: args.i, AcademicYearID: args.y})
		case PRoute:
			ok, err = q.RcRouteInYear(ctx, sqlc.RcRouteInYearParams{TenantID: args.t, ID: args.i, AcademicYearID: args.y})
		case PDepartment:
			ok, err = q.RcDepartmentExists(ctx, sqlc.RcDepartmentExistsParams{TenantID: args.t, ID: args.i})
		case PStore:
			ok, err = q.RcStoreExists(ctx, sqlc.RcStoreExistsParams{TenantID: args.t, ID: args.i})
		case PLeaveType:
			ok, err = q.RcLeaveTypeExists(ctx, sqlc.RcLeaveTypeExistsParams{TenantID: args.t, ID: args.i})
		default:
			continue
		}
		if err != nil || !ok {
			msg := "That " + strings.ToLower(p.Label) + " isn't in this academic year."
			if p.Kind == PSection && p.DependsOn != "" && in.v.uuid(p.DependsOn) != nil {
				msg = "That section isn't in the chosen class."
			}
			out = append(out, apperr.FieldError{Field: p.Key, Code: "not_found", Message: msg})
		}
	}
	return out
}

// Describe returns a report's definition with options for its entity filters.
func (s *Service) Describe(ctx context.Context, p *auth.Principal, id string, query url.Values) (Described, error) {
	d, err := definition(p, id)
	if err != nil {
		return Described{}, err
	}
	out := Described{Definition: *d, Values: map[string]string{}}
	out.Params = append([]Param{}, d.Params...)
	// Only the context matters here: describe with no filters so defaults and options resolve.
	ctxQuery := url.Values{}
	for _, k := range []string{"branch_id", "academic_year_id"} {
		if v := query.Get(k); v != "" {
			ctxQuery.Set(k, v)
		}
	}
	err = database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		if out.Columns, err = customColumns(ctx, q, p, d); err != nil {
			return err
		}
		in, err := s.prepare(ctx, q, p, d, ctxQuery)
		if err != nil {
			// Required filters without defaults are expected to be missing here; anything else is real.
			var ae *apperr.Error
			if !errors.As(err, &ae) || ae.Kind != apperr.KindValidation {
				return err
			}
		}
		out.Values = in.v.echo()
		if in.year != nil {
			out.Year = &YearRef{in.year.ID, in.year.Name}
		}
		for i, prm := range out.Params {
			opts, err := s.options(ctx, q, in, prm.Kind)
			if err != nil {
				return err
			}
			if opts != nil {
				out.Params[i].Options = opts
			}
		}
		return nil
	})
	return out, err
}

func (s *Service) options(ctx context.Context, q *sqlc.Queries, in runInput, k ParamKind) ([]Option, error) {
	type row = struct {
		ID           uuid.UUID
		Name, Parent string
	}
	var rows []row
	add := func(id uuid.UUID, name, parent string) { rows = append(rows, row{id, name, parent}) }
	rows = []row{}
	switch k {
	case PClass:
		if in.year == nil {
			return []Option{}, nil
		}
		r, err := q.RcOptClasses(ctx, sqlc.RcOptClassesParams{TenantID: in.tenant, BranchID: in.year.BranchID})
		if err != nil {
			return nil, err
		}
		for _, x := range r {
			add(x.ID, x.Name, x.Parent)
		}
	case PSection:
		r, err := q.RcOptSections(ctx, sqlc.RcOptSectionsParams{TenantID: in.tenant, AcademicYearID: in.yearID()})
		if err != nil {
			return nil, err
		}
		for _, x := range r {
			add(x.ID, x.Name, x.Parent)
		}
	case PExam:
		r, err := q.RcOptExams(ctx, sqlc.RcOptExamsParams{TenantID: in.tenant, AcademicYearID: in.yearID()})
		if err != nil {
			return nil, err
		}
		for _, x := range r {
			add(x.ID, x.Name, x.Parent)
		}
	case PRoute:
		r, err := q.RcOptRoutes(ctx, sqlc.RcOptRoutesParams{TenantID: in.tenant, AcademicYearID: in.yearID()})
		if err != nil {
			return nil, err
		}
		for _, x := range r {
			add(x.ID, x.Name, x.Parent)
		}
	case PDepartment:
		r, err := q.RcOptDepartments(ctx, in.tenant)
		if err != nil {
			return nil, err
		}
		for _, x := range r {
			add(x.ID, x.Name, x.Parent)
		}
	case PStore:
		r, err := q.RcOptStores(ctx, sqlc.RcOptStoresParams{TenantID: in.tenant, BranchIds: in.branches})
		if err != nil {
			return nil, err
		}
		for _, x := range r {
			add(x.ID, x.Name, x.Parent)
		}
	case PLeaveType:
		r, err := q.RcOptLeaveTypes(ctx, in.tenant)
		if err != nil {
			return nil, err
		}
		for _, x := range r {
			add(x.ID, x.Name, x.Parent)
		}
	default:
		return nil, nil
	}
	out := make([]Option, len(rows))
	for i, r := range rows {
		out[i] = Option{Value: r.ID.String(), Label: r.Name, Parent: r.Parent}
	}
	return out, nil
}

// Run executes a report for the screen (limit RunLimit rows) or an export (limit ExportLimit).
func (s *Service) Run(ctx context.Context, p *auth.Principal, id string, query url.Values, export bool) (Result, error) {
	d, err := definition(p, id)
	if err != nil {
		return Result{}, err
	}
	if d.run == nil {
		return Result{}, errLinkOnly
	}
	limit := RunLimit
	if export {
		limit = ExportLimit
	}
	var res Result
	err = database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		in, err := s.prepare(ctx, q, p, d, query)
		if err != nil {
			return err
		}
		in.lim = int32(limit + 1)
		raw, err := d.run(ctx, q, in)
		if err != nil {
			return err
		}
		rows, err := toRows(raw)
		if err != nil {
			return err
		}
		cols, err := customColumns(ctx, q, p, d)
		if err != nil {
			return err
		}
		flattenCustom(rows, cols[len(d.Columns):], d.Custom != "")
		res = Result{ReportID: d.ID, Title: d.Title, Columns: cols, Values: in.v.echo(), Currency: in.currency,
			Timezone: in.tz, GeneratedAt: s.clock.Now()}
		if in.year != nil {
			res.Year = &YearRef{in.year.ID, in.year.Name}
		}
		if len(rows) > limit {
			if export {
				return apperr.Rule("export_too_large",
					fmt.Sprintf("More than %d rows match. Narrow the filters and export again.", ExportLimit))
			}
			rows, res.Truncated = rows[:limit], true
		}
		res.Rows, res.RowCount = rows, len(rows)
		res.Totals = totals(cols, rows)
		return nil
	})
	return res, err
}

// customPrefix keys the custom-field columns of a report (cf_<field key>).
const customPrefix = "cf_"

// customColumns is the definition's columns plus its entity's active custom fields; fields not marked
// "show in list" are hidden (exported, and the user can show them).
func customColumns(ctx context.Context, q *sqlc.Queries, p *auth.Principal, d *Definition) ([]Column, error) {
	if d.Custom == "" {
		return d.Columns, nil
	}
	defs, err := customfields.Load(ctx, q, p.TenantID, d.Custom)
	if err != nil {
		return nil, err
	}
	cols := slices.Clone(d.Columns)
	for _, f := range defs {
		if !f.Active {
			continue
		}
		t := CText
		switch f.Type {
		case customfields.Number:
			t = CNumber
		case customfields.Date:
			t = CDate
		case customfields.Boolean:
			t = CBool
		}
		cols = append(cols, Column{Key: customPrefix + f.Key, Label: f.Label, Type: t, Hidden: !f.InList})
	}
	return cols, nil
}

// flattenCustom moves each row's custom_fields object into its cf_<key> columns.
func flattenCustom(rows []map[string]any, cols []Column, has bool) {
	if !has {
		return
	}
	for _, r := range rows {
		// jsonb arrives as []byte, which the row encoding turned into base64.
		var m map[string]any
		if enc, ok := r["custom_fields"].(string); ok {
			if b, err := base64.StdEncoding.DecodeString(enc); err == nil {
				dec := json.NewDecoder(bytes.NewReader(b))
				dec.UseNumber()
				_ = dec.Decode(&m)
			}
		}
		delete(r, "custom_fields")
		for _, c := range cols {
			v := m[strings.TrimPrefix(c.Key, customPrefix)]
			switch v.(type) {
			case nil, json.Number, bool, string:
			default:
				v = customfields.TextOf(customfields.Def{}, v)
			}
			r[c.Key] = v
		}
	}
}

// toRows turns sqlc row structs into maps keyed by their JSON (column) names, keeping numbers exact.
func toRows(raw any) ([]map[string]any, error) {
	b, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	rows := []map[string]any{}
	if err := dec.Decode(&rows); err != nil {
		return nil, err
	}
	return rows, nil
}

// totals sums the columns marked Total. Integers stay integers.
func totals(cols []Column, rows []map[string]any) map[string]any {
	var out map[string]any
	for _, c := range cols {
		if !c.Total {
			continue
		}
		var i int64
		var f float64
		isFloat := false
		for _, r := range rows {
			n, ok := r[c.Key].(json.Number)
			if !ok {
				continue
			}
			if x, err := n.Int64(); err == nil && !isFloat {
				i += x
				continue
			}
			if !isFloat {
				isFloat, f = true, float64(i)
			}
			x, _ := n.Float64()
			f += x
		}
		if out == nil {
			out = map[string]any{}
		}
		if isFloat {
			out[c.Key] = math.Round(f*100) / 100
		} else {
			out[c.Key] = i
		}
	}
	return out
}

// ── Saved views ───────────────────────────────────────────────────────────────

// Views lists the caller's views of a report and those shared with the school.
func (s *Service) Views(ctx context.Context, p *auth.Principal, id string) ([]View, error) {
	if _, err := definition(p, id); err != nil {
		return nil, err
	}
	out := []View{}
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := sqlc.New(tx).RcListViews(ctx, sqlc.RcListViewsParams{TenantID: p.TenantID, ReportID: id, UserID: p.UserID})
		for _, r := range rows {
			v := View{ID: r.ID, ReportID: r.ReportID, Name: r.Name, Shared: r.Shared, Mine: r.UserID == p.UserID,
				OwnerName: r.OwnerName, CreatedAt: r.CreatedAt, Params: map[string]string{}}
			_ = json.Unmarshal(r.Params, &v.Params)
			out = append(out, v)
		}
		return err
	})
	return out, err
}

// SaveView stores a named filter set after checking it against the report's filters.
func (s *Service) SaveView(ctx context.Context, p *auth.Principal, id string, in SaveView) (View, error) {
	d, err := definition(p, id)
	if err != nil {
		return View{}, err
	}
	var fields []apperr.FieldError
	name := strings.Join(strings.Fields(in.Name), " ")
	if name == "" {
		fields = append(fields, apperr.FieldError{Field: "name", Code: "required", Message: "Give the view a name."})
	}
	query := url.Values{}
	for k, v := range in.Params {
		if v != "" {
			query.Set(k, v)
		}
	}
	// Formats only: options can change, and a view is re-checked in full every time it runs.
	_, perrs := d.parse(query, time.Now().UTC(), nil)
	for _, f := range perrs {
		if f.Code != "required" {
			f.Field = "params." + f.Field
			fields = append(fields, f)
		}
	}
	if len(fields) > 0 {
		return View{}, apperr.Validation(fields)
	}
	params, _ := json.Marshal(query2map(query))
	var out View
	err = database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		n, err := q.RcCountViews(ctx, sqlc.RcCountViewsParams{TenantID: p.TenantID, UserID: p.UserID})
		if err != nil {
			return err
		}
		if n >= maxViews {
			return errViewLimit
		}
		r, err := q.RcCreateView(ctx, sqlc.RcCreateViewParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID, UserID: p.UserID,
			ReportID: id, Name: name, Params: params, Shared: in.Shared})
		if _, dup := database.IsUniqueViolation(err); dup {
			return apperr.Validation([]apperr.FieldError{{Field: "name", Code: "taken", Message: "You already have a view with this name."}})
		}
		if err != nil {
			return err
		}
		out = View{ID: r.ID, ReportID: r.ReportID, Name: r.Name, Shared: r.Shared, Mine: true, CreatedAt: r.CreatedAt,
			Params: query2map(query)}
		return nil
	})
	return out, err
}

// DeleteView removes one of the caller's views.
func (s *Service) DeleteView(ctx context.Context, p *auth.Principal, viewID uuid.UUID) error {
	return database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		owner, err := q.RcViewOwner(ctx, sqlc.RcViewOwnerParams{TenantID: p.TenantID, ID: viewID})
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoView
		}
		if err != nil {
			return err
		}
		if owner != p.UserID {
			return errNotYours
		}
		return q.RcDeleteView(ctx, sqlc.RcDeleteViewParams{TenantID: p.TenantID, ID: viewID})
	})
}

func query2map(q url.Values) map[string]string {
	out := make(map[string]string, len(q))
	for k := range q {
		out[k] = q.Get(k)
	}
	return out
}

// cell renders a value for CSV and as Excel text.
func cell(c Column, v any, tz string) string {
	if v == nil {
		return ""
	}
	switch c.Type {
	case CMoney:
		if n, ok := v.(json.Number); ok {
			if x, err := n.Int64(); err == nil {
				return moneyText(x)
			}
		}
	case CBool:
		if b, ok := v.(bool); ok {
			if b {
				return "Yes"
			}
			return "No"
		}
	case CDateTime:
		if s, ok := v.(string); ok {
			if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
				loc, lerr := time.LoadLocation(tz)
				if lerr != nil {
					loc = time.UTC
				}
				return t.In(loc).Format("2006-01-02 15:04")
			}
		}
	case CBadge:
		if s, ok := v.(string); ok {
			return humanize(s)
		}
	}
	switch x := v.(type) {
	case json.Number:
		return x.String()
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func moneyText(minor int64) string {
	sign := ""
	if minor < 0 {
		sign, minor = "-", -minor
	}
	return fmt.Sprintf("%s%d.%02d", sign, minor/100, minor%100)
}

func humanize(s string) string {
	s = strings.ReplaceAll(s, "_", " ")
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
