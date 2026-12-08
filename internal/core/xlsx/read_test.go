package xlsx

import (
	"bytes"
	"reflect"
	"testing"
)

func TestReadRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	rows := [][]Cell{{T("1"), T("ADM-1"), T("Ali & Sons <A>"), N(61.5)}, {T("2"), T("ADM-2"), T("Sara"), T("A")}}
	if err := Write(&buf, "Marks", []string{"Roll", "Admission no", "Student", "Marks"}, rows, nil); err != nil {
		t.Fatal(err)
	}
	got, err := Read(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"Roll", "Admission no", "Student", "Marks"},
		{"1", "ADM-1", "Ali & Sons <A>", "61.5"},
		{"2", "ADM-2", "Sara", "A"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestReadRejectsOtherFiles(t *testing.T) {
	if _, err := Read([]byte("roll,marks\n1,50\n")); err != ErrNotXLSX {
		t.Fatalf("want ErrNotXLSX, got %v", err)
	}
}

func TestColIndex(t *testing.T) {
	for ref, want := range map[string]int{"A1": 0, "Z9": 25, "AA3": 26, "AB12": 27, "12": -1} {
		if got := colIndex(ref); got != want {
			t.Errorf("%s: got %d want %d", ref, got, want)
		}
	}
}
