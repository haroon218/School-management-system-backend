package school

import "testing"

func TestLimitsAndMB(t *testing.T) {
	l := limits([]byte(`{"students":200,"branches":1}`))
	if l["students"] != 200 || l["branches"] != 1 || l["storage_mb"] != -1 || l["sms_credits"] != -1 {
		t.Fatalf("limits: %v", l)
	}
	if got := limits([]byte(`not json`))["students"]; got != -1 {
		t.Fatalf("bad json: %d", got)
	}
	for in, want := range map[int64]int64{0: 0, 1: 1, 1 << 20: 1, 1<<20 + 1: 2} {
		if got := mbUp(in); got != want {
			t.Errorf("mbUp(%d) = %d, want %d", in, got, want)
		}
	}
}
