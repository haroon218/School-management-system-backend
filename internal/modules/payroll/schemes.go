package payroll

import (
	"bytes"
	"context"
	"encoding/csv"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Statutory and voluntary schemes (P3, D107): setup, members and contribution reports.

var schemeCodeRe = regexp.MustCompile(`^[A-Z0-9_]{1,12}$`)

var (
	errScheme        = apperr.NotFound("Scheme")
	errSchemeUsed    = apperr.Conflict("scheme_used", "This scheme is on payslips; switch it off instead of deleting it.")
	errSchemeCode    = fieldErr("code", "taken", "Another scheme uses this code.")
	errTooManyMember = fieldErr("members", "max", "A scheme can have at most 5,000 members.")
)

// schemeRequest is the body of POST/PUT /payroll/schemes.
type schemeRequest struct {
	Name                  string `json:"name" validate:"required,max=60"`
	Code                  string `json:"code" validate:"required,max=12"`
	Category              string `json:"category" validate:"required,oneof=provident_fund eobi social_security pension health_insurance gratuity other"`
	Base                  string `json:"base" validate:"required,oneof=basic gross"`
	EmployeeCalc          string `json:"employee_calc" validate:"required,oneof=none percent fixed"`
	EmployeeRateBp        *int32 `json:"employee_rate_bp"`
	EmployeeFixedMinor    *int64 `json:"employee_fixed_minor"`
	EmployerCalc          string `json:"employer_calc" validate:"required,oneof=none percent fixed"`
	EmployerRateBp        *int32 `json:"employer_rate_bp"`
	EmployerFixedMinor    *int64 `json:"employer_fixed_minor"`
	BaseCeilingMinor      *int64 `json:"base_ceiling_minor"`
	EmployeeCapMinor      *int64 `json:"employee_cap_minor"`
	EmployerCapMinor      *int64 `json:"employer_cap_minor"`
	EmployeeTaxDeductible bool   `json:"employee_tax_deductible"`
	Membership            string `json:"membership" validate:"required,oneof=all enrolled"`
	IsActive              bool   `json:"is_active"`
}

// SchemeView is a scheme as the API returns it.
type SchemeView struct {
	ID                    uuid.UUID `json:"id"`
	Name                  string    `json:"name"`
	Code                  string    `json:"code"`
	Category              string    `json:"category"`
	Base                  string    `json:"base"`
	EmployeeCalc          string    `json:"employee_calc"`
	EmployeeRateBp        *int32    `json:"employee_rate_bp"`
	EmployeeFixedMinor    *int64    `json:"employee_fixed_minor"`
	EmployerCalc          string    `json:"employer_calc"`
	EmployerRateBp        *int32    `json:"employer_rate_bp"`
	EmployerFixedMinor    *int64    `json:"employer_fixed_minor"`
	BaseCeilingMinor      *int64    `json:"base_ceiling_minor"`
	EmployeeCapMinor      *int64    `json:"employee_cap_minor"`
	EmployerCapMinor      *int64    `json:"employer_cap_minor"`
	EmployeeTaxDeductible bool      `json:"employee_tax_deductible"`
	Membership            string    `json:"membership"`
	IsActive              bool      `json:"is_active"`
	MemberCount           int32     `json:"member_count"`
	Used                  bool      `json:"used"`
}

func schemeView(s sqlc.PayrollScheme, members int32, used bool) SchemeView {
	return SchemeView{ID: s.ID, Name: s.Name, Code: s.Code, Category: s.Category, Base: s.Base, EmployeeCalc: s.EmployeeCalc,
		EmployeeRateBp: s.EmployeeRateBp, EmployeeFixedMinor: s.EmployeeFixedMinor, EmployerCalc: s.EmployerCalc,
		EmployerRateBp: s.EmployerRateBp, EmployerFixedMinor: s.EmployerFixedMinor, BaseCeilingMinor: s.BaseCeilingMinor,
		EmployeeCapMinor: s.EmployeeCapMinor, EmployerCapMinor: s.EmployerCapMinor,
		EmployeeTaxDeductible: s.EmployeeTaxDeductible, Membership: s.Membership, IsActive: s.IsActive,
		MemberCount: members, Used: used}
}

func schemeFromRow(r sqlc.PsGetRow) (sqlc.PayrollScheme, int32, bool) {
	return sqlc.PayrollScheme{ID: r.ID, TenantID: r.TenantID, Name: r.Name, Code: r.Code, Category: r.Category, Base: r.Base,
		EmployeeCalc: r.EmployeeCalc, EmployeeRateBp: r.EmployeeRateBp, EmployeeFixedMinor: r.EmployeeFixedMinor,
		EmployerCalc: r.EmployerCalc, EmployerRateBp: r.EmployerRateBp, EmployerFixedMinor: r.EmployerFixedMinor,
		BaseCeilingMinor: r.BaseCeilingMinor, EmployeeCapMinor: r.EmployeeCapMinor, EmployerCapMinor: r.EmployerCapMinor,
		EmployeeTaxDeductible: r.EmployeeTaxDeductible, Membership: r.Membership, IsActive: r.IsActive}, r.MemberCount, r.Used
}

// normalise keeps only the fields each share's calculation uses and upper-cases the code.
func (in *schemeRequest) normalise() Scheme {
	in.Name, in.Code = strings.TrimSpace(in.Name), strings.ToUpper(strings.TrimSpace(in.Code))
	if in.EmployeeCalc != "percent" {
		in.EmployeeRateBp = nil
	}
	if in.EmployeeCalc != "fixed" {
		in.EmployeeFixedMinor = nil
	}
	if in.EmployerCalc != "percent" {
		in.EmployerRateBp = nil
	}
	if in.EmployerCalc != "fixed" {
		in.EmployerFixedMinor = nil
	}
	if in.EmployeeCalc == "none" {
		in.EmployeeCapMinor, in.EmployeeTaxDeductible = nil, false
	}
	if in.EmployerCalc == "none" {
		in.EmployerCapMinor = nil
	}
	return Scheme{Code: in.Code, Name: in.Name, Category: in.Category, Base: in.Base, EmployeeCalc: in.EmployeeCalc,
		EmployeeRate: in.EmployeeRateBp, EmployeeFixed: in.EmployeeFixedMinor, EmployerCalc: in.EmployerCalc,
		EmployerRate: in.EmployerRateBp, EmployerFixed: in.EmployerFixedMinor, Ceiling: in.BaseCeilingMinor,
		EmployeeCap: in.EmployeeCapMinor, EmployerCap: in.EmployerCapMinor, TaxDeductible: in.EmployeeTaxDeductible}
}

func (in schemeRequest) validate() error {
	if in.Name == "" {
		return fieldErr("name", "required", "Enter a name.")
	}
	if !schemeCodeRe.MatchString(in.Code) {
		return fieldErr("code", "format", "Use 1–12 capital letters, digits or _.")
	}
	return nil
}

// Schemes lists the school's schemes.
func (s *Service) Schemes(ctx context.Context, p *auth.Principal) ([]SchemeView, error) {
	out := []SchemeView{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.PsList(ctx, p.TenantID)
		for _, r := range rows {
			sc, n, used := schemeFromRow(sqlc.PsGetRow(r))
			out = append(out, schemeView(sc, n, used))
		}
		return err
	})
	return out, err
}

// SaveScheme adds (id nil) or edits a scheme. Changes apply to runs computed from now on.
func (s *Service) SaveScheme(ctx context.Context, p *auth.Principal, id *uuid.UUID, in schemeRequest, m audit.Meta) (SchemeView, error) {
	calc := in.normalise()
	if err := in.validate(); err != nil {
		return SchemeView{}, err
	}
	if f, msg := ValidateScheme(calc); f != "" {
		return SchemeView{}, fieldErr(f, "invalid", msg)
	}
	var out SchemeView
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		var before any
		sid := uuid.Must(uuid.NewV7())
		if id != nil {
			cur, err := q.PsGet(ctx, sqlc.PsGetParams{TenantID: p.TenantID, ID: *id})
			if database.IsNoRows(err) {
				return errScheme
			} else if err != nil {
				return err
			}
			sid, before = *id, cur
		} else if n, err := q.PsCount(ctx, p.TenantID); err != nil {
			return err
		} else if n >= 50 {
			return apperr.Rule("too_many_schemes", "A school can have at most 50 schemes.")
		}
		if taken, err := q.PsCodeTaken(ctx, sqlc.PsCodeTakenParams{TenantID: p.TenantID, Code: in.Code, ID: sid}); err != nil {
			return err
		} else if taken {
			return errSchemeCode
		}
		var err error
		if id == nil {
			err = q.PsInsert(ctx, sqlc.PsInsertParams{ID: sid, TenantID: p.TenantID, Name: in.Name, Code: in.Code,
				Category: in.Category, Base: in.Base, EmployeeCalc: in.EmployeeCalc, EmployeeRateBp: in.EmployeeRateBp,
				EmployeeFixedMinor: in.EmployeeFixedMinor, EmployerCalc: in.EmployerCalc, EmployerRateBp: in.EmployerRateBp,
				EmployerFixedMinor: in.EmployerFixedMinor, BaseCeilingMinor: in.BaseCeilingMinor,
				EmployeeCapMinor: in.EmployeeCapMinor, EmployerCapMinor: in.EmployerCapMinor,
				EmployeeTaxDeductible: in.EmployeeTaxDeductible, Membership: in.Membership, IsActive: in.IsActive})
		} else {
			err = q.PsUpdate(ctx, sqlc.PsUpdateParams{ID: sid, TenantID: p.TenantID, Name: in.Name, Code: in.Code,
				Category: in.Category, Base: in.Base, EmployeeCalc: in.EmployeeCalc, EmployeeRateBp: in.EmployeeRateBp,
				EmployeeFixedMinor: in.EmployeeFixedMinor, EmployerCalc: in.EmployerCalc, EmployerRateBp: in.EmployerRateBp,
				EmployerFixedMinor: in.EmployerFixedMinor, BaseCeilingMinor: in.BaseCeilingMinor,
				EmployeeCapMinor: in.EmployeeCapMinor, EmployerCapMinor: in.EmployerCapMinor,
				EmployeeTaxDeductible: in.EmployeeTaxDeductible, Membership: in.Membership, IsActive: in.IsActive})
		}
		if err != nil {
			return err
		}
		row, err := q.PsGet(ctx, sqlc.PsGetParams{TenantID: p.TenantID, ID: sid})
		if err != nil {
			return err
		}
		out = schemeView(schemeFromRow(row))
		action := "payroll.scheme.update"
		if id == nil {
			action = "payroll.scheme.create"
		}
		return s.audit(ctx, tx, p, action, "payroll_scheme", sid, nil, before, out, m)
	})
	return out, err
}

// DeleteScheme removes a scheme that no payslip has used.
func (s *Service) DeleteScheme(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		cur, err := q.PsGet(ctx, sqlc.PsGetParams{TenantID: p.TenantID, ID: id})
		if database.IsNoRows(err) {
			return errScheme
		} else if err != nil {
			return err
		}
		if cur.Used {
			return errSchemeUsed
		}
		if err := q.PsDelete(ctx, sqlc.PsDeleteParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "payroll.scheme.delete", "payroll_scheme", id, nil, cur, nil, m)
	})
}

// SchemeMember is one enrolled employee.
type SchemeMember struct {
	EmployeeID   uuid.UUID `json:"employee_id"`
	EmployeeName string    `json:"employee_name"`
	EmployeeCode string    `json:"employee_code"`
	BranchName   string    `json:"branch_name"`
	MemberNumber *string   `json:"member_number"`
}

type memberRequest struct {
	EmployeeID   string `json:"employee_id" validate:"required,uuid"`
	MemberNumber string `json:"member_number" validate:"max=40"`
}

type membersRequest struct {
	Members []memberRequest `json:"members" validate:"max=5000,dive"`
}

func (s *Service) members(ctx context.Context, q *sqlc.Queries, tenantID, schemeID uuid.UUID) ([]SchemeMember, error) {
	rows, err := q.PsMembers(ctx, sqlc.PsMembersParams{TenantID: tenantID, SchemeID: schemeID})
	out := make([]SchemeMember, 0, len(rows))
	for _, r := range rows {
		out = append(out, SchemeMember{EmployeeID: r.EmployeeID, EmployeeName: r.EmployeeName, EmployeeCode: r.EmployeeCode,
			BranchName: r.BranchName, MemberNumber: r.MemberNumber})
	}
	return out, err
}

// SchemeMembers lists a scheme's enrolled staff (and their member numbers, used on reports for "all" schemes too).
func (s *Service) SchemeMembers(ctx context.Context, p *auth.Principal, id uuid.UUID) ([]SchemeMember, error) {
	var out []SchemeMember
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if _, err := q.PsGet(ctx, sqlc.PsGetParams{TenantID: p.TenantID, ID: id}); database.IsNoRows(err) {
			return errScheme
		} else if err != nil {
			return err
		}
		var err error
		out, err = s.members(ctx, q, p.TenantID, id)
		return err
	})
	return out, err
}

// SetSchemeMembers replaces a scheme's members.
func (s *Service) SetSchemeMembers(ctx context.Context, p *auth.Principal, id uuid.UUID, in membersRequest, m audit.Meta) ([]SchemeMember, error) {
	seen := map[uuid.UUID]bool{}
	arg := sqlc.PsInsertMembersParams{TenantID: p.TenantID, SchemeID: id}
	for i, mr := range in.Members {
		eid := uuid.MustParse(mr.EmployeeID)
		if seen[eid] {
			return nil, fieldErr("members."+strconv.Itoa(i)+".employee_id", "duplicate", "Listed more than once.")
		}
		seen[eid] = true
		arg.Ids = append(arg.Ids, uuid.Must(uuid.NewV7()))
		arg.EmployeeIds = append(arg.EmployeeIds, eid)
		arg.MemberNumbers = append(arg.MemberNumbers, strings.TrimSpace(mr.MemberNumber))
	}
	var out []SchemeMember
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		if _, err := q.PsGet(ctx, sqlc.PsGetParams{TenantID: p.TenantID, ID: id}); database.IsNoRows(err) {
			return errScheme
		} else if err != nil {
			return err
		}
		if n, err := q.PsEmployeesExist(ctx, sqlc.PsEmployeesExistParams{TenantID: p.TenantID, Ids: arg.EmployeeIds}); err != nil {
			return err
		} else if int(n) != len(arg.EmployeeIds) {
			return fieldErr("members", "not_found", "Some of these staff no longer exist.")
		}
		before, err := s.members(ctx, q, p.TenantID, id)
		if err != nil {
			return err
		}
		if err := q.PsClearMembers(ctx, sqlc.PsClearMembersParams{TenantID: p.TenantID, SchemeID: id}); err != nil {
			return err
		}
		if len(arg.Ids) > 0 {
			if err := q.PsInsertMembers(ctx, arg); err != nil {
				return err
			}
		}
		if out, err = s.members(ctx, q, p.TenantID, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "payroll.scheme.members", "payroll_scheme", id, nil,
			map[string]any{"count": len(before)}, map[string]any{"count": len(out)}, m)
	})
	return out, err
}

// ContributionRow is one payslip's contribution on a scheme report.
type ContributionRow struct {
	Period        string    `json:"period"`
	BranchName    string    `json:"branch_name"`
	EmployeeID    uuid.UUID `json:"employee_id"`
	EmployeeName  string    `json:"employee_name"`
	EmployeeCode  string    `json:"employee_code"`
	MemberNumber  *string   `json:"member_number"`
	BaseMinor     int64     `json:"base_minor"`
	EmployeeMinor int64     `json:"employee_minor"`
	EmployerMinor int64     `json:"employer_minor"`
}

// ContributionReport is a scheme's contributions over a range of months (approved, paid and locked runs).
type ContributionReport struct {
	Scheme        SchemeView        `json:"scheme"`
	From          string            `json:"from"`
	To            string            `json:"to"`
	Rows          []ContributionRow `json:"rows"`
	Employees     int               `json:"employees"`
	EmployeeMinor int64             `json:"employee_minor"`
	EmployerMinor int64             `json:"employer_minor"`
}

// Contributions builds a scheme's contribution report for months from..to (YYYY-MM, at most 24 months).
func (s *Service) Contributions(ctx context.Context, p *auth.Principal, id uuid.UUID, from, to string) (ContributionReport, error) {
	f, err1 := time.Parse("2006-01", from)
	t, err2 := time.Parse("2006-01", to)
	switch {
	case err1 != nil:
		return ContributionReport{}, fieldErr("from", "format", "Use YYYY-MM.")
	case err2 != nil:
		return ContributionReport{}, fieldErr("to", "format", "Use YYYY-MM.")
	case t.Before(f):
		return ContributionReport{}, fieldErr("to", "range", "The end month can't be before the start.")
	case t.After(f.AddDate(2, -1, 0)):
		return ContributionReport{}, fieldErr("to", "range", "Report on at most 24 months at a time.")
	}
	out := ContributionReport{From: from, To: to, Rows: []ContributionRow{}}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		row, err := q.PsGet(ctx, sqlc.PsGetParams{TenantID: p.TenantID, ID: id})
		if database.IsNoRows(err) {
			return errScheme
		} else if err != nil {
			return err
		}
		out.Scheme = schemeView(schemeFromRow(row))
		rows, err := q.PcReport(ctx, sqlc.PcReportParams{TenantID: p.TenantID, SchemeID: id, FromPeriod: pgDate(f),
			ToPeriod: pgDate(t), BranchIds: p.BranchIDs})
		if err != nil {
			return err
		}
		people := map[uuid.UUID]bool{}
		for _, r := range rows {
			out.Rows = append(out.Rows, ContributionRow{Period: r.Period, BranchName: r.BranchName, EmployeeID: r.EmployeeID,
				EmployeeName: r.EmployeeName, EmployeeCode: r.EmployeeCode, MemberNumber: r.MemberNumber,
				BaseMinor: r.BaseMinor, EmployeeMinor: r.EmployeeMinor, EmployerMinor: r.EmployerMinor})
			people[r.EmployeeID] = true
			out.EmployeeMinor += r.EmployeeMinor
			out.EmployerMinor += r.EmployerMinor
		}
		out.Employees = len(people)
		return nil
	})
	return out, err
}

// ContributionsCSV is the report as a spreadsheet for the scheme's return.
func ContributionsCSV(rep ContributionReport) ([]byte, string) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"Period", "Branch", "Employee code", "Employee", "Member number", "Base", "Employee share",
		"Employer share", "Total"})
	for _, r := range rep.Rows {
		_ = w.Write([]string{r.Period, csvSafe(r.BranchName), csvSafe(r.EmployeeCode), csvSafe(r.EmployeeName),
			csvSafe(deref(r.MemberNumber)), decimal(r.BaseMinor), decimal(r.EmployeeMinor), decimal(r.EmployerMinor),
			decimal(r.EmployeeMinor + r.EmployerMinor)})
	}
	_ = w.Write([]string{"Total", "", "", "", "", "", decimal(rep.EmployeeMinor), decimal(rep.EmployerMinor),
		decimal(rep.EmployeeMinor + rep.EmployerMinor)})
	w.Flush()
	name := strings.ToLower(rep.Scheme.Code) + "-contributions-" + rep.From
	if rep.To != rep.From {
		name += "-to-" + rep.To
	}
	return buf.Bytes(), name + ".csv"
}

// runSchemes loads the active schemes, who belongs to the enrolled ones, and which components are basic.
func runSchemes(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) ([]Scheme, func(schemeID, employeeID uuid.UUID) bool,
	map[uuid.UUID]bool, error) {
	rows, err := q.PsActive(ctx, tenantID)
	if err != nil {
		return nil, nil, nil, err
	}
	schemes := make([]Scheme, 0, len(rows))
	enrolledOnly := map[uuid.UUID]bool{}
	for _, r := range rows {
		schemes = append(schemes, schemeOf(r))
		enrolledOnly[r.ID] = r.Membership == "enrolled"
	}
	members := map[[2]uuid.UUID]bool{}
	if len(rows) > 0 {
		ms, err := q.PsEnrolled(ctx, tenantID)
		if err != nil {
			return nil, nil, nil, err
		}
		for _, m := range ms {
			members[[2]uuid.UUID{m.SchemeID, m.EmployeeID}] = true
		}
	}
	basic := map[uuid.UUID]bool{}
	comps, err := q.PayListComponents(ctx, tenantID)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, c := range comps {
		if c.IsBasic {
			basic[c.ID] = true
		}
	}
	member := func(schemeID, employeeID uuid.UUID) bool {
		return !enrolledOnly[schemeID] || members[[2]uuid.UUID{schemeID, employeeID}]
	}
	return schemes, member, basic, nil
}

// slipContributions is a payslip's scheme contributions for its view and PDF.
func slipContributions(ctx context.Context, q *sqlc.Queries, tenantID, payslipID uuid.UUID) ([]Contribution, error) {
	rows, err := q.PcByPayslip(ctx, sqlc.PcByPayslipParams{TenantID: tenantID, PayslipID: payslipID})
	out := make([]Contribution, 0, len(rows))
	for _, r := range rows {
		out = append(out, Contribution{SchemeID: r.SchemeID, Code: r.Code, Name: r.Name, Category: r.Category,
			BaseMinor: r.BaseMinor, EmployeeMinor: r.EmployeeMinor, EmployerMinor: r.EmployerMinor})
	}
	return out, err
}

// ── Handlers ──

func (h *handler) schemes(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Schemes(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) saveScheme(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errScheme)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in schemeRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.SaveScheme(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	code := http.StatusOK
	if id == nil {
		code = http.StatusCreated
	}
	reply(w, r, code, out, err)
}

func (h *handler) deleteScheme(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errScheme)
	if err == nil {
		err = h.svc.DeleteScheme(r.Context(), auth.MustPrincipal(r.Context()), *id, audit.MetaFrom(r))
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) schemeMembers(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errScheme)
	var out []SchemeMember
	if err == nil {
		out, err = h.svc.SchemeMembers(r.Context(), auth.MustPrincipal(r.Context()), *id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) setSchemeMembers(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errScheme)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in membersRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.SetSchemeMembers(r.Context(), auth.MustPrincipal(r.Context()), *id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) contributions(asCSV bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := urlID(r, "id", errScheme)
		var rep ContributionReport
		if err == nil {
			rep, err = h.svc.Contributions(r.Context(), auth.MustPrincipal(r.Context()), *id,
				r.URL.Query().Get("from"), r.URL.Query().Get("to"))
		}
		if !asCSV {
			reply(w, r, http.StatusOK, rep, err)
			return
		}
		var b []byte
		var name string
		if err == nil {
			b, name = ContributionsCSV(rep)
		}
		sendFile(w, r, b, name, "text/csv; charset=utf-8", err)
	}
}
