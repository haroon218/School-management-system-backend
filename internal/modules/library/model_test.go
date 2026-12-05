package library

import "testing"

func TestNormalizeISBN(t *testing.T) {
	cases := []struct {
		in, want string
		ok       bool
	}{
		{"978-0-06-112008-4", "9780061120084", true},
		{"0-306-40615-2", "0306406152", true},
		{"0 8044 2957 x", "080442957X", true},
		{"978-0-06-112008-5", "9780061120085", false},
		{"0306406153", "0306406153", false},
		{"12345", "", false},
		{"978O061120084", "", false},
		{"X306406152", "", false},
	}
	for _, c := range cases {
		got, ok := normalizeISBN(c.in)
		if ok != c.ok || (c.ok && got != c.want) {
			t.Errorf("%q: got %q %v", c.in, got, ok)
		}
	}
}

func TestCleanAuthors(t *testing.T) {
	got := cleanAuthors([]string{"  Harper   Lee ", "", "harper lee", "E. B. White"})
	if len(got) != 2 || got[0] != "Harper Lee" || got[1] != "E. B. White" {
		t.Fatalf("got %q", got)
	}
	if got := cleanAuthors(nil); got == nil || len(got) != 0 {
		t.Fatalf("nil authors should be an empty list")
	}
}
