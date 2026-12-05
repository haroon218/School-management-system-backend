package documents

import (
	"slices"
	"strings"
	"testing"
)

func TestPlaceholders(t *testing.T) {
	keys, bad := placeholders("Dear {{ student.name }}, {{custom.reason}} {{student.name}} {{nope}} {{custom.Bad}}")
	if !slices.Equal(keys, []string{"student.name", "custom.reason"}) || !slices.Equal(bad, []string{"nope", "custom.Bad"}) {
		t.Fatalf("keys %v bad %v", keys, bad)
	}
	if _, bad := placeholders("open {{student.name"); len(bad) != 1 || bad[0] != "{{" {
		t.Fatalf("unclosed: %v", bad)
	}
	if got := customFields("{{custom.a}}", "{{custom.b}} {{custom.a}}"); !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("custom: %v", got)
	}
}

func TestFillEscapes(t *testing.T) {
	vars := map[string]string{"student.name": `<script>alert(1)</script>`}
	got := paragraphs("Hello <b>{{student.name}}</b>\nline two\n\nSecond", vars)
	want := "<p>Hello &lt;b&gt;&lt;script&gt;alert(1)&lt;/script&gt;&lt;/b&gt;<br>line two</p><p>Second</p>"
	if got != want {
		t.Fatalf("got %s", got)
	}
	if fillPlain("{{student.name}} & co", vars) != "<script>alert(1)</script> & co" {
		t.Fatal("plain fill")
	}
}

func TestTemplateClean(t *testing.T) {
	in := templateRequest{Type: "custom", Name: " X ", Title: "T", Body: "Hi {{student.nam}}"}
	if err := in.clean(); err == nil || !strings.Contains(err.Error(), "") {
		t.Fatal("unknown placeholder accepted")
	}
	in = templateRequest{Type: "custom", Name: " X ", Title: "T", Body: "Hi {{student.name}}"}
	if err := in.clean(); err != nil || in.Name != "X" || in.PageSize != "A4" || in.Signatory != "Principal" {
		t.Fatalf("clean: %v %+v", err, in)
	}
	for _, st := range starters {
		s := st
		if err := s.clean(); err != nil {
			t.Fatalf("starter %s: %v", st.Name, err)
		}
	}
}

func TestRenderPage(t *testing.T) {
	p := renderPage(page{Title: "{{student.name}}", Body: "x", Signatory: "Principal", PageSize: "A5", Orientation: "landscape",
		Header: header{School: "S & Co"}, Vars: map[string]string{"student.name": "Ali"}, VerifyURL: "http://x/verify/s/ABC", Code: "ABC"})
	for _, want := range []string{"width:210mm;height:148mm;page:A5-landscape", "S &amp; Co", "<h2>Ali</h2>", "data:image/png;base64,", stampMark} {
		if !strings.Contains(p, want) {
			t.Fatalf("missing %q in %s", want, p)
		}
	}
	doc := document([]string{p, p}, []bool{true, false})
	if strings.Count(doc, "REVOKED") != 1 || !strings.HasPrefix(doc, "<!doctype html>") {
		t.Fatal("revoked stamp")
	}
	if c := verificationCode(); len(c) != 10 || strings.ContainsAny(c, "01OIL") {
		t.Fatalf("code %s", c)
	}
}
