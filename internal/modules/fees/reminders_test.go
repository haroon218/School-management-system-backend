package fees

import "testing"

func TestFormatMinor(t *testing.T) {
	cases := map[int64]string{0: "PKR 0", 50: "PKR 0.50", 1250000: "PKR 12,500", 123456789: "PKR 1,234,567.89", -1005: "PKR -10.05"}
	for in, want := range cases {
		if got := formatMinor(in, "PKR"); got != want {
			t.Errorf("formatMinor(%d) = %q, want %q", in, got, want)
		}
	}
	if got := formatMinor(100000, ""); got != "1,000" {
		t.Errorf("no currency: %q", got)
	}
}
