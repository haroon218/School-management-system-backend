package timetable

import (
	"fmt"
	"testing"

	"github.com/google/uuid"
)

// week builds days × periods cells, periods an hour apart from 08:00.
func week(days, periods int) []genCell {
	var cs []genCell
	for d := 1; d <= days; d++ {
		for p := range periods {
			cs = append(cs, genCell{Day: int16(d), PeriodID: uuid.New(), Index: p,
				Start: fmt.Sprintf("%02d:00", 8+p), End: fmt.Sprintf("%02d:50", 8+p)})
		}
	}
	return cs
}

func check(t *testing.T, in genInput, out []genPlacement) map[uuid.UUID]map[int16]int {
	t.Helper()
	seen := map[[2]any]bool{}
	per := map[uuid.UUID]map[int16]int{}
	for _, p := range out {
		k := [2]any{p.Cell.Day, p.Cell.Start}
		if seen[k] {
			t.Fatalf("two lessons in day %d at %s", p.Cell.Day, p.Cell.Start)
		}
		seen[k] = true
		if per[p.Subject] == nil {
			per[p.Subject] = map[int16]int{}
		}
		per[p.Subject][p.Cell.Day]++
		if p.Teacher != nil {
			for _, b := range in.TeacherBusy[*p.Teacher] {
				if b.Day == p.Cell.Day && overlaps(b.Start, b.End, p.Cell.Start, p.Cell.End) {
					t.Fatalf("teacher busy at day %d %s", p.Cell.Day, p.Cell.Start)
				}
			}
		}
	}
	return per
}

func TestGenerateSpreadsSubjects(t *testing.T) {
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	math, eng, urdu := uuid.New(), uuid.New(), uuid.New()
	in := genInput{Cells: week(5, 6), Days: 5, Subjects: []genSubject{
		{ID: math, Name: "Maths", Teacher: &a, Need: 7},
		{ID: eng, Name: "English", Teacher: &b, Need: 5},
		{ID: urdu, Name: "Urdu", Teacher: &c, Need: 4},
	}}
	out, missing := generate(in, 100_000)
	if len(missing) != 0 || len(out) != 16 {
		t.Fatalf("placed %d, missing %v", len(out), missing)
	}
	per := check(t, in, out)
	for d, n := range per[math] {
		if n > 2 {
			t.Fatalf("maths %d lessons on day %d (cap 2)", n, d)
		}
	}
	if len(per[eng]) != 5 {
		t.Fatalf("english should be daily: %v", per[eng])
	}
	// Two maths lessons on a day aren't back to back when there's room.
	idx := map[int16][]int{}
	for _, p := range out {
		if p.Subject == math {
			idx[p.Cell.Day] = append(idx[p.Cell.Day], p.Cell.Index)
		}
	}
	for d, is := range idx {
		if len(is) == 2 && (is[1]-is[0] == 1 || is[0]-is[1] == 1) {
			t.Fatalf("maths back to back on day %d: %v", d, is)
		}
	}
}

func TestGenerateRespectsTeacherBusyAndLimits(t *testing.T) {
	a := uuid.New()
	math := uuid.New()
	in := genInput{Cells: week(5, 4), Days: 5,
		Subjects: []genSubject{{ID: math, Name: "Maths", Teacher: &a, Need: 8}},
		// Teaching elsewhere in the first three periods every day; at most 2 periods a day, and already
		// 1 elsewhere, so only one more each day.
		TeacherBusy: map[uuid.UUID][]genBusy{},
		TeacherLoad: map[uuid.UUID]map[int16]int{a: {}},
		TeacherMax:  map[uuid.UUID]int{a: 2},
	}
	for d := int16(1); d <= 5; d++ {
		in.TeacherBusy[a] = append(in.TeacherBusy[a], genBusy{Day: d, Start: "08:00", End: "10:50"})
		in.TeacherLoad[a][d] = 1
	}
	out, missing := generate(in, 100_000)
	check(t, in, out)
	if len(out) != 5 || missing[math] != 3 {
		t.Fatalf("placed %d, missing %v", len(out), missing)
	}
	for _, p := range out {
		if p.Cell.Index != 3 {
			t.Fatalf("lesson outside the free period: %+v", p.Cell)
		}
	}
}

func TestGenerateRoomBusyAndBacktracking(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	s1, s2 := uuid.New(), uuid.New()
	cells := week(1, 3)
	// The room is taken in period 3; teacher a can only do period 1; teacher b is free.
	// Greedy order would give b period 1; backtracking must leave it to a.
	in := genInput{Cells: cells, Days: 1,
		Subjects: []genSubject{
			{ID: s2, Name: "B", Teacher: &b, Need: 1},
			{ID: s1, Name: "A", Teacher: &a, Need: 1},
		},
		TeacherBusy: map[uuid.UUID][]genBusy{a: {{Day: 1, Start: "09:00", End: "10:50"}}},
		RoomBusy:    []genBusy{{Day: 1, Start: "10:00", End: "10:50"}},
	}
	out, missing := generate(in, 100_000)
	check(t, in, out)
	if len(out) != 2 || len(missing) != 0 {
		t.Fatalf("placed %+v missing %v", out, missing)
	}
	for _, p := range out {
		if p.Cell.Index == 2 {
			t.Fatal("room was busy in period 3")
		}
	}
}

func TestGenerateFillKeepsExisting(t *testing.T) {
	math := uuid.New()
	cells := week(2, 3)
	in := genInput{Cells: cells[1:], Days: 2, // period 1 of day 1 is kept
		Subjects: []genSubject{{ID: math, Name: "Maths", Need: 2, Already: map[int16]int{1: 1}}},
		Taken:    map[int16]map[int]uuid.UUID{1: {0: math}},
	}
	out, missing := generate(in, 1000)
	if len(missing) != 0 || len(out) != 2 {
		t.Fatalf("placed %d missing %v", len(out), missing)
	}
	// Cap is ceil(3/2) = 2 a day: one more on day 1 (not next to the kept one), one on day 2.
	days := map[int16]int{}
	for _, p := range out {
		days[p.Cell.Day]++
		if p.Cell.Day == 1 && p.Cell.Index == 1 {
			t.Fatal("placed back to back with the kept lesson")
		}
	}
	if days[1] != 1 || days[2] != 1 {
		t.Fatalf("days: %v", days)
	}
}
