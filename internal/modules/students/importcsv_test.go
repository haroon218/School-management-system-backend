package students

import (
	"errors"
	"strings"
	"testing"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
)

func TestParseCSV(t *testing.T) {
	data := "\uFEFFStudent Name,DOB,Gender,Grade,Extra\n\"Khan, Ali\",2018-01-01,m,G1,x\n,,,,\nSara,02/03/2019,F,,\n"
	tb, err := parseCSV(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tb.rows) != 2 || tb.lines[0] != 2 || tb.lines[1] != 4 {
		t.Fatalf("rows/lines: %+v %v", tb.rows, tb.lines)
	}
	if tb.rows[0]["name"] != "Khan, Ali" || tb.rows[0]["class"] != "G1" || tb.mapping["Grade"] != "class" {
		t.Fatalf("mapping: %+v %+v", tb.rows[0], tb.mapping)
	}
	if len(tb.ignored) != 1 || tb.ignored[0] != "Extra" {
		t.Fatalf("ignored: %v", tb.ignored)
	}
	// Explicit mapping wins.
	tb, err = parseCSV("Kid,Born,Sex\nAli,2018-01-01,m\n", map[string]string{"Kid": "first_name", "Born": "dob"})
	if err != nil || tb.rows[0]["first_name"] != "Ali" || tb.rows[0]["dob"] != "2018-01-01" {
		t.Fatalf("explicit mapping: %v %+v", err, tb.rows)
	}
	if _, err := parseCSV("a,b\n1,2\n", nil); !errors.Is(err, errCSVHeaders) {
		t.Fatalf("headers: %v", err)
	}
	if _, err := parseCSV("name,dob,gender\n", nil); !errors.Is(err, errCSVEmpty) {
		t.Fatalf("empty: %v", err)
	}
	big := "name,dob,gender\n" + strings.Repeat("A,2018-01-01,m\n", maxImportRows+1)
	if _, err := parseCSV(big, nil); !errors.Is(err, errCSVTooBig) {
		t.Fatalf("too big: %v", err)
	}
}

func TestNormalisers(t *testing.T) {
	for in, want := range map[string]string{"2018-03-04": "2018-03-04", "04/03/2018": "2018-03-04", "4/3/2018": "2018-03-04", "04-03-2018": "2018-03-04", "31/31/2018": "31/31/2018"} {
		if got := normDate(in); got != want {
			t.Errorf("normDate(%q) = %q", in, got)
		}
	}
	for in, want := range map[string]string{"M": "male", "girl": "female", "Other": "other", "x": "x"} {
		if got := normGender(in); got != want {
			t.Errorf("normGender(%q) = %q", in, got)
		}
	}
	if f, l := splitName("  Ali  Raza Khan "); f != "Ali Raza" || l != "Khan" {
		t.Errorf("splitName: %q %q", f, l)
	}
	if f, l := splitName("Ali"); f != "Ali" || l != "" {
		t.Errorf("splitName single: %q %q", f, l)
	}
}

func TestImportMessage(t *testing.T) {
	cases := []struct {
		f    apperr.FieldError
		want string
	}{
		{apperr.FieldError{Field: "dob", Code: "datetime", Message: "is invalid (datetime)"}, "Use a real date, like 14/03/2017 (day first) or 2017-03-14."},
		{apperr.FieldError{Field: "gender", Code: "oneof", Message: "x"}, "Use male, female or other (M/F also work)."},
		{apperr.FieldError{Field: "first_name", Code: "required", Message: "is required"}, "is required"},
	}
	for _, c := range cases {
		if got := importMessage(c.f); got != c.want {
			t.Errorf("importMessage(%+v) = %q, want %q", c.f, got, c.want)
		}
	}
}
