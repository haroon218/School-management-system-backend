// Package clock abstracts time so services stay deterministic in tests.
package clock

import "time"

// Clock returns the current time.
type Clock interface{ Now() time.Time }

// System is the real clock (UTC).
type System struct{}

// Now returns the current UTC time.
func (System) Now() time.Time { return time.Now().UTC() }

// Fixed is a test clock that always returns T.
type Fixed struct{ T time.Time }

// Now returns the fixed time.
func (f Fixed) Now() time.Time { return f.T }

// DateIn is the calendar date of t in the IANA time zone tz, as UTC midnight (how dates are stored). An unknown
// zone falls back to UTC. Use it for "today" defaults so a school east of UTC doesn't get yesterday's date.
func DateIn(t time.Time, tz string) time.Time {
	loc, err := time.LoadLocation(tz)
	if err != nil || tz == "" {
		loc = time.UTC
	}
	l := t.In(loc)
	return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, time.UTC)
}
