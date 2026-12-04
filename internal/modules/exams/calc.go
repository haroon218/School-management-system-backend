package exams

import (
	"cmp"
	"slices"

	"github.com/google/uuid"
)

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
}

type calcSubjectOut struct {
	calcSubject
	Percentage *Score
	GradeOut   string
	Point      *Score
	IsPass     bool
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
	SectionRank  int // 0 = unranked
	ClassRank    int
	Subjects     []calcSubjectOut
}

// computeResults applies D036: marks subjects add up to the total (exempt ones drop out; absent ones count 0 and
// fail); grade-only subjects are reported but never change the total or the outcome. A missing mark withholds the
// result. Failing up to compartmentMax subjects gives a compartment, more a fail. Non-withheld results are ranked
// by percentage within section and class; equal percentages share a rank (1, 2, 2, 4).
func computeResults(students []calcStudent, bands []Band, gpa bool, compartmentMax int) []calcResult {
	out := make([]calcResult, len(students))
	for i, st := range students {
		r := calcResult{EnrollmentID: st.EnrollmentID, ClassID: st.ClassID, SectionID: st.SectionID,
			Subjects: make([]calcSubjectOut, len(st.Subjects))}
		missing := st.Withheld
		var points, counted int64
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
				// grade-only subjects never fail a result (o.IsPass stays true)
			default:
				got := sj.Obtained
				if sj.Status == SubjectAbsent {
					got = 0
				}
				o.Obtained = got
				pc := pct(got, sj.Max)
				o.Percentage = &pc
				if b, ok := gradeFor(bands, pc); ok {
					o.GradeOut, o.Point = b.Grade, b.GradePoint
				}
				o.IsPass = sj.Status == SubjectSat && got >= sj.Pass
				if !o.IsPass {
					r.Failed++
				}
				r.Obtained += got
				r.Max += sj.Max
				if o.Point != nil {
					points += int64(*o.Point)
				}
				counted++
			}
			r.Subjects[k] = o
		}
		switch {
		case st.Overall != nil:
			r.Percentage = *st.Overall
			r.Obtained, r.Max = *st.Overall, 10000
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
			r.Result = ResultWithheld
		case r.Failed == 0:
			r.Result = ResultPass
		case r.Failed <= compartmentMax:
			r.Result = ResultCompartment
		default:
			r.Result = ResultFail
		}
		out[i] = r
	}
	rank(out, func(r calcResult) uuid.UUID { return r.SectionID }, func(r *calcResult, n int) { r.SectionRank = n })
	rank(out, func(r calcResult) uuid.UUID { return r.ClassID }, func(r *calcResult, n int) { r.ClassRank = n })
	return out
}

func rankable(r calcResult) bool { return r.Result != ResultWithheld && r.Max > 0 }

// rank gives standard competition ranks by percentage within each group.
func rank(rs []calcResult, key func(calcResult) uuid.UUID, set func(*calcResult, int)) {
	groups := map[uuid.UUID][]int{}
	for i, r := range rs {
		if rankable(r) && key(r) != uuid.Nil {
			groups[key(r)] = append(groups[key(r)], i)
		}
	}
	for _, idx := range groups {
		slices.SortFunc(idx, func(a, b int) int { return cmp.Compare(rs[b].Percentage, rs[a].Percentage) })
		pos := 0
		for n, i := range idx {
			if n == 0 || rs[idx[n-1]].Percentage != rs[i].Percentage {
				pos = n + 1
			}
			set(&rs[i], pos)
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
