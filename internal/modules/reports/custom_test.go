package reports

import (
	"encoding/base64"
	"encoding/json"
	"testing"
)

func TestFlattenCustom(t *testing.T) {
	raw := base64.StdEncoding.EncodeToString([]byte(`{"house":"Red","bus":true,"weight":42.5,"sports":["Cricket","Chess"]}`))
	rows := []map[string]any{{"student": "Ali", "custom_fields": raw}, {"student": "Sara", "custom_fields": nil}}
	cols := []Column{{Key: "cf_house"}, {Key: "cf_bus"}, {Key: "cf_weight"}, {Key: "cf_sports"}, {Key: "cf_missing"}}
	flattenCustom(rows, cols, true)
	r := rows[0]
	if _, ok := r["custom_fields"]; ok {
		t.Fatal("custom_fields should be removed")
	}
	if r["cf_house"] != "Red" || r["cf_bus"] != true || r["cf_weight"] != json.Number("42.5") || r["cf_sports"] != "Cricket, Chess" {
		t.Fatalf("unexpected row %+v", r)
	}
	if v, ok := r["cf_missing"]; !ok || v != nil {
		t.Fatalf("missing key should be present and nil, got %v", v)
	}
	if rows[1]["cf_house"] != nil {
		t.Fatalf("empty row should have nil values: %+v", rows[1])
	}
}
