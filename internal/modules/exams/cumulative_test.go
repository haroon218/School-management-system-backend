package exams

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

func cumS(v int64) *Score { s := Score(v); return &s }

func row(year uuid.UUID, yname, kind string, pct int64, gpa *Score, result string) cumRow {
	id := uuid.New()
	return cumRow{ID: id, YearID: year, YearName: yname, ClassName: "Class " + yname,
		Result: TranscriptResult{ID: id, Title: kind + " " + yname, Kind: kind, Percentage: Score(pct), GPA: gpa, Result: result}}
}

func TestMeanScore(t *testing.T) {
	if meanScore(nil) != nil {
		t.Fatal("no values, no mean")
	}
	if got := *meanScore([]Score{8000, 7001}); got != 7501 { // 75.005 rounds half up
		t.Fatalf("got %d", got)
	}
	if got := *meanScore([]Score{350, 325, 300}); got != 325 {
		t.Fatalf("got %d", got)
	}
}

func TestCumulateBasis(t *testing.T) {
	y1, y2, y3, y4 := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	rows := []cumRow{
		// Year 1: two terms and a year result — the year result decides.
		row(y1, "2023", KindTerm, 7000, cumS(300), "pass"),
		row(y1, "2023", KindTerm, 9000, cumS(400), "pass"),
		row(y1, "2023", KindYear, 8200, cumS(350), "pass"),
		// Year 2: two terms only — their mean.
		row(y2, "2024", "exam", 5000, nil, "pass"),
		row(y2, "2024", KindTerm, 6000, cumS(250), "pass"),
		row(y2, "2024", KindTerm, 7001, cumS(300), "fail"),
		// Year 3: exams only, no GPA.
		row(y3, "2025", "exam", 6000, nil, "pass"),
		row(y3, "2025", "exam", 6500, nil, "pass"),
		// Year 4: an "other" combined result beats exams.
		row(y4, "2026", "exam", 1000, nil, "fail"),
		row(y4, "2026", KindOther, 9000, cumS(400), "pass"),
	}
	years, pct, gpa := cumulate(rows)
	if len(years) != 4 {
		t.Fatalf("years %d", len(years))
	}
	want := []struct {
		basis   string
		pct     int64
		gpa     *Score
		outcome string
		cumPct  int64
		cgpa    *Score
	}{
		{KindYear, 8200, cumS(350), "pass", 8200, cumS(350)},
		{KindTerm, 6501, cumS(275), "", 7351, cumS(313)}, // (6000+7001)/2 = 6500.5 → 6501; CGPA (350+275)/2 = 312.5 → 313
		{kindExam, 6250, nil, "", 6984, nil},             // (8200+6501+6250)/3 = 6983.67 → 6984; a year without a GPA ends the CGPA
		{KindOther, 9000, cumS(400), "", 7488, nil},      // (…+9000)/4 = 7487.75 → 7488
	}
	for i, w := range want {
		y := years[i]
		if y.Basis != w.basis || *y.Percentage != Score(w.pct) || y.Outcome != w.outcome || *y.CumulativePercentage != Score(w.cumPct) {
			t.Errorf("year %d: basis %s pct %v outcome %q cum %v", i, y.Basis, *y.Percentage, y.Outcome, *y.CumulativePercentage)
		}
		if (y.GPA == nil) != (w.gpa == nil) || (y.GPA != nil && *y.GPA != *w.gpa) {
			t.Errorf("year %d gpa %v", i, y.GPA)
		}
		if (y.CGPA == nil) != (w.cgpa == nil) || (y.CGPA != nil && *y.CGPA != *w.cgpa) {
			t.Errorf("year %d cgpa %v", i, y.CGPA)
		}
	}
	if *pct != 7488 || gpa != nil {
		t.Fatalf("final %v %v", *pct, gpa)
	}
	if years[0].headline != rows[2].ID || years[1].headline != rows[5].ID {
		t.Fatal("subjects come from the deciding (latest) result")
	}
}

func TestCumulateMixedGPA(t *testing.T) {
	y := uuid.New()
	years, _, gpa := cumulate([]cumRow{row(y, "2026", KindTerm, 7000, cumS(300), "pass"), row(y, "2026", KindTerm, 8000, nil, "pass")})
	if years[0].GPA != nil || gpa != nil {
		t.Fatal("a year has a GPA only when every deciding result has one")
	}
	y2 := uuid.New()
	years, _, gpa = cumulate([]cumRow{row(y2, "2025", KindYear, 7000, cumS(300), "pass"), row(y, "2026", KindTerm, 8000, nil, "pass")})
	if years[0].CGPA == nil || years[1].CGPA != nil || gpa != nil {
		t.Fatal("CGPA stops once a year has no GPA")
	}
	if ys, p, g := cumulate(nil); len(ys) != 0 || p != nil || g != nil {
		t.Fatal("no results, no figures")
	}
}

func TestRankCumulative(t *testing.T) {
	rows := []CumulativeRow{
		{FullName: "A", CGPA: cumS(300), CumulativePercentage: cumS(7000)},
		{FullName: "B", CGPA: cumS(350), CumulativePercentage: cumS(8000)},
		{FullName: "C"},
		{FullName: "D", CGPA: cumS(300), CumulativePercentage: cumS(7000)},
		{FullName: "E", CGPA: cumS(300), CumulativePercentage: cumS(7500)},
	}
	rankCumulative(rows)
	got := []string{}
	for _, r := range rows {
		rk := "-"
		if r.Rank != nil {
			rk = string(rune('0' + *r.Rank))
		}
		got = append(got, r.FullName+rk)
	}
	if strings.Join(got, " ") != "B1 E2 A3 D3 C-" {
		t.Fatalf("got %v", got)
	}
	pctOnly := []CumulativeRow{{FullName: "X", CumulativePercentage: cumS(6000)}, {FullName: "Y", CumulativePercentage: cumS(9000)}}
	rankCumulative(pctOnly)
	if pctOnly[0].FullName != "Y" || *pctOnly[0].Rank != 1 {
		t.Fatal("without GPAs, rank by percentage")
	}
}

func TestRenderTranscript(t *testing.T) {
	y := uuid.New()
	years, pct, gpa := cumulate([]cumRow{row(y, "2026", KindYear, 8250, cumS(350), "pass")})
	years[0].Subjects = []ResultSubject{{SubjectName: "Mathematics <b>", Status: "sat", Obtained: cumS(8000), Max: cumS(10000),
		Percentage: cumS(8000), Grade: "A", GradePoint: cumS(400)}}
	b, err := RenderTranscript(Transcript{School: "Greenfield", Student: TranscriptStudent{FullName: "Ayesha Khan"},
		Years: years, CumulativePercentage: pct, CGPA: gpa, IssuedOn: "2026-12-08"})
	if err != nil {
		t.Fatal(err)
	}
	h := string(b)
	for _, s := range []string{"Academic transcript", "Ayesha Khan", "82.5%", "3.5", "Mathematics &lt;b&gt;", "80/100", "year result", "Pass"} {
		if !strings.Contains(h, s) {
			t.Errorf("missing %q", s)
		}
	}
}
