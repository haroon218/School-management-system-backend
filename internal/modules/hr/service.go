package hr

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/approval"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/clock"
	"github.com/haroon218/school-management-system-backend/internal/core/customfields"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Service implements M06 (employees).
type Service struct {
	db         *pgxpool.Pool
	clock      clock.Clock
	numbers    Numbers
	calendar   Calendar
	attendance StaffLeave
	logins     StaffInviter
	approvals  approval.Gate
}

var (
	errBranchScope = apperr.ForbiddenCode("branch_scope", "You can only manage staff of your own branches.")
	errCode        = apperr.Conflict("employee_code_taken", "Another employee already uses this code.")
	errUserLinked  = apperr.Conflict("user_already_linked", "This login is already linked to another employee.")
)

func fieldErr(field, code, msg string) error {
	return apperr.Validation([]apperr.FieldError{{Field: field, Code: code, Message: msg}})
}

// EmployeeFilter narrows the directory.
type EmployeeFilter struct {
	Q                               string
	BranchID, DepartmentID, DesigID *uuid.UUID
	Status                          string
	IsTeaching                      *bool
}

// ListEmployees returns the staff directory (newest first, keyset-paginated).
func (s *Service) ListEmployees(ctx context.Context, p *auth.Principal, f EmployeeFilter, page httpx.PageParams) ([]EmployeeSummary, httpx.ListMeta, error) {
	arg := sqlc.ListEmployeesParams{
		TenantID: p.TenantID, BranchID: f.BranchID, DepartmentID: f.DepartmentID, DesignationID: f.DesigID,
		IsTeaching: f.IsTeaching, Lim: int32(page.Limit + 1), //nolint:gosec // limit ≤ 100
	}
	if len(p.BranchIDs) > 0 {
		arg.BranchIds = p.BranchIDs
	}
	if q := strings.TrimSpace(f.Q); q != "" {
		q = strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(q)
		arg.Q = &q
	}
	if f.Status != "" {
		arg.Status = &f.Status
	}
	if page.Cursor != nil {
		arg.CursorTs, arg.CursorID = &page.Cursor.T, &page.Cursor.ID
	}
	out := []EmployeeSummary{}
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := sqlc.New(tx).ListEmployees(ctx, arg)
		for _, r := range rows {
			out = append(out, EmployeeSummary{
				ID: r.ID, BranchID: r.BranchID, EmployeeCode: r.EmployeeCode, FullName: r.FullName, FirstName: r.FirstName,
				LastName: r.LastName, Phone: r.Phone, Email: r.Email, DepartmentID: r.DepartmentID, DepartmentName: r.DepartmentName,
				DesignationID: r.DesignationID, DesignationName: r.DesignationName, EmploymentType: r.EmploymentType,
				IsTeaching: r.IsTeaching, JoiningDate: fromPG(r.JoiningDate), Status: r.Status, UserID: r.UserID,
				PhotoFileID: r.PhotoFileID, CreatedAt: r.CreatedAt,
			})
		}
		return err
	})
	if err != nil {
		return nil, httpx.ListMeta{}, err
	}
	meta := httpx.ListMeta{Limit: page.Limit}
	if len(out) > page.Limit {
		out = out[:page.Limit]
		last := out[len(out)-1]
		meta.HasMore, meta.NextCursor = true, httpx.Cursor{T: last.CreatedAt, ID: last.ID}.Encode()
	}
	return out, meta, nil
}

// GetEmployee returns a full profile.
func (s *Service) GetEmployee(ctx context.Context, p *auth.Principal, id uuid.UUID) (EmployeeResponse, error) {
	var out EmployeeResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		out, err = load(ctx, sqlc.New(tx), p, id)
		return err
	})
	return out, err
}

func load(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (EmployeeResponse, error) {
	r, err := q.GetEmployee(ctx, sqlc.GetEmployeeParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(r.BranchID)) {
		return EmployeeResponse{}, apperr.NotFound("Employee")
	} else if err != nil {
		return EmployeeResponse{}, err
	}
	return EmployeeResponse{
		ID: r.ID, BranchID: r.BranchID, UserID: r.UserID, EmployeeCode: r.EmployeeCode, FirstName: r.FirstName,
		LastName: r.LastName, FullName: r.FullName, Gender: r.Gender, DOB: fromPG(r.Dob), NationalID: r.NationalID,
		Phone: r.Phone, Email: r.Email, Address: r.Address, PhotoFileID: r.PhotoFileID, DepartmentID: r.DepartmentID,
		DepartmentName: r.DepartmentName, DesignationID: r.DesignationID, DesignationName: r.DesignationName,
		EmploymentType: r.EmploymentType, IsTeaching: r.IsTeaching, JoiningDate: fromPG(r.JoiningDate),
		ExitDate: fromPG(r.ExitDate), Status: r.Status, Qualifications: r.Qualifications,
		EmergencyContact: r.EmergencyContact, CustomFields: r.CustomFields, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		ReportsToID: r.ReportsToID, ReportsToName: r.ReportsToName,
	}, nil
}

// draft is a validated employee ready to write.
type draft struct {
	branchID                  uuid.UUID
	userID, deptID, desigID   *uuid.UUID
	self, reportsTo           *uuid.UUID // self is nil on create
	first, last               string
	gender, nationalID        *string
	phone, email              *string
	dob                       *time.Time
	joining                   time.Time
	employment                string
	isTeaching                *bool
	address, quals, emergency []byte
	custom                    []byte
}

func optUUID(field string, s *string) (*uuid.UUID, error) {
	if s == nil || *s == "" {
		return nil, nil
	}
	id, err := uuid.Parse(*s)
	if err != nil {
		return nil, fieldErr(field, "uuid", "Must be a UUID.")
	}
	return &id, nil
}

func optDate(field string, s *string) (*time.Time, error) {
	if s == nil || *s == "" {
		return nil, nil
	}
	t, err := time.Parse(time.DateOnly, *s)
	if err != nil {
		return nil, fieldErr(field, "date", "Use YYYY-MM-DD.")
	}
	return &t, nil
}

func checkJSON(field string, raw []byte, want byte) error {
	if len(raw) == 0 {
		return nil
	}
	var v any
	if json.Unmarshal(raw, &v) != nil || raw[0] != want {
		kind := "an object"
		if want == '[' {
			kind = "an array"
		}
		return fieldErr(field, "json", field+" must be "+kind+".")
	}
	return nil
}

// checkRefs validates branch access and references inside tx. Returns the designation's teaching flag.
func checkRefs(ctx context.Context, q *sqlc.Queries, p *auth.Principal, d *draft) error {
	if !p.CanAccessBranch(d.branchID) {
		return errBranchScope
	}
	if ok, err := q.HRBranchExists(ctx, sqlc.HRBranchExistsParams{TenantID: p.TenantID, ID: d.branchID}); err != nil {
		return err
	} else if !ok {
		return fieldErr("branch_id", "exists", "Branch not found.")
	}
	if d.deptID != nil {
		if ok, err := q.HRDepartmentExists(ctx, sqlc.HRDepartmentExistsParams{TenantID: p.TenantID, ID: *d.deptID}); err != nil {
			return err
		} else if !ok {
			return fieldErr("department_id", "exists", "Department not found.")
		}
	}
	if d.desigID != nil {
		teaching, err := q.HRDesignation(ctx, sqlc.HRDesignationParams{TenantID: p.TenantID, ID: *d.desigID})
		if database.IsNoRows(err) {
			return fieldErr("designation_id", "exists", "Designation not found.")
		} else if err != nil {
			return err
		}
		if d.isTeaching == nil {
			d.isTeaching = &teaching
		}
	}
	if d.reportsTo != nil {
		if d.self != nil && *d.reportsTo == *d.self {
			return fieldErr("reports_to_id", "self", "Someone can't report to themselves.")
		}
		if ok, err := q.HREmployeeExists(ctx, sqlc.HREmployeeExistsParams{TenantID: p.TenantID, ID: *d.reportsTo}); err != nil {
			return err
		} else if !ok {
			return fieldErr("reports_to_id", "exists", "Pick a current employee as the reporting manager.")
		}
		if d.self != nil {
			chain, err := q.HRManagerChain(ctx, sqlc.HRManagerChainParams{TenantID: p.TenantID, ID: *d.reportsTo})
			if err != nil {
				return err
			}
			if slices.Contains(chain, *d.self) {
				return fieldErr("reports_to_id", "loop", "That manager already reports to this employee, directly or through others.")
			}
		}
	}
	if d.userID != nil {
		if ok, err := q.HRMembershipExists(ctx, sqlc.HRMembershipExistsParams{TenantID: p.TenantID, UserID: *d.userID}); err != nil {
			return err
		} else if !ok {
			return fieldErr("user_id", "exists", "This person isn't an active member of the school.")
		}
	}
	return nil
}

// CreateEmployee adds an employee. The code comes from the branch's `employee` sequence unless given.
func (s *Service) CreateEmployee(ctx context.Context, p *auth.Principal, in employeeRequest, m audit.Meta) (EmployeeResponse, error) {
	d := draft{
		first: strings.TrimSpace(in.FirstName), last: strings.TrimSpace(in.LastName), gender: in.Gender,
		nationalID: trimPtr(in.NationalID), phone: trimPtr(in.Phone), email: trimPtr(in.Email),
		employment: in.EmploymentType, isTeaching: in.IsTeaching,
		address: rawOr(in.Address, "{}"), quals: rawOr(in.Qualifications, "[]"), custom: rawOr(in.CustomFields, "{}"),
	}
	if len(in.EmergencyContact) > 0 && string(in.EmergencyContact) != "null" {
		d.emergency = in.EmergencyContact
	}
	if d.employment == "" {
		d.employment = "permanent"
	}
	var err error
	d.branchID, _ = uuid.Parse(in.BranchID)
	if d.deptID, err = optUUID("department_id", in.DepartmentID); err != nil {
		return EmployeeResponse{}, err
	}
	if d.desigID, err = optUUID("designation_id", in.DesignationID); err != nil {
		return EmployeeResponse{}, err
	}
	if d.userID, err = optUUID("user_id", in.UserID); err != nil {
		return EmployeeResponse{}, err
	}
	if d.reportsTo, err = optUUID("reports_to_id", in.ReportsToID); err != nil {
		return EmployeeResponse{}, err
	}
	if d.dob, err = optDate("dob", in.DOB); err != nil {
		return EmployeeResponse{}, err
	}
	j, err := optDate("joining_date", &in.JoiningDate)
	if err != nil {
		return EmployeeResponse{}, err
	}
	d.joining = *j
	if err := validateDraft(&d, s.clock.Now()); err != nil {
		return EmployeeResponse{}, err
	}

	var out EmployeeResponse
	err = database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		if err := checkRefs(ctx, q, p, &d); err != nil {
			return err
		}
		custom, err := customValues(ctx, q, p.TenantID, nil, in.CustomFields)
		if err != nil {
			return err
		}
		d.custom = custom
		code := ""
		if in.EmployeeCode != nil && strings.TrimSpace(*in.EmployeeCode) != "" {
			code = strings.ToUpper(strings.TrimSpace(*in.EmployeeCode))
		} else {
			var err error
			if code, err = s.numbers.NextNumber(ctx, tx, p.TenantID, "employee", &d.branchID); err != nil {
				return err
			}
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.InsertEmployee(ctx, sqlc.InsertEmployeeParams{
			ID: id, TenantID: p.TenantID, BranchID: d.branchID, UserID: d.userID, EmployeeCode: code, FirstName: d.first,
			LastName: d.last, Gender: d.gender, Dob: pgDate(d.dob), NationalID: d.nationalID, Phone: d.phone, Email: d.email,
			Address: d.address, DepartmentID: d.deptID, DesignationID: d.desigID, EmploymentType: d.employment,
			IsTeaching: d.isTeaching != nil && *d.isTeaching, JoiningDate: pgDate(&d.joining), Qualifications: d.quals,
			EmergencyContact: d.emergency, CustomFields: d.custom, CreatedBy: &p.UserID, ReportsToID: d.reportsTo,
		}); err != nil {
			return uniqueErr(err)
		}
		if out, err = load(ctx, q, p, id); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{
			TenantID: p.TenantID, ActorID: &p.UserID, Action: "hr.employee.create", EntityType: "employee",
			EntityID: &id, BranchID: &d.branchID, After: out,
		}, m)
	})
	return out, err
}

func uniqueErr(err error) error {
	if c, ok := database.IsUniqueViolation(err); ok {
		if c == "ux_employees__tenant_user" {
			return errUserLinked
		}
		return errCode
	}
	return err
}

func validateDraft(d *draft, now time.Time) error {
	if d.dob != nil && !d.dob.Before(now) {
		return fieldErr("dob", "past", "Date of birth must be in the past.")
	}
	for _, c := range []struct {
		f    string
		raw  []byte
		want byte
	}{{"address", d.address, '{'}, {"qualifications", d.quals, '['}, {"emergency_contact", d.emergency, '{'}, {"custom_fields", d.custom, '{'}} {
		if err := checkJSON(c.f, c.raw, c.want); err != nil {
			return err
		}
	}
	return nil
}

// UpdateEmployee patches an employee. Moving to another branch needs access to both branches.
func (s *Service) UpdateEmployee(ctx context.Context, p *auth.Principal, id uuid.UUID, in employeePatch, m audit.Meta) (EmployeeResponse, error) {
	var out EmployeeResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		before, err := load(ctx, q, p, id)
		if err != nil {
			return err
		}
		d := draft{
			branchID: before.BranchID, userID: before.UserID, deptID: before.DepartmentID, desigID: before.DesignationID,
			first: before.FirstName, last: before.LastName, gender: before.Gender, nationalID: before.NationalID,
			phone: before.Phone, email: before.Email, joining: before.JoiningDate.Time, employment: before.EmploymentType,
			address: before.Address, quals: before.Qualifications, emergency: before.EmergencyContact, custom: before.CustomFields,
			self: &id, reportsTo: before.ReportsToID,
		}
		teaching := before.IsTeaching
		d.isTeaching = &teaching
		if !before.DOB.IsZero() {
			d.dob = &before.DOB.Time
		}
		if err := applyPatch(&d, in); err != nil {
			return err
		}
		if in.DesignationID != nil && in.IsTeaching == nil {
			d.isTeaching = nil // re-derive from the new designation
		}
		if in.CustomFields != nil {
			if d.custom, err = customValues(ctx, q, p.TenantID, before.CustomFields, in.CustomFields); err != nil {
				return err
			}
		}
		if err := validateDraft(&d, s.clock.Now()); err != nil {
			return err
		}
		if err := checkRefs(ctx, q, p, &d); err != nil {
			return err
		}
		if err := q.UpdateEmployee(ctx, sqlc.UpdateEmployeeParams{
			BranchID: d.branchID, UserID: d.userID, FirstName: d.first, LastName: d.last, Gender: d.gender, Dob: pgDate(d.dob),
			NationalID: d.nationalID, Phone: d.phone, Email: d.email, Address: d.address, DepartmentID: d.deptID,
			DesignationID: d.desigID, EmploymentType: d.employment, IsTeaching: d.isTeaching != nil && *d.isTeaching,
			JoiningDate: pgDate(&d.joining), Qualifications: d.quals, EmergencyContact: d.emergency,
			CustomFields: d.custom, UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: id, ReportsToID: d.reportsTo,
		}); err != nil {
			return uniqueErr(err)
		}
		if out, err = load(ctx, q, p, id); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{
			TenantID: p.TenantID, ActorID: &p.UserID, Action: "hr.employee.update", EntityType: "employee",
			EntityID: &id, BranchID: &d.branchID, Before: before, After: out,
		}, m)
	})
	return out, err
}

func applyPatch(d *draft, in employeePatch) error {
	var err error
	if in.BranchID != nil {
		d.branchID, _ = uuid.Parse(*in.BranchID)
	}
	if in.FirstName != nil {
		d.first = strings.TrimSpace(*in.FirstName)
	}
	if in.LastName != nil {
		d.last = strings.TrimSpace(*in.LastName)
	}
	if in.Gender != nil {
		d.gender = in.Gender
		switch *in.Gender {
		case "": // clears, like the other nullable fields
			d.gender = nil
		case "male", "female", "other":
		default:
			return fieldErr("gender", "oneof", "Gender must be male, female or other.")
		}
	}
	if in.DOB != nil {
		if d.dob, err = optDate("dob", in.DOB); err != nil {
			return err
		}
	}
	if in.NationalID != nil {
		d.nationalID = trimPtr(in.NationalID)
	}
	if in.Phone != nil {
		d.phone = trimPtr(in.Phone)
	}
	if in.Email != nil {
		d.email = trimPtr(in.Email)
	}
	if in.Address != nil {
		d.address = rawOr(in.Address, "{}")
	}
	if in.DepartmentID != nil {
		if d.deptID, err = optUUID("department_id", in.DepartmentID); err != nil {
			return err
		}
	}
	if in.DesignationID != nil {
		if d.desigID, err = optUUID("designation_id", in.DesignationID); err != nil {
			return err
		}
	}
	if in.EmploymentType != nil {
		d.employment = *in.EmploymentType
	}
	if in.ReportsToID != nil {
		if d.reportsTo, err = optUUID("reports_to_id", in.ReportsToID); err != nil {
			return err
		}
	}
	if in.IsTeaching != nil {
		d.isTeaching = in.IsTeaching
	}
	if in.JoiningDate != nil {
		j, err := optDate("joining_date", in.JoiningDate)
		if err != nil {
			return err
		}
		if j != nil {
			d.joining = *j
		}
	}
	if in.UserID != nil {
		if d.userID, err = optUUID("user_id", in.UserID); err != nil {
			return err
		}
	}
	if in.Qualifications != nil {
		d.quals = rawOr(in.Qualifications, "[]")
	}
	if in.EmergencyContact != nil {
		d.emergency = nil
		if string(in.EmergencyContact) != "null" {
			d.emergency = in.EmergencyContact
		}
	}
	if in.CustomFields != nil {
		d.custom = rawOr(in.CustomFields, "{}")
	}
	if d.first == "" {
		return fieldErr("first_name", "required", "First name is required.")
	}
	return nil
}

// SetStatus changes an employee's status. Leaving (resigned/terminated) needs an exit date on/after joining;
// returning to active/on_leave clears it.
func (s *Service) SetStatus(ctx context.Context, p *auth.Principal, id uuid.UUID, in statusRequest, m audit.Meta) (EmployeeResponse, error) {
	exit, err := optDate("exit_date", in.ExitDate)
	if err != nil {
		return EmployeeResponse{}, err
	}
	leaving := in.Status == "resigned" || in.Status == "terminated"
	if leaving && exit == nil {
		return EmployeeResponse{}, fieldErr("exit_date", "required", "An exit date is required when someone leaves.")
	}
	if !leaving {
		exit = nil
	}
	var out EmployeeResponse
	err = database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		before, err := load(ctx, q, p, id)
		if err != nil {
			return err
		}
		if !leaving {
			if _, err := q.HrGetExit(ctx, sqlc.HrGetExitParams{TenantID: p.TenantID, EmployeeID: id}); err == nil {
				return errExitRecorded
			} else if !database.IsNoRows(err) {
				return err
			}
		}
		if exit != nil && exit.Before(before.JoiningDate.Time) {
			return fieldErr("exit_date", "after", "Exit date can't be before the joining date.")
		}
		if err := q.SetEmployeeStatus(ctx, sqlc.SetEmployeeStatusParams{
			Status: in.Status, ExitDate: pgDate(exit), UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: id,
		}); err != nil {
			return err
		}
		if out, err = load(ctx, q, p, id); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{
			TenantID: p.TenantID, ActorID: &p.UserID, Action: "hr.employee.status", EntityType: "employee",
			EntityID: &id, BranchID: &before.BranchID,
			Before: map[string]any{"status": before.Status}, After: map[string]any{"status": out.Status, "exit_date": out.ExitDate},
		}, m)
	})
	return out, err
}

// customValues validates custom_fields against the school's staff field definitions (D093). "Required" applies
// when creating with a custom_fields object; old records aren't blocked by fields added later.
func customValues(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, current []byte, patch json.RawMessage) ([]byte, error) {
	defs, err := customfields.Load(ctx, q, tenantID, "employee")
	if err != nil {
		return nil, err
	}
	out, errs := customfields.Apply(defs, current, patch, current == nil && len(patch) > 0)
	if len(errs) > 0 {
		return nil, apperr.Validation(errs)
	}
	return out, nil
}
