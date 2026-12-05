package fees

import (
	"testing"
	"time"
)

func d(s string) time.Time { t, _ := time.Parse(time.DateOnly, s); return t }

func TestRideForMonth(t *testing.T) {
	rides := []ride{
		{from: d("2027-04-01"), to: d("2027-06-10"), fee: 3000, stop: "A"},
		{from: d("2027-06-11"), to: d("2028-03-31"), fee: 2500, stop: "B"},
	}
	cases := map[string]string{"2027-03-01": "", "2027-04-01": "A", "2027-05-01": "A", "2027-06-01": "B", "2027-07-01": "B", "2028-04-01": ""}
	for m, want := range cases {
		got := ""
		if r := rideForMonth(rides, d(m)); r != nil {
			got = r.stop
		}
		if got != want {
			t.Errorf("rideForMonth(%s) = %q, want %q", m, got, want)
		}
	}
}

func TestYearTransport(t *testing.T) {
	start, end := d("2027-04-01"), d("2028-03-31")
	rides := []ride{
		{from: d("2027-03-15"), to: d("2027-06-10"), fee: 3000}, // Apr–Jun inside the year: 3 months
		{from: d("2027-06-11"), to: d("2028-03-31"), fee: 2500}, // Jun–Mar: 10 months
	}
	if got := yearTransport(rides, start, end); got != 3*3000+10*2500 {
		t.Errorf("yearTransport = %d", got)
	}
	if got := yearTransport([]ride{{from: d("2028-05-01"), to: d("2028-06-01"), fee: 100}}, start, end); got != 0 {
		t.Errorf("outside the year = %d", got)
	}
}
