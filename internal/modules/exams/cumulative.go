package exams

import (
	"bytes"
	"context"
	_ "embed"
	"html/template"
	"net/http"
	"slices"
	"sort"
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

// Cumulative results and transcripts (E10, D103). A combined result (aggregation) is a term result, a year (final)
// result or other. A year's figure comes from the first group that has published results: the year result (latest),
// else the mean of the term results, else the mean of the other combined results, else the mean of the exams.
// Cumulative percentage and CGPA are the mean of the year figures so far, each year weighted equally. Only published
// results count. A GPA exists only where the results carry one (GPA grading scales).

const (
	KindTerm  = "term"
	KindYear  = "year"
	KindOther = "other"
	kindExam  = "exam"
)

var aggKinds = []string{KindTerm, KindYear, KindOther}

var errStudent = apperr.NotFound("Student")

// TranscriptResult is one published result on a transcript.
type TranscriptResult struct {
	ID          uuid.UUID  `json:"id"`
	Title       string     `json:"title"`
	Kind        string     `json:"kind"` // term | year | other | exam
	Percentage  Score      `json:"percentage"`
	GPA         *Score     `json:"gpa"`
	Grade       string     `json:"grade"`
	Result      string     `json:"result"`
	SectionRank *int32     `json:"section_rank"`
	Obtained    Score      `json:"total_obtained"`
	Max         Score      `json:"total_max"`
	PublishedAt *time.Time `json:"published_at"`
}

// TranscriptYear is one academic year on a transcript with its figure and the running cumulative figures.
type TranscriptYear struct {
	YearID      uuid.UUID          `json:"year_id"`
	YearName    string             `json:"year_name"`
	ClassName   string             `json:"class_name"`
	SectionName string             `json:"section_name"`
	Results     []TranscriptResult `json:"results"`
	// Basis says which results make the year's figure: year | term | other | exam.
	Basis      string `json:"basis"`
	Percentage *Score `json:"percentage"`
	GPA        *Score `json:"gpa"`
	// Outcome is the year result's pass/fail/... when a year result decides the year; "" otherwise.
	Outcome              string          `json:"outcome"`
	CumulativePercentage *Score          `json:"cumulative_percentage"`
	CGPA                 *Score          `json:"cgpa"`
	SubjectsFrom         string          `json:"subjects_from"`
	Subjects             []ResultSubject `json:"subjects"`
	headline             uuid.UUID
}

// TranscriptStudent is the transcript's header.
type TranscriptStudent struct {
	ID            uuid.UUID `json:"id"`
	FullName      string    `json:"full_name"`
	AdmissionNo   string    `json:"admission_no"`
	DOB           string    `json:"dob"`
	Gender        string    `json:"gender"`
	AdmissionDate string    `json:"admission_date"`
	Status        string    `json:"status"`
	BranchName    string    `json:"branch_name"`
	ClassName     string    `json:"class_name"`
	SectionName   string    `json:"section_name"`
	RollNo        string    `json:"roll_no"`
}

// Transcript is a student's results across years with year figures and CGPA.
type Transcript struct {
	School               string            `json:"school"`
	Student              TranscriptStudent `json:"student"`
	Years                []TranscriptYear  `json:"years"`
	CumulativePercentage *Score            `json:"cumulative_percentage"`
	CGPA                 *Score            `json:"cgpa"`
	IssuedOn             string            `json:"issued_on"`
}

// CumulativeRow is one student of a section with their year figures and cumulative standing.
type CumulativeRow struct {
	StudentID            uuid.UUID        `json:"student_id"`
	FullName             string           `json:"full_name"`
	AdmissionNo          string           `json:"admission_no"`
	RollNo               string           `json:"roll_no"`
	Years                []CumulativeYear `json:"years"`
	CumulativePercentage *Score           `json:"cumulative_percentage"`
	CGPA                 *Score           `json:"cgpa"`
	Rank                 *int32           `json:"rank"`
}

// CumulativeYear is a year's figure in the section list.
type CumulativeYear struct {
	YearName   string `json:"year_name"`
	Basis      string `json:"basis"`
	Percentage *Score `json:"percentage"`
	GPA        *Score `json:"gpa"`
}

// CumulativeList is a section's cumulative standings.
type CumulativeList struct {
	SectionID   uuid.UUID       `json:"section_id"`
	SectionName string          `json:"section_name"`
	ClassName   string          `json:"class_name"`
	YearName    string          `json:"year_name"`
	YearNames   []string        `json:"year_names"` // columns, oldest first
	HasGPA      bool            `json:"has_gpa"`
	Rows        []CumulativeRow `json:"rows"`
}

// ── Pure calculation ────────────────────────────────────────────────────

// cumRow is a published result as the calculation needs it.
type cumRow struct {
	ID          uuid.UUID
	YearID      uuid.UUID
	YearName    string
	ClassName   string
	SectionName string
	Result      TranscriptResult
}

// meanScore is the mean of scores in hundredths, rounded half up; nil when there are none.
func meanScore(vs []Score) *Score {
	if len(vs) == 0 {
		return nil
	}
	var sum int64
	for _, v := range vs {
		sum += int64(v)
	}
	n := int64(len(vs))
	m := Score((2*sum + n) / (2 * n))
	if sum < 0 {
		m = Score(-((-2*sum + n) / (2 * n)))
	}
	return &m
}

// cumulate groups published results (oldest first) into years and works out the year and running figures.
func cumulate(rows []cumRow) ([]TranscriptYear, *Score, *Score) {
	var years []TranscriptYear
	idx := map[uuid.UUID]int{}
	for _, r := range rows {
		i, ok := idx[r.YearID]
		if !ok {
			i = len(years)
			idx[r.YearID] = i
			years = append(years, TranscriptYear{YearID: r.YearID, YearName: r.YearName, Results: []TranscriptResult{}})
		}
		y := &years[i]
		// The class and section of the latest result of the year (a mid-year section change shows the later one).
		y.ClassName, y.SectionName = r.ClassName, r.SectionName
		y.Results = append(y.Results, r.Result)
	}
	var pcts, gpas []Score
	allGPA := true // a CGPA only while every year so far has a GPA
	for i := range years {
		y := &years[i]
		var basis []TranscriptResult
		for _, k := range []string{KindYear, KindTerm, KindOther, kindExam} {
			for _, r := range y.Results {
				if r.Kind == k {
					basis = append(basis, r)
				}
			}
			if len(basis) > 0 {
				y.Basis = k
				break
			}
		}
		if y.Basis == KindYear { // the latest year result decides
			basis = basis[len(basis)-1:]
			y.Outcome = basis[0].Result
		}
		var bp, bg []Score
		for _, r := range basis {
			bp = append(bp, r.Percentage)
			if r.GPA != nil {
				bg = append(bg, *r.GPA)
			}
		}
		y.Percentage = meanScore(bp)
		if len(bg) == len(basis) { // a GPA only when every deciding result has one
			y.GPA = meanScore(bg)
		}
		y.headline = basis[len(basis)-1].ID
		y.SubjectsFrom = basis[len(basis)-1].Title
		if y.Percentage != nil {
			pcts = append(pcts, *y.Percentage)
		}
		if y.GPA != nil {
			gpas = append(gpas, *y.GPA)
		} else if y.Percentage != nil {
			allGPA = false
		}
		y.CumulativePercentage = meanScore(pcts)
		if allGPA {
			y.CGPA = meanScore(gpas)
		}
	}
	if len(years) == 0 {
		return []TranscriptYear{}, nil, nil
	}
	last := years[len(years)-1]
	return years, last.CumulativePercentage, last.CGPA
}

// rankCumulative ranks rows by CGPA (when any row has one), then cumulative percentage; ties share a rank and rows
// without figures get no rank.
func rankCumulative(rows []CumulativeRow) {
	byGPA := slices.ContainsFunc(rows, func(r CumulativeRow) bool { return r.CGPA != nil })
	key := func(r CumulativeRow) (int64, int64, bool) {
		g, p := int64(-1), int64(-1)
		if r.CGPA != nil {
			g = int64(*r.CGPA)
		}
		if r.CumulativePercentage != nil {
			p = int64(*r.CumulativePercentage)
		}
		if byGPA {
			return g, p, r.CGPA != nil
		}
		return p, 0, r.CumulativePercentage != nil
	}
	order := make([]int, len(rows))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		ga, pa, oka := key(rows[order[a]])
		gb, pb, okb := key(rows[order[b]])
		if oka != okb {
			return oka
		}
		if ga != gb {
			return ga > gb
		}
		return pa > pb
	})
	var rank int32
	var prevG, prevP int64
	for n, i := range order {
		g, p, ok := key(rows[i])
		if !ok {
			continue
		}
		if n == 0 || g != prevG || p != prevP {
			rank = int32(n + 1)
		}
		prevG, prevP = g, p
		r := rank
		rows[i].Rank = &r
	}
	sorted := make([]CumulativeRow, len(rows))
	for n, i := range order {
		sorted[n] = rows[i]
	}
	copy(rows, sorted)
}

// ── Service ─────────────────────────────────────────────────────────────

func cumRows(rs []sqlc.TrResultsRow) map[uuid.UUID][]cumRow {
	out := map[uuid.UUID][]cumRow{}
	for _, r := range rs {
		rank := optRank(r.SectionRank)
		out[r.StudentID] = append(out[r.StudentID], cumRow{ID: r.ID, YearID: r.YearID, YearName: r.YearName,
			ClassName: r.ClassName, SectionName: r.SectionName, Result: TranscriptResult{ID: r.ID, Title: r.Title,
				Kind: r.Kind, Percentage: Score(r.PctX100), GPA: optScore(r.GpaX100), Grade: r.Grade, Result: r.Result,
				SectionRank: rank, Obtained: Score(r.ObtainedX100), Max: Score(r.MaxX100), PublishedAt: r.PublishedAt}})
	}
	return out
}

func (s *Service) transcript(ctx context.Context, q *sqlc.Queries, p *auth.Principal, studentID uuid.UUID, staff bool) (Transcript, error) {
	var out Transcript
	st, err := q.TrStudent(ctx, sqlc.TrStudentParams{TenantID: p.TenantID, ID: studentID})
	if database.IsNoRows(err) || (err == nil && staff && !p.CanAccessBranch(st.BranchID)) {
		return out, errStudent
	}
	if err != nil {
		return out, err
	}
	school, err := q.TrSchool(ctx, p.TenantID)
	if err != nil {
		return out, err
	}
	rs, err := q.TrResults(ctx, sqlc.TrResultsParams{TenantID: p.TenantID, StudentIds: []uuid.UUID{studentID}})
	if err != nil {
		return out, err
	}
	years, pct, gpa := cumulate(cumRows(rs)[studentID])
	var heads []uuid.UUID
	for _, y := range years {
		heads = append(heads, y.headline)
	}
	subs, err := q.ResSubjects(ctx, sqlc.ResSubjectsParams{TenantID: p.TenantID, ResultIds: heads})
	if err != nil {
		return out, err
	}
	for i := range years {
		years[i].Subjects = []ResultSubject{}
		for _, sj := range subs {
			if sj.ResultID == years[i].headline {
				years[i].Subjects = append(years[i].Subjects, resultSubject(sj))
			}
		}
	}
	today, _ := s.today(ctx, q, p.TenantID)
	out = Transcript{School: school.Name, Years: years, CumulativePercentage: pct, CGPA: gpa,
		IssuedOn: today.Format(time.DateOnly), Student: TranscriptStudent{ID: st.ID, FullName: st.FullName,
			AdmissionNo: st.AdmissionNo, DOB: st.Dob, Gender: st.Gender, AdmissionDate: st.AdmissionDate, Status: st.Status,
			BranchName: st.BranchName, ClassName: st.ClassName, SectionName: st.SectionName, RollNo: st.RollNo}}
	return out, nil
}

// StudentTranscript is a student's transcript for staff who may view results.
func (s *Service) StudentTranscript(ctx context.Context, p *auth.Principal, studentID uuid.UUID) (Transcript, error) {
	var out Transcript
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = s.transcript(ctx, q, p, studentID, true)
		return err
	})
	return out, err
}

// MyTranscript is a child's transcript for a guardian.
func (s *Service) MyTranscript(ctx context.Context, p *auth.Principal, studentID uuid.UUID) (Transcript, error) {
	var out Transcript
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		ok, err := q.ResGuardianOf(ctx, sqlc.ResGuardianOfParams{TenantID: p.TenantID, StudentID: studentID, UserID: &p.UserID})
		if err != nil {
			return err
		}
		if !ok {
			return errStudent
		}
		out, err = s.transcript(ctx, q, p, studentID, false)
		return err
	})
	return out, err
}

//go:embed transcript.html
var transcriptHTML string

var transcriptTmpl = template.Must(template.New("transcript").Funcs(template.FuncMap{
	"score": func(v *Score) string {
		if v == nil {
			return "—"
		}
		return v.String()
	},
	"kindLabel": func(k string) string {
		return map[string]string{KindTerm: "Term", KindYear: "Year", KindOther: "Combined", kindExam: "Exam"}[k]
	},
	"basisLabel": func(k string) string {
		return map[string]string{KindTerm: "mean of term results", KindYear: "year result", KindOther: "mean of combined results",
			kindExam: "mean of exams"}[k]
	},
	"outcome": func(o string) string { return outcomeLabel[o] },
}).Parse(transcriptHTML))

// RenderTranscript renders a transcript to HTML.
func RenderTranscript(t Transcript) ([]byte, error) {
	var b bytes.Buffer
	err := transcriptTmpl.Execute(&b, t)
	return b.Bytes(), err
}

func (s *Service) transcriptPDF(ctx context.Context, t Transcript) ([]byte, string, error) {
	html, err := RenderTranscript(t)
	if err != nil {
		return nil, "", err
	}
	b, err := s.htmlToPDF(ctx, html)
	return b, fileName("Transcript", t.Student.FullName), err
}

// SectionCumulative lists a section's students with their year figures and cumulative standing, ranked.
func (s *Service) SectionCumulative(ctx context.Context, p *auth.Principal, sectionID uuid.UUID) (CumulativeList, error) {
	var out CumulativeList
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		sec, err := q.TrSection(ctx, sqlc.TrSectionParams{TenantID: p.TenantID, ID: sectionID})
		if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(sec.BranchID)) {
			return errSection
		}
		if err != nil {
			return err
		}
		sts, err := q.TrSectionStudents(ctx, sqlc.TrSectionStudentsParams{TenantID: p.TenantID, SectionID: &sectionID})
		if err != nil {
			return err
		}
		ids := make([]uuid.UUID, len(sts))
		for i, st := range sts {
			ids[i] = st.ID
		}
		rs, err := q.TrResults(ctx, sqlc.TrResultsParams{TenantID: p.TenantID, StudentIds: ids})
		if err != nil {
			return err
		}
		by := cumRows(rs)
		out = CumulativeList{SectionID: sectionID, SectionName: sec.Name, ClassName: sec.ClassName, YearName: sec.YearName,
			YearNames: []string{}, Rows: make([]CumulativeRow, 0, len(sts))}
		type yr struct {
			name  string
			start time.Time
		}
		seen := map[string]yr{}
		for _, r := range rs {
			if _, ok := seen[r.YearName]; !ok {
				seen[r.YearName] = yr{r.YearName, r.YearStart.Time}
			}
		}
		ys := make([]yr, 0, len(seen))
		for _, y := range seen {
			ys = append(ys, y)
		}
		sort.Slice(ys, func(a, b int) bool { return ys[a].start.Before(ys[b].start) })
		for _, y := range ys {
			out.YearNames = append(out.YearNames, y.name)
		}
		for _, st := range sts {
			years, pct, gpa := cumulate(by[st.ID])
			row := CumulativeRow{StudentID: st.ID, FullName: st.FullName, AdmissionNo: st.AdmissionNo, RollNo: st.RollNo,
				Years: make([]CumulativeYear, 0, len(years)), CumulativePercentage: pct, CGPA: gpa}
			for _, y := range years {
				row.Years = append(row.Years, CumulativeYear{YearName: y.YearName, Basis: y.Basis, Percentage: y.Percentage, GPA: y.GPA})
			}
			if gpa != nil {
				out.HasGPA = true
			}
			out.Rows = append(out.Rows, row)
		}
		rankCumulative(out.Rows)
		return nil
	})
	return out, err
}

// SetAggregationKind marks a combined result as a term, year or other result (any status: it only changes how
// cumulative figures are worked out).
func (s *Service) SetAggregationKind(ctx context.Context, p *auth.Principal, id uuid.UUID, kind string, m audit.Meta) (Aggregation, error) {
	var out Aggregation
	if !slices.Contains(aggKinds, kind) {
		return out, apperr.Validation([]apperr.FieldError{fe("kind", "oneof", "Choose term, year or other.")})
	}
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		a, err := s.aggregation(ctx, q, p, id)
		if err != nil {
			return err
		}
		if a.YearStatus == "closed" {
			return errYearClosed
		}
		if err := q.TrSetKind(ctx, sqlc.TrSetKindParams{Kind: kind, UserID: &p.UserID, TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, p, "exams.aggregation.kind", "result_aggregation", id, &a.BranchID,
			map[string]any{"kind": a.Kind}, map[string]any{"kind": kind}, m); err != nil {
			return err
		}
		a.Kind = kind
		out = aggregationOf(a)
		return nil
	})
	return out, err
}

// ── Handlers ────────────────────────────────────────────────────────────

func (h *handler) studentTranscript(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Student")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.StudentTranscript(r.Context(), auth.MustPrincipal(r.Context()), id)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) studentTranscriptPDF(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Student")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	t, err := h.svc.StudentTranscript(r.Context(), auth.MustPrincipal(r.Context()), id)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	b, name, err := h.svc.transcriptPDF(r.Context(), t)
	sendPDF(w, r, b, name, err)
}

func (h *handler) myTranscript(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Student")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.MyTranscript(r.Context(), auth.MustPrincipal(r.Context()), id)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) myTranscriptPDF(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Student")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	t, err := h.svc.MyTranscript(r.Context(), auth.MustPrincipal(r.Context()), id)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	b, name, err := h.svc.transcriptPDF(r.Context(), t)
	sendPDF(w, r, b, name, err)
}

func (h *handler) sectionCumulative(w http.ResponseWriter, r *http.Request) {
	id, err := queryUUID(r, "section_id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.SectionCumulative(r.Context(), auth.MustPrincipal(r.Context()), id)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) setAggregationKind(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Combined result")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in struct {
		Kind string `json:"kind"`
	}
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.SetAggregationKind(r.Context(), auth.MustPrincipal(r.Context()), id, in.Kind, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}
