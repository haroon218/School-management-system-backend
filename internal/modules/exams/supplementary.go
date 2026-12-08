package exams

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Supplementary and improvement exams (E5, D098). Such an exam re-examines students of an earlier (parent) exam in
// some subjects: a supplementary exam those with a compartment result in the subjects they failed, an improvement
// exam anyone who opts in. Its result is the parent result with the new marks laid over it (supplementary: the new
// mark replaces; improvement: the better percentage stays), recomputed under the same rules with no further
// compartment. Promotion suggestions follow the newest such result.

const (
	KindRegular       = "regular"
	KindSupplementary = "supplementary"
	KindImprovement   = "improvement"
)

var (
	errParent        = apperr.NotFound("Earlier exam")
	errParentKind    = apperr.Conflict("parent_not_regular", "Link a re-exam to a regular exam, not to another re-exam.")
	errParentResults = apperr.Conflict("parent_not_computed", "Compute the earlier exam's results first.")
	errNotReexam     = apperr.Conflict("not_reexam", "Only supplementary and improvement exams have candidates.")
	errCandidatesOff = apperr.Conflict("candidates_closed", "Candidates can change only before marks entry opens.")
)

// checkParent validates a re-exam's kind and parent on create; classes default to the parent's.
func (s *Service) checkParent(ctx context.Context, q *sqlc.Queries, p *auth.Principal, in *ExamInput) error {
	if in.Kind == "" {
		in.Kind = KindRegular
	}
	if in.Kind == KindRegular {
		if in.ParentExamID != nil {
			return apperr.Validation([]apperr.FieldError{fe("parent_exam_id", "regular", "A regular exam has no earlier exam.")})
		}
		return nil
	}
	if in.ParentExamID == nil {
		return apperr.Validation([]apperr.FieldError{fe("parent_exam_id", "required", "Pick the exam being re-taken.")})
	}
	px, err := q.ExGet(ctx, sqlc.ExGetParams{TenantID: p.TenantID, ID: *in.ParentExamID})
	if database.IsNoRows(err) || (err == nil && (px.BranchID != in.BranchID || px.AcademicYearID != in.AcademicYearID)) {
		return errParent
	}
	if err != nil {
		return err
	}
	if px.Kind != KindRegular {
		return errParentKind
	}
	if !slices.Contains([]string{StatusComputed, StatusPublished, StatusLocked}, px.Status) {
		return errParentResults
	}
	in.WithPapers = false // papers follow the candidates' subjects
	return nil
}

// CandidateSubject is a subject a candidate re-sits.
type CandidateSubject struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// PoolStudent is a parent-exam student who could sit the re-exam.
type PoolStudent struct {
	EnrollmentID   uuid.UUID          `json:"enrollment_id"`
	FullName       string             `json:"full_name"`
	AdmissionNo    string             `json:"admission_no"`
	RollNo         string             `json:"roll_no"`
	ClassID        uuid.UUID          `json:"class_id"`
	ClassName      string             `json:"class_name"`
	SectionName    string             `json:"section_name"`
	Result         string             `json:"result"`
	Percentage     Score              `json:"percentage"`
	FailedSubjects []CandidateSubject `json:"failed_subjects"`
	// Subjects are the parent exam's subjects for the student's class (what an improvement may pick).
	Subjects []CandidateSubject `json:"subjects"`
	// Chosen is the subjects the student is entered for (empty = not a candidate).
	Chosen []uuid.UUID `json:"chosen"`
	Source string      `json:"source"`
}

// CandidateList is a re-exam's candidates and the parent pool they come from.
type CandidateList struct {
	Kind        string        `json:"kind"`
	ParentID    uuid.UUID     `json:"parent_exam_id"`
	ParentName  string        `json:"parent_name"`
	Editable    bool          `json:"editable"`
	Candidates  int           `json:"candidates"`
	Compartment int           `json:"compartment"` // parent students with a compartment result
	Students    []PoolStudent `json:"students"`
}

func candidatesEditable(x sqlc.ExGetRow) bool {
	return x.YearStatus != "closed" && (x.Status == StatusDraft || x.Status == StatusScheduled)
}

func (s *Service) reexam(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.ExGetRow, error) {
	x, err := s.exam(ctx, q, p, id)
	if err != nil {
		return x, err
	}
	if x.ParentExamID == nil {
		return x, errNotReexam
	}
	return x, nil
}

// GetCandidates lists the parent exam's students with what they sit in the re-exam.
func (s *Service) GetCandidates(ctx context.Context, p *auth.Principal, examID uuid.UUID) (CandidateList, error) {
	var out CandidateList
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		x, err := s.reexam(ctx, q, p, examID)
		if err != nil {
			return err
		}
		out, err = s.candidateList(ctx, q, p, x)
		return err
	})
	return out, err
}

func (s *Service) candidateList(ctx context.Context, q *sqlc.Queries, p *auth.Principal, x sqlc.ExGetRow) (CandidateList, error) {
	out := CandidateList{Kind: x.Kind, ParentID: *x.ParentExamID, ParentName: x.ParentName,
		Editable: candidatesEditable(x), Students: []PoolStudent{}}
	pool, err := q.ExParentResults(ctx, sqlc.ExParentResultsParams{TenantID: p.TenantID, ExamID: x.ParentExamID})
	if err != nil {
		return out, err
	}
	papers, err := q.ExPapers(ctx, sqlc.ExPapersParams{TenantID: p.TenantID, ExamID: *x.ParentExamID})
	if err != nil {
		return out, err
	}
	names := map[uuid.UUID]string{}
	byClass := map[uuid.UUID][]CandidateSubject{}
	for _, pp := range papers {
		names[pp.SubjectID] = pp.SubjectName
		if pp.AssessmentMode != "grade" {
			byClass[pp.ClassID] = append(byClass[pp.ClassID], CandidateSubject{ID: pp.SubjectID, Name: pp.SubjectName})
		}
	}
	cands, err := q.ExCandidates(ctx, sqlc.ExCandidatesParams{TenantID: p.TenantID, ExamID: x.ID})
	if err != nil {
		return out, err
	}
	chosen := map[uuid.UUID]sqlc.ExCandidatesRow{}
	for _, c := range cands {
		chosen[c.EnrollmentID] = c
	}
	classes, err := examClassSet(ctx, q, p.TenantID, x.ID)
	if err != nil {
		return out, err
	}
	for _, r := range pool {
		if !classes[r.ClassID] {
			continue
		}
		ps := PoolStudent{EnrollmentID: r.EnrollmentID, FullName: r.FullName, AdmissionNo: r.AdmissionNo, RollNo: r.RollNo,
			ClassID: r.ClassID, ClassName: r.ClassName, SectionName: r.SectionName, Result: r.Result,
			Percentage: Score(r.PctX100), FailedSubjects: []CandidateSubject{}, Subjects: byClass[r.ClassID], Chosen: []uuid.UUID{}}
		if ps.Subjects == nil {
			ps.Subjects = []CandidateSubject{}
		}
		for _, f := range r.FailedSubjects {
			ps.FailedSubjects = append(ps.FailedSubjects, CandidateSubject{ID: f, Name: names[f]})
		}
		if c, ok := chosen[r.EnrollmentID]; ok {
			ps.Chosen, ps.Source = c.SubjectIds, c.Source
			out.Candidates++
		}
		if r.Result == ResultCompartment {
			out.Compartment++
		}
		// A supplementary exam lists only students who can sit it (compartment or already entered).
		if x.Kind == KindSupplementary && r.Result != ResultCompartment && ps.Source == "" {
			continue
		}
		out.Students = append(out.Students, ps)
	}
	return out, nil
}

// examClassSet is the classes the re-exam is held for; candidates come only from these.
func examClassSet(ctx context.Context, q *sqlc.Queries, tenantID, examID uuid.UUID) (map[uuid.UUID]bool, error) {
	rows, err := q.ExClasses(ctx, sqlc.ExClassesParams{TenantID: tenantID, ExamID: examID})
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]bool, len(rows))
	for _, r := range rows {
		out[r.ClassID] = true
	}
	return out, nil
}

// CandidateInput enters one student for some subjects.
type CandidateInput struct {
	EnrollmentID uuid.UUID
	SubjectIDs   []uuid.UUID
}

// SaveCandidates replaces the re-exam's candidates. fromParent (supplementary only) enters every compartment
// student for the subjects they failed, keeping manual entries. Papers are added for any new class × subject.
func (s *Service) SaveCandidates(ctx context.Context, p *auth.Principal, examID uuid.UUID, in []CandidateInput,
	fromParent bool, m audit.Meta) (CandidateList, error) {
	var out CandidateList
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		x, err := s.reexam(ctx, q, p, examID)
		if err != nil {
			return err
		}
		if !candidatesEditable(x) {
			return errCandidatesOff
		}
		pool, err := q.ExParentResults(ctx, sqlc.ExParentResultsParams{TenantID: p.TenantID, ExamID: x.ParentExamID})
		if err != nil {
			return err
		}
		ppapers, err := q.ExParentPaperSubjects(ctx, sqlc.ExParentPaperSubjectsParams{TenantID: p.TenantID, ExamID: *x.ParentExamID})
		if err != nil {
			return err
		}
		offered := map[[2]uuid.UUID]sqlc.ExParentPaperSubjectsRow{}
		for _, pp := range ppapers {
			offered[[2]uuid.UUID{pp.ClassID, pp.SubjectID}] = pp
		}
		classes, err := examClassSet(ctx, q, p.TenantID, x.ID)
		if err != nil {
			return err
		}
		cur, err := q.ExCandidates(ctx, sqlc.ExCandidatesParams{TenantID: p.TenantID, ExamID: x.ID})
		if err != nil {
			return err
		}
		entered := map[uuid.UUID]string{}
		for _, c := range cur {
			entered[c.EnrollmentID] = c.Source
		}
		poolOf := map[uuid.UUID]sqlc.ExParentResultsRow{}
		for _, r := range pool {
			if classes[r.ClassID] {
				poolOf[r.EnrollmentID] = r
			}
		}
		sources := map[uuid.UUID]string{}
		if fromParent {
			if x.Kind != KindSupplementary {
				return apperr.Conflict("not_supplementary", "Only a supplementary exam takes the compartment students.")
			}
			in = nil
			for _, c := range cur {
				if c.Source == "manual" {
					in = append(in, CandidateInput{EnrollmentID: c.EnrollmentID, SubjectIDs: c.SubjectIds})
					sources[c.EnrollmentID] = "manual"
				}
			}
			for _, r := range poolOf {
				if r.Result == ResultCompartment && len(r.FailedSubjects) > 0 && sources[r.EnrollmentID] == "" {
					in = append(in, CandidateInput{EnrollmentID: r.EnrollmentID, SubjectIDs: r.FailedSubjects})
					sources[r.EnrollmentID] = "compartment"
				}
			}
		}
		var errs []apperr.FieldError
		seen := map[uuid.UUID]bool{}
		need := map[[2]uuid.UUID]bool{}
		arg := sqlc.ExInsertCandidatesParams{TenantID: p.TenantID, ExamID: x.ID}
		for i, c := range in {
			r, ok := poolOf[c.EnrollmentID]
			field := "candidates[" + itoa(i) + "]"
			switch {
			case !ok:
				errs = append(errs, fe(field, "not_in_parent", "This student has no result in the earlier exam for the classes sitting this one."))
				continue
			case seen[c.EnrollmentID]:
				errs = append(errs, fe(field, "duplicate", "This student is listed twice."))
				continue
			case x.Kind == KindSupplementary && r.Result != ResultCompartment && entered[c.EnrollmentID] == "":
				errs = append(errs, fe(field, "not_compartment", "Only students with a compartment result sit a supplementary exam."))
				continue
			}
			seen[c.EnrollmentID] = true
			subs := uniqueIDs(c.SubjectIDs)
			ids := make([]string, 0, len(subs))
			for _, sj := range subs {
				k := [2]uuid.UUID{r.ClassID, sj}
				if _, ok := offered[k]; !ok {
					errs = append(errs, fe(field+".subject_ids", "not_offered", "A subject wasn't in the earlier exam for this class."))
					continue
				}
				if x.Kind == KindSupplementary && !slices.Contains(r.FailedSubjects, sj) {
					errs = append(errs, fe(field+".subject_ids", "not_failed", "A supplementary paper is only for a subject the student failed."))
					continue
				}
				need[k] = true
				ids = append(ids, sj.String())
			}
			if len(ids) == 0 {
				continue
			}
			src := sources[c.EnrollmentID]
			if src == "" {
				src = "manual"
				if x.Kind == KindSupplementary && r.Result == ResultCompartment && sameIDs(subs, r.FailedSubjects) {
					src = "compartment"
				}
			}
			arg.Ids = append(arg.Ids, newID())
			arg.EnrollmentIds = append(arg.EnrollmentIds, c.EnrollmentID)
			arg.Subjects = append(arg.Subjects, strings.Join(ids, ","))
			arg.Sources = append(arg.Sources, src)
		}
		if errs != nil {
			return apperr.Validation(errs)
		}
		if err := q.ExDeleteCandidates(ctx, sqlc.ExDeleteCandidatesParams{TenantID: p.TenantID, ExamID: x.ID}); err != nil {
			return err
		}
		if len(arg.Ids) > 0 {
			if err := q.ExInsertCandidates(ctx, arg); err != nil {
				return err
			}
		}
		if err := s.ensureReexamPapers(ctx, q, p.TenantID, x.ID, need, offered); err != nil {
			return err
		}
		if out, err = s.candidateList(ctx, q, p, x); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "exams.candidates.save", "exam", x.ID, &x.BranchID, nil,
			map[string]any{"candidates": len(arg.Ids), "from_parent": fromParent}, m)
	})
	return out, err
}

// ensureReexamPapers adds a paper (the parent's marks, no date yet) for every class × subject a candidate needs.
func (s *Service) ensureReexamPapers(ctx context.Context, q *sqlc.Queries, tenantID, examID uuid.UUID,
	need map[[2]uuid.UUID]bool, offered map[[2]uuid.UUID]sqlc.ExParentPaperSubjectsRow) error {
	have, err := q.ExPapers(ctx, sqlc.ExPapersParams{TenantID: tenantID, ExamID: examID})
	if err != nil {
		return err
	}
	exists := map[[2]uuid.UUID]bool{}
	for _, h := range have {
		exists[[2]uuid.UUID{h.ClassID, h.SubjectID}] = true
	}
	arg := sqlc.ExUpsertPapersParams{TenantID: tenantID, ExamID: examID}
	keys := make([][2]uuid.UUID, 0, len(need))
	for k := range need {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b [2]uuid.UUID) int {
		return strings.Compare(a[0].String()+a[1].String(), b[0].String()+b[1].String())
	})
	for _, k := range keys {
		if exists[k] {
			continue
		}
		pp := offered[k]
		addPaper(&arg, PaperInput{ClassID: k[0], SubjectID: k[1], MaxMarks: Score(pp.MaxX100), PassMarks: Score(pp.PassX100),
			Components: parseComponents(pp.Components)})
	}
	if len(arg.Ids) == 0 {
		return nil
	}
	return q.ExUpsertPapers(ctx, arg)
}

func sameIDs(a, b []uuid.UUID) bool {
	if len(a) != len(b) {
		return false
	}
	for _, x := range a {
		if !slices.Contains(b, x) {
			return false
		}
	}
	return true
}

func itoa(i int) string {
	const digits = "0123456789"
	if i < 10 {
		return digits[i : i+1]
	}
	return itoa(i/10) + digits[i%10:i%10+1]
}

// ── Computing a re-exam ─────────────────────────────────────────────────

// mergeReexam lays a re-exam's marks over the parent's for its candidates: a supplementary mark replaces the
// parent's (an absence too), an improvement mark replaces it only when its percentage is higher. Subjects the
// candidate didn't re-sit, and re-exam marks still missing, keep the parent's.
func mergeReexam(parent, reexam []calcStudent, kind string) []calcStudent {
	byEnrollment := map[uuid.UUID]calcStudent{}
	for _, st := range reexam {
		byEnrollment[st.EnrollmentID] = st
	}
	out := []calcStudent{}
	for _, ps := range parent {
		rs, ok := byEnrollment[ps.EnrollmentID]
		if !ok {
			continue
		}
		merged := ps
		merged.Subjects = slices.Clone(ps.Subjects)
		for _, ns := range rs.Subjects {
			i := slices.IndexFunc(merged.Subjects, func(x calcSubject) bool { return x.SubjectID == ns.SubjectID })
			if i < 0 || ns.Status == SubjectMissing || ns.Status == SubjectExempt {
				continue
			}
			old := merged.Subjects[i]
			switch kind {
			case KindImprovement:
				if ns.Status == SubjectSat && (old.Status != SubjectSat || pct(ns.Obtained, ns.Max) > pct(old.Obtained, old.Max)) {
					merged.Subjects[i] = ns
				}
			default:
				merged.Subjects[i] = ns
			}
		}
		out = append(out, merged)
	}
	return out
}

// reexamInputs builds a re-exam's computation input: the parent's marks of its candidates with the new ones over.
func (s *Service) reexamInputs(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, x sqlc.ExGetRow,
	reexam []calcStudent) ([]calcStudent, map[uuid.UUID]uuid.UUID, error) {
	papers, err := q.ExPapers(ctx, sqlc.ExPapersParams{TenantID: tenantID, ExamID: *x.ParentExamID})
	if err != nil {
		return nil, nil, err
	}
	cands, err := q.ResCandidates(ctx, sqlc.ResCandidatesParams{TenantID: tenantID, ExamID: *x.ParentExamID})
	if err != nil {
		return nil, nil, err
	}
	parent, studentOf := examInputs(papers, cands)
	return mergeReexam(parent, reexam, x.Kind), studentOf, nil
}

// noCompartment turns off a further compartment: failing a re-exam fails.
func noCompartment(students []calcStudent) {
	for i := range students {
		if students[i].Rules != nil {
			r := *students[i].Rules
			r.SupplementaryMax = 0
			students[i].Rules = &r
		}
	}
}

// ── Promotion after a re-exam ───────────────────────────────────────────

// latestReexam is the newest computed re-exam result per enrollment.
func (s *Service) latestReexam(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, enrollments []uuid.UUID) (map[uuid.UUID]sqlc.ExLatestSupplementaryRow, error) {
	out := map[uuid.UUID]sqlc.ExLatestSupplementaryRow{}
	if len(enrollments) == 0 {
		return out, nil
	}
	rows, err := q.ExLatestSupplementary(ctx, sqlc.ExLatestSupplementaryParams{TenantID: tenantID, EnrollmentIds: enrollments})
	for _, r := range rows {
		out[r.EnrollmentID] = r
	}
	return out, err
}

// ReexamLink is a re-exam of an exam, shown on the parent.
type ReexamLink struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	Kind   string    `json:"kind"`
	Status string    `json:"status"`
}
