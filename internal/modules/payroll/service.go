package payroll

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/approval"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/clock"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/pdf"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Payroll setup (3.3, D049): components, structures and employee salary revisions.

// Service implements payroll.
type Service struct {
	db       *pgxpool.Pool
	clock    clock.Clock
	pdf      pdf.Renderer
	calendar Calendar
	notify   Notifier
	ledger   GeneralLedger
	// approvals runs payroll approval workflows (H1); nil = single-step approval.
	approvals approval.Gate
	// files keeps claim receipts (P7); nil = receipts can't be uploaded.
	files Files
}

var (
	errComponent     = apperr.NotFound("Salary component")
	errStructure     = apperr.NotFound("Salary structure")
	errEmployee      = apperr.NotFound("Employee")
	errRevision      = apperr.NotFound("Salary revision")
	errCodeTaken     = apperr.Conflict("component_code_taken", "Another component already uses this code.")
	errNameTaken     = apperr.Conflict("structure_name_taken", "Another structure already has this name.")
	errInUse         = apperr.Conflict("component_in_use", "This component is used by salary structures; its type and calculation can't change.")
	errRevisionOrder = apperr.Conflict("revision_order", "Revisions are added in date order; this date is on or before the latest revision.")
	errNotLatest     = apperr.Conflict("not_latest_revision", "Only the latest revision can be deleted.")
	errStructureOff  = apperr.Rule("structure_inactive", "That structure isn't in use.")
)

func fieldErr(field, code, msg string) error {
	return apperr.Validation([]apperr.FieldError{{Field: field, Code: code, Message: msg}})
}

// Date is a calendar date serialised as YYYY-MM-DD (null when zero).
type Date struct{ time.Time }

// MarshalJSON writes YYYY-MM-DD or null.
func (d Date) MarshalJSON() ([]byte, error) {
	if d.IsZero() {
		return []byte("null"), nil
	}
	return json.Marshal(d.Format(time.DateOnly))
}

func fromPG(d pgtype.Date) Date {
	if !d.Valid {
		return Date{}
	}
	return Date{d.Time}
}

func pgDate(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }

func trimPtr(s *string) *string {
	if s == nil {
		return nil
	}
	t := strings.TrimSpace(*s)
	if t == "" {
		return nil
	}
	return &t
}

func (s *Service) tx(ctx context.Context, p *auth.Principal, fn func(context.Context, pgx.Tx, *sqlc.Queries) error) error {
	return database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		return fn(ctx, tx, sqlc.New(tx))
	})
}

func (s *Service) audit(ctx context.Context, tx pgx.Tx, p *auth.Principal, action, entity string, id uuid.UUID,
	branchID *uuid.UUID, before, after any, m audit.Meta) error {
	return audit.Write(ctx, tx, audit.Entry{TenantID: p.TenantID, ActorID: &p.UserID, Action: action, EntityType: entity,
		EntityID: &id, BranchID: branchID, Before: before, After: after}, m)
}

// localToday is the school's local date.
func (s *Service) localToday(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) time.Time {
	now := s.clock.Now()
	if tz, err := q.HrTenantZone(ctx, tenantID); err == nil {
		if loc, err := time.LoadLocation(tz); err == nil {
			now = now.In(loc)
		}
	}
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
}

// ── Components ──

// ComponentOut is a salary component.
type ComponentOut struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Code      string    `json:"code"`
	Kind      string    `json:"kind"`
	Calc      string    `json:"calc"`
	RateBp    *int32    `json:"rate_bp"`
	IsBasic   bool      `json:"is_basic"`
	IsTaxable bool      `json:"is_taxable"`
	IsActive  bool      `json:"is_active"`
	Sort      int32     `json:"sort"`
}

type componentRequest struct {
	Name      string `json:"name" validate:"required,max=60"`
	Code      string `json:"code" validate:"omitempty,max=12"`
	Kind      string `json:"kind" validate:"required,oneof=earning deduction"`
	Calc      string `json:"calc" validate:"required,oneof=fixed percent_of_basic"`
	RateBp    *int32 `json:"rate_bp" validate:"omitempty,min=0,max=100000"`
	IsTaxable *bool  `json:"is_taxable"`
	IsActive  *bool  `json:"is_active"`
	Sort      int32  `json:"sort"`
}

func componentOut(c sqlc.SalaryComponent) ComponentOut {
	return ComponentOut{ID: c.ID, Name: c.Name, Code: c.Code, Kind: c.Kind, Calc: c.Calc, RateBp: c.RateBp,
		IsBasic: c.IsBasic, IsTaxable: c.IsTaxable, IsActive: c.IsActive, Sort: c.Sort}
}

func calcComponent(c sqlc.SalaryComponent) Component {
	out := Component{ID: c.ID, Code: c.Code, Name: c.Name, Kind: c.Kind, Calc: c.Calc, IsBasic: c.IsBasic,
		Taxable: c.IsTaxable, Sort: c.Sort, IsActive: c.IsActive}
	if c.RateBp != nil {
		out.RateBp = *c.RateBp
	}
	return out
}

var defaultComponents = []struct {
	name, code, kind, calc string
	rate                   int32
	basic, taxable         bool
}{
	{"Basic salary", "BASIC", "earning", "fixed", 0, true, true},
	{"House rent allowance", "HRA", "earning", "percent_of_basic", 4500, false, true},
	{"Medical allowance", "MED", "earning", "percent_of_basic", 1000, false, false},
	{"Conveyance allowance", "CONV", "earning", "fixed", 0, false, true},
	{"Provident fund", "PF", "deduction", "percent_of_basic", 833, false, false},
	{"EOBI", "EOBI", "deduction", "fixed", 0, false, false},
}

// ensureSetup seeds the default components and a "Standard" structure the first time payroll is opened (D049).
func ensureSetup(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) error {
	n, err := q.PayCountComponents(ctx, tenantID)
	if err != nil || n > 0 {
		return err
	}
	// Not set up yet: take the school's setup lock, then check again (another request may have just done it).
	if err := q.PayLockSetup(ctx, tenantID); err != nil {
		return err
	}
	n, err = q.PayCountComponents(ctx, tenantID)
	if err != nil || n > 0 {
		return err
	}
	ids := map[string]uuid.UUID{}
	for i, c := range defaultComponents {
		id := uuid.Must(uuid.NewV7())
		ids[c.code] = id
		var rate *int32
		if c.calc == "percent_of_basic" {
			r := c.rate
			rate = &r
		}
		if err := q.PayInsertComponent(ctx, sqlc.PayInsertComponentParams{ID: id, TenantID: tenantID, Name: c.name,
			Code: c.code, Kind: c.kind, Calc: c.calc, RateBp: rate, IsBasic: c.basic, IsTaxable: c.taxable, IsActive: true,
			Sort: int32(i + 1)}); err != nil { //nolint:gosec // small index
			return err
		}
	}
	sid := uuid.Must(uuid.NewV7())
	desc := "Basic with house rent, medical and conveyance; EOBI deducted."
	if err := q.PayInsertStructure(ctx, sqlc.PayInsertStructureParams{ID: sid, TenantID: tenantID, Name: "Standard",
		Description: &desc, IsActive: true}); err != nil {
		return err
	}
	conv, eobi := int64(300000), int64(37000)
	for _, l := range []struct {
		code string
		amt  *int64
	}{{"BASIC", nil}, {"HRA", nil}, {"MED", nil}, {"CONV", &conv}, {"EOBI", &eobi}} {
		if err := q.PayInsertStructureLine(ctx, sqlc.PayInsertStructureLineParams{ID: uuid.Must(uuid.NewV7()),
			TenantID: tenantID, SalaryStructureID: sid, ComponentID: ids[l.code], AmountMinor: l.amt}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) components(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) ([]sqlc.SalaryComponent, error) {
	if err := ensureSetup(ctx, q, tenantID); err != nil {
		return nil, err
	}
	return q.PayListComponents(ctx, tenantID)
}

// Components lists salary components in display order.
func (s *Service) Components(ctx context.Context, p *auth.Principal) ([]ComponentOut, error) {
	var out []ComponentOut
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		list, err := s.components(ctx, q, p.TenantID)
		for _, c := range list {
			out = append(out, componentOut(c))
		}
		return err
	})
	return out, err
}

func (in *componentRequest) clean() (code string, rate *int32, err error) {
	in.Name = strings.TrimSpace(in.Name)
	code = strings.ToUpper(strings.TrimSpace(in.Code))
	if code == "" {
		for _, w := range strings.Fields(in.Name) {
			code += strings.ToUpper(w[:1])
		}
	}
	if !codeOK(code) {
		return "", nil, fieldErr("code", "format", "Use 1–12 letters, digits or underscores.")
	}
	if in.Calc == "percent_of_basic" {
		if in.RateBp == nil {
			return "", nil, fieldErr("rate_bp", "required", "Give the percentage of basic.")
		}
		rate = in.RateBp
	}
	return code, rate, nil
}

func codeOK(code string) bool {
	if code == "" || len(code) > 12 {
		return false
	}
	for _, r := range code {
		if (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' {
			return false
		}
	}
	return true
}

// SaveComponent adds (id nil) or updates a component. The basic component's kind and calculation are fixed, and a
// component used by structures keeps its kind and calculation.
func (s *Service) SaveComponent(ctx context.Context, p *auth.Principal, id *uuid.UUID, in componentRequest, m audit.Meta) (ComponentOut, error) {
	code, rate, err := in.clean()
	if err != nil {
		return ComponentOut{}, err
	}
	taxable, active := true, true
	if in.IsTaxable != nil {
		taxable = *in.IsTaxable
	}
	if in.IsActive != nil {
		active = *in.IsActive
	}
	var out ComponentOut
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		if err := ensureSetup(ctx, q, p.TenantID); err != nil {
			return err
		}
		var before *ComponentOut
		cid := uuid.Must(uuid.NewV7())
		if id != nil {
			c, err := q.PayGetComponent(ctx, sqlc.PayGetComponentParams{TenantID: p.TenantID, ID: *id})
			if database.IsNoRows(err) {
				return errComponent
			} else if err != nil {
				return err
			}
			b := componentOut(c)
			before, cid = &b, c.ID
			if c.IsBasic && (in.Kind != "earning" || in.Calc != "fixed" || !active) {
				return apperr.Rule("basic_fixed", "Basic salary is always an active, fixed earning.")
			}
			if in.Kind != c.Kind || in.Calc != c.Calc {
				used, err := q.PayComponentInUse(ctx, sqlc.PayComponentInUseParams{TenantID: p.TenantID, ID: c.ID})
				if err != nil {
					return err
				}
				if used {
					return errInUse
				}
			}
			err = q.PayUpdateComponent(ctx, sqlc.PayUpdateComponentParams{Name: in.Name, Code: code, Kind: in.Kind,
				Calc: in.Calc, RateBp: rate, IsTaxable: taxable, IsActive: active, Sort: in.Sort, TenantID: p.TenantID, ID: c.ID})
			if _, dup := database.IsUniqueViolation(err); dup {
				return errCodeTaken
			} else if err != nil {
				return err
			}
		} else {
			err := q.PayInsertComponent(ctx, sqlc.PayInsertComponentParams{ID: cid, TenantID: p.TenantID, Name: in.Name,
				Code: code, Kind: in.Kind, Calc: in.Calc, RateBp: rate, IsTaxable: taxable, IsActive: active, Sort: in.Sort})
			if _, dup := database.IsUniqueViolation(err); dup {
				return errCodeTaken
			} else if err != nil {
				return err
			}
		}
		c, err := q.PayGetComponent(ctx, sqlc.PayGetComponentParams{TenantID: p.TenantID, ID: cid})
		if err != nil {
			return err
		}
		out = componentOut(c)
		return s.audit(ctx, tx, p, "payroll.component.save", "salary_component", cid, nil, before, out, m)
	})
	return out, err
}

// ── Structures ──

// StructureLineOut is a component in a structure.
type StructureLineOut struct {
	ComponentID uuid.UUID `json:"component_id"`
	AmountMinor *int64    `json:"amount_minor"`
	RateBp      *int32    `json:"rate_bp"`
}

// StructureOut is a salary structure (template).
type StructureOut struct {
	ID          uuid.UUID          `json:"id"`
	Name        string             `json:"name"`
	Description *string            `json:"description"`
	IsActive    bool               `json:"is_active"`
	Employees   int32              `json:"employees"`
	Lines       []StructureLineOut `json:"lines"`
}

type structureRequest struct {
	Name        string  `json:"name" validate:"required,max=80"`
	Description *string `json:"description" validate:"omitempty,max=500"`
	IsActive    *bool   `json:"is_active"`
	Lines       []struct {
		ComponentID string `json:"component_id" validate:"required,uuid"`
		AmountMinor *int64 `json:"amount_minor" validate:"omitempty,min=0"`
		RateBp      *int32 `json:"rate_bp" validate:"omitempty,min=0,max=100000"`
	} `json:"lines" validate:"required,min=1,max=40,dive"`
}

func structureLines(ctx context.Context, q *sqlc.Queries, tenantID, id uuid.UUID) ([]StructureLine, error) {
	rows, err := q.PayStructureLines(ctx, sqlc.PayStructureLinesParams{TenantID: tenantID, SalaryStructureID: id})
	if err != nil {
		return nil, err
	}
	out := make([]StructureLine, len(rows))
	for i, r := range rows {
		out[i] = StructureLine{ComponentID: r.ComponentID, AmountMinor: r.AmountMinor, RateBp: r.RateBp}
	}
	return out, nil
}

func linesOut(comps []sqlc.SalaryComponent, lines []StructureLine) []StructureLineOut {
	by := map[uuid.UUID]StructureLine{}
	for _, l := range lines {
		by[l.ComponentID] = l
	}
	out := []StructureLineOut{}
	for _, c := range comps { // component order
		if l, ok := by[c.ID]; ok {
			out = append(out, StructureLineOut{ComponentID: c.ID, AmountMinor: l.AmountMinor, RateBp: l.RateBp})
		}
	}
	return out
}

// Structures lists structures with their lines and how many people are on each now.
func (s *Service) Structures(ctx context.Context, p *auth.Principal) ([]StructureOut, error) {
	var out []StructureOut
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		comps, err := s.components(ctx, q, p.TenantID)
		if err != nil {
			return err
		}
		rows, err := q.PayListStructures(ctx, p.TenantID)
		if err != nil {
			return err
		}
		for _, r := range rows {
			lines, err := structureLines(ctx, q, p.TenantID, r.ID)
			if err != nil {
				return err
			}
			out = append(out, StructureOut{ID: r.ID, Name: r.Name, Description: r.Description, IsActive: r.IsActive,
				Employees: r.Employees, Lines: linesOut(comps, lines)})
		}
		return nil
	})
	return out, err
}

// SaveStructure adds (id nil) or replaces a structure and its lines. Existing salaries keep their computed lines;
// the new lines apply to revisions made afterwards.
func (s *Service) SaveStructure(ctx context.Context, p *auth.Principal, id *uuid.UUID, in structureRequest, m audit.Meta) (StructureOut, error) {
	in.Name = strings.TrimSpace(in.Name)
	active := in.IsActive == nil || *in.IsActive
	var out StructureOut
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		comps, err := s.components(ctx, q, p.TenantID)
		if err != nil {
			return err
		}
		byID := map[uuid.UUID]sqlc.SalaryComponent{}
		for _, c := range comps {
			byID[c.ID] = c
		}
		lines := make([]StructureLine, 0, len(in.Lines))
		seen := map[uuid.UUID]bool{}
		hasBasic := false
		for _, l := range in.Lines {
			cid := uuid.MustParse(l.ComponentID)
			c, ok := byID[cid]
			if !ok {
				return fieldErr("lines", "unknown_component", "A line refers to an unknown component.")
			}
			if seen[cid] {
				return fieldErr("lines", "duplicate", c.Name+" is listed twice.")
			}
			seen[cid] = true
			hasBasic = hasBasic || c.IsBasic
			if c.Calc == "fixed" && l.RateBp != nil || c.Calc == "percent_of_basic" && l.AmountMinor != nil {
				return fieldErr("lines", "calc", c.Name+": fixed components take an amount, percentage components a rate.")
			}
			lines = append(lines, StructureLine{ComponentID: cid, AmountMinor: l.AmountMinor, RateBp: l.RateBp})
		}
		if !hasBasic {
			return fieldErr("lines", "no_basic", "A structure must include the basic salary.")
		}
		sid := uuid.Must(uuid.NewV7())
		var before any
		if id != nil {
			st, err := q.PayGetStructure(ctx, sqlc.PayGetStructureParams{TenantID: p.TenantID, ID: *id})
			if database.IsNoRows(err) {
				return errStructure
			} else if err != nil {
				return err
			}
			old, err := structureLines(ctx, q, p.TenantID, st.ID)
			if err != nil {
				return err
			}
			before = map[string]any{"name": st.Name, "lines": linesOut(comps, old)}
			sid = st.ID
			err = q.PayUpdateStructure(ctx, sqlc.PayUpdateStructureParams{Name: in.Name, Description: trimPtr(in.Description),
				IsActive: active, TenantID: p.TenantID, ID: sid})
			if _, dup := database.IsUniqueViolation(err); dup {
				return errNameTaken
			} else if err != nil {
				return err
			}
			if err := q.PayDeleteStructureLines(ctx, sqlc.PayDeleteStructureLinesParams{TenantID: p.TenantID, SalaryStructureID: sid}); err != nil {
				return err
			}
		} else {
			err := q.PayInsertStructure(ctx, sqlc.PayInsertStructureParams{ID: sid, TenantID: p.TenantID, Name: in.Name,
				Description: trimPtr(in.Description), IsActive: active})
			if _, dup := database.IsUniqueViolation(err); dup {
				return errNameTaken
			} else if err != nil {
				return err
			}
		}
		for _, l := range lines {
			if err := q.PayInsertStructureLine(ctx, sqlc.PayInsertStructureLineParams{ID: uuid.Must(uuid.NewV7()),
				TenantID: p.TenantID, SalaryStructureID: sid, ComponentID: l.ComponentID, AmountMinor: l.AmountMinor,
				RateBp: l.RateBp}); err != nil {
				return err
			}
		}
		out = StructureOut{ID: sid, Name: in.Name, Description: trimPtr(in.Description), IsActive: active,
			Lines: linesOut(comps, lines)}
		return s.audit(ctx, tx, p, "payroll.structure.save", "salary_structure", sid, nil, before, out, m)
	})
	return out, err
}

// ── Employee salaries ──

// Revision is one entry of an employee's salary history.
type Revision struct {
	ID              uuid.UUID        `json:"id"`
	StructureID     uuid.UUID        `json:"structure_id"`
	StructureName   string           `json:"structure_name"`
	EffectiveFrom   Date             `json:"effective_from"`
	EffectiveTo     Date             `json:"effective_to"`
	Amounts         map[string]int64 `json:"amounts"`
	Lines           []Line           `json:"lines"`
	GrossMinor      int64            `json:"gross_minor"`
	DeductionsMinor int64            `json:"deductions_minor"`
	NetMinor        int64            `json:"net_minor"`
	Reason          *string          `json:"reason"`
	CreatedByName   string           `json:"created_by_name,omitempty"`
	CreatedAt       time.Time        `json:"created_at"`
	IsCurrent       bool             `json:"is_current"`
}

// EmployeeSalary is an employee's salary history, newest first, with the one in force today.
type EmployeeSalary struct {
	EmployeeID   uuid.UUID  `json:"employee_id"`
	EmployeeName string     `json:"employee_name"`
	EmployeeCode string     `json:"employee_code"`
	Current      *Revision  `json:"current"`
	History      []Revision `json:"history"`
}

type salaryRequest struct {
	StructureID   string           `json:"structure_id" validate:"required,uuid"`
	EffectiveFrom string           `json:"effective_from" validate:"required,datetime=2006-01-02"`
	Amounts       map[string]int64 `json:"amounts"`
	Reason        *string          `json:"reason" validate:"omitempty,max=300"`
}

type previewRequest struct {
	StructureID string           `json:"structure_id" validate:"required,uuid"`
	Amounts     map[string]int64 `json:"amounts"`
}

func (s *Service) employee(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.PayEmployeeRow, error) {
	e, err := q.PayEmployee(ctx, sqlc.PayEmployeeParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(e.BranchID)) {
		return e, errEmployee
	}
	return e, err
}

func parseAmounts(in map[string]int64) (map[uuid.UUID]int64, error) {
	out := make(map[uuid.UUID]int64, len(in))
	for k, v := range in {
		id, err := uuid.Parse(k)
		if err != nil {
			return nil, fieldErr("amounts", "uuid", "Amounts are keyed by component id.")
		}
		out[id] = v
	}
	return out, nil
}

// compute prices a structure for one person.
func (s *Service) compute(ctx context.Context, q *sqlc.Queries, p *auth.Principal, structureID uuid.UUID,
	amounts map[uuid.UUID]int64) (sqlc.SalaryStructure, Breakdown, error) {
	st, err := q.PayGetStructure(ctx, sqlc.PayGetStructureParams{TenantID: p.TenantID, ID: structureID})
	if database.IsNoRows(err) {
		return st, Breakdown{}, errStructure
	} else if err != nil {
		return st, Breakdown{}, err
	}
	comps, err := s.components(ctx, q, p.TenantID)
	if err != nil {
		return st, Breakdown{}, err
	}
	lines, err := structureLines(ctx, q, p.TenantID, st.ID)
	if err != nil {
		return st, Breakdown{}, err
	}
	cc := make([]Component, len(comps))
	for i, c := range comps {
		cc[i] = calcComponent(c)
	}
	b, err := Compute(cc, lines, amounts)
	return st, b, err
}

// Preview prices a structure with the given amounts without saving anything.
func (s *Service) Preview(ctx context.Context, p *auth.Principal, in previewRequest) (Breakdown, error) {
	amounts, err := parseAmounts(in.Amounts)
	if err != nil {
		return Breakdown{}, err
	}
	var out Breakdown
	err = s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		_, b, err := s.compute(ctx, q, p, uuid.MustParse(in.StructureID), amounts)
		out = b
		return err
	})
	return out, err
}

func revisionOut(r sqlc.PaySalaryHistoryRow, today time.Time) Revision {
	out := Revision{ID: r.ID, StructureID: r.SalaryStructureID, StructureName: r.StructureName,
		EffectiveFrom: fromPG(r.EffectiveFrom), EffectiveTo: fromPG(r.EffectiveTo), GrossMinor: r.GrossMinor,
		DeductionsMinor: r.DeductionsMinor, NetMinor: r.NetMinor, Reason: r.Reason, CreatedByName: r.CreatedByName,
		CreatedAt: r.CreatedAt, Amounts: map[string]int64{}}
	_ = json.Unmarshal(r.Amounts, &out.Amounts)
	_ = json.Unmarshal(r.Lines, &out.Lines)
	out.IsCurrent = !out.EffectiveFrom.After(today) && (out.EffectiveTo.IsZero() || !out.EffectiveTo.Before(today))
	return out
}

func (s *Service) salary(ctx context.Context, q *sqlc.Queries, p *auth.Principal, e sqlc.PayEmployeeRow) (EmployeeSalary, error) {
	rows, err := q.PaySalaryHistory(ctx, sqlc.PaySalaryHistoryParams{TenantID: p.TenantID, EmployeeID: e.ID})
	if err != nil {
		return EmployeeSalary{}, err
	}
	today := s.localToday(ctx, q, p.TenantID)
	out := EmployeeSalary{EmployeeID: e.ID, EmployeeName: e.FullName, EmployeeCode: e.EmployeeCode, History: []Revision{}}
	for _, r := range rows {
		rev := revisionOut(r, today)
		if rev.IsCurrent {
			c := rev
			out.Current = &c
		}
		out.History = append(out.History, rev)
	}
	return out, nil
}

// Salary returns an employee's salary history.
func (s *Service) Salary(ctx context.Context, p *auth.Principal, employeeID uuid.UUID) (EmployeeSalary, error) {
	var out EmployeeSalary
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		e, err := s.employee(ctx, q, p, employeeID)
		if err != nil {
			return err
		}
		out, err = s.salary(ctx, q, p, e)
		return err
	})
	return out, err
}

// Revise adds a salary revision (the first assignment, an increment or a change of structure). It must start after
// the latest revision, which then ends the day before.
func (s *Service) Revise(ctx context.Context, p *auth.Principal, employeeID uuid.UUID, in salaryRequest, m audit.Meta) (EmployeeSalary, error) {
	from, err := time.Parse(time.DateOnly, in.EffectiveFrom)
	if err != nil {
		return EmployeeSalary{}, fieldErr("effective_from", "date", "Must be a date (YYYY-MM-DD).")
	}
	amounts, err := parseAmounts(in.Amounts)
	if err != nil {
		return EmployeeSalary{}, err
	}
	var out EmployeeSalary
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		e, err := s.employee(ctx, q, p, employeeID)
		if err != nil {
			return err
		}
		if from.Before(e.JoiningDate.Time) {
			return fieldErr("effective_from", "after", "A salary can't start before the joining date.")
		}
		if e.ExitDate.Valid && from.After(e.ExitDate.Time) {
			return fieldErr("effective_from", "before", "A salary can't start after the exit date.")
		}
		st, b, err := s.compute(ctx, q, p, uuid.MustParse(in.StructureID), amounts)
		if err != nil {
			return err
		}
		if !st.IsActive {
			return errStructureOff
		}
		latest, err := q.PayLatestSalary(ctx, sqlc.PayLatestSalaryParams{TenantID: p.TenantID, EmployeeID: employeeID})
		var before any
		switch {
		case err == nil:
			if !from.After(latest.EffectiveFrom.Time) {
				return errRevisionOrder
			}
			end := pgDate(from.AddDate(0, 0, -1))
			if err := q.PayCloseSalary(ctx, sqlc.PayCloseSalaryParams{EffectiveTo: end, TenantID: p.TenantID, ID: latest.ID}); err != nil {
				return err
			}
			before = map[string]any{"structure_id": latest.SalaryStructureID, "gross_minor": latest.GrossMinor, "net_minor": latest.NetMinor}
		case !database.IsNoRows(err):
			return err
		}
		amountsJSON, _ := json.Marshal(in.Amounts)
		if in.Amounts == nil {
			amountsJSON = []byte("{}")
		}
		linesJSON, _ := json.Marshal(b.Lines)
		id := uuid.Must(uuid.NewV7())
		if err := q.PayInsertSalary(ctx, sqlc.PayInsertSalaryParams{ID: id, TenantID: p.TenantID, EmployeeID: employeeID,
			SalaryStructureID: st.ID, EffectiveFrom: pgDate(from), Amounts: amountsJSON, Lines: linesJSON,
			GrossMinor: b.GrossMinor, DeductionsMinor: b.DeductionsMinor, NetMinor: b.NetMinor, Reason: trimPtr(in.Reason),
			CreatedBy: &p.UserID}); err != nil {
			return err
		}
		if out, err = s.salary(ctx, q, p, e); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "payroll.salary.revise", "employee", employeeID, &e.BranchID, before,
			map[string]any{"structure_id": st.ID, "effective_from": in.EffectiveFrom, "gross_minor": b.GrossMinor,
				"net_minor": b.NetMinor, "reason": in.Reason}, m)
	})
	return out, err
}

// DeleteRevision removes the latest revision (entered by mistake); the previous one becomes open-ended again.
func (s *Service) DeleteRevision(ctx context.Context, p *auth.Principal, employeeID, revisionID uuid.UUID, m audit.Meta) (EmployeeSalary, error) {
	var out EmployeeSalary
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		e, err := s.employee(ctx, q, p, employeeID)
		if err != nil {
			return err
		}
		latest, err := q.PayLatestSalary(ctx, sqlc.PayLatestSalaryParams{TenantID: p.TenantID, EmployeeID: employeeID})
		if database.IsNoRows(err) {
			return errRevision
		} else if err != nil {
			return err
		}
		if latest.ID != revisionID {
			hist, err := q.PaySalaryHistory(ctx, sqlc.PaySalaryHistoryParams{TenantID: p.TenantID, EmployeeID: employeeID})
			if err != nil {
				return err
			}
			for _, h := range hist {
				if h.ID == revisionID {
					return errNotLatest
				}
			}
			return errRevision
		}
		if err := q.PayDeleteSalary(ctx, sqlc.PayDeleteSalaryParams{TenantID: p.TenantID, ID: latest.ID}); err != nil {
			return err
		}
		prev, err := q.PayPreviousSalary(ctx, sqlc.PayPreviousSalaryParams{TenantID: p.TenantID, EmployeeID: employeeID,
			Before: latest.EffectiveFrom})
		if err == nil {
			if err := q.PayCloseSalary(ctx, sqlc.PayCloseSalaryParams{TenantID: p.TenantID, ID: prev}); err != nil {
				return err
			}
		} else if !database.IsNoRows(err) {
			return err
		}
		if out, err = s.salary(ctx, q, p, e); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "payroll.salary.delete", "employee", employeeID, &e.BranchID,
			map[string]any{"revision_id": latest.ID, "effective_from": fromPG(latest.EffectiveFrom), "gross_minor": latest.GrossMinor}, nil, m)
	})
	return out, err
}

// SalaryRow is one person on the salary register.
type SalaryRow struct {
	EmployeeID      uuid.UUID `json:"employee_id"`
	FullName        string    `json:"full_name"`
	EmployeeCode    string    `json:"employee_code"`
	BranchID        uuid.UUID `json:"branch_id"`
	Status          string    `json:"status"`
	DesignationName string    `json:"designation_name"`
	HasSalary       bool      `json:"has_salary"`
	EffectiveFrom   Date      `json:"effective_from"`
	StructureName   string    `json:"structure_name"`
	GrossMinor      int64     `json:"gross_minor"`
	DeductionsMinor int64     `json:"deductions_minor"`
	NetMinor        int64     `json:"net_minor"`
}

// SalaryTotals sums the register.
type SalaryTotals struct {
	Employees       int   `json:"employees"`
	Missing         int   `json:"missing"`
	GrossMinor      int64 `json:"gross_minor"`
	DeductionsMinor int64 `json:"deductions_minor"`
	NetMinor        int64 `json:"net_minor"`
}

// SalaryRegister is the salary in force today for active staff.
type SalaryRegister struct {
	Rows   []SalaryRow  `json:"rows"`
	Totals SalaryTotals `json:"totals"`
}

// RegisterFilter narrows the register.
type RegisterFilter struct {
	BranchID *uuid.UUID
	Q        string
	Missing  bool
}

// Register lists active staff with their current salary (or none) and totals.
func (s *Service) Register(ctx context.Context, p *auth.Principal, f RegisterFilter) (SalaryRegister, error) {
	if f.BranchID != nil && !p.CanAccessBranch(*f.BranchID) {
		return SalaryRegister{}, apperr.NotFound("Branch")
	}
	out := SalaryRegister{Rows: []SalaryRow{}}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var qp *string
		if t := strings.TrimSpace(f.Q); t != "" {
			qp = &t
		}
		rows, err := q.PaySalaryList(ctx, sqlc.PaySalaryListParams{OnDate: pgDate(s.localToday(ctx, q, p.TenantID)),
			TenantID: p.TenantID, BranchIds: p.BranchIDs, BranchID: f.BranchID, Q: qp, MissingOnly: f.Missing})
		if err != nil {
			return err
		}
		for _, r := range rows {
			out.Rows = append(out.Rows, SalaryRow{EmployeeID: r.EmployeeID, FullName: r.FullName, EmployeeCode: r.EmployeeCode,
				BranchID: r.BranchID, Status: r.Status, DesignationName: r.DesignationName, HasSalary: r.HasSalary,
				EffectiveFrom: fromPG(r.EffectiveFrom), StructureName: r.StructureName, GrossMinor: r.GrossMinor,
				DeductionsMinor: r.DeductionsMinor, NetMinor: r.NetMinor})
			out.Totals.Employees++
			if !r.HasSalary {
				out.Totals.Missing++
			}
			out.Totals.GrossMinor += r.GrossMinor
			out.Totals.DeductionsMinor += r.DeductionsMinor
			out.Totals.NetMinor += r.NetMinor
		}
		return nil
	})
	return out, err
}
