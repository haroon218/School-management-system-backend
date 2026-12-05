package exams

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

func sp(v int64) *Score { s := Score(v); return &s }
func rp(v int32) *int32 { return &v }

func TestRenderReportCards(t *testing.T) {
	maths, art := uuid.New(), uuid.New()
	card := ReportCard{
		School: ReportSchool{Name: "Greenfield <School>", Branch: "Main", PrincipalName: "Dr. Khan"},
		Title:  "Mid-term", YearName: "2026-27", DOB: &Date{time.Date(2018, 1, 2, 0, 0, 0, 0, time.UTC)},
		Result: StudentResult{FullName: "Ali Raza", AdmissionNo: "ADM-1", ClassName: "Grade 2", SectionName: "A",
			Obtained: 15000, Max: 20000, Percentage: 7500, Grade: "B", Result: ResultPass, SectionRank: rp(2), ClassRank: rp(11),
			AttendancePercent: sp(9333), TeacherRemarks: "Steady <work>.",
			Subjects: []ResultSubject{
				{SubjectID: maths, SubjectName: "Maths", Mode: "marks", Status: SubjectSat, Obtained: sp(8000), Max: sp(10000),
					PassMarks: sp(4000), Percentage: sp(8000), Grade: "A", IsPass: true},
				{SubjectID: art, SubjectName: "Art", Mode: "grade", Status: SubjectSat, Grade: "A+", IsPass: true},
			}},
		CoScholastic: []CoGrade{{Area: "Discipline", Grade: "A"}},
	}
	agg := card
	agg.Title = "Annual"
	agg.Published = true
	agg.Columns = []ReportColumn{{Name: "Mid-term", Weight: 3000}, {Name: "Final", Weight: 7000}}
	agg.ComponentScores = map[uuid.UUID][]*Score{maths: {sp(8000), nil}}
	b, err := RenderReportCards([]ReportCard{card, agg})
	if err != nil {
		t.Fatal(err)
	}
	html := string(b)
	if p := os.Getenv("DUMP"); p != "" {
		_ = os.WriteFile(p, b, 0o644)
	}
	for _, want := range []string{"Greenfield &lt;School&gt;", "Steady &lt;work&gt;.", "Draft — not published", "75%", "2nd", "11th",
		"93.33%", "02 Jan 2018", "Mid-term (30%)", "Final (70%)", "Discipline", "Art", "Dr. Khan"} {
		if !strings.Contains(html, want) {
			t.Errorf("report card HTML lacks %q", want)
		}
	}
	if strings.Count(html, `class="card"`) != 2 || strings.Count(html, "Draft — not published") != 1 {
		t.Error("one page per card; only the unpublished one is marked draft")
	}
}

func TestSuggest(t *testing.T) {
	next := &sqlc.RcNextClassRow{ID: uuid.New(), Name: "Grade 3"}
	for _, c := range []struct {
		result string
		next   *sqlc.RcNextClassRow
		want   string
	}{{ResultPass, next, "promote"}, {ResultPass, nil, "graduate"}, {ResultFail, next, "detain"},
		{ResultCompartment, next, "review"}, {ResultWithheld, next, "review"}} {
		if got, _ := suggest(c.result, c.next); got != c.want {
			t.Errorf("%s: %s, want %s", c.result, got, c.want)
		}
	}
}

func TestReportHelpers(t *testing.T) {
	for n, want := range map[int32]string{1: "1st", 2: "2nd", 3: "3rd", 4: "4th", 11: "11th", 12: "12th", 13: "13th", 21: "21st", 112: "112th"} {
		if got := ordinal(rp(n)); got != want {
			t.Errorf("ordinal(%d) = %s", n, got)
		}
	}
	if ordinal(nil) != "—" {
		t.Error("nil rank")
	}
	if got := fileName("Mid-term", `Ali/Raza "A"`); got != "Mid-term - Ali-Raza -A-.pdf" {
		t.Errorf("fileName = %q", got)
	}
	if got := formatAddress([]byte(`{"line1":"1 Mall Rd","city":"Lahore","postal_code":""}`)); got != "1 Mall Rd, Lahore" {
		t.Errorf("address = %q", got)
	}
}

func TestCardAchievementLevelName(t *testing.T) {
	for in, want := range map[string]string{"school": "School", "inter_school": "Inter-school", "national": "National"} {
		if got := (CardAchievement{Level: in}).LevelName(); got != want {
			t.Errorf("%s: got %q", in, got)
		}
	}
}
