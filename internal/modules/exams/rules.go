package exams

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Result rule sets (E1, D094): how each class level's results are decided.

const maxRuleSets = 20

// RuleSet is a school's result rules and the class levels that use them.
type RuleSet struct {
	ID                  uuid.UUID   `json:"id"`
	Name                string      `json:"name"`
	IsDefault           bool        `json:"is_default"`
	PassMode            string      `json:"pass_mode"`
	PassPercent         Score       `json:"pass_percent"`
	PassSubjects        string      `json:"pass_subjects"`
	PassSubjectIDs      []uuid.UUID `json:"pass_subject_ids"`
	AggregateMinPercent *Score      `json:"aggregate_min_percent"`
	SupplementaryMax    *int32      `json:"supplementary_max"`
	GraceEnabled        bool        `json:"grace_enabled"`
	GraceMaxPercent     Score       `json:"grace_max_percent"`
	GraceMaxSubjects    int32       `json:"grace_max_subjects"`
	MedicalPolicy       string      `json:"medical_policy"`
	RoundMarks          string      `json:"round_marks"`
	RankMethod          string      `json:"rank_method"`
	RankPassedOnly      bool        `json:"rank_passed_only"`
	ClassLevelIDs       []uuid.UUID `json:"class_level_ids"`
	UpdatedAt           time.Time   `json:"updated_at"`
}

// RuleSetInput is the body of POST/PUT /exams/result-rules.
type RuleSetInput struct {
	Name                string      `json:"name"`
	IsDefault           bool        `json:"is_default"`
	PassMode            string      `json:"pass_mode"`
	PassPercent         *Score      `json:"pass_percent"`
	PassSubjects        string      `json:"pass_subjects"`
	PassSubjectIDs      []uuid.UUID `json:"pass_subject_ids"`
	AggregateMinPercent *Score      `json:"aggregate_min_percent"`
	SupplementaryMax    *int32      `json:"supplementary_max"`
	GraceEnabled        bool        `json:"grace_enabled"`
	GraceMaxPercent     *Score      `json:"grace_max_percent"`
	GraceMaxSubjects    *int32      `json:"grace_max_subjects"`
	MedicalPolicy       string      `json:"medical_policy"`
	RoundMarks          string      `json:"round_marks"`
	RankMethod          string      `json:"rank_method"`
	RankPassedOnly      bool        `json:"rank_passed_only"`
	ClassLevelIDs       []uuid.UUID `json:"class_level_ids"`
}

var (
	errRuleSet        = apperr.NotFound("result rule set")
	errDefaultRuleSet = apperr.Conflict("default_rule_set", "The default rules can't be deleted. Make another set the default first.")
	errKeepDefault    = apperr.Conflict("default_rule_set", "Make another set the default instead; a school always has one.")
	errTooManySets    = apperr.Conflict("too_many_rule_sets", "A school can have up to 20 result rule sets.")
)

func ruleSet(r sqlc.RrListRow) RuleSet {
	out := RuleSet{ID: r.ID, Name: r.Name, IsDefault: r.IsDefault, PassMode: r.PassMode, PassPercent: Score(r.PassPercentX100),
		PassSubjects: r.PassSubjects, PassSubjectIDs: r.PassSubjectIds, AggregateMinPercent: optScore(r.AggregateMinX100),
		GraceEnabled: r.GraceEnabled, GraceMaxPercent: Score(r.GraceMaxPercentX100), GraceMaxSubjects: r.GraceMaxSubjects,
		MedicalPolicy: r.MedicalPolicy, RoundMarks: r.RoundMarks, RankMethod: r.RankMethod, RankPassedOnly: r.RankPassedOnly,
		ClassLevelIDs: r.ClassLevelIds, UpdatedAt: r.UpdatedAt}
	if r.SupplementaryMax >= 0 {
		n := r.SupplementaryMax
		out.SupplementaryMax = &n
	}
	if out.PassSubjectIDs == nil {
		out.PassSubjectIDs = []uuid.UUID{}
	}
	if out.ClassLevelIDs == nil {
		out.ClassLevelIDs = []uuid.UUID{}
	}
	return out
}

// rules turns a stored set into the computation rules; supDefault fills a blank supplementary limit.
func (r RuleSet) rules(supDefault int) *Rules {
	out := &Rules{SetID: r.ID, PassMode: r.PassMode, PassPercent: r.PassPercent, AggregateMin: r.AggregateMinPercent,
		SupplementaryMax: supDefault, GraceMaxSubjects: int(r.GraceMaxSubjects), MedicalExempt: r.MedicalPolicy == "exempt",
		RoundMarks: r.RoundMarks, RankDense: r.RankMethod == "dense", RankPassedOnly: r.RankPassedOnly}
	if r.SupplementaryMax != nil {
		out.SupplementaryMax = int(*r.SupplementaryMax)
	}
	if r.GraceEnabled {
		out.GraceMaxPercent = r.GraceMaxPercent
	}
	if r.PassSubjects == "selected" {
		out.PassSubjects = map[uuid.UUID]bool{}
		for _, id := range r.PassSubjectIDs {
			out.PassSubjects[id] = true
		}
	}
	return out
}

// applyRules gives each student the rules of their class level (else the default set, else the built-in rules).
func (s *Service) applyRules(ctx context.Context, q *sqlc.Queries, tenantID, branchID uuid.UUID, students []calcStudent) error {
	sup := s.compartmentMax(ctx, q, tenantID, branchID)
	rows, err := q.RrList(ctx, tenantID)
	if err != nil {
		return err
	}
	def := &Rules{SupplementaryMax: sup}
	byLevel := map[uuid.UUID]*Rules{}
	for _, row := range rows {
		rs := ruleSet(row)
		r := rs.rules(sup)
		if rs.IsDefault {
			def = r
		}
		for _, l := range rs.ClassLevelIDs {
			byLevel[l] = r
		}
	}
	classIDs := []uuid.UUID{}
	for _, st := range students {
		if !slices.Contains(classIDs, st.ClassID) {
			classIDs = append(classIDs, st.ClassID)
		}
	}
	levels, err := q.RrClassLevels(ctx, sqlc.RrClassLevelsParams{TenantID: tenantID, ClassIds: classIDs})
	if err != nil {
		return err
	}
	levelOf := map[uuid.UUID]uuid.UUID{}
	for _, l := range levels {
		levelOf[l.ClassID] = l.ClassLevelID
	}
	for i := range students {
		students[i].Rules = def
		if r, ok := byLevel[levelOf[students[i].ClassID]]; ok {
			students[i].Rules = r
		}
	}
	return nil
}

// RuleSets lists the school's result rule sets, default first.
func (s *Service) RuleSets(ctx context.Context, p *auth.Principal) ([]RuleSet, error) {
	out := []RuleSet{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.RrList(ctx, p.TenantID)
		for _, r := range rows {
			out = append(out, ruleSet(r))
		}
		return err
	})
	return out, err
}

func checkRuleSet(in *RuleSetInput) []apperr.FieldError {
	var errs []apperr.FieldError
	add := func(f, c, m string) { errs = append(errs, apperr.FieldError{Field: f, Code: c, Message: m}) }
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len([]rune(in.Name)) > 60 {
		add("name", "invalid", "Enter a name of up to 60 characters.")
	}
	orDefault := func(v *string, d string) {
		if *v == "" {
			*v = d
		}
	}
	orDefault(&in.PassMode, "paper")
	orDefault(&in.PassSubjects, "all")
	orDefault(&in.MedicalPolicy, "fail")
	orDefault(&in.RoundMarks, "none")
	orDefault(&in.RankMethod, "competition")
	oneOf := func(f, v string, allowed ...string) {
		if !slices.Contains(allowed, v) {
			add(f, "invalid", "Choose one of: "+strings.Join(allowed, ", ")+".")
		}
	}
	oneOf("pass_mode", in.PassMode, "paper", "percent")
	oneOf("pass_subjects", in.PassSubjects, "all", "selected")
	oneOf("medical_policy", in.MedicalPolicy, "fail", "exempt")
	oneOf("round_marks", in.RoundMarks, "none", "nearest", "up")
	oneOf("rank_method", in.RankMethod, "competition", "dense")
	if in.PassPercent == nil {
		v := Score(3300)
		in.PassPercent = &v
	}
	if *in.PassPercent < 0 || *in.PassPercent > 10000 {
		add("pass_percent", "range", "Enter a pass percentage from 0 to 100.")
	}
	if in.AggregateMinPercent != nil && (*in.AggregateMinPercent < 0 || *in.AggregateMinPercent > 10000) {
		add("aggregate_min_percent", "range", "Enter an overall minimum from 0 to 100.")
	}
	if in.SupplementaryMax != nil && (*in.SupplementaryMax < 0 || *in.SupplementaryMax > 10) {
		add("supplementary_max", "range", "Allow 0 to 10 subjects.")
	}
	if in.GraceMaxPercent == nil {
		var z Score
		in.GraceMaxPercent = &z
	}
	if in.GraceMaxSubjects == nil {
		one := int32(1)
		in.GraceMaxSubjects = &one
	}
	if *in.GraceMaxPercent < 0 || *in.GraceMaxPercent > 2000 {
		add("grace_max_percent", "range", "Grace can be up to 20% of a subject's marks.")
	}
	if in.GraceEnabled && *in.GraceMaxPercent == 0 {
		add("grace_max_percent", "required", "Enter how much grace a subject can get.")
	}
	if *in.GraceMaxSubjects < 1 || *in.GraceMaxSubjects > 10 {
		add("grace_max_subjects", "range", "Grace can go to 1 to 10 subjects.")
	}
	in.PassSubjectIDs = uniqueIDs(in.PassSubjectIDs)
	if in.PassSubjects == "selected" && len(in.PassSubjectIDs) == 0 {
		add("pass_subject_ids", "required", "Pick the subjects a student must pass.")
	}
	if in.PassSubjects == "all" {
		in.PassSubjectIDs = []uuid.UUID{}
	}
	in.ClassLevelIDs = uniqueIDs(in.ClassLevelIDs)
	return errs
}

func uniqueIDs(ids []uuid.UUID) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// SaveRuleSet creates (id nil) or replaces a rule set. The first set becomes the default; making a set the default
// takes it from the previous one. Levels assigned here move from any other set.
func (s *Service) SaveRuleSet(ctx context.Context, p *auth.Principal, id *uuid.UUID, in RuleSetInput, m audit.Meta) (RuleSet, error) {
	if errs := checkRuleSet(&in); len(errs) > 0 {
		return RuleSet{}, apperr.Validation(errs)
	}
	var out RuleSet
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.RrList(ctx, p.TenantID)
		if err != nil {
			return err
		}
		var before *RuleSet
		setID := newID()
		if id != nil {
			i := slices.IndexFunc(rows, func(r sqlc.RrListRow) bool { return r.ID == *id })
			if i < 0 {
				return errRuleSet
			}
			b := ruleSet(rows[i])
			before, setID = &b, *id
			if b.IsDefault && !in.IsDefault {
				return errKeepDefault
			}
		} else {
			if len(rows) >= maxRuleSets {
				return errTooManySets
			}
			if len(rows) == 0 {
				in.IsDefault = true
			}
		}
		taken, err := q.RrNameTaken(ctx, sqlc.RrNameTakenParams{TenantID: p.TenantID, Name: in.Name, ID: setID})
		if err != nil {
			return err
		}
		if taken {
			return apperr.Validation([]apperr.FieldError{{Field: "name", Code: "taken", Message: "Another rule set has this name."}})
		}
		if n, err := q.RrLevelsValid(ctx, sqlc.RrLevelsValidParams{TenantID: p.TenantID, Ids: in.ClassLevelIDs}); err != nil {
			return err
		} else if int(n) != len(in.ClassLevelIDs) {
			return apperr.Validation([]apperr.FieldError{{Field: "class_level_ids", Code: "exists", Message: "A class level wasn't found."}})
		}
		if n, err := q.RrSubjectsValid(ctx, sqlc.RrSubjectsValidParams{TenantID: p.TenantID, Ids: in.PassSubjectIDs}); err != nil {
			return err
		} else if int(n) != len(in.PassSubjectIDs) {
			return apperr.Validation([]apperr.FieldError{{Field: "pass_subject_ids", Code: "exists", Message: "A subject wasn't found."}})
		}
		if in.IsDefault {
			if err := q.RrClearDefault(ctx, sqlc.RrClearDefaultParams{TenantID: p.TenantID, ID: setID}); err != nil {
				return err
			}
		}
		agg, sup := int64(-1), int32(-1)
		if in.AggregateMinPercent != nil {
			agg = int64(*in.AggregateMinPercent)
		}
		if in.SupplementaryMax != nil {
			sup = *in.SupplementaryMax
		}
		if err := q.RrUpsert(ctx, sqlc.RrUpsertParams{ID: setID, TenantID: p.TenantID, Name: in.Name, IsDefault: in.IsDefault,
			PassMode: in.PassMode, PassPercentX100: int64(*in.PassPercent), PassSubjects: in.PassSubjects,
			PassSubjectIds: in.PassSubjectIDs, AggregateMinX100: agg, SupplementaryMax: sup, GraceEnabled: in.GraceEnabled,
			GraceMaxPercentX100: int64(*in.GraceMaxPercent), GraceMaxSubjects: *in.GraceMaxSubjects,
			MedicalPolicy: in.MedicalPolicy, RoundMarks: in.RoundMarks, RankMethod: in.RankMethod,
			RankPassedOnly: in.RankPassedOnly, UserID: &p.UserID}); err != nil {
			return err
		}
		if err := q.RrClearLevels(ctx, sqlc.RrClearLevelsParams{TenantID: p.TenantID, RuleSetID: setID, ClassLevelIds: in.ClassLevelIDs}); err != nil {
			return err
		}
		if len(in.ClassLevelIDs) > 0 {
			if err := q.RrAddLevels(ctx, sqlc.RrAddLevelsParams{TenantID: p.TenantID, RuleSetID: setID, ClassLevelIds: in.ClassLevelIDs}); err != nil {
				return err
			}
		}
		after, err := q.RrList(ctx, p.TenantID)
		if err != nil {
			return err
		}
		for _, r := range after {
			if r.ID == setID {
				out = ruleSet(r)
			}
		}
		action := "exams.result_rules.create"
		if before != nil {
			action = "exams.result_rules.update"
		}
		return s.audit(ctx, tx, p, action, "result_rule_set", setID, nil, before, out, m)
	})
	return out, err
}

// DeleteRuleSet removes a non-default set; its class levels fall back to the default.
func (s *Service) DeleteRuleSet(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		ok, err := q.RrExists(ctx, sqlc.RrExistsParams{TenantID: p.TenantID, ID: id})
		if err != nil {
			return err
		}
		if !ok {
			return errRuleSet
		}
		n, err := q.RrDelete(ctx, sqlc.RrDeleteParams{TenantID: p.TenantID, ID: id})
		if err != nil {
			return err
		}
		if n == 0 {
			return errDefaultRuleSet
		}
		return s.audit(ctx, tx, p, "exams.result_rules.delete", "result_rule_set", id, nil, nil, nil, m)
	})
}

// ── Handlers ─────────────────────────────────────────────────────────────

func (h *handler) ruleSets(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.RuleSets(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) createRuleSet(w http.ResponseWriter, r *http.Request) {
	var in RuleSetInput
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.SaveRuleSet(r.Context(), auth.MustPrincipal(r.Context()), nil, in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) updateRuleSet(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Result rule set")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in RuleSetInput
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.SaveRuleSet(r.Context(), auth.MustPrincipal(r.Context()), &id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) deleteRuleSet(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Result rule set")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	noContent(w, r, h.svc.DeleteRuleSet(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r)))
}
