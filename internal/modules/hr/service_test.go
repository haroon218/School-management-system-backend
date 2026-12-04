package hr

import (
	"encoding/json"
	"testing"
	"time"
)

func TestValidateDraft(t *testing.T) {
	now := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	future := now.AddDate(1, 0, 0)
	ok := draft{address: []byte(`{}`), quals: []byte(`[]`), custom: []byte(`{}`)}
	if err := validateDraft(&ok, now); err != nil {
		t.Fatal(err)
	}
	cases := map[string]draft{
		"future dob":       {dob: &future},
		"quals not array":  {quals: []byte(`{}`)},
		"address not obj":  {address: []byte(`[1]`)},
		"emergency string": {emergency: []byte(`"x"`)},
	}
	for name, d := range cases {
		if err := validateDraft(&d, now); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
	if string(rawOr(json.RawMessage("null"), "{}")) != "{}" || string(rawOr(nil, "[]")) != "[]" {
		t.Error("rawOr")
	}
	if b, _ := (Date{}).MarshalJSON(); string(b) != "null" {
		t.Error("zero date should be null")
	}
}
