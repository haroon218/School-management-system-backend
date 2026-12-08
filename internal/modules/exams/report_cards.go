package exams

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/pdf"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Report cards, co-scholastic grades and promotion suggestions (2.4 part 2, D037).

const settingCoScholastic = "exams.co_scholastic"

var (
	errPDFOff      = apperr.Unavailable("pdf_unavailable", "PDF downloads aren't set up on this server.")
	errNoResults   = apperr.Conflict("no_results", "Compute the results first.")
	errCoNotYours  = apperr.ForbiddenCode("not_class_teacher", "Only the section's class teacher can grade co-scholastic areas.")
	errTerm        = apperr.NotFound("Term")
	errNotComputed = apperr.Conflict("not_computed", "Compute this result before suggesting promotions.")
)

// ── Co-scholastic grades ────────────────────────────────────────────────

type coConfig struct {
	Areas  []string `json:"areas"`
	Grades []string `json:"grades"`
}

func (s *Service) coConfig(ctx context.Context, q *sqlc.Queries, tenantID, branchID uuid.UUID) coConfig {
	def := coConfig{Areas: []string{"Discipline", "Punctuality", "Neatness", "Participation", "Sports"},
		Grades: []string{"A", "B", "C", "D", "E"}}
	raw, err := q.RcSetting(ctx, sqlc.RcSettingParams{TenantID: tenantID, Key: settingCoScholastic, BranchID: &branchID})
	if err != nil {
		return def
	}
	var c coConfig
	if json.Unmarshal(raw, &c) != nil || len(c.Grades) == 0 {
		return def
	}
	if c.Areas == nil {
		c.Areas = []string{}
	}
	return c
}

// CoStudent is one student's co-scholastic grades (area → grade).
type CoStudent struct {
	EnrollmentID uuid.UUID         `json:"enrollment_id"`
	FullName     string            `json:"full_name"`
	AdmissionNo  string            `json:"admission_no"`
	RollNo       string            `json:"roll_no"`
	Grades       map[string]string `json:"grades"`
}

// CoSheet is a section's co-scholastic grades for a term (or the year when term_id is null).
type CoSheet struct {
	SectionID   uuid.UUID   `json:"section_id"`
	SectionName string      `json:"section_name"`
	ClassName   string      `json:"class_name"`
	TermID      *uuid.UUID  `json:"term_id"`
	Areas       []string    `json:"areas"`
	Grades      []string    `json:"grades"`
	Editable    bool        `json:"editable"`
	Students    []CoStudent `json:"students"`
}

// CoRecord sets one student's grades; a blank grade clears that area.
type CoRecord struct {
	EnrollmentID uuid.UUID         `json:"enrollment_id"`
	Grades       map[string]string `json:"grades"`
}

func (s *Service) coSection(ctx context.Context, q *sqlc.Queries, p *auth.Principal, sectionID uuid.UUID, termID *uuid.UUID) (sqlc.RcSectionRow, error) {
	sec, err := q.RcSection(ctx, sqlc.RcSectionParams{TenantID: p.TenantID, ID: sectionID})
	if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(sec.BranchID)) {
		return sec, errSection
	}
	if err != nil {
		return sec, err
	}
	if termID != nil {
		if _, err := q.RcTermOf(ctx, sqlc.RcTermOfParams{TenantID: p.TenantID, ID: *termID, AcademicYearID: sec.AcademicYearID}); err != nil {
			if database.IsNoRows(err) {
				return sec, errTerm
			}
			return sec, err
		}
	}
	return sec, nil
}

func canGradeSection(p *auth.Principal, classTeacher uuid.UUID) bool {
	return p.Can(permResultsManage) || (p.Can(permResultsRemark) && classTeacher == p.UserID)
}

func termOrNil(t *uuid.UUID) uuid.UUID {
	if t == nil {
		return uuid.Nil
	}
	return *t
}

func (s *Service) coSheet(ctx context.Context, q *sqlc.Queries, p *auth.Principal, sec sqlc.RcSectionRow, termID *uuid.UUID) (CoSheet, error) {
	cfg := s.coConfig(ctx, q, p.TenantID, sec.BranchID)
	out := CoSheet{SectionID: sec.ID, SectionName: sec.Name, ClassName: sec.ClassName, TermID: termID, Areas: cfg.Areas,
		Grades: cfg.Grades, Editable: sec.YearStatus != "closed" && canGradeSection(p, sec.ClassTeacherUserID),
		Students: []CoStudent{}}
	rows, err := q.RcSectionStudents(ctx, sqlc.RcSectionStudentsParams{TenantID: p.TenantID, SectionID: &sec.ID})
	if err != nil {
		return out, err
	}
	ids := make([]uuid.UUID, len(rows))
	idx := map[uuid.UUID]int{}
	for i, r := range rows {
		ids[i] = r.EnrollmentID
		idx[r.EnrollmentID] = i
		out.Students = append(out.Students, CoStudent{EnrollmentID: r.EnrollmentID, FullName: r.FullName,
			AdmissionNo: r.AdmissionNo, RollNo: r.RollNo, Grades: map[string]string{}})
	}
	grades, err := q.RcCoGrades(ctx, sqlc.RcCoGradesParams{TenantID: p.TenantID, EnrollmentIds: ids, TermID: termOrNil(termID)})
	if err != nil {
		return out, err
	}
	for _, g := range grades {
		out.Students[idx[g.EnrollmentID]].Grades[g.Area] = g.Grade
	}
	return out, nil
}

// CoScholastic returns a section's co-scholastic grade sheet.
func (s *Service) CoScholastic(ctx context.Context, p *auth.Principal, sectionID uuid.UUID, termID *uuid.UUID) (CoSheet, error) {
	var out CoSheet
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		sec, err := s.coSection(ctx, q, p, sectionID, termID)
		if err != nil {
			return err
		}
		out, err = s.coSheet(ctx, q, p, sec, termID)
		return err
	})
	return out, err
}

// SaveCoScholastic replaces the grades of the given students (class teacher of the section, or a results manager).
func (s *Service) SaveCoScholastic(ctx context.Context, p *auth.Principal, sectionID uuid.UUID, termID *uuid.UUID, recs []CoRecord, m audit.Meta) (CoSheet, error) {
	var out CoSheet
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		sec, err := s.coSection(ctx, q, p, sectionID, termID)
		if err != nil {
			return err
		}
		if sec.YearStatus == "closed" {
			return errYearClosed
		}
		if !canGradeSection(p, sec.ClassTeacherUserID) {
			return errCoNotYours
		}
		cur, err := s.coSheet(ctx, q, p, sec, termID)
		if err != nil {
			return err
		}
		var errs []apperr.FieldError
		var del []uuid.UUID
		var ins sqlc.RcInsertCoGradesParams
		seen := map[uuid.UUID]bool{}
		for i, r := range recs {
			f := fmt.Sprintf("records[%d]", i)
			if seen[r.EnrollmentID] || !slices.ContainsFunc(cur.Students, func(c CoStudent) bool { return c.EnrollmentID == r.EnrollmentID }) {
				errs = append(errs, fe(f+".enrollment_id", "invalid", "Pick students of this section, once each."))
				continue
			}
			seen[r.EnrollmentID] = true
			del = append(del, r.EnrollmentID)
			for area, grade := range r.Grades {
				grade = strings.TrimSpace(grade)
				switch {
				case !slices.Contains(cur.Areas, area):
					errs = append(errs, fe(f+".grades", "unknown_area", fmt.Sprintf("%q isn't a co-scholastic area.", area)))
				case grade == "":
				case !slices.Contains(cur.Grades, grade):
					errs = append(errs, fe(f+".grades", "unknown_grade", fmt.Sprintf("Use one of %s.", strings.Join(cur.Grades, ", "))))
				default:
					ins.Ids = append(ins.Ids, newID())
					ins.EnrollmentIds = append(ins.EnrollmentIds, r.EnrollmentID)
					ins.Areas = append(ins.Areas, area)
					ins.Grades = append(ins.Grades, grade)
				}
			}
		}
		if errs != nil {
			return apperr.Validation(errs)
		}
		if err := q.RcDeleteCoGrades(ctx, sqlc.RcDeleteCoGradesParams{TenantID: p.TenantID, EnrollmentIds: del, TermID: termOrNil(termID)}); err != nil {
			return err
		}
		if len(ins.Ids) > 0 {
			ins.TenantID, ins.TermID, ins.UserID = p.TenantID, termOrNil(termID), &p.UserID
			if err := q.RcInsertCoGrades(ctx, ins); err != nil {
				return err
			}
		}
		if out, err = s.coSheet(ctx, q, p, sec, termID); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "exams.co_scholastic.update", "section", sectionID, &sec.BranchID, nil,
			map[string]any{"term_id": termID, "students": len(del)}, m)
	})
	return out, err
}

// ── Report cards ────────────────────────────────────────────────────────

// ReportSchool is the report card header.
type ReportSchool struct {
	Name          string `json:"name"`
	Motto         string `json:"motto"`
	Affiliation   string `json:"affiliation"`
	Branch        string `json:"branch"`
	Address       string `json:"address"`
	Phone         string `json:"phone"`
	Email         string `json:"email"`
	PrincipalName string `json:"principal_name"`
}

// ReportColumn is a component exam of an aggregation (a column of per-exam percentages).
type ReportColumn struct {
	ExamID uuid.UUID `json:"exam_id"`
	Name   string    `json:"name"`
	Weight Score     `json:"weight"`
}

// ReportCard is everything printed on one student's report card.
type ReportCard struct {
	School           ReportSchool           `json:"school"`
	Title            string                 `json:"title"`
	YearName         string                 `json:"academic_year_name"`
	TermName         string                 `json:"term_name"`
	Published        bool                   `json:"published"`
	DOB              *Date                  `json:"dob"`
	GuardianName     string                 `json:"guardian_name"`
	ClassTeacherName string                 `json:"class_teacher_name"`
	Result           StudentResult          `json:"result"`
	Columns          []ReportColumn         `json:"columns"`
	ComponentScores  map[uuid.UUID][]*Score `json:"component_scores"` // subject → percentage per column (null = not sat)
	CoScholastic     []CoGrade              `json:"co_scholastic"`
	Achievements     []CardAchievement      `json:"achievements"`
	// Layout is what the card prints (E7); IssuedOn is the date printed, else the publish date; GradeKey lists
	// the grading scale's bands for the grade key block.
	Layout   CardLayout    `json:"layout"`
	IssuedOn *Date         `json:"issued_on"`
	GradeKey []GradeKeyRow `json:"grade_key"`
}

// CardAchievement is an achievement printed on a report card (D069).
type CardAchievement struct {
	Title      string `json:"title"`
	Level      string `json:"level"`
	Position   string `json:"position"`
	AchievedOn Date   `json:"achieved_on"`
}

// LevelName reads an achievement level for print.
func (a CardAchievement) LevelName() string {
	return strings.ToUpper(a.Level[:1]) + strings.ReplaceAll(a.Level[1:], "_", "-")
}

// CoGrade is one co-scholastic area on a report card.
type CoGrade struct {
	Area  string `json:"area"`
	Grade string `json:"grade"`
}

func formatAddress(raw []byte) string {
	var a map[string]string
	if json.Unmarshal(raw, &a) != nil {
		return ""
	}
	var parts []string
	for _, k := range []string{"line1", "line2", "city", "state", "postal_code"} {
		if v := strings.TrimSpace(a[k]); v != "" {
			parts = append(parts, v)
		}
	}
	return strings.Join(parts, ", ")
}

// reportCards builds the cards of an exam or aggregation, narrowed to a section or one result.
func (s *Service) reportCards(ctx context.Context, q *sqlc.Queries, p *auth.Principal, examID, aggID, sectionID, resultID uuid.UUID) ([]ReportCard, error) {
	src, err := q.RcSourceInfo(ctx, sqlc.RcSourceInfoParams{TenantID: p.TenantID, ExamID: examID, AggregationID: aggID})
	if err != nil {
		return nil, err
	}
	rows, err := q.ResList(ctx, sqlc.ResListParams{TenantID: p.TenantID, ExamID: examID, AggregationID: aggID,
		SectionID: sectionID, ResultID: resultID})
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return []ReportCard{}, nil
	}
	h, err := q.RcHeader(ctx, sqlc.RcHeaderParams{TenantID: p.TenantID, BranchID: src.BranchID, AcademicYearID: src.AcademicYearID})
	if err != nil {
		return nil, err
	}
	school := ReportSchool{Name: h.SchoolName, Motto: h.Motto, Affiliation: h.Affiliation, Branch: h.BranchName,
		Address: formatAddress(h.Address), Phone: h.Phone, Email: h.Email, PrincipalName: h.PrincipalName}

	ids, ens := make([]uuid.UUID, len(rows)), make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i], ens[i] = r.ID, r.EnrollmentID
	}
	subs, err := q.ResSubjects(ctx, sqlc.ResSubjectsParams{TenantID: p.TenantID, ResultIds: ids})
	if err != nil {
		return nil, err
	}
	bySubject := map[uuid.UUID][]ResultSubject{}
	for _, sj := range subs {
		bySubject[sj.ResultID] = append(bySubject[sj.ResultID], resultSubject(sj))
	}
	studs, err := q.RcStudents(ctx, sqlc.RcStudentsParams{TenantID: p.TenantID, EnrollmentIds: ens})
	if err != nil {
		return nil, err
	}
	info := map[uuid.UUID]sqlc.RcStudentsRow{}
	for _, st := range studs {
		info[st.EnrollmentID] = st
	}
	// Co-scholastic grades: the exam's term, else the whole year.
	co, err := q.RcCoGrades(ctx, sqlc.RcCoGradesParams{TenantID: p.TenantID, EnrollmentIds: ens, TermID: src.TermID})
	if err != nil {
		return nil, err
	}
	coBy := map[uuid.UUID][]CoGrade{}
	for _, g := range co {
		coBy[g.EnrollmentID] = append(coBy[g.EnrollmentID], CoGrade{Area: g.Area, Grade: g.Grade})
	}
	achs, err := q.RcAchievements(ctx, sqlc.RcAchievementsParams{TenantID: p.TenantID, EnrollmentIds: ens})
	if err != nil {
		return nil, err
	}
	achBy := map[uuid.UUID][]CardAchievement{}
	for _, a := range achs {
		achBy[a.EnrollmentID] = append(achBy[a.EnrollmentID], CardAchievement{Title: a.Title, Level: a.Level,
			Position: a.Position, AchievedOn: Date{a.AchievedOn.Time}})
	}
	// Aggregations: a percentage column per component exam.
	var cols []ReportColumn
	scores := map[[2]uuid.UUID][]*Score{} // (enrollment, subject) → per column
	if aggID != uuid.Nil {
		comps := parseAggComponents(src.Components)
		examIDs := make([]uuid.UUID, len(comps))
		for i, c := range comps {
			examIDs[i] = c.ExamID
		}
		names, err := q.RcExamNames(ctx, sqlc.RcExamNamesParams{TenantID: p.TenantID, Ids: examIDs})
		if err != nil {
			return nil, err
		}
		pos := map[uuid.UUID]int{}
		for i, c := range comps {
			col := ReportColumn{ExamID: c.ExamID, Weight: c.Weight}
			for _, n := range names {
				if n.ID == c.ExamID {
					col.Name = n.Name
				}
			}
			cols = append(cols, col)
			pos[c.ExamID] = i
		}
		cs, err := q.RcComponentSubjects(ctx, sqlc.RcComponentSubjectsParams{TenantID: p.TenantID, ExamIds: examIDs, EnrollmentIds: ens})
		if err != nil {
			return nil, err
		}
		for _, c := range cs {
			k := [2]uuid.UUID{c.EnrollmentID, c.SubjectID}
			if scores[k] == nil {
				scores[k] = make([]*Score, len(comps))
			}
			scores[k][pos[c.ExamID]] = optScore(c.PctX100)
		}
	}
	if cols == nil {
		cols = []ReportColumn{}
	}
	classIDs := []uuid.UUID{}
	for _, r := range rows {
		if !slices.Contains(classIDs, r.ClassID) {
			classIDs = append(classIDs, r.ClassID)
		}
	}
	layouts, err := layoutsFor(ctx, q, p.TenantID, classIDs)
	if err != nil {
		return nil, err
	}
	bands, err := q.ExBands(ctx, sqlc.ExBandsParams{TenantID: p.TenantID, ScaleIds: []uuid.UUID{src.GradingScaleID}})
	if err != nil {
		return nil, err
	}
	key := make([]GradeKeyRow, len(bands))
	for i, b := range bands {
		key[i] = GradeKeyRow{Grade: b.Grade, Min: Score(b.MinX100), Max: Score(b.MaxX100), Remark: b.Remark}
	}
	var issued *Date
	if t, err := time.Parse(time.DateOnly, src.IssueDate); err == nil {
		issued = &Date{t}
	}
	out := make([]ReportCard, len(rows))
	for i, r := range rows {
		res := studentResult(r)
		if s := bySubject[r.ID]; s != nil {
			res.Subjects = s
		}
		st := info[r.EnrollmentID]
		card := ReportCard{School: school, Title: src.Name, YearName: h.YearName, TermName: src.TermName,
			Published: r.PublishedAt != nil, DOB: dateOf(st.Dob), GuardianName: st.GuardianName,
			ClassTeacherName: st.ClassTeacherName, Result: res, Columns: cols,
			ComponentScores: map[uuid.UUID][]*Score{}, CoScholastic: coBy[r.EnrollmentID], GradeKey: key,
			IssuedOn: issued}
		if l, ok := layouts[r.ClassID]; ok {
			card.Layout = l
		} else {
			card.Layout = BuiltinLayout()
		}
		if card.IssuedOn == nil && r.PublishedAt != nil {
			card.IssuedOn = &Date{*r.PublishedAt}
		}
		if card.Achievements = achBy[r.EnrollmentID]; card.Achievements == nil {
			card.Achievements = []CardAchievement{}
		}
		if card.CoScholastic == nil {
			card.CoScholastic = []CoGrade{}
		}
		if aggID != uuid.Nil {
			for _, sj := range res.Subjects {
				if sc := scores[[2]uuid.UUID{r.EnrollmentID, sj.SubjectID}]; sc != nil {
					card.ComponentScores[sj.SubjectID] = sc
				}
			}
		}
		out[i] = card
	}
	return out, nil
}

// ReportCard returns one result's report card data.
func (s *Service) ReportCard(ctx context.Context, p *auth.Principal, resultID uuid.UUID) (ReportCard, error) {
	var out ReportCard
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		src, err := s.resultSource(ctx, q, p, resultID)
		if err != nil {
			return err
		}
		cards, err := s.reportCards(ctx, q, p, src.ExamID, src.AggregationID, uuid.Nil, resultID)
		if err != nil {
			return err
		}
		if len(cards) == 0 {
			return errResult
		}
		out = cards[0]
		return nil
	})
	return out, err
}

// ReportCardPDF renders one result's report card.
func (s *Service) ReportCardPDF(ctx context.Context, p *auth.Principal, resultID uuid.UUID) ([]byte, string, error) {
	card, err := s.ReportCard(ctx, p, resultID)
	if err != nil {
		return nil, "", err
	}
	b, err := s.renderCards(ctx, []ReportCard{card})
	return b, fileName(card.Title, card.Result.FullName), err
}

// SectionReportCardsPDF renders the report cards of a section (one page each) for an exam or aggregation.
func (s *Service) SectionReportCardsPDF(ctx context.Context, p *auth.Principal, examID, aggID, sectionID uuid.UUID) ([]byte, string, error) {
	var cards []ReportCard
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if examID != uuid.Nil {
			if _, err := s.exam(ctx, q, p, examID); err != nil {
				return err
			}
		} else if _, err := s.aggregation(ctx, q, p, aggID); err != nil {
			return err
		}
		var err error
		cards, err = s.reportCards(ctx, q, p, examID, aggID, sectionID, uuid.Nil)
		return err
	})
	if err != nil {
		return nil, "", err
	}
	if len(cards) == 0 {
		return nil, "", errNoResults
	}
	r := cards[0].Result
	b, err := s.renderCards(ctx, cards)
	return b, fileName(cards[0].Title, r.ClassName+" "+r.SectionName), err
}

func fileName(parts ...string) string {
	name := strings.Join(parts, " - ")
	name = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`"\/:*?<>|`, r) {
			return '-'
		}
		return r
	}, name)
	return strings.TrimSpace(name) + ".pdf"
}

//go:embed report_card.html
var reportCardHTML string

var reportCardTmpl = template.Must(template.New("card").Funcs(template.FuncMap{
	"pct": func(s *Score) string {
		if s == nil {
			return "—"
		}
		return s.String() + "%"
	},
	"score": func(s *Score) string {
		if s == nil {
			return "—"
		}
		return s.String()
	},
	"val":     func(s Score) string { return s.String() },
	"ord":     ordinal,
	"title":   func(s string) string { return strings.ToUpper(s[:1]) + s[1:] },
	"colpct":  func(c ReportCard, sid uuid.UUID, i int) *Score { return colScore(c, sid, i) },
	"hasCols": func(c ReportCard) bool { return len(c.Columns) > 0 },
	"graph":   subjectGraph,
	"signer":  signatureName,
	"marks": func(subs []ResultSubject) []ResultSubject {
		return slices.DeleteFunc(slices.Clone(subs), func(s ResultSubject) bool { return s.Mode != "marks" })
	},
	"graded": func(subs []ResultSubject) []ResultSubject {
		return slices.DeleteFunc(slices.Clone(subs), func(s ResultSubject) bool { return s.Mode != "grade" })
	},
}).Parse(reportCardHTML))

func colScore(c ReportCard, sid uuid.UUID, i int) *Score {
	sc := c.ComponentScores[sid]
	if i < len(sc) {
		return sc[i]
	}
	return nil
}

func ordinal(n *int32) string {
	if n == nil {
		return "—"
	}
	v := *n
	suf := "th"
	if v%100 < 11 || v%100 > 13 {
		switch v % 10 {
		case 1:
			suf = "st"
		case 2:
			suf = "nd"
		case 3:
			suf = "rd"
		}
	}
	return fmt.Sprintf("%d%s", v, suf)
}

// RenderReportCards renders report cards as one HTML document (a page each); used for PDFs and previews.
func RenderReportCards(cards []ReportCard) ([]byte, error) {
	for i := range cards {
		if len(cards[i].Layout.Blocks) == 0 {
			cards[i].Layout = BuiltinLayout()
		}
	}
	var b bytes.Buffer
	err := reportCardTmpl.Execute(&b, cards)
	return b.Bytes(), err
}

func (s *Service) renderCards(ctx context.Context, cards []ReportCard) ([]byte, error) {
	html, err := RenderReportCards(cards)
	if err != nil {
		return nil, err
	}
	return s.htmlToPDF(ctx, html)
}

func (s *Service) htmlToPDF(ctx context.Context, html []byte) ([]byte, error) {
	r := s.pdf
	if r == nil {
		r = pdf.Disabled{}
	}
	out, err := r.HTML(ctx, html)
	if errors.Is(err, pdf.ErrDisabled) {
		return nil, errPDFOff
	}
	return out, err
}

// ── Promotion suggestions ───────────────────────────────────────────────

// PromotionSuggestion is what the year-end promotion wizard (M04) proposes for a student from a final result.
type PromotionSuggestion struct {
	EnrollmentID  uuid.UUID  `json:"enrollment_id"`
	StudentID     uuid.UUID  `json:"student_id"`
	FullName      string     `json:"full_name"`
	AdmissionNo   string     `json:"admission_no"`
	RollNo        string     `json:"roll_no"`
	ClassID       uuid.UUID  `json:"class_id"`
	ClassName     string     `json:"class_name"`
	SectionName   string     `json:"section_name"`
	Result        string     `json:"result"`
	Percentage    Score      `json:"percentage"`
	ClassRank     *int32     `json:"class_rank"`
	Suggestion    string     `json:"suggestion"` // promote | graduate | detain | review
	Reason        string     `json:"reason"`
	NextClassID   *uuid.UUID `json:"next_class_id"`
	NextClassName string     `json:"next_class_name"`
}

// suggest applies D037: pass → promote to the next class by order (graduate from the last); fail → detain;
// compartment and withheld → review (a supplementary exam or a missing mark decides).
func suggest(result string, next *sqlc.RcNextClassRow) (string, string) {
	switch result {
	case ResultPass:
		if next == nil {
			return "graduate", "Passed the final class."
		}
		return "promote", "Passed."
	case ResultFail:
		return "detain", "Failed."
	case ResultCompartment:
		return "review", "Compartment: promote after a supplementary exam, or detain."
	default:
		return "review", "Result withheld: a mark is missing."
	}
}

// Promotion suggests promote/detain/review per student from a computed aggregation (usually the annual result).
func (s *Service) Promotion(ctx context.Context, p *auth.Principal, aggID uuid.UUID) ([]PromotionSuggestion, error) {
	out := []PromotionSuggestion{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		a, err := s.aggregation(ctx, q, p, aggID)
		if err != nil {
			return err
		}
		if a.ComputedAt == nil || a.Status == "draft" {
			return errNotComputed
		}
		classes, err := q.RcNextClass(ctx, sqlc.RcNextClassParams{TenantID: p.TenantID, BranchID: a.BranchID})
		if err != nil {
			return err
		}
		rows, err := q.ResList(ctx, sqlc.ResListParams{TenantID: p.TenantID, AggregationID: aggID})
		if err != nil {
			return err
		}
		ens := make([]uuid.UUID, len(rows))
		for i, r := range rows {
			ens[i] = r.EnrollmentID
		}
		re, err := s.latestReexam(ctx, q, p.TenantID, ens)
		if err != nil {
			return err
		}
		for _, r := range rows {
			var next *sqlc.RcNextClassRow
			if i := slices.IndexFunc(classes, func(c sqlc.RcNextClassRow) bool { return c.ID == r.ClassID }); i >= 0 && i+1 < len(classes) {
				next = &classes[i+1]
			}
			sg, why := suggest(r.Result, next)
			// A later supplementary or improvement result decides (E5).
			if x, ok := re[r.EnrollmentID]; ok && (r.Result == ResultCompartment || r.Result == ResultFail || r.Result == ResultWithheld) {
				r.Result, r.PctX100 = x.Result, x.PctX100
				sg, why = suggest(x.Result, next)
				why = "After " + x.ExamName + ": " + why
			}
			ps := PromotionSuggestion{EnrollmentID: r.EnrollmentID, StudentID: r.StudentID, FullName: r.FullName,
				AdmissionNo: r.AdmissionNo, RollNo: r.RollNo, ClassID: r.ClassID, ClassName: r.ClassName,
				SectionName: r.SectionName, Result: r.Result, Percentage: Score(r.PctX100), ClassRank: optRank(r.ClassRank),
				Suggestion: sg, Reason: why}
			if next != nil {
				ps.NextClassID, ps.NextClassName = &next.ID, next.Name
			}
			out = append(out, ps)
		}
		return nil
	})
	return out, err
}
