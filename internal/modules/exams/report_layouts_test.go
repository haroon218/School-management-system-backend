package exams

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestCheckLayout(t *testing.T) {
	in := LayoutInput{Name: "  Primary  ", Blocks: []string{"summary", "marks", "summary", "graph"}, Signatures: []string{" ", ""}}
	if errs := checkLayout(&in); errs != nil {
		t.Fatalf("unexpected errors %v", errs)
	}
	if in.Name != "Primary" || !slices.Equal(in.Blocks, []string{"summary", "marks", "graph"}) {
		t.Errorf("trim and dedupe keeping order: %q %v", in.Name, in.Blocks)
	}
	if len(in.Signatures) != 0 {
		t.Errorf("blank signature labels dropped: %v", in.Signatures)
	}
	in = LayoutInput{Name: "x", Blocks: []string{"marks", "signatures"}}
	checkLayout(&in)
	if !slices.Equal(in.Signatures, defaultSignatures) {
		t.Errorf("signatures block without labels gets the defaults: %v", in.Signatures)
	}
	codes := func(in LayoutInput) []string {
		var out []string
		for _, e := range checkLayout(&in) {
			out = append(out, e.Field+":"+e.Code)
		}
		return out
	}
	for _, c := range []struct {
		in   LayoutInput
		want string
	}{
		{LayoutInput{Name: "", Blocks: []string{"marks"}}, "name:invalid"},
		{LayoutInput{Name: "a", Blocks: nil}, "blocks:required"},
		{LayoutInput{Name: "a", Blocks: []string{"photo"}}, "blocks:invalid"},
		{LayoutInput{Name: "a", Blocks: []string{"remarks", "signatures"}}, "blocks:no_result"},
		{LayoutInput{Name: "a", Blocks: []string{"marks"}, Signatures: []string{"1", "2", "3", "4", "5"}}, "signatures:too_many"},
		{LayoutInput{Name: "a", Blocks: []string{"marks"}, Signatures: []string{strings.Repeat("x", 41)}}, "signatures:too_long"},
		{LayoutInput{Name: "a", Blocks: []string{"marks"}, Heading: strings.Repeat("h", 81)}, "heading:too_long"},
		{LayoutInput{Name: "a", Blocks: []string{"marks"}, FooterNote: strings.Repeat("f", 301)}, "footer_note:too_long"},
	} {
		if got := codes(c.in); !slices.Contains(got, c.want) {
			t.Errorf("%+v: want %s, got %v", c.in, c.want, got)
		}
	}
}

func TestCheckBankRemark(t *testing.T) {
	in := BankRemarkInput{Body: "  Excellent work.  "}
	if errs := checkBankRemark(&in); errs != nil {
		t.Fatal(errs)
	}
	if in.Body != "Excellent work." || in.Kind != "both" || *in.MinPercent != 0 || *in.MaxPercent != 10000 {
		t.Errorf("defaults: %+v", in)
	}
	bad := BankRemarkInput{Body: "x", Kind: "parent", MinPercent: sp(8000), MaxPercent: sp(6000)}
	errs := checkBankRemark(&bad)
	if len(errs) != 2 {
		t.Errorf("kind and band errors, got %v", errs)
	}
	if errs := checkBankRemark(&BankRemarkInput{Body: strings.Repeat("r", 301)}); len(errs) != 1 {
		t.Errorf("too long body, got %v", errs)
	}
}

func TestSuggestRemarks(t *testing.T) {
	bank := []BankRemark{
		{Body: "Outstanding", Kind: "both", MinPercent: 9000, MaxPercent: 10000},
		{Body: "Keep it up", Kind: "teacher", MinPercent: 7000, MaxPercent: 8999},
		{Body: "Well done", Kind: "principal", MinPercent: 7000, MaxPercent: 10000},
		{Body: "Needs support", Kind: "both", MinPercent: 0, MaxPercent: 3999},
	}
	names := func(rs []BankRemark) []string {
		var out []string
		for _, r := range rs {
			out = append(out, r.Body)
		}
		return out
	}
	if got := names(SuggestRemarks(bank, 9000, "teacher")); !slices.Equal(got, []string{"Outstanding"}) {
		t.Errorf("teacher at 90: %v", got)
	}
	if got := names(SuggestRemarks(bank, 9000, "principal")); !slices.Equal(got, []string{"Outstanding", "Well done"}) {
		t.Errorf("principal at 90: %v", got)
	}
	if got := names(SuggestRemarks(bank, 8999, "teacher")); !slices.Equal(got, []string{"Keep it up"}) {
		t.Errorf("bounds are inclusive: %v", got)
	}
	if got := SuggestRemarks(bank, 5000, "teacher"); len(got) != 0 {
		t.Errorf("no band at 50: %v", got)
	}
}

func TestSubjectGraph(t *testing.T) {
	if subjectGraph(nil) != "" {
		t.Error("no marks subjects, no graph")
	}
	g := string(subjectGraph([]ResultSubject{
		{SubjectName: "Maths & Logic", Mode: "marks", Percentage: sp(8000), IsPass: true},
		{SubjectName: "Art", Mode: "grade", Grade: "A"},
		{SubjectName: "Urdu", Mode: "marks", Percentage: sp(2500)},
		{SubjectName: "Absent", Mode: "marks"},
	}))
	for _, want := range []string{"<svg", "Maths &amp; Logic", "80%", "25%", "#ab091e"} {
		if !strings.Contains(g, want) {
			t.Errorf("graph lacks %q", want)
		}
	}
	if strings.Contains(g, ">Art<") || strings.Contains(g, ">Absent<") {
		t.Error("graph shows only marks subjects with a percentage")
	}
}

func TestRenderCustomLayout(t *testing.T) {
	card := ReportCard{
		School: ReportSchool{Name: "Greenfield", PrincipalName: "Dr. Khan"}, Title: "Mid-term", YearName: "2026-27",
		ClassTeacherName: "Ms. Ayesha", IssuedOn: &Date{time.Date(2026, 3, 14, 0, 0, 0, 0, time.UTC)},
		Result: StudentResult{FullName: "Ali", Percentage: 7500, Grade: "B", Result: ResultPass, SectionRank: rp(2),
			AttendancePercent: sp(9333), TeacherRemarks: "Steady.",
			Subjects: []ResultSubject{{SubjectID: uuid.New(), SubjectName: "Maths", Mode: "marks", Percentage: sp(8000), IsPass: true}}},
		GradeKey: []GradeKeyRow{{Grade: "A", Min: 8000, Max: 10000, Remark: "Excellent"}},
		Layout: CardLayout{Blocks: []string{"summary", "graph", "grade_key", "signatures"}, Heading: "Progress report",
			FooterNote: "Computer-generated.", Signatures: []string{"Class teacher", "Principal"}},
	}
	b, err := RenderReportCards([]ReportCard{card})
	if err != nil {
		t.Fatal(err)
	}
	html := string(b)
	if p := os.Getenv("DUMP_LAYOUT"); p != "" {
		_ = os.WriteFile(p, b, 0o644)
	}
	for _, want := range []string{"Progress report · 2026-27", "Issued on 14 March 2026", "<svg", "Grade key", "Excellent",
		"Ms. Ayesha", "Dr. Khan", "Computer-generated.", "repeat(2, 1fr)"} {
		if !strings.Contains(html, want) {
			t.Errorf("custom card lacks %q", want)
		}
	}
	for _, absent := range []string{"Section position", "Attendance", "Steady.", "Parent / guardian", "<th class=\"n\">Max</th>"} {
		if strings.Contains(html, absent) {
			t.Errorf("custom card should not print %q", absent)
		}
	}
}
