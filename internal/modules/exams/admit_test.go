package exams

import (
	"strings"
	"testing"
	"time"
)

func TestAdmitHeld(t *testing.T) {
	cases := []struct {
		block    bool
		overdue  int64
		released bool
		want     bool
	}{
		{false, 5000, false, false}, // the exam doesn't hold cards
		{true, 0, false, false},     // nothing overdue
		{true, 5000, false, true},
		{true, 5000, true, false}, // released by the office
	}
	for _, c := range cases {
		if got := admitHeld(c.block, c.overdue, c.released); got != c.want {
			t.Errorf("admitHeld(%v,%d,%v) = %v, want %v", c.block, c.overdue, c.released, got, c.want)
		}
	}
}

func TestAdmitCode(t *testing.T) {
	seen := map[string]bool{}
	for range 200 {
		c := admitCode()
		if len(c) != 10 || strings.ContainsAny(c, "01ILO") {
			t.Fatalf("bad code %q", c)
		}
		seen[c] = true
	}
	if len(seen) < 199 {
		t.Fatalf("codes repeat: %d unique of 200", len(seen))
	}
}

func TestRenderAdmitCards(t *testing.T) {
	d := &Date{time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC)}
	card := AdmitCard{School: ReportSchool{Name: "Greenfield <School>", Branch: "Main"}, ExamName: "Mid-term",
		FullName: "Ali Khan", AdmissionNo: "A-1", RollNo: "7", Class: "Class 6 A", SeatNo: 14, SeatRoom: "Hall",
		Papers:       []AdmitPaper{{Date: d, Start: "09:00", End: "11:00", Subject: "English", Room: "Hall"}, {Subject: "Art"}},
		Instructions: []string{"Bring this card."}, Code: "ABCDEFGHJK", VerifyURL: "https://x/verify-admit/s/ABCDEFGHJK"}
	card.QR = qrURI(card.VerifyURL)
	b, err := RenderAdmitCards([]AdmitCard{card, card})
	if err != nil {
		t.Fatal(err)
	}
	html := string(b)
	for _, want := range []string{"Greenfield &lt;School&gt;", "Admit card · Mid-term", "Mon 1 Feb", "09:00–11:00",
		"To be announced", "<b>14</b>", "Bring this card.", "ABCDEFGHJK", "data:image/png;base64,", "Paste photo"} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Count(html, `class="card"`) != 2 {
		t.Errorf("want two cards")
	}
}
