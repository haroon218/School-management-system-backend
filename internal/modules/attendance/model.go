package attendance

import (
	"encoding/json"
	"math"
	"slices"
	"time"

	"github.com/google/uuid"
)

// Student and staff statuses (DB CHECK constraints mirror these).
var (
	StudentStatuses = []string{"present", "absent", "late", "half_day", "leave", "excused"}
	StaffStatuses   = []string{"present", "absent", "late", "half_day", "leave"}
)

// Date is a calendar date written as YYYY-MM-DD.
type Date struct{ time.Time }

// MarshalJSON writes YYYY-MM-DD.
func (d Date) MarshalJSON() ([]byte, error) { return json.Marshal(d.Format(time.DateOnly)) }

// Counts tallies marks by status.
type Counts struct {
	Present int32 `json:"present"`
	Absent  int32 `json:"absent"`
	Late    int32 `json:"late"`
	HalfDay int32 `json:"half_day"`
	Leave   int32 `json:"leave"`
	Excused int32 `json:"excused"`
	Total   int32 `json:"total"`
}

func (c *Counts) add(status string, n int32) {
	switch status {
	case "present":
		c.Present += n
	case "absent":
		c.Absent += n
	case "late":
		c.Late += n
	case "half_day":
		c.HalfDay += n
	case "leave":
		c.Leave += n
	case "excused":
		c.Excused += n
	default:
		return
	}
	c.Total += n
}

func (c *Counts) merge(o Counts) {
	c.Present += o.Present
	c.Absent += o.Absent
	c.Late += o.Late
	c.HalfDay += o.HalfDay
	c.Leave += o.Leave
	c.Excused += o.Excused
	c.Total += o.Total
}

// Percentage is attendance % to one decimal: (present + late + ½ half-day) over marked days that are
// not excused. Leave counts as absent. nil when nothing countable was marked.
func (c Counts) Percentage() *float64 {
	den := c.Total - c.Excused
	if den <= 0 {
		return nil
	}
	num := float64(c.Present+c.Late) + float64(c.HalfDay)/2
	v := math.Round(num/float64(den)*1000) / 10
	return &v
}

// Edit blocks: why a date can't be marked as-is. Hard blocks never pass; soft ones pass with override.
const (
	blockFuture     = "future"
	blockOutOfYear  = "out_of_year"
	blockYearClosed = "year_closed"
	blockClosedDay  = "closed_day"
	blockLocked     = "locked"
	blockWindow     = "edit_window"
)

func hardBlock(b string) bool { return b == blockFuture || b == blockOutOfYear }

// editRules is what decides whether a date's attendance can change.
type editRules struct {
	date, today        time.Time
	yearStart, yearEnd time.Time // zero = no year (staff)
	yearClosed         bool
	closedDay          bool
	locked             bool
	windowDays         int
}

// block returns the first reason the date can't be edited freely, or "".
func (r editRules) block() string {
	switch {
	case r.date.After(r.today):
		return blockFuture
	case !r.yearStart.IsZero() && (r.date.Before(r.yearStart) || r.date.After(r.yearEnd)):
		return blockOutOfYear
	case r.yearClosed:
		return blockYearClosed
	case r.closedDay:
		return blockClosedDay
	case r.locked:
		return blockLocked
	case r.today.Sub(r.date) > time.Duration(r.windowDays)*24*time.Hour:
		return blockWindow
	}
	return ""
}

// mark is one row to write.
type mark struct {
	id       uuid.UUID // person (student or employee)
	status   string
	remarks  string
	early    bool // staff only (D106)
	overtime int
}

// fill gives everyone on the roster a status: the explicit one, else def. Unknown or repeated ids are
// returned by index so the caller can report them.
func fill(roster []uuid.UUID, explicit []mark, def string) (out []mark, unknown, dup []int) {
	idx := make(map[uuid.UUID]int, len(explicit))
	for i, m := range explicit {
		if !slices.Contains(roster, m.id) {
			unknown = append(unknown, i)
			continue
		}
		if _, seen := idx[m.id]; seen {
			dup = append(dup, i)
			continue
		}
		idx[m.id] = i
	}
	out = make([]mark, 0, len(roster))
	for _, id := range roster {
		if i, ok := idx[id]; ok {
			out = append(out, explicit[i])
		} else {
			out = append(out, mark{id: id, status: def})
		}
	}
	return out, unknown, dup
}

// monthDays lists the dates of month (YYYY-MM) that fall within [from, to].
func monthDays(month time.Time, from, to time.Time) []time.Time {
	var out []time.Time
	for d := month; d.Month() == month.Month(); d = d.AddDate(0, 0, 1) {
		if !d.Before(from) && !d.After(to) {
			out = append(out, d)
		}
	}
	return out
}
