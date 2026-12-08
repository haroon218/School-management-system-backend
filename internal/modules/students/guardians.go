package students

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

var (
	errGuardianFound = apperr.NotFound("Guardian")
	errLinkFound     = apperr.NotFound("Guardian link")
)

// guardianDraft holds validated guardian fields.
type guardianDraft struct {
	name, phone                                  string
	alt, email, nationalID, occupation, employer *string
	income                                       *int64
	address, custom                              []byte
	// customIn is custom_fields as sent (nil when absent), validated against the definitions on insert.
	customIn json.RawMessage
}

func draftFrom(in guardianFields) (guardianDraft, error) {
	d := guardianDraft{
		name: strings.TrimSpace(in.FullName), phone: strings.TrimSpace(in.Phone), alt: trimPtr(in.AltPhone),
		email: lowerPtr(in.Email), nationalID: trimPtr(in.NationalID), occupation: trimPtr(in.Occupation),
		employer: trimPtr(in.Employer), income: in.AnnualIncomeMinor, customIn: in.CustomFields,
	}
	var err error
	if d.address, err = object("address", in.Address, "{}"); err != nil {
		return d, err
	}
	if d.custom, err = object("custom_fields", in.CustomFields, "{}"); err != nil {
		return d, err
	}
	if d.name == "" {
		return d, fieldErr("full_name", "required", "Name is required.")
	}
	if d.phone == "" {
		return d, fieldErr("phone", "required", "Phone is required.")
	}
	return d, nil
}

func lowerPtr(s *string) *string {
	t := trimPtr(s)
	if t != nil {
		l := strings.ToLower(*t)
		t = &l
	}
	return t
}

func insertGuardian(ctx context.Context, q *sqlc.Queries, p *auth.Principal, d guardianDraft) (uuid.UUID, error) {
	id := uuid.Must(uuid.NewV7())
	return id, q.InsertGuardian(ctx, sqlc.InsertGuardianParams{
		ID: id, TenantID: p.TenantID, FullName: d.name, Phone: d.phone, AltPhone: d.alt, Email: d.email,
		NationalID: d.nationalID, Occupation: d.occupation, Employer: d.employer, AnnualIncomeMinor: d.income,
		Address: d.address, CustomFields: d.custom, CreatedBy: &p.UserID,
	})
}

// linkPlan is a validated guardian link for a new student.
type linkPlan struct {
	guardianID *uuid.UUID
	draft      *guardianDraft
	flags      linkFlags
}

// prepareLinks validates the guardians of an admission and defaults the flags: the first guardian becomes the
// primary contact if none is marked, and the primary contact becomes the fee payer if none is marked.
func prepareLinks(in []studentGuardianRequest) ([]linkPlan, error) {
	out := make([]linkPlan, 0, len(in))
	primary, payer := -1, false
	seen := map[uuid.UUID]bool{}
	for i, g := range in {
		lp := linkPlan{flags: g.linkFlags}
		switch {
		case g.GuardianID != nil && g.Guardian != nil, g.GuardianID == nil && g.Guardian == nil:
			return nil, fieldErr("guardians", "one_of", "Give either guardian_id or guardian for each guardian.")
		case g.GuardianID != nil:
			id, _ := uuid.Parse(*g.GuardianID)
			if seen[id] {
				return nil, fieldErr("guardians", "duplicate", "A guardian is listed twice.")
			}
			seen[id], lp.guardianID = true, &id
		default:
			d, err := draftFrom(*g.Guardian)
			if err != nil {
				return nil, err
			}
			lp.draft = &d
		}
		if isTrue(g.IsPrimaryContact) {
			if primary >= 0 {
				return nil, fieldErr("guardians", "one_primary", "Only one guardian can be the primary contact.")
			}
			primary = i
		}
		payer = payer || isTrue(g.IsFeePayer)
		out = append(out, lp)
	}
	if len(out) > 0 {
		if primary < 0 {
			primary = 0
			out[0].flags.IsPrimaryContact = ptr(true)
		}
		if !payer {
			out[primary].flags.IsFeePayer = ptr(true)
		}
	}
	return out, nil
}

func isTrue(b *bool) bool { return b != nil && *b }

func ptr[T any](v T) *T { return &v }

// link creates (if needed) and links one guardian to a student inside the admission transaction.
func (s *Service) link(ctx context.Context, q *sqlc.Queries, p *auth.Principal, studentID uuid.UUID, l linkPlan) error {
	var gid uuid.UUID
	if l.guardianID != nil {
		gid = *l.guardianID
		if _, err := q.GetGuardian(ctx, sqlc.GetGuardianParams{TenantID: p.TenantID, ID: gid}); database.IsNoRows(err) {
			return fieldErr("guardians", "exists", "Guardian not found.")
		} else if err != nil {
			return err
		}
	} else {
		d := *l.draft
		var err error
		if d.custom, err = customValues(ctx, q, p.TenantID, "guardian", nil, d.customIn); err != nil {
			return err
		}
		if gid, err = insertGuardian(ctx, q, p, d); err != nil {
			return err
		}
	}
	return q.UpsertStudentGuardian(ctx, upsertParams(p.TenantID, studentID, gid, l.flags, false))
}

func upsertParams(tenantID, studentID, guardianID uuid.UUID, f linkFlags, livesDefault bool) sqlc.UpsertStudentGuardianParams {
	lives := livesDefault
	if f.LivesWith != nil {
		lives = *f.LivesWith
	}
	pickup := true
	if f.CanPickup != nil {
		pickup = *f.CanPickup
	}
	return sqlc.UpsertStudentGuardianParams{
		ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, StudentID: studentID, GuardianID: guardianID,
		Relationship: f.Relationship, IsPrimaryContact: isTrue(f.IsPrimaryContact), IsFeePayer: isTrue(f.IsFeePayer),
		CanPickup: pickup, LivesWith: lives,
	}
}

// SearchGuardians finds guardians by name or phone (for "link existing guardian" and sibling detection).
func (s *Service) SearchGuardians(ctx context.Context, p *auth.Principal, q string) ([]GuardianSummary, error) {
	out := []GuardianSummary{}
	arg := sqlc.SearchGuardiansParams{TenantID: p.TenantID, Lim: 20}
	if t := escapeLike(q); t != "" {
		arg.Q = &t
	}
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := sqlc.New(tx).SearchGuardians(ctx, arg)
		for _, r := range rows {
			out = append(out, GuardianSummary(r))
		}
		return err
	})
	return out, err
}

// GetGuardian returns a guardian with the wards the caller can see.
func (s *Service) GetGuardian(ctx context.Context, p *auth.Principal, id uuid.UUID) (GuardianResponse, error) {
	var out GuardianResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		out, err = loadGuardian(ctx, sqlc.New(tx), p, id)
		return err
	})
	return out, err
}

func loadGuardian(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (GuardianResponse, error) {
	g, err := q.GetGuardian(ctx, sqlc.GetGuardianParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) {
		return GuardianResponse{}, errGuardianFound
	}
	if err != nil {
		return GuardianResponse{}, err
	}
	out := GuardianResponse{
		ID: g.ID, UserID: g.UserID, FullName: g.FullName, Phone: g.Phone, AltPhone: g.AltPhone, Email: g.Email,
		NationalID: g.NationalID, Occupation: g.Occupation, Employer: g.Employer, AnnualIncomeMinor: g.AnnualIncomeMinor,
		Address: g.Address, PhotoFileID: g.PhotoFileID, CustomFields: g.CustomFields, CreatedAt: g.CreatedAt,
		Students: []GuardianStudent{}, PortalStatus: g.PortalStatus,
	}
	ws, err := q.ListGuardianStudents(ctx, sqlc.ListGuardianStudentsParams{TenantID: p.TenantID, GuardianID: id})
	if err != nil {
		return out, err
	}
	visible := len(ws) == 0 || len(p.BranchIDs) == 0
	for _, w := range ws {
		if p.CanAccessBranch(w.BranchID) {
			out.Students, visible = append(out.Students, GuardianStudent(w)), true
		}
	}
	if !visible { // a branch-scoped user only sees guardians of their own branches' students
		return GuardianResponse{}, errGuardianFound
	}
	return out, nil
}

// CreateGuardian adds a standalone guardian (link them to students afterwards).
func (s *Service) CreateGuardian(ctx context.Context, p *auth.Principal, in guardianFields, m audit.Meta) (GuardianResponse, error) {
	d, err := draftFrom(in)
	if err != nil {
		return GuardianResponse{}, err
	}
	var out GuardianResponse
	err = database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		var err error
		if d.custom, err = customValues(ctx, q, p.TenantID, "guardian", nil, in.CustomFields); err != nil {
			return err
		}
		id, err := insertGuardian(ctx, q, p, d)
		if err != nil {
			return err
		}
		if out, err = loadGuardian(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "students.guardian.create", "guardian", id, nil, nil, out, m)
	})
	return out, err
}

// UpdateGuardian patches a guardian's details.
func (s *Service) UpdateGuardian(ctx context.Context, p *auth.Principal, id uuid.UUID, in guardianPatch, m audit.Meta) (GuardianResponse, error) {
	var out GuardianResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		before, err := loadGuardian(ctx, q, p, id)
		if err != nil {
			return err
		}
		f := guardianFields{
			FullName: before.FullName, Phone: before.Phone, AltPhone: before.AltPhone, Email: before.Email,
			NationalID: before.NationalID, Occupation: before.Occupation, Employer: before.Employer,
			AnnualIncomeMinor: before.AnnualIncomeMinor, Address: before.Address, CustomFields: before.CustomFields,
		}
		set := func(dst **string, v *string) {
			if v != nil {
				*dst = v
			}
		}
		if in.FullName != nil {
			f.FullName = *in.FullName
		}
		if in.Phone != nil {
			f.Phone = *in.Phone
		}
		set(&f.AltPhone, in.AltPhone)
		set(&f.Email, in.Email)
		set(&f.NationalID, in.NationalID)
		set(&f.Occupation, in.Occupation)
		set(&f.Employer, in.Employer)
		if in.AnnualIncomeMinor != nil {
			f.AnnualIncomeMinor = in.AnnualIncomeMinor
		}
		if in.Address != nil {
			f.Address = in.Address
		}
		d, err := draftFrom(f)
		if err != nil {
			return err
		}
		if in.CustomFields != nil {
			if d.custom, err = customValues(ctx, q, p.TenantID, "guardian", before.CustomFields, in.CustomFields); err != nil {
				return err
			}
		}
		if d.email != nil && !strings.Contains(*d.email, "@") {
			return fieldErr("email", "email", "Enter a valid email address.")
		}
		if err := q.UpdateGuardian(ctx, sqlc.UpdateGuardianParams{
			FullName: d.name, Phone: d.phone, AltPhone: d.alt, Email: d.email, NationalID: d.nationalID,
			Occupation: d.occupation, Employer: d.employer, AnnualIncomeMinor: d.income, Address: d.address,
			CustomFields: d.custom, UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: id,
		}); err != nil {
			return err
		}
		if out, err = loadGuardian(ctx, q, p, id); err != nil {
			return err
		}
		before.Students = nil
		after := out
		after.Students = nil
		return s.audit(ctx, tx, p, "students.guardian.update", "guardian", id, nil, before, after, m)
	})
	return out, err
}

// LinkGuardian creates or updates the link between a student and an existing guardian. Marking a guardian as
// primary contact moves the flag from whoever had it.
func (s *Service) LinkGuardian(ctx context.Context, p *auth.Principal, studentID, guardianID uuid.UUID, in linkFlags, m audit.Meta) (StudentResponse, error) {
	var out StudentResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		st, err := loadProfile(ctx, q, p, studentID)
		if err != nil {
			return err
		}
		if _, err := q.GetGuardian(ctx, sqlc.GetGuardianParams{TenantID: p.TenantID, ID: guardianID}); database.IsNoRows(err) {
			return errGuardianFound
		} else if err != nil {
			return err
		}
		cur, err := q.ListStudentGuardians(ctx, sqlc.ListStudentGuardiansParams{TenantID: p.TenantID, StudentID: studentID})
		if err != nil {
			return err
		}
		var existing *sqlc.ListStudentGuardiansRow
		for i := range cur {
			if cur[i].GuardianID == guardianID {
				existing = &cur[i]
			}
		}
		// Unspecified flags keep their current value (or a sensible default for a new link).
		if existing != nil {
			keep := func(dst **bool, v bool) {
				if *dst == nil {
					*dst = &v
				}
			}
			keep(&in.IsPrimaryContact, existing.IsPrimaryContact)
			keep(&in.IsFeePayer, existing.IsFeePayer)
			keep(&in.CanPickup, existing.CanPickup)
			keep(&in.LivesWith, existing.LivesWith)
		} else if len(cur) == 0 && in.IsPrimaryContact == nil {
			in.IsPrimaryContact = ptr(true)
		}
		if existing != nil && existing.IsPrimaryContact && !isTrue(in.IsPrimaryContact) {
			return apperr.Rule("primary_contact_required", "Mark another guardian as the primary contact first.")
		}
		if isTrue(in.IsPrimaryContact) {
			if err := q.ClearPrimaryContact(ctx, sqlc.ClearPrimaryContactParams{
				TenantID: p.TenantID, StudentID: studentID, KeepGuardianID: guardianID,
			}); err != nil {
				return err
			}
		}
		if err := q.UpsertStudentGuardian(ctx, upsertParams(p.TenantID, studentID, guardianID, in, false)); err != nil {
			return err
		}
		if out, err = load(ctx, q, p, studentID); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "students.guardian.link", "student", studentID, &st.BranchID, existing,
			map[string]any{"guardian_id": guardianID, "link": in}, m)
	})
	return out, err
}

// UnlinkGuardian removes a guardian from a student. The primary contact can't be removed while others remain.
func (s *Service) UnlinkGuardian(ctx context.Context, p *auth.Principal, studentID, guardianID uuid.UUID, m audit.Meta) error {
	return database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		st, err := loadProfile(ctx, q, p, studentID)
		if err != nil {
			return err
		}
		cur, err := q.ListStudentGuardians(ctx, sqlc.ListStudentGuardiansParams{TenantID: p.TenantID, StudentID: studentID})
		if err != nil {
			return err
		}
		var existing *sqlc.ListStudentGuardiansRow
		for i := range cur {
			if cur[i].GuardianID == guardianID {
				existing = &cur[i]
			}
		}
		if existing == nil {
			return errLinkFound
		}
		if existing.IsPrimaryContact && len(cur) > 1 {
			return apperr.Rule("primary_contact_required", "Mark another guardian as the primary contact first.")
		}
		if _, err := q.DeleteStudentGuardian(ctx, sqlc.DeleteStudentGuardianParams{
			TenantID: p.TenantID, StudentID: studentID, GuardianID: guardianID,
		}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "students.guardian.unlink", "student", studentID, &st.BranchID, existing, nil, m)
	})
}
