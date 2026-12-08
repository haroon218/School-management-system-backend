package exams

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

func scp(v Score) *Score { return &v }

func TestModerated(t *testing.T) {
	const max, cap = 10000, 10000
	cases := []struct {
		name      string
		cur       Score
		method    string
		value     float64
		cap       Score
		onlyBelow *Score
		want      Score
	}{
		{"add", 3150, "add", 2, cap, nil, 3350},
		{"add stops at cap", 9900, "add", 5, cap, nil, 10000},
		{"cap below max", 3800, "add", 5, 4000, nil, 4000},
		{"above cap is never lowered by a raise", 4500, "add", 5, 4000, nil, 4500},
		{"negative add floors at 0", 100, "add", -5, cap, nil, 0},
		{"scale", 5000, "scale", 1.1, cap, nil, 5500},
		{"scale rounds", 3333, "scale", 1.1, cap, nil, 3666},
		{"scale down", 8000, "scale", 0.9, cap, nil, 7200},
		{"only below leaves higher marks", 5000, "add", 3, cap, scp(4000), 5000},
		{"only below changes lower marks", 3900, "add", 3, cap, scp(4000), 4200},
		{"unknown method", 3000, "zap", 3, cap, nil, 3000},
	}
	for _, c := range cases {
		if got := moderated(c.cur, max, c.cap, c.method, c.value, c.onlyBelow); got != c.want {
			t.Errorf("%s: got %d want %d", c.name, got, c.want)
		}
	}
}

func TestCheckModeration(t *testing.T) {
	plain := PaperRules{Max: 10000}
	parts := PaperRules{Max: 10000, Components: []Component{{Code: "th", Name: "Theory", Max: 7500}, {Code: "pr", Name: "Practical", Max: 2500}}}
	fields := func(in ModerationInput, r PaperRules) string {
		var f []string
		for _, e := range checkModeration(&in, r, true) {
			f = append(f, e.Field)
		}
		return strings.Join(f, ",")
	}
	if got := fields(ModerationInput{Method: "add", Value: 2, Reason: "Hard paper"}, plain); got != "" {
		t.Fatalf("valid add: %s", got)
	}
	if errs := checkModeration(&ModerationInput{Method: "add", Value: 2}, plain, false); len(errs) != 0 {
		t.Fatalf("a preview needs no reason: %v", errs)
	}
	if got := fields(ModerationInput{Method: "scale", Value: 1, Reason: ""}, plain); got != "reason,value" {
		t.Fatalf("scale 1 without reason: %s", got)
	}
	if got := fields(ModerationInput{Method: "add", Value: 2.555, Reason: "x"}, plain); got != "value" {
		t.Fatalf("three decimals: %s", got)
	}
	if got := fields(ModerationInput{Method: "add", Value: 2, Reason: "x"}, parts); got != "component" {
		t.Fatalf("parts need a component: %s", got)
	}
	if got := fields(ModerationInput{Method: "add", Value: 30, Component: "pr", Reason: "x"}, parts); got != "value" {
		t.Fatalf("add beyond the part's max: %s", got)
	}
	if got := fields(ModerationInput{Method: "add", Value: 2, Component: "pr", Cap: scp(3000), Reason: "x"}, parts); got != "cap" {
		t.Fatalf("cap beyond the part's max: %s", got)
	}
	if got := fields(ModerationInput{Method: "add", Value: 2, Reason: "x"}, PaperRules{Max: 100, GradeMode: true}); got != "method" {
		t.Fatalf("graded: %s", got)
	}
}

func TestDeadlineFlags(t *testing.T) {
	due := pgtype.Date{Time: time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC), Valid: true}
	day := func(d int) time.Time { return time.Date(2026, 12, d, 0, 0, 0, 0, time.UTC) }
	at := func(d, h int) *time.Time { t := time.Date(2026, 12, d, h, 0, 0, 0, time.UTC); return &t }
	cases := []struct {
		name          string
		due           pgtype.Date
		status        string
		submitted     *time.Time
		today         time.Time
		overdue, late bool
	}{
		{"no deadline", pgtype.Date{}, SheetDraft, nil, day(20), false, false},
		{"draft on the day", due, SheetDraft, nil, day(10), false, false},
		{"draft after", due, SheetDraft, nil, day(11), true, false},
		{"submitted on the day", due, SheetSubmitted, at(10, 23), day(12), false, false},
		{"submitted late", due, SheetApproved, at(11, 1), day(12), false, true},
	}
	for _, c := range cases {
		o, l := deadlineFlags(c.due, c.status, c.submitted, c.today, time.UTC)
		if o != c.overdue || l != c.late {
			t.Errorf("%s: got overdue=%v late=%v", c.name, o, l)
		}
	}
	// Submitted at 20:00 UTC on the 10th is the 11th in Karachi (UTC+5): late there.
	kar, _ := time.LoadLocation("Asia/Karachi")
	if _, late := deadlineFlags(due, SheetSubmitted, at(10, 20), day(12), kar); !late {
		t.Error("school time zone should decide lateness")
	}
}

func TestParseMarkRows(t *testing.T) {
	a, b, c, d := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	roster := []rosterKey{{a, "ADM-1", "1"}, {b, "ADM-2", "2"}, {c, "ADM-3", "3"}, {d, "ADM-4", "04"}}
	rows := [][]string{
		{"Roll No.", "Admission_No", "Student", "Marks (out of 100)", "Remarks"},
		{"1", "adm-1", "Ali", "61.5", "Good"},
		{"", "ADM-2", "Sara", "A", ""},
		{"3", "", "Omar", "M", ""},
		{"4.0", "", "Zoya", "abc", ""},
		{"9", "ADM-9", "Nobody", "50", ""},
		{"1", "", "Ali again", "70", ""},
		{"", "", "", "", ""},
	}
	got := parseMarkRows(rows, PaperRules{Max: 10000}, roster)
	if got.Matched != 3 || got.Unmatched != 1 || len(got.Problems) != 3 {
		t.Fatalf("matched=%d unmatched=%d problems=%+v", got.Matched, got.Unmatched, got.Problems)
	}
	r0 := got.Records[0]
	if r0.EnrollmentID != a.String() || r0.Marks == nil || *r0.Marks != 6150 || r0.Remarks != "Good" {
		t.Fatalf("row 2: %+v", r0)
	}
	if !got.Records[1].IsAbsent || got.Records[1].AbsenceReason != "absent" {
		t.Fatalf("row 3: %+v", got.Records[1])
	}
	if !got.Records[2].IsAbsent || got.Records[2].AbsenceReason != "medical" || got.Records[2].EnrollmentID != c.String() {
		t.Fatalf("row 4: %+v", got.Records[2])
	}
	if got.Problems[0].Row != 5 || !strings.Contains(got.Problems[0].Message, "abc") {
		t.Fatalf("bad number: %+v", got.Problems[0])
	}
	if got.Problems[2].Row != 7 || !strings.Contains(got.Problems[2].Message, "row 2") {
		t.Fatalf("duplicate: %+v", got.Problems[2])
	}
	if strings.Join(got.Columns, ",") != "roll_no,admission_no,ignored,marks,remarks" {
		t.Fatalf("columns: %v", got.Columns)
	}

	// Over the maximum is caught by the usual entry rules.
	over := parseMarkRows([][]string{{"Roll no", "Marks"}, {"1", "120"}}, PaperRules{Max: 10000}, roster)
	if over.Matched != 0 || len(over.Problems) != 1 || over.Problems[0].Row != 2 {
		t.Fatalf("over max: %+v", over)
	}
}

func TestParseMarkRowsComponentsAndHeaders(t *testing.T) {
	a := uuid.New()
	roster := []rosterKey{{a, "ADM-1", "1"}}
	r := PaperRules{Max: 10000, Components: []Component{{Code: "th", Name: "Theory", Max: 7500}, {Code: "pr", Name: "Practical", Max: 2500}}}
	got := parseMarkRows([][]string{{"Admission no", "Theory (out of 75)", "PR"}, {"ADM-1", "60", "20,5"}}, r, roster)
	if got.Matched != 1 || got.Records[0].Components["th"] != 6000 || got.Records[0].Components["pr"] != 2050 {
		t.Fatalf("components: %+v %+v", got, got.Records)
	}
	noKey := parseMarkRows([][]string{{"Student", "Marks"}, {"Ali", "50"}}, PaperRules{Max: 10000}, roster)
	if len(noKey.Problems) != 1 || !strings.Contains(noKey.Problems[0].Message, "Admission no") {
		t.Fatalf("no key column: %+v", noKey.Problems)
	}
	noMarks := parseMarkRows([][]string{{"Roll no", "Score?"}, {"1", "50"}}, r, roster)
	if len(noMarks.Problems) != 1 || !strings.Contains(noMarks.Problems[0].Message, "Theory, Practical") {
		t.Fatalf("no value column: %+v", noMarks.Problems)
	}
	graded := parseMarkRows([][]string{{"Roll no", "Grade"}, {"1", "B"}, {"1", "C"}}, PaperRules{GradeMode: true, Grades: []string{"A", "B"}}, roster)
	if graded.Matched != 1 || graded.Records[0].Grade != "B" {
		t.Fatalf("graded: %+v", graded)
	}
}

func TestParseScore(t *testing.T) {
	for in, want := range map[string]Score{"61.5": 6150, "61,25": 6125, " 7 ": 700, "0": 0} {
		if got, ok := parseScore(in); !ok || got != want {
			t.Errorf("%q: got %d %v", in, got, ok)
		}
	}
	for _, in := range []string{"-1", "abc", "1.234", "NaN", ""} {
		if _, ok := parseScore(in); ok {
			t.Errorf("%q should fail", in)
		}
	}
}

func TestGroupReminders(t *testing.T) {
	u1, u2, x1, x2 := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	due := pgtype.Date{Time: time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC), Valid: true}
	row := func(u, x uuid.UUID, cls, sec, subj string) sqlc.ExReminderTargetsRow {
		return sqlc.ExReminderTargetsRow{UserID: u, ExamID: x, ExamName: "Mid-term", MarksDueOn: due, ClassName: cls,
			SectionName: sec, SubjectName: subj, FullName: "T", Email: "t@example.com"}
	}
	got := groupReminders([]sqlc.ExReminderTargetsRow{
		row(u1, x1, "Class 3", "A", "Maths"), row(u1, x1, "Class 3", "B", "Maths"), row(u1, x2, "Class 4", "A", "Maths"),
		row(u2, x1, "Class 3", "A", "English"),
	}, "auto:2026-12-08")
	if len(got) != 3 {
		t.Fatalf("want 3 notices, got %d", len(got))
	}
	if strings.Join(got[0].Sheets, "|") != "Class 3 A · Maths|Class 3 B · Maths" || got[0].DueOn != "10 Dec 2026" {
		t.Fatalf("first: %+v", got[0])
	}
	if got[0].Ref == got[1].Ref || got[0].Ref != got[2].Ref {
		t.Fatalf("refs: %q %q %q", got[0].Ref, got[1].Ref, got[2].Ref)
	}
}
