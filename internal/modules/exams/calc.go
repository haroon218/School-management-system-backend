package exams

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// Rules decide a student's result (E1, D094). The zero value plus SupplementaryMax reproduces the rules before
// E1: each paper's pass marks, every subject counts, no aggregate minimum, no grace, competition ranks.
type Rules struct {
	SetID        uuid.UUID // uuid.Nil = built-in defaults
	PassMode     string    // paper | percent
	PassPercent  Score     // hundredths of a percent (3300 = 33 %)
	PassSubjects map[uuid.UUID]bool
	// AggregateMin: an overall percentage below it fails a student who passed every subject.
	AggregateMin     *Score
	SupplementaryMax int
	GraceMaxPercent  Score // of a subject's maximum; 0 = no grace
	GraceMaxSubjects int
	MedicalExempt    bool
	RoundMarks       string // none | nearest | up
	RankDense        bool
	RankPassedOnly   bool
}

// counts reports whether failing the subject affects the result.
func (r *Rules) counts(subject uuid.UUID) bool {
	return r.PassSubjects == nil || r.PassSubjects[subject]
}

// passMark is the marks needed to pass a subject.
func (r *Rules) passMark(sj calcSubject) Score {
	if r.PassMode != "percent" && sj.Pass > 0 {
		return sj.Pass
	}
	// ceil to the hundredth: 33 % of 45 = 14.85 marks
	return Score((int64(sj.Max)*int64(r.PassPercent) + 9999) / 10000)
}

// round applies the marks rounding (to whole marks; scores are hundredths).
func (r *Rules) round(v Score) Score {
	switch r.RoundMarks {
	case "nearest":
		return (v + 50) / 100 * 100
	case "up":
		return (v + 99) / 100 * 100
	}
	return v
}

// Result outcomes (results.result).
const (
	ResultPass        = "pass"
	ResultFail        = "fail"
	ResultCompartment = "compartment"
	ResultWithheld    = "withheld"
)

// Subject statuses on a result (result_subjects.status).
const (
	SubjectSat     = "sat"
	SubjectAbsent  = "absent"
	SubjectExempt  = "exempt"
	SubjectMissing = "missing"
)

// calcSubject is one subject of one student going into a computation. Marks are hundredths; for a weighted
// aggregation Obtained, Max and Pass are already weighted percentages (Max = 100 %).
type calcSubject struct {
	SubjectID uuid.UUID
	Mode      string // marks | grade
	Status    string // sat | absent | exempt | missing
	Obtained  Score
	Max       Score
	Pass      Score
	Grade     string // grade-only subjects
	// Medical: absent for medical reasons (the rules may excuse it).
	Medical bool
	// Name is used in the outcome note.
	Name string
}

type calcStudent struct {
	EnrollmentID uuid.UUID
	ClassID      uuid.UUID
	SectionID    uuid.UUID // uuid.Nil = no section
	Subjects     []calcSubject
	// Overall, when set, is the weighted overall percentage of an aggregation; else it's total/max.
	Overall *Score
	// Withheld forces a withheld result (a component result missing or withheld).
	Withheld bool
	// Rules decide the outcome; nil = built-in defaults with no supplementary.
	Rules *Rules
}

type calcSubjectOut struct {
	calcSubject
	Percentage *Score
	GradeOut   string
	Point      *Score
	IsPass     bool
	Grace      Score
}

type calcResult struct {
	EnrollmentID uuid.UUID
	ClassID      uuid.UUID
	SectionID    uuid.UUID
	Obtained     Score
	Max          Score
	Percentage   Score
	Grade        string
	GPA          *Score
	Result       string
	Failed       int
	Grace        Score
	Note         string
	RuleSetID    uuid.UUID
	SectionRank  int // 0 = unranked
	ClassRank    int
	Subjects     []calcSubjectOut
}

// computeResults applies D036 under each student's Rules (D094): marks subjects add up to the total (exempt ones
// drop out; absent ones count 0 and fail unless a medical absence is excused); grade-only subjects are reported but
// never change the total or the outcome. Grace lifts the subjects closest to passing, within the caps. A missing
// mark withholds the result. Failing up to SupplementaryMax counting subjects gives a supplementary (compartment)
// result, more a fail; passing every subject below the aggregate minimum fails. Results are ranked by percentage
// within section and class.
func computeResults(students []calcStudent, bands []Band, gpa bool) []calcResult {
	out := make([]calcResult, len(students))
	defaults := &Rules{}
	for i, st := range students {
		rules := st.Rules
		if rules == nil {
			rules = defaults
		}
		r := calcResult{EnrollmentID: st.EnrollmentID, ClassID: st.ClassID, SectionID: st.SectionID,
			RuleSetID: rules.SetID, Subjects: make([]calcSubjectOut, len(st.Subjects))}
		missing := st.Withheld
		// first pass: statuses, rounded marks and pass/fail per subject
		var near []int // failing, sat, counting subjects (grace candidates)
		for k, sj := range st.Subjects {
			o := calcSubjectOut{calcSubject: sj, IsPass: true}
			switch {
			case sj.Status == SubjectMissing:
				missing = true
			case sj.Status == SubjectExempt:
			case sj.Mode == "grade":
				o.GradeOut = sj.Grade
				if b, ok := bandByGrade(bands, sj.Grade); ok {
					o.Point = b.GradePoint
				}
			case sj.Status == SubjectAbsent && sj.Medical && rules.MedicalExempt:
				o.Status = SubjectExempt
			default:
				got := Score(0)
				if sj.Status == SubjectSat {
					got = rules.round(sj.Obtained)
				}
				o.Obtained = got
				need := rules.passMark(sj)
				o.Pass = need
				o.IsPass = sj.Status == SubjectSat && got >= need
				if !o.IsPass && sj.Status == SubjectSat && rules.counts(sj.SubjectID) {
					near = append(near, k)
				}
			}
			r.Subjects[k] = o
		}
		// grace: smallest shortfalls first, each within the per-subject cap
		if rules.GraceMaxPercent > 0 && len(near) > 0 {
			slices.SortStableFunc(near, func(a, b int) int {
				sa, sb := r.Subjects[a], r.Subjects[b]
				return cmp.Compare(sa.Pass-sa.Obtained, sb.Pass-sb.Obtained)
			})
			given := 0
			var names []string
			for _, k := range near {
				o := &r.Subjects[k]
				short := o.Pass - o.Obtained
				limit := Score((int64(o.Max)*int64(rules.GraceMaxPercent) + 9999) / 10000)
				if given >= max(rules.GraceMaxSubjects, 1) || short > limit {
					continue
				}
				o.Grace, o.Obtained, o.IsPass = short, o.Pass, true
				r.Grace += short
				given++
				names = append(names, fmt.Sprintf("%s %s in %s", fmtScore(short), plural(short, "mark"), nameOr(o.Name)))
			}
			if len(names) > 0 {
				r.Note = "Grace: " + strings.Join(names, ", ") + "."
			}
		}
		// totals, grades and points
		var points, counted int64
		for k := range r.Subjects {
			o := &r.Subjects[k]
			if o.Status == SubjectMissing || o.Status == SubjectExempt || o.Mode == "grade" {
				continue
			}
			pc := pct(o.Obtained, o.Max)
			o.Percentage = &pc
			if b, ok := gradeFor(bands, pc); ok {
				o.GradeOut, o.Point = b.Grade, b.GradePoint
			}
			if !o.IsPass && rules.counts(o.SubjectID) {
				r.Failed++
			}
			r.Obtained += o.Obtained
			r.Max += o.Max
			if o.Point != nil {
				points += int64(*o.Point)
			}
			counted++
		}
		switch {
		case st.Overall != nil:
			r.Percentage = *st.Overall + pct(r.Grace, r.Max)
			r.Obtained, r.Max = r.Percentage, 10000
		case r.Max > 0:
			r.Percentage = pct(r.Obtained, r.Max)
		}
		if b, ok := gradeFor(bands, r.Percentage); ok && r.Max > 0 {
			r.Grade = b.Grade
		}
		if gpa && counted > 0 {
			g := Score((points*2 + counted) / (counted * 2)) // half up
			r.GPA = &g
		}
		switch {
		case missing:
			r.Result, r.Note = ResultWithheld, ""
		case r.Failed == 0 && rules.AggregateMin != nil && r.Max > 0 && r.Percentage < *rules.AggregateMin:
			r.Result = ResultFail
			r.Note = strings.TrimSpace(r.Note + fmt.Sprintf(" Overall %s%% is below the %s%% needed to pass.",
				fmtScore(r.Percentage), fmtScore(*rules.AggregateMin)))
		case r.Failed == 0:
			r.Result = ResultPass
		case r.Failed <= rules.SupplementaryMax:
			r.Result = ResultCompartment
		default:
			r.Result = ResultFail
		}
		out[i] = r
	}
	rank(out, func(r calcResult) uuid.UUID { return r.SectionID }, func(r *calcResult, n int) { r.SectionRank = n }, students)
	rank(out, func(r calcResult) uuid.UUID { return r.ClassID }, func(r *calcResult, n int) { r.ClassRank = n }, students)
	return out
}

func nameOr(n string) string {
	if n == "" {
		return "a subject"
	}
	return n
}

func plural(v Score, word string) string {
	if v == 100 {
		return word
	}
	return word + "s"
}

// fmtScore prints hundredths without trailing zeros: 250 → "2.5", 300 → "3".
func fmtScore(v Score) string {
	s := fmt.Sprintf("%d.%02d", v/100, v%100)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	return s
}

func rankable(r calcResult, rules *Rules) bool {
	if r.Result == ResultWithheld || r.Max <= 0 {
		return false
	}
	return rules == nil || !rules.RankPassedOnly || r.Result == ResultPass
}

// rank ranks by percentage within each group: competition (1, 2, 2, 4) or dense (1, 2, 2, 3) per the rules.
func rank(rs []calcResult, key func(calcResult) uuid.UUID, set func(*calcResult, int), in []calcStudent) {
	groups := map[uuid.UUID][]int{}
	for i, r := range rs {
		if rankable(r, in[i].Rules) && key(r) != uuid.Nil {
			groups[key(r)] = append(groups[key(r)], i)
		}
	}
	for _, idx := range groups {
		slices.SortFunc(idx, func(a, b int) int { return cmp.Compare(rs[b].Percentage, rs[a].Percentage) })
		dense := in[idx[0]].Rules != nil && in[idx[0]].Rules.RankDense
		pos, distinct := 0, 0
		for n, i := range idx {
			if n == 0 || rs[idx[n-1]].Percentage != rs[i].Percentage {
				pos = n + 1
				distinct++
			}
			if dense {
				set(&rs[i], distinct)
			} else {
				set(&rs[i], pos)
			}
		}
	}
}

func bandByGrade(bands []Band, g string) (Band, bool) {
	for _, b := range bands {
		if b.Grade == g {
			return b, true
		}
	}
	return Band{}, false
}

// weighted is Σ wᵢ·vᵢ / Σ wᵢ, rounded half up (weights and values in hundredths).
func weighted(vals, weights []Score) Score {
	var num, den int64
	for i, v := range vals {
		num += int64(v) * int64(weights[i])
		den += int64(weights[i])
	}
	if den == 0 {
		return 0
	}
	return Score((num*2 + den) / (den * 2))
}
