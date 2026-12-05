package learning

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
)

func raw(s string) json.RawMessage { return json.RawMessage(s) }

func TestCheckQuestion(t *testing.T) {
	cases := []struct {
		name string
		q    questionRequest
		ok   bool
		ans  string
	}{
		{"mcq", questionRequest{Kind: QMCQ, Prompt: "2+2?", Options: []string{"3", " 4 "}, Answer: raw("1"), Marks: 1}, true, "1"},
		{"mcq out of range", questionRequest{Kind: QMCQ, Prompt: "x", Options: []string{"a", "b"}, Answer: raw("2"), Marks: 1}, false, ""},
		{"mcq one option", questionRequest{Kind: QMCQ, Prompt: "x", Options: []string{"a"}, Answer: raw("0"), Marks: 1}, false, ""},
		{"mcq empty option", questionRequest{Kind: QMCQ, Prompt: "x", Options: []string{"a", " "}, Answer: raw("0"), Marks: 1}, false, ""},
		{"multi sorted set", questionRequest{Kind: QMulti, Prompt: "x", Options: []string{"a", "b", "c"}, Answer: raw("[2,0,2]"), Marks: 2}, true, "[0,2]"},
		{"multi none", questionRequest{Kind: QMulti, Prompt: "x", Options: []string{"a", "b"}, Answer: raw("[]"), Marks: 2}, false, ""},
		{"true false", questionRequest{Kind: QTrueFalse, Prompt: "x", Options: []string{"ignored"}, Answer: raw("false"), Marks: 1}, true, "false"},
		{"true false bad", questionRequest{Kind: QTrueFalse, Prompt: "x", Answer: raw(`"yes"`), Marks: 1}, false, ""},
		{"short", questionRequest{Kind: QShort, Prompt: "x", Answer: raw(`[" Paris ","paris",""]`), Marks: 1}, true, `["Paris","paris"]`},
		{"short none", questionRequest{Kind: QShort, Prompt: "x", Answer: raw(`[" "]`), Marks: 1}, false, ""},
		{"blank prompt", questionRequest{Kind: QShort, Prompt: "  ", Answer: raw(`["a"]`), Marks: 1}, false, ""},
	}
	for _, c := range cases {
		opts, ans, err := checkQuestion(0, c.q)
		if (err == nil) != c.ok {
			t.Errorf("%s: err = %v", c.name, err)
			continue
		}
		if c.ok && string(ans) != c.ans {
			t.Errorf("%s: answer = %s, want %s", c.name, ans, c.ans)
		}
		if c.ok && (c.q.Kind == QTrueFalse || c.q.Kind == QShort) && len(opts) != 0 {
			t.Errorf("%s: options kept: %v", c.name, opts)
		}
	}
}

func TestGradeOne(t *testing.T) {
	cases := []struct {
		kind, answer, resp string
		want               bool
	}{
		{QMCQ, "1", "1", true},
		{QMCQ, "1", "0", false},
		{QMCQ, "1", `"1"`, false},
		{QMulti, "[0,2]", "[2,0]", true},
		{QMulti, "[0,2]", "[0]", false},
		{QMulti, "[0,2]", "[0,1,2]", false},
		{QTrueFalse, "true", "true", true},
		{QTrueFalse, "true", "false", false},
		{QShort, `["New York","NYC"]`, `"  new   york "`, true},
		{QShort, `["New York"]`, `"york"`, false},
		{QShort, `["a"]`, `""`, false},
		{QMCQ, "0", "", false},
		{QMCQ, "0", "null", false},
	}
	for _, c := range cases {
		if got := gradeOne(c.kind, raw(c.answer), raw(c.resp)); got != c.want {
			t.Errorf("%s %s vs %s = %v", c.kind, c.answer, c.resp, got)
		}
	}
}

func TestScoreAndResponses(t *testing.T) {
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	qs := []Question{{ID: a, Kind: QMCQ, Answer: raw("0"), Marks: 2}, {ID: b, Kind: QTrueFalse, Answer: raw("true"), Marks: 3}}
	kept, err := keepResponses(map[string]json.RawMessage{a.String(): raw("0"), b.String(): raw("false"),
		c.String(): raw("1"), "junk": raw("1")}, []uuid.UUID{a, b})
	if err != nil || len(kept) != 2 {
		t.Fatalf("kept %v %v", kept, err)
	}
	body, _ := json.Marshal(kept)
	if got := score(qs, body); got != 2 {
		t.Fatalf("score = %d", got)
	}
	long := make([]byte, maxResponse+1)
	if _, err := keepResponses(map[string]json.RawMessage{a.String(): long}, []uuid.UUID{a}); err == nil {
		t.Fatal("long answer accepted")
	}
}

func TestQuizStateAndDeadline(t *testing.T) {
	opens := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	closes := opens.Add(2 * time.Hour)
	at := func(m int) time.Time { return opens.Add(time.Duration(m) * time.Minute) }
	for _, c := range []struct {
		now        time.Time
		attempts   int
		inProgress bool
		want       string
	}{
		{at(-1), 0, false, QuizUpcoming},
		{at(0), 0, false, QuizOpen},
		{at(30), 1, true, QuizInProgress},
		{at(30), 2, false, QuizDone},
		{at(120), 0, false, QuizClosed},
	} {
		if got := quizState(c.now, opens, closes, c.attempts, 2, c.inProgress); got != c.want {
			t.Errorf("%v: %s, want %s", c.now, got, c.want)
		}
	}
	d := int16(30)
	if got := deadline(at(10), closes, &d); !got.Equal(at(40)) {
		t.Errorf("timed: %v", got)
	}
	if got := deadline(at(100), closes, &d); !got.Equal(closes) {
		t.Errorf("capped: %v", got)
	}
	if got := deadline(at(10), closes, nil); !got.Equal(closes) {
		t.Errorf("untimed: %v", got)
	}
}

func TestCheckMaterial(t *testing.T) {
	s := func(v string) *string { return &v }
	ok := []materialRequest{
		{Kind: KindFile, FileID: s(uuid.NewString()), URL: s("https://x.test")},
		{Kind: KindLink, URL: s(" https://example.com/video ")},
		{Kind: KindNote, Body: s("Read chapter 3.")},
	}
	for i := range ok {
		if err := checkMaterial(&ok[i]); err != nil {
			t.Errorf("%s: %v", ok[i].Kind, err)
		}
	}
	if ok[0].URL != nil || *ok[1].URL != "https://example.com/video" {
		t.Errorf("not normalised: %+v %+v", ok[0], ok[1])
	}
	bad := []materialRequest{
		{Kind: KindFile},
		{Kind: KindLink, URL: s("javascript:alert(1)")},
		{Kind: KindLink, URL: s("ftp://x")},
		{Kind: KindNote, Body: s("   ")},
	}
	for _, in := range bad {
		if err := checkMaterial(&in); err == nil {
			t.Errorf("accepted %+v", in)
		}
	}
}
