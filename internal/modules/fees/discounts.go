package fees

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/approval"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// ── Types ────────────────────────────────────────────────────────────────

type discountTypeRequest struct {
	Name                *string         `json:"name" validate:"omitempty,min=2,max=80"`
	Code                *string         `json:"code" validate:"omitempty,min=1,max=20"`
	Kind                *string         `json:"kind" validate:"omitempty,oneof=percentage fixed"`
	Percent             *json.Number    `json:"percent"`
	AmountMinor         *int64          `json:"amount_minor" validate:"omitempty,min=1"`
	AppliesToFeeHeadIDs *[]string       `json:"applies_to_fee_head_ids" validate:"omitempty,max=50,dive,uuid"` // [] = all heads
	MaxAmountMinor      *int64          `json:"max_amount_minor" validate:"omitempty,min=0"`                   // 0 clears the cap
	Rule                *string         `json:"rule" validate:"omitempty,oneof=manual sibling staff_child early_payment category"`
	RuleConfig          json.RawMessage `json:"rule_config"`
	RequiresApproval    *bool           `json:"requires_approval"`
	IsActive            *bool           `json:"is_active"`
}

// DiscountType is a kind of discount; manual ones are assigned to students, rule-based ones apply automatically.
type DiscountType struct {
	ID                  uuid.UUID       `json:"id"`
	Name                string          `json:"name"`
	Code                string          `json:"code"`
	Kind                string          `json:"kind"`
	Percent             *json.Number    `json:"percent"`
	AmountMinor         *int64          `json:"amount_minor"`
	AppliesToFeeHeadIDs []uuid.UUID     `json:"applies_to_fee_head_ids"` // empty = all
	MaxAmountMinor      *int64          `json:"max_amount_minor"`
	Rule                string          `json:"rule"`
	RuleConfig          json.RawMessage `json:"rule_config"`
	RequiresApproval    bool            `json:"requires_approval"`
	IsActive            bool            `json:"is_active"`
	CreatedAt           time.Time       `json:"created_at"`
	UpdatedAt           time.Time       `json:"updated_at"`
}

type studentDiscountRequest struct {
	StudentID      string       `json:"student_id" validate:"required,uuid"`
	DiscountTypeID string       `json:"discount_type_id" validate:"required,uuid"`
	AcademicYearID string       `json:"academic_year_id" validate:"required,uuid"`
	Percent        *json.Number `json:"percent"`                                             // overrides the type's percent
	AmountMinor    *int64       `json:"amount_minor" validate:"omitempty,min=1"`             // overrides the type's amount
	ValidFrom      *string      `json:"valid_from" validate:"omitempty,datetime=2006-01-02"` // default: year start
	ValidTo        *string      `json:"valid_to" validate:"omitempty,datetime=2006-01-02"`
	Reason         string       `json:"reason" validate:"required,min=3,max=500"`
}

type decisionRequest struct {
	Note *string `json:"note" validate:"omitempty,max=500"`
}

// StudentDiscount is a discount granted (or requested) for a student in a year.
type StudentDiscount struct {
	ID             uuid.UUID    `json:"id"`
	StudentID      uuid.UUID    `json:"student_id"`
	StudentName    string       `json:"student_name"`
	AdmissionNo    string       `json:"admission_no"`
	BranchID       uuid.UUID    `json:"branch_id"`
	DiscountTypeID uuid.UUID    `json:"discount_type_id"`
	DiscountName   string       `json:"discount_name"`
	Kind           string       `json:"kind"`
	AcademicYearID uuid.UUID    `json:"academic_year_id"`
	Percent        *json.Number `json:"percent"`      // effective (override or type)
	AmountMinor    *int64       `json:"amount_minor"` // effective (override or type)
	ValidFrom      Date         `json:"valid_from"`
	ValidTo        *Date        `json:"valid_to"`
	Reason         string       `json:"reason"`
	Status         string       `json:"status"`
	RequestedBy    *uuid.UUID   `json:"requested_by"`
	DecidedBy      *uuid.UUID   `json:"decided_by"`
	DecidedAt      *time.Time   `json:"decided_at"`
	DecisionNote   *string      `json:"decision_note"`
	CreatedAt      time.Time    `json:"created_at"`
}

var (
	errDiscountTypeFound = apperr.NotFound("Discount type")
	errDiscountCode      = apperr.Conflict("discount_code_taken", "Another discount type already uses this code.")
	errDiscountInUse     = apperr.Conflict("discount_type_in_use", "Students have live discounts of this type; revoke them or deactivate the type.")
	errStudentDiscount   = apperr.NotFound("Student discount")
	errDiscountExists    = apperr.Conflict("discount_exists", "The student already has this discount (pending or approved) for the year.")
	errNotManual         = apperr.Rule("discount_not_manual", "Rule-based discounts apply automatically; only manual discounts are assigned to students.")
	errDiscountInactive  = apperr.Rule("discount_inactive", "This discount type is inactive.")
	errDecided           = apperr.Conflict("discount_already_decided", "This discount is no longer pending.")
)

// ── Rule config ──────────────────────────────────────────────────────────

// parseRuleConfig validates the config of a rule and returns its stored form (percents in hundredths).
//
//	sibling:       {"2": 10, "3": 15}      → % off for the 2nd, 3rd … child (ordinal by admission date)
//	category:      {"categories": ["staff"]} → students whose category is listed
//	early_payment: {"days_before_due": 7}
//	manual, staff_child: {}
func parseRuleConfig(rule string, raw json.RawMessage) ([]byte, error) {
	bad := func(msg string) ([]byte, error) { return nil, fieldErr("rule_config", "invalid", msg) }
	empty := len(raw) == 0 || string(raw) == "null"
	switch rule {
	case "sibling":
		var in map[string]json.Number
		if empty || json.Unmarshal(raw, &in) != nil || len(in) == 0 {
			return bad(`Give the % per child, e.g. {"2": 10, "3": 15}.`)
		}
		out := map[string]int64{}
		for k, v := range in {
			n, err := strconv.Atoi(k)
			pct, ok := parsePercent(v)
			if err != nil || n < 2 || n > 10 || !ok {
				return bad("Child numbers are 2–10 and percents 0.01–100.")
			}
			out[strconv.Itoa(n)] = pct
		}
		return json.Marshal(out)
	case "category":
		var in struct{ Categories []string }
		if empty || json.Unmarshal(raw, &in) != nil || len(in.Categories) == 0 {
			return bad(`Give the student categories, e.g. {"categories": ["staff"]}.`)
		}
		cats := []string{}
		for _, c := range in.Categories {
			if c = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(c), " ", "_")); c != "" {
				cats = append(cats, c)
			}
		}
		return json.Marshal(map[string][]string{"categories": cats})
	case "early_payment":
		var in struct {
			DaysBeforeDue int `json:"days_before_due"`
		}
		if empty || json.Unmarshal(raw, &in) != nil || in.DaysBeforeDue < 0 || in.DaysBeforeDue > 60 {
			return bad(`Give days_before_due (0–60), e.g. {"days_before_due": 7}.`)
		}
		return json.Marshal(in)
	}
	return []byte("{}"), nil
}

// renderRuleConfig turns stored config back into the API form (sibling hundredths → percents).
func renderRuleConfig(rule string, stored []byte) json.RawMessage {
	if rule != "sibling" {
		return stored
	}
	var in map[string]int64
	_ = json.Unmarshal(stored, &in)
	out := map[string]json.Number{}
	for k, v := range in {
		out[k] = percentNumber(v)
	}
	b, _ := json.Marshal(out)
	return b
}

// ── Discount types ───────────────────────────────────────────────────────

func discountTypeOut(r sqlc.GetDiscountTypeRow) DiscountType {
	out := DiscountType{
		ID: r.ID, Name: r.Name, Code: r.Code, Kind: r.Kind, AmountMinor: r.AmountMinor, MaxAmountMinor: r.MaxAmountMinor,
		AppliesToFeeHeadIDs: r.AppliesToFeeHeadIds, Rule: r.Rule, RuleConfig: renderRuleConfig(r.Rule, r.RuleConfig),
		RequiresApproval: r.RequiresApproval, IsActive: r.IsActive, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
	if out.AppliesToFeeHeadIDs == nil {
		out.AppliesToFeeHeadIDs = []uuid.UUID{}
	}
	if r.PercentHundredths != nil {
		n := percentNumber(int64(*r.PercentHundredths))
		out.Percent = &n
	}
	return out
}

// ListDiscountTypes returns all discount types.
func (s *Service) ListDiscountTypes(ctx context.Context, p *auth.Principal) ([]DiscountType, error) {
	out := []DiscountType{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.ListDiscountTypes(ctx, p.TenantID)
		for _, r := range rows {
			out = append(out, discountTypeOut(sqlc.GetDiscountTypeRow(r)))
		}
		return err
	})
	return out, err
}

// SaveDiscountType creates (id nil) or patches a discount type. Tenant-wide admins only.
func (s *Service) SaveDiscountType(ctx context.Context, p *auth.Principal, id *uuid.UUID, in discountTypeRequest, m audit.Meta) (DiscountType, error) {
	if len(p.BranchIDs) > 0 {
		return DiscountType{}, errTenantWide
	}
	var out DiscountType
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		cur := sqlc.GetDiscountTypeRow{Rule: "manual", RequiresApproval: true, IsActive: true, RuleConfig: []byte("{}")}
		var before any
		if id != nil {
			r, err := q.GetDiscountType(ctx, sqlc.GetDiscountTypeParams{TenantID: p.TenantID, ID: *id})
			if database.IsNoRows(err) {
				return errDiscountTypeFound
			}
			if err != nil {
				return err
			}
			cur, before = r, discountTypeOut(r)
		} else if in.Name == nil || in.Code == nil || in.Kind == nil {
			return fieldErr("name", "required", "Name, code and kind are required.")
		}
		if err := mergeDiscountType(&cur, in); err != nil {
			return err
		}
		if len(cur.AppliesToFeeHeadIds) > 0 {
			found, err := q.ActiveFeeHeadIDs(ctx, sqlc.ActiveFeeHeadIDsParams{TenantID: p.TenantID, Ids: cur.AppliesToFeeHeadIds})
			if err != nil {
				return err
			}
			if len(found) != len(cur.AppliesToFeeHeadIds) {
				return fieldErr("applies_to_fee_head_ids", "exists", "Fee head not found.")
			}
		}
		var err error
		if id == nil {
			nid := uuid.Must(uuid.NewV7())
			id = &nid
			err = q.InsertDiscountType(ctx, sqlc.InsertDiscountTypeParams{
				ID: nid, TenantID: p.TenantID, Name: cur.Name, Code: cur.Code, Kind: cur.Kind,
				PercentHundredths: cur.PercentHundredths, AmountMinor: cur.AmountMinor, AppliesToFeeHeadIds: cur.AppliesToFeeHeadIds,
				MaxAmountMinor: cur.MaxAmountMinor, Rule: cur.Rule, RuleConfig: cur.RuleConfig,
				RequiresApproval: cur.RequiresApproval, IsActive: cur.IsActive, CreatedBy: &p.UserID,
			})
		} else {
			err = q.UpdateDiscountType(ctx, sqlc.UpdateDiscountTypeParams{
				Name: cur.Name, Code: cur.Code, Kind: cur.Kind, PercentHundredths: cur.PercentHundredths,
				AmountMinor: cur.AmountMinor, AppliesToFeeHeadIds: cur.AppliesToFeeHeadIds, MaxAmountMinor: cur.MaxAmountMinor,
				Rule: cur.Rule, RuleConfig: cur.RuleConfig, RequiresApproval: cur.RequiresApproval, IsActive: cur.IsActive,
				UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: *id,
			})
		}
		if _, dup := database.IsUniqueViolation(err); dup {
			return errDiscountCode
		}
		if err != nil {
			return err
		}
		r, err := q.GetDiscountType(ctx, sqlc.GetDiscountTypeParams{TenantID: p.TenantID, ID: *id})
		if err != nil {
			return err
		}
		out = discountTypeOut(r)
		action := "fees.discount_type.update"
		if before == nil {
			action = "fees.discount_type.create"
		}
		return s.audit(ctx, tx, p, action, "discount_type", *id, nil, before, out, m)
	})
	return out, err
}

// mergeDiscountType applies a request onto the current row and checks the result is consistent.
func mergeDiscountType(cur *sqlc.GetDiscountTypeRow, in discountTypeRequest) error {
	if in.Name != nil {
		cur.Name = strings.TrimSpace(*in.Name)
	}
	if in.Code != nil {
		cur.Code = normCode(*in.Code)
	}
	if in.Kind != nil {
		cur.Kind = *in.Kind
	}
	ruleChanged := in.Rule != nil && *in.Rule != cur.Rule
	if in.Rule != nil {
		cur.Rule = *in.Rule
	}
	if in.RuleConfig != nil || ruleChanged {
		cfg, err := parseRuleConfig(cur.Rule, in.RuleConfig)
		if err != nil {
			return err
		}
		cur.RuleConfig = cfg
	}
	if in.Percent != nil {
		pct, ok := parsePercent(*in.Percent)
		if !ok {
			return fieldErr("percent", "percent", "Percent must be between 0.01 and 100, with at most 2 decimals.")
		}
		v := int32(pct) //nolint:gosec // ≤ 10000
		cur.PercentHundredths = &v
	}
	if in.AmountMinor != nil {
		cur.AmountMinor = in.AmountMinor
	}
	if in.MaxAmountMinor != nil {
		cur.MaxAmountMinor = in.MaxAmountMinor
		if *in.MaxAmountMinor == 0 {
			cur.MaxAmountMinor = nil
		}
	}
	if in.AppliesToFeeHeadIDs != nil {
		ids := []uuid.UUID{}
		for _, s := range *in.AppliesToFeeHeadIDs {
			ids = append(ids, uuid.MustParse(s))
		}
		cur.AppliesToFeeHeadIds = ids
		if len(ids) == 0 {
			cur.AppliesToFeeHeadIds = nil
		}
	}
	if in.RequiresApproval != nil {
		cur.RequiresApproval = *in.RequiresApproval
	}
	if in.IsActive != nil {
		cur.IsActive = *in.IsActive
	}
	if cur.Name == "" || cur.Code == "" {
		return fieldErr("name", "required", "Name and code can't be empty.")
	}
	switch {
	case cur.Kind == "fixed":
		cur.PercentHundredths = nil
		if cur.AmountMinor == nil {
			return fieldErr("amount_minor", "required", "A fixed discount needs amount_minor.")
		}
		if cur.Rule == "sibling" {
			return fieldErr("kind", "sibling", "Sibling discounts are percentages.")
		}
	case cur.Rule == "sibling":
		cur.AmountMinor, cur.PercentHundredths = nil, nil // the per-child percents live in rule_config
	default:
		cur.AmountMinor = nil
		if cur.PercentHundredths == nil {
			return fieldErr("percent", "required", "A percentage discount needs percent.")
		}
	}
	return nil
}

// DeleteDiscountType archives a type with no live student discounts.
func (s *Service) DeleteDiscountType(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	if len(p.BranchIDs) > 0 {
		return errTenantWide
	}
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, err := q.GetDiscountType(ctx, sqlc.GetDiscountTypeParams{TenantID: p.TenantID, ID: id})
		if database.IsNoRows(err) {
			return errDiscountTypeFound
		}
		if err != nil {
			return err
		}
		if used, err := q.DiscountTypeInUse(ctx, sqlc.DiscountTypeInUseParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		} else if used {
			return errDiscountInUse
		}
		if err := q.DeleteDiscountType(ctx, sqlc.DeleteDiscountTypeParams{UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "fees.discount_type.delete", "discount_type", id, nil, discountTypeOut(r), nil, m)
	})
}

// ── Student discounts ────────────────────────────────────────────────────

// StudentDiscountFilter narrows the list.
type StudentDiscountFilter struct {
	StudentID, AcademicYearID *uuid.UUID
	Status                    string
}

func studentDiscountOut(r sqlc.ListStudentDiscountsRow) StudentDiscount {
	out := StudentDiscount{
		ID: r.ID, StudentID: r.StudentID, StudentName: r.StudentName, AdmissionNo: r.AdmissionNo, BranchID: r.BranchID,
		DiscountTypeID: r.DiscountTypeID, DiscountName: r.DiscountName, Kind: r.Kind, AcademicYearID: r.AcademicYearID,
		ValidFrom: Date{r.ValidFrom.Time}, Reason: r.Reason, Status: r.Status, RequestedBy: r.RequestedBy,
		DecidedBy: r.DecidedBy, DecidedAt: r.DecidedAt, DecisionNote: r.DecisionNote, CreatedAt: r.CreatedAt,
	}
	if r.ValidTo.Valid {
		out.ValidTo = &Date{r.ValidTo.Time}
	}
	pct := r.PercentHundredths
	if pct == nil {
		pct = r.TypePercentHundredths
	}
	if pct != nil {
		n := percentNumber(int64(*pct))
		out.Percent = &n
	}
	out.AmountMinor = r.AmountMinor
	if out.AmountMinor == nil {
		out.AmountMinor = r.TypeAmountMinor
	}
	return out
}

// ListStudentDiscounts returns up to 200 student discounts, newest first.
func (s *Service) ListStudentDiscounts(ctx context.Context, p *auth.Principal, f StudentDiscountFilter) ([]StudentDiscount, error) {
	arg := sqlc.ListStudentDiscountsParams{TenantID: p.TenantID, StudentID: f.StudentID, AcademicYearID: f.AcademicYearID}
	if len(p.BranchIDs) > 0 {
		arg.BranchIds = p.BranchIDs
	}
	if f.Status != "" {
		arg.Status = &f.Status
	}
	out := []StudentDiscount{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.ListStudentDiscounts(ctx, arg)
		for _, r := range rows {
			out = append(out, studentDiscountOut(r))
		}
		return err
	})
	return out, err
}

func loadStudentDiscount(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (StudentDiscount, error) {
	arg := sqlc.ListStudentDiscountsParams{TenantID: p.TenantID, OnlyID: &id}
	if len(p.BranchIDs) > 0 {
		arg.BranchIds = p.BranchIDs
	}
	rows, err := q.ListStudentDiscounts(ctx, arg)
	if err != nil {
		return StudentDiscount{}, err
	}
	if len(rows) == 0 {
		return StudentDiscount{}, errStudentDiscount
	}
	return studentDiscountOut(rows[0]), nil
}

// CreateStudentDiscount grants a manual discount. It is approved at once when the type needs no approval or
// the requester may approve; otherwise it waits for an approver.
func (s *Service) CreateStudentDiscount(ctx context.Context, p *auth.Principal, in studentDiscountRequest, m audit.Meta) (StudentDiscount, error) {
	studentID, _ := uuid.Parse(in.StudentID)
	typeID, _ := uuid.Parse(in.DiscountTypeID)
	yearID, _ := uuid.Parse(in.AcademicYearID)
	var out StudentDiscount
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		st, err := q.FeesStudent(ctx, sqlc.FeesStudentParams{TenantID: p.TenantID, ID: studentID})
		if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(st.BranchID)) {
			return fieldErr("student_id", "exists", "Student not found.")
		}
		if err != nil {
			return err
		}
		dt, err := q.GetDiscountType(ctx, sqlc.GetDiscountTypeParams{TenantID: p.TenantID, ID: typeID})
		if database.IsNoRows(err) {
			return fieldErr("discount_type_id", "exists", "Discount type not found.")
		}
		if err != nil {
			return err
		}
		if !dt.IsActive {
			return errDiscountInactive
		}
		if dt.Rule != "manual" {
			return errNotManual
		}
		y, err := openYear(ctx, q, p.TenantID, yearID, st.BranchID)
		if err != nil {
			return err
		}
		arg := sqlc.InsertStudentDiscountParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID, StudentID: studentID, DiscountTypeID: typeID,
			AcademicYearID: yearID, ValidFrom: y.StartDate, Reason: strings.TrimSpace(in.Reason), Status: "pending",
			RequestedBy: &p.UserID,
		}
		if err := overrides(&arg, dt.Kind, in); err != nil {
			return err
		}
		if in.ValidFrom != nil {
			d, _ := time.Parse(time.DateOnly, *in.ValidFrom)
			arg.ValidFrom = pgtype.Date{Time: d, Valid: true}
		}
		if in.ValidTo != nil {
			d, _ := time.Parse(time.DateOnly, *in.ValidTo)
			if d.Before(arg.ValidFrom.Time) {
				return fieldErr("valid_to", "after", "valid_to can't be before valid_from.")
			}
			arg.ValidTo = pgtype.Date{Time: d, Valid: true}
		}
		if err := q.InsertStudentDiscount(ctx, arg); err != nil {
			if _, dup := database.IsUniqueViolation(err); dup {
				return errDiscountExists
			}
			return err
		}
		if out, err = loadStudentDiscount(ctx, q, p, arg.ID); err != nil {
			return err
		}
		// A matching workflow decides it even when the requester could approve it themselves (H1, D104).
		governed := false
		if dt.RequiresApproval && s.approvals != nil {
			if governed, err = s.approvals.Open(ctx, tx, p, discountSubject(out)); err != nil {
				return err
			}
		}
		if !governed && (!dt.RequiresApproval || p.Can("fees.discount.approve")) {
			now := s.clock.Now()
			if _, err := q.DecideStudentDiscount(ctx, sqlc.DecideStudentDiscountParams{ToStatus: "approved", DecidedBy: &p.UserID,
				DecidedAt: &now, TenantID: p.TenantID, ID: arg.ID, FromStatus: "pending"}); err != nil {
				return err
			}
			if out, err = loadStudentDiscount(ctx, q, p, arg.ID); err != nil {
				return err
			}
		}
		return s.audit(ctx, tx, p, "fees.discount.create", "student_discount", arg.ID, &st.BranchID, nil, out, m)
	})
	return out, err
}

func overrides(arg *sqlc.InsertStudentDiscountParams, kind string, in studentDiscountRequest) error {
	if in.Percent != nil {
		if kind != "percentage" {
			return fieldErr("percent", "kind", "This is a fixed-amount discount; use amount_minor.")
		}
		pct, ok := parsePercent(*in.Percent)
		if !ok {
			return fieldErr("percent", "percent", "Percent must be between 0.01 and 100, with at most 2 decimals.")
		}
		v := int32(pct) //nolint:gosec // ≤ 10000
		arg.PercentHundredths = &v
	}
	if in.AmountMinor != nil {
		if kind != "fixed" {
			return fieldErr("amount_minor", "kind", "This is a percentage discount; use percent.")
		}
		arg.AmountMinor = in.AmountMinor
	}
	return nil
}

// transitions allowed by DecideStudentDiscount: action → from statuses → to status.
var transitions = map[string]struct {
	from []string
	to   string
}{
	"approve": {[]string{"pending"}, "approved"},
	"reject":  {[]string{"pending"}, "rejected"},
	"revoke":  {[]string{"approved", "pending"}, "revoked"},
}

// DecideStudentDiscount approves, rejects or revokes a student discount.
func (s *Service) DecideStudentDiscount(ctx context.Context, p *auth.Principal, id uuid.UUID, action string, in decisionRequest, m audit.Meta) (StudentDiscount, error) {
	var out StudentDiscount
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := loadStudentDiscount(ctx, q, p, id)
		if err != nil {
			return err
		}
		if !containsStr(transitions[action].from, before.Status) {
			return errDecided
		}
		if before.Status == "pending" && s.approvals != nil {
			if action == "revoke" {
				if err := s.approvals.Withdraw(ctx, tx, p, approval.TypeDiscount, id); err != nil {
					return err
				}
			} else {
				res, err := s.approvals.Decide(ctx, tx, p, discountSubject(before), action == "approve", noteOf(in.Note))
				if err != nil {
					return err
				}
				if res.Workflow && !res.Final {
					out = before
					return nil
				}
			}
		}
		out, err = s.decideDiscount(ctx, tx, q, p, before, action, trimPtr(in.Note), m)
		return err
	})
	return out, err
}

func containsStr(xs []string, s string) bool { return slices.Contains(xs, s) }
