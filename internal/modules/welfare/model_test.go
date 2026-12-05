package welfare

import (
	"errors"
	"strings"
	"testing"
)

func TestCleanList(t *testing.T) {
	got, err := cleanList("allergies", []string{"  Peanuts ", "peanuts", "", "Bee  stings", "Dust"})
	if err != nil || strings.Join(got, "|") != "Peanuts|Bee stings|Dust" {
		t.Fatalf("got %v %v", got, err)
	}
	if _, err := cleanList("allergies", []string{strings.Repeat("x", 101)}); err == nil {
		t.Fatal("too long accepted")
	}
	many := make([]string, 21)
	for i := range many {
		many[i] = strings.Repeat("a", i+1)
	}
	if _, err := cleanList("allergies", many); err == nil {
		t.Fatal("21 entries accepted")
	}
	if got, _ := cleanList("conditions", nil); got == nil || len(got) != 0 {
		t.Fatalf("nil should become an empty list: %#v", got)
	}
}

func TestVisitDecision(t *testing.T) {
	if o, err := visitDecision("", false); o != "returned_to_class" || err != nil {
		t.Fatalf("default: %s %v", o, err)
	}
	if _, err := visitDecision("sent_home", false); !errors.Is(err, errNotInformed) {
		t.Fatalf("sent home without telling anyone: %v", err)
	}
	if o, err := visitDecision("sent_home", true); o != "sent_home" || err != nil {
		t.Fatalf("sent home: %s %v", o, err)
	}
}
