package exams

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Result analysis (E6, D099): one exam's results cut by grade, percentage band, section, subject and teacher, its
// toppers and weak students, and a comparison with another exam of the branch (any year).

const (
	analysisToppers        = 10
	analysisSubjectToppers = 3
	analysisWeakLimit      = 200
	analysisMovers         = 5
	defaultWeakBelow       = Score(4000) // 40%
)

var errCompareExam = apperr.NotFound("Exam to compare with")

// AnalysisInput narrows an analysis.
type AnalysisInput struct {
	ClassID, SectionID, CompareID uuid.UUID
	// WeakBelow lists students under this percentage (hundredths) as weak, besides those who failed. 0 = 40%.
	WeakBelow Score
}

type GradeCount struct {
	Grade    string `json:"grade"`
	Students int    `json:"students"`
	Fail     bool   `json:"fail"`
}

// Bucket counts students whose percentage is in [From, To) (the last bucket includes 100).
type Bucket struct {
	From     int `json:"from"`
	To       int `json:"to"`
	Students int `json:"students"`
}

type AnalysisOverview struct {
	ResultStats
	Lowest Score `json:"lowest"`
	Median Score `json:"median"`
}

type SectionStat struct {
	ClassID     uuid.UUID  `json:"class_id"`
	ClassName   string     `json:"class_name"`
	SectionID   *uuid.UUID `json:"section_id"`
	SectionName string     `json:"section_name"`
	Students    int        `json:"students"`
	Passed      int        `json:"passed"`
	PassRate    Score      `json:"pass_rate"`
	Average     Score      `json:"average"`
	Highest     Score      `json:"highest"`
	Lowest      Score      `json:"lowest"`
}

type Topper struct {
	Rank         int        `json:"rank"`
	EnrollmentID uuid.UUID  `json:"enrollment_id"`
	StudentID    uuid.UUID  `json:"student_id"`
	FullName     string     `json:"full_name"`
	ClassName    string     `json:"class_name"`
	SectionName  string     `json:"section_name"`
	Percentage   Score      `json:"percentage"`
	Grade        string     `json:"grade"`
	ResultID     *uuid.UUID `json:"result_id,omitempty"`
}

type SubjectAnalysis struct {
	SubjectID uuid.UUID    `json:"subject_id"`
	Name      string       `json:"name"`
	Students  int          `json:"students"`
	Absent    int          `json:"absent"`
	Passed    int          `json:"passed"`
	PassRate  Score        `json:"pass_rate"`
	Average   Score        `json:"average"`
	Highest   Score        `json:"highest"`
	Lowest    Score        `json:"lowest"`
	Grades    []GradeCount `json:"grades"`
	Toppers   []Topper     `json:"toppers"`
}

type TeacherLine struct {
	ClassName   string `json:"class_name"`
	SectionName string `json:"section_name"`
	SubjectName string `json:"subject_name"`
	Students    int    `json:"students"`
	PassRate    Score  `json:"pass_rate"`
	Average     Score  `json:"average"`
}

// TeacherStat is a teacher's papers (section × subject they teach). EmployeeID nil groups unassigned papers.
type TeacherStat struct {
	EmployeeID *uuid.UUID    `json:"employee_id"`
	Name       string        `json:"name"`
	Students   int           `json:"students"`
	PassRate   Score         `json:"pass_rate"`
	Average    Score         `json:"average"`
	Lines      []TeacherLine `json:"lines"`
	acc        *rateAccumulator
	lineAcc    map[string]*lineAcc
}

type WeakStudent struct {
	ResultID       uuid.UUID `json:"result_id"`
	EnrollmentID   uuid.UUID `json:"enrollment_id"`
	StudentID      uuid.UUID `json:"student_id"`
	FullName       string    `json:"full_name"`
	AdmissionNo    string    `json:"admission_no"`
	RollNo         string    `json:"roll_no"`
	ClassName      string    `json:"class_name"`
	SectionName    string    `json:"section_name"`
	Percentage     Score     `json:"percentage"`
	Result         string    `json:"result"`
	FailedSubjects []string  `json:"failed_subjects"`
	Attendance     *Score    `json:"attendance_percent"`
}

type SubjectDelta struct {
	SubjectID    uuid.UUID `json:"subject_id"`
	Name         string    `json:"name"`
	Average      *Score    `json:"average"`
	PrevAverage  *Score    `json:"prev_average"`
	PassRate     *Score    `json:"pass_rate"`
	PrevPassRate *Score    `json:"prev_pass_rate"`
}

type Mover struct {
	StudentID      uuid.UUID `json:"student_id"`
	FullName       string    `json:"full_name"`
	ClassName      string    `json:"class_name"`
	SectionName    string    `json:"section_name"`
	Percentage     Score     `json:"percentage"`
	PrevPercentage Score     `json:"prev_percentage"`
	Change         Score     `json:"change"`
}

type Comparison struct {
	ExamID   uuid.UUID      `json:"exam_id"`
	Name     string         `json:"name"`
	YearName string         `json:"year_name"`
	Current  ResultStats    `json:"current"`
	Previous ResultStats    `json:"previous"`
	Subjects []SubjectDelta `json:"subjects"`
	Matched  int            `json:"matched"`
	Improved int            `json:"improved"`
	Declined int            `json:"declined"`
	Risers   []Mover        `json:"risers"`
	Fallers  []Mover        `json:"fallers"`
}

type CompareOption struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	YearName string    `json:"year_name"`
}

type Analysis struct {
	ExamID         uuid.UUID         `json:"exam_id"`
	Name           string            `json:"name"`
	Status         string            `json:"status"`
	Classes        []IDName          `json:"classes"`
	SectionList    []SectionRef      `json:"section_list"`
	Overview       AnalysisOverview  `json:"overview"`
	Grades         []GradeCount      `json:"grades"`
	Buckets        []Bucket          `json:"buckets"`
	Sections       []SectionStat     `json:"sections"`
	Subjects       []SubjectAnalysis `json:"subjects"`
	Teachers       []TeacherStat     `json:"teachers"`
	Toppers        []Topper          `json:"toppers"`
	WeakBelow      Score             `json:"weak_below"`
	WeakTotal      int               `json:"weak_total"`
	Weak           []WeakStudent     `json:"weak"`
	Compare        *Comparison       `json:"compare"`
	CompareOptions []CompareOption   `json:"compare_options"`
}

// ── Service ─────────────────────────────────────────────────────────────

// ExamAnalysis analyses an exam's computed results.
func (s *Service) ExamAnalysis(ctx context.Context, p *auth.Principal, examID uuid.UUID, in AnalysisInput) (Analysis, error) {
	var out Analysis
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		x, err := s.exam(ctx, q, p, examID)
		if err != nil {
			return err
		}
		var sheet ResultSheet
		if err := s.resultSheet(ctx, q, p.TenantID, x.ID, uuid.Nil, in.ClassID, in.SectionID, &sheet); err != nil {
			return err
		}
		bands, err := q.ExBands(ctx, sqlc.ExBandsParams{TenantID: p.TenantID, ScaleIds: []uuid.UUID{x.GradingScaleID}})
		if err != nil {
			return err
		}
		secIDs := make([]uuid.UUID, 0, len(sheet.Sections))
		for _, sc := range sheet.Sections {
			secIDs = append(secIDs, sc.ID)
		}
		trows, err := q.AnTeachers(ctx, sqlc.AnTeachersParams{TenantID: p.TenantID, SectionIds: secIDs})
		if err != nil {
			return err
		}
		teachers := map[[2]uuid.UUID]teacherRef{}
		for _, t := range trows {
			teachers[[2]uuid.UUID{t.SectionID, t.SubjectID}] = teacherRef{ID: t.EmployeeID, Name: t.FullName}
		}
		out = analyze(sheet.Results, gradeOrder(bands), teachers, in.WeakBelow)
		out.ExamID, out.Name, out.Status = x.ID, x.Name, x.Status
		out.Classes, out.SectionList = sheet.Classes, sheet.Sections

		opts, err := q.AnCompareOptions(ctx, sqlc.AnCompareOptionsParams{TenantID: p.TenantID, BranchID: x.BranchID, ExamID: x.ID})
		if err != nil {
			return err
		}
		out.CompareOptions = make([]CompareOption, 0, len(opts))
		for _, o := range opts {
			out.CompareOptions = append(out.CompareOptions, CompareOption{ID: o.ID, Name: o.Name, YearName: o.YearName})
		}
		if in.CompareID == uuid.Nil {
			return nil
		}
		i := slices.IndexFunc(out.CompareOptions, func(o CompareOption) bool { return o.ID == in.CompareID })
		if i < 0 {
			return errCompareExam
		}
		var prev ResultSheet
		if err := s.resultSheet(ctx, q, p.TenantID, in.CompareID, uuid.Nil, in.ClassID, uuid.Nil, &prev); err != nil {
			return err
		}
		c := compareResults(sheet.Results, prev.Results, in.SectionID != uuid.Nil)
		c.ExamID, c.Name, c.YearName = in.CompareID, out.CompareOptions[i].Name, out.CompareOptions[i].YearName
		out.Compare = &c
		return nil
	})
	return out, err
}

type teacherRef struct {
	ID   uuid.UUID
	Name string
}

// gradeOrder lists a scale's grades best first, marking failing ones.
func gradeOrder(bands []sqlc.ExBandsRow) []GradeCount {
	slices.SortFunc(bands, func(a, b sqlc.ExBandsRow) int { return cmp.Compare(b.MinX100, a.MinX100) })
	out := make([]GradeCount, 0, len(bands))
	for _, b := range bands {
		if !slices.ContainsFunc(out, func(g GradeCount) bool { return g.Grade == b.Grade }) {
			out = append(out, GradeCount{Grade: b.Grade, Fail: b.IsFail})
		}
	}
	return out
}

// ── Pure aggregation ────────────────────────────────────────────────────

type rateAccumulator struct {
	students, passed int
	sum              int64
	lo, hi           Score
}

func (a *rateAccumulator) add(p Score, pass bool) {
	if a.students == 0 || p < a.lo {
		a.lo = p
	}
	a.hi = max(a.hi, p)
	a.students++
	a.sum += int64(p)
	if pass {
		a.passed++
	}
}

func (a *rateAccumulator) avg() Score {
	if a.students == 0 {
		return 0
	}
	return Score((a.sum*2 + int64(a.students)) / (int64(a.students) * 2))
}

type lineAcc struct {
	line TeacherLine
	acc  rateAccumulator
}

// counted is whether a result takes part in averages (withheld results and results with no marks don't).
func counted(r StudentResult) bool { return r.Result != ResultWithheld && r.Max > 0 }

// subjectCounted is whether a subject row takes part in subject averages (marks subjects sat or absent).
func subjectCounted(sj ResultSubject) bool {
	return sj.Mode == "marks" && sj.Percentage != nil && (sj.Status == SubjectSat || sj.Status == SubjectAbsent)
}

func countGrades(order []GradeCount, grades []string) []GradeCount {
	out := make([]GradeCount, len(order))
	copy(out, order)
	for _, g := range grades {
		if g == "" {
			continue
		}
		i := slices.IndexFunc(out, func(x GradeCount) bool { return x.Grade == g })
		if i < 0 {
			out = append(out, GradeCount{Grade: g})
			i = len(out) - 1
		}
		out[i].Students++
	}
	return out
}

func analyze(rs []StudentResult, order []GradeCount, teachers map[[2]uuid.UUID]teacherRef, weakBelow Score) Analysis {
	if weakBelow <= 0 {
		weakBelow = defaultWeakBelow
	}
	out := Analysis{WeakBelow: weakBelow, Sections: []SectionStat{}, Subjects: []SubjectAnalysis{}, Teachers: []TeacherStat{},
		Toppers: []Topper{}, Weak: []WeakStudent{}, CompareOptions: []CompareOption{}}
	stats, _ := resultStats(rs)
	out.Overview.ResultStats = stats

	// Overall: lowest, median, grades, buckets.
	pcts := []Score{}
	grades := []string{}
	out.Buckets = make([]Bucket, 10)
	for i := range out.Buckets {
		out.Buckets[i] = Bucket{From: i * 10, To: i*10 + 10}
	}
	for _, r := range rs {
		if !counted(r) {
			continue
		}
		pcts = append(pcts, r.Percentage)
		grades = append(grades, r.Grade)
		out.Buckets[min(int(r.Percentage)/1000, 9)].Students++
	}
	slices.Sort(pcts)
	if n := len(pcts); n > 0 {
		out.Overview.Lowest = pcts[0]
		if n%2 == 1 {
			out.Overview.Median = pcts[n/2]
		} else {
			out.Overview.Median = Score((int64(pcts[n/2-1]) + int64(pcts[n/2]) + 1) / 2)
		}
	}
	out.Grades = countGrades(order, grades)

	// Sections.
	type secKey struct{ class, section uuid.UUID }
	secs := map[secKey]*struct {
		st  SectionStat
		acc rateAccumulator
	}{}
	secOrder := []secKey{}
	for _, r := range rs {
		k := secKey{class: r.ClassID}
		if r.SectionID != nil {
			k.section = *r.SectionID
		}
		e, ok := secs[k]
		if !ok {
			e = &struct {
				st  SectionStat
				acc rateAccumulator
			}{st: SectionStat{ClassID: r.ClassID, ClassName: r.ClassName, SectionID: r.SectionID, SectionName: r.SectionName}}
			secs[k] = e
			secOrder = append(secOrder, k)
		}
		if counted(r) {
			e.acc.add(r.Percentage, r.Result == ResultPass)
		}
	}
	for _, k := range secOrder {
		e := secs[k]
		e.st.Students, e.st.Passed = e.acc.students, e.acc.passed
		e.st.PassRate, e.st.Average, e.st.Highest, e.st.Lowest = ratio(e.acc.passed, e.acc.students), e.acc.avg(), e.acc.hi, e.acc.lo
		out.Sections = append(out.Sections, e.st)
	}

	// Subjects and teachers.
	type subAcc struct {
		sa      SubjectAnalysis
		acc     rateAccumulator
		grades  []string
		toppers []Topper
		first   int
	}
	subs := map[uuid.UUID]*subAcc{}
	tchs := map[uuid.UUID]*TeacherStat{}
	tOrder := []uuid.UUID{}
	for _, r := range rs {
		if r.Result == ResultWithheld {
			continue
		}
		for _, sj := range r.Subjects {
			if !subjectCounted(sj) {
				continue
			}
			a, ok := subs[sj.SubjectID]
			if !ok {
				a = &subAcc{sa: SubjectAnalysis{SubjectID: sj.SubjectID, Name: sj.SubjectName}, first: len(subs)}
				subs[sj.SubjectID] = a
			}
			p := *sj.Percentage
			a.acc.add(p, sj.IsPass)
			if sj.Status == SubjectAbsent {
				a.sa.Absent++
			} else {
				a.grades = append(a.grades, sj.Grade)
				a.toppers = append(a.toppers, Topper{EnrollmentID: r.EnrollmentID, StudentID: r.StudentID, FullName: r.FullName,
					ClassName: r.ClassName, SectionName: r.SectionName, Percentage: p, Grade: sj.Grade})
			}
			// Teacher of the section × subject.
			var t teacherRef
			if r.SectionID != nil {
				t = teachers[[2]uuid.UUID{*r.SectionID, sj.SubjectID}]
			}
			ts, ok := tchs[t.ID]
			if !ok {
				ts = &TeacherStat{Name: t.Name, acc: &rateAccumulator{}, lineAcc: map[string]*lineAcc{}}
				if t.ID != uuid.Nil {
					id := t.ID
					ts.EmployeeID = &id
				} else {
					ts.Name = "No teacher assigned"
				}
				tchs[t.ID] = ts
				tOrder = append(tOrder, t.ID)
			}
			ts.acc.add(p, sj.IsPass)
			lk := r.ClassName + "\x00" + r.SectionName + "\x00" + sj.SubjectName
			la, ok := ts.lineAcc[lk]
			if !ok {
				la = &lineAcc{line: TeacherLine{ClassName: r.ClassName, SectionName: r.SectionName, SubjectName: sj.SubjectName}}
				ts.lineAcc[lk] = la
			}
			la.acc.add(p, sj.IsPass)
		}
	}
	for _, a := range subs {
		a.sa.Students, a.sa.Passed = a.acc.students, a.acc.passed
		a.sa.PassRate, a.sa.Average, a.sa.Highest, a.sa.Lowest = ratio(a.acc.passed, a.acc.students), a.acc.avg(), a.acc.hi, a.acc.lo
		a.sa.Grades = countGrades(order, a.grades)
		a.sa.Toppers = rankToppers(a.toppers, analysisSubjectToppers)
		out.Subjects = append(out.Subjects, a.sa)
	}
	slices.SortFunc(out.Subjects, func(a, b SubjectAnalysis) int { return strings.Compare(a.Name, b.Name) })
	for _, id := range tOrder {
		ts := tchs[id]
		ts.Students, ts.PassRate, ts.Average = ts.acc.students, ratio(ts.acc.passed, ts.acc.students), ts.acc.avg()
		ts.Lines = make([]TeacherLine, 0, len(ts.lineAcc))
		for _, la := range ts.lineAcc {
			la.line.Students, la.line.PassRate, la.line.Average = la.acc.students, ratio(la.acc.passed, la.acc.students), la.acc.avg()
			ts.Lines = append(ts.Lines, la.line)
		}
		slices.SortFunc(ts.Lines, func(a, b TeacherLine) int {
			return cmp.Or(strings.Compare(a.ClassName, b.ClassName), strings.Compare(a.SectionName, b.SectionName),
				strings.Compare(a.SubjectName, b.SubjectName))
		})
		out.Teachers = append(out.Teachers, *ts)
	}
	slices.SortFunc(out.Teachers, func(a, b TeacherStat) int {
		// Unassigned last; then by name.
		return cmp.Or(cmp.Compare(boolInt(a.EmployeeID == nil), boolInt(b.EmployeeID == nil)), strings.Compare(a.Name, b.Name))
	})

	// Toppers and weak students.
	all := []Topper{}
	for _, r := range rs {
		if counted(r) {
			id := r.ID
			all = append(all, Topper{EnrollmentID: r.EnrollmentID, StudentID: r.StudentID, FullName: r.FullName, ClassName: r.ClassName,
				SectionName: r.SectionName, Percentage: r.Percentage, Grade: r.Grade, ResultID: &id})
		}
	}
	out.Toppers = rankToppers(all, analysisToppers)
	weak := []WeakStudent{}
	for _, r := range rs {
		if !counted(r) || (r.Result == ResultPass && r.Percentage >= weakBelow) {
			continue
		}
		w := WeakStudent{ResultID: r.ID, EnrollmentID: r.EnrollmentID, StudentID: r.StudentID, FullName: r.FullName,
			AdmissionNo: r.AdmissionNo, RollNo: r.RollNo, ClassName: r.ClassName, SectionName: r.SectionName,
			Percentage: r.Percentage, Result: r.Result, FailedSubjects: []string{}, Attendance: r.AttendancePercent}
		for _, sj := range r.Subjects {
			if !sj.IsPass && sj.Status != SubjectExempt {
				w.FailedSubjects = append(w.FailedSubjects, sj.SubjectName)
			}
		}
		weak = append(weak, w)
	}
	slices.SortStableFunc(weak, func(a, b WeakStudent) int {
		return cmp.Or(cmp.Compare(a.Percentage, b.Percentage), strings.Compare(a.FullName, b.FullName))
	})
	out.WeakTotal = len(weak)
	out.Weak = weak[:min(len(weak), analysisWeakLimit)]
	return out
}

// rankToppers sorts by percentage (best first) with competition ranks and keeps everyone ranked within the top n
// (ties at the cut stay in).
func rankToppers(ts []Topper, n int) []Topper {
	slices.SortStableFunc(ts, func(a, b Topper) int {
		return cmp.Or(cmp.Compare(b.Percentage, a.Percentage), strings.Compare(a.FullName, b.FullName))
	})
	out := []Topper{}
	for i := range ts {
		if i > 0 && ts[i].Percentage == ts[i-1].Percentage {
			ts[i].Rank = ts[i-1].Rank
		} else {
			ts[i].Rank = i + 1
		}
		if ts[i].Rank > n {
			break
		}
		out = append(out, ts[i])
	}
	return out
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// compareResults compares this exam's results with an earlier exam's, matching students across years by student.
// When onlyMatched, the earlier exam's figures cover only students in this list (a section was picked).
func compareResults(cur, prev []StudentResult, onlyMatched bool) Comparison {
	byStudent := map[uuid.UUID]StudentResult{}
	for _, r := range prev {
		byStudent[r.StudentID] = r
	}
	inCur := map[uuid.UUID]bool{}
	for _, r := range cur {
		inCur[r.StudentID] = true
	}
	if onlyMatched {
		kept := prev[:0:0]
		for _, r := range prev {
			if inCur[r.StudentID] {
				kept = append(kept, r)
			}
		}
		prev = kept
	}
	c := Comparison{Subjects: []SubjectDelta{}, Risers: []Mover{}, Fallers: []Mover{}}
	var curSubs, prevSubs []SubjectStat
	c.Current, curSubs = resultStats(cur)
	c.Previous, prevSubs = resultStats(prev)
	idx := map[uuid.UUID]int{}
	for _, s := range curSubs {
		a, pr := s.Average, s.PassRate
		idx[s.SubjectID] = len(c.Subjects)
		c.Subjects = append(c.Subjects, SubjectDelta{SubjectID: s.SubjectID, Name: s.Name, Average: &a, PassRate: &pr})
	}
	for _, s := range prevSubs {
		a, pr := s.Average, s.PassRate
		if i, ok := idx[s.SubjectID]; ok {
			c.Subjects[i].PrevAverage, c.Subjects[i].PrevPassRate = &a, &pr
		} else {
			c.Subjects = append(c.Subjects, SubjectDelta{SubjectID: s.SubjectID, Name: s.Name, PrevAverage: &a, PrevPassRate: &pr})
		}
	}
	slices.SortFunc(c.Subjects, func(a, b SubjectDelta) int { return strings.Compare(a.Name, b.Name) })
	movers := []Mover{}
	for _, r := range cur {
		pr, ok := byStudent[r.StudentID]
		if !ok || !counted(r) || !counted(pr) {
			continue
		}
		c.Matched++
		m := Mover{StudentID: r.StudentID, FullName: r.FullName, ClassName: r.ClassName, SectionName: r.SectionName,
			Percentage: r.Percentage, PrevPercentage: pr.Percentage, Change: r.Percentage - pr.Percentage}
		switch {
		case m.Change > 0:
			c.Improved++
		case m.Change < 0:
			c.Declined++
		}
		movers = append(movers, m)
	}
	slices.SortStableFunc(movers, func(a, b Mover) int {
		return cmp.Or(cmp.Compare(b.Change, a.Change), strings.Compare(a.FullName, b.FullName))
	})
	for _, m := range movers {
		if m.Change > 0 && len(c.Risers) < analysisMovers {
			c.Risers = append(c.Risers, m)
		}
	}
	for i := len(movers) - 1; i >= 0; i-- {
		if movers[i].Change < 0 && len(c.Fallers) < analysisMovers {
			c.Fallers = append(c.Fallers, movers[i])
		}
	}
	return c
}
