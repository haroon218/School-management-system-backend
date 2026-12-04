package students

import (
	"testing"
	"time"
)

func TestPrepareLinksDefaults(t *testing.T) {
	g := func(primary, payer *bool) studentGuardianRequest {
		r := studentGuardianRequest{Guardian: &guardianFields{FullName: "Parent", Phone: "12345"}}
		r.Relationship, r.IsPrimaryContact, r.IsFeePayer = "mother", primary, payer
		return r
	}
	links, err := prepareLinks([]studentGuardianRequest{g(nil, nil), g(nil, nil)})
	if err != nil || !isTrue(links[0].flags.IsPrimaryContact) || !isTrue(links[0].flags.IsFeePayer) || isTrue(links[1].flags.IsPrimaryContact) {
		t.Fatalf("defaults: %v %+v", err, links)
	}
	links, err = prepareLinks([]studentGuardianRequest{g(nil, nil), g(ptr(true), nil)})
	if err != nil || isTrue(links[0].flags.IsPrimaryContact) || !isTrue(links[1].flags.IsFeePayer) {
		t.Fatalf("explicit primary pays: %v %+v", err, links)
	}
	links, err = prepareLinks([]studentGuardianRequest{g(nil, ptr(true)), g(ptr(true), nil)})
	if err != nil || isTrue(links[1].flags.IsFeePayer) || !isTrue(links[0].flags.IsFeePayer) {
		t.Fatalf("explicit payer kept: %v %+v", err, links)
	}
	if _, err := prepareLinks([]studentGuardianRequest{g(ptr(true), nil), g(ptr(true), nil)}); err == nil {
		t.Fatal("two primaries accepted")
	}
	if _, err := prepareLinks([]studentGuardianRequest{{}}); err == nil {
		t.Fatal("empty guardian accepted")
	}
}

func TestPreparePlacement(t *testing.T) {
	def := time.Date(2025, 4, 1, 0, 0, 0, 0, time.UTC)
	ok := enrollmentRequest{AcademicYearID: "0193a000-0000-7000-8000-000000000001", ClassID: "0193a000-0000-7000-8000-000000000002"}
	pl, err := preparePlacement(ok, def)
	if err != nil || !pl.on.Equal(def) || pl.sectionID != nil {
		t.Fatalf("placement: %v %+v", err, pl)
	}
	roll := "4"
	ok.RollNo = &roll
	if _, err := preparePlacement(ok, def); err == nil {
		t.Fatal("roll without section accepted")
	}
}

func TestEscapeLike(t *testing.T) {
	if got := escapeLike(" 50%_a\\ "); got != `50\%\_a\\` {
		t.Fatalf("escapeLike: %q", got)
	}
}
