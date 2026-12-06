package timetable

import (
	"cmp"
	"slices"

	"github.com/google/uuid"
)

// The timetable generator (5.12, D088): places a section's weekly lessons into free periods.
//
// Hard rules: one lesson per period; a teacher is never in two places at overlapping times (other sections'
// published timetables), never in a period they're unavailable, never over their maximum periods a day; the
// section's room is never double-booked. A subject gets at most ceil(periods ÷ teaching days) lessons a day so
// it spreads across the week. Branch and bound looks for the placement that leaves the fewest lessons out,
// within a step budget; candidates are tried best-first (the subject's emptiest day, no back-to-back repeats,
// the teacher's lightest day, earlier periods), so the first answer is usually the one kept.

// genCell is one free teaching period of the section.
type genCell struct {
	Day        int16
	PeriodID   uuid.UUID
	Start, End string
	Index      int // position within the day, for "back-to-back" checks
}

// genSubject is a subject still needing Need lessons, taught by Teacher (nil = nobody assigned yet).
type genSubject struct {
	ID      uuid.UUID
	Name    string
	Teacher *uuid.UUID
	Need    int
	// Already is how many lessons the subject keeps from the current timetable (fill mode), per day.
	Already map[int16]int
}

// genBusy is a time a teacher or room is taken.
type genBusy struct {
	Day        int16
	Start, End string
}

type genInput struct {
	Cells       []genCell
	Subjects    []genSubject
	Days        int
	TeacherBusy map[uuid.UUID][]genBusy
	RoomBusy    []genBusy
	// TeacherLoad is lessons a teacher already has on a day (other sections, plus kept lessons here).
	TeacherLoad map[uuid.UUID]map[int16]int
	TeacherMax  map[uuid.UUID]int
	// Taken marks kept lessons by day and index (for back-to-back checks): subject id.
	Taken map[int16]map[int]uuid.UUID
}

type genPlacement struct {
	Cell    genCell
	Subject uuid.UUID
	Teacher *uuid.UUID
}

type genUnit struct {
	subject int // index into Subjects
}

type solver struct {
	in       genInput
	units    []genUnit
	cap      []int // per subject, lessons a day
	used     []bool
	perDay   []map[int16]int // per subject
	tLoad    map[uuid.UUID]map[int16]int
	grid     map[int16]map[int]uuid.UUID
	cur      []int // cell per unit, -1 = left out
	best     []int
	bestMiss int
	steps    int
	budget   int
}

// generate places as many lessons as it can and returns them with the count left out per subject.
func generate(in genInput, budget int) ([]genPlacement, map[uuid.UUID]int) {
	slices.SortFunc(in.Cells, func(a, b genCell) int {
		return cmp.Or(cmp.Compare(a.Day, b.Day), cmp.Compare(a.Start, b.Start))
	})
	s := &solver{in: in, budget: budget, tLoad: map[uuid.UUID]map[int16]int{}, grid: map[int16]map[int]uuid.UUID{}}
	for t, days := range in.TeacherLoad {
		s.tLoad[t] = map[int16]int{}
		for d, n := range days {
			s.tLoad[t][d] = n
		}
	}
	for d, row := range in.Taken {
		s.grid[d] = map[int]uuid.UUID{}
		for i, sub := range row {
			s.grid[d][i] = sub
		}
	}
	days := max(in.Days, 1)
	s.cap = make([]int, len(in.Subjects))
	s.perDay = make([]map[int16]int, len(in.Subjects))
	for i, sub := range in.Subjects {
		total := sub.Need
		s.perDay[i] = map[int16]int{}
		for d, n := range sub.Already {
			total += n
			s.perDay[i][d] = n
		}
		s.cap[i] = (total + days - 1) / days
	}
	// Most constrained subjects first: fewest usable cells for their teacher, then most lessons.
	free := make([]int, len(in.Subjects))
	for i := range in.Subjects {
		for c := range in.Cells {
			if s.teacherFits(i, c) {
				free[i]++
			}
		}
	}
	order := make([]int, len(in.Subjects))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int {
		return cmp.Or(cmp.Compare(free[a]-in.Subjects[a].Need, free[b]-in.Subjects[b].Need),
			cmp.Compare(in.Subjects[b].Need, in.Subjects[a].Need), cmp.Compare(in.Subjects[a].Name, in.Subjects[b].Name))
	})
	for _, i := range order {
		for range in.Subjects[i].Need {
			s.units = append(s.units, genUnit{subject: i})
		}
	}
	s.used = make([]bool, len(in.Cells))
	s.cur = make([]int, len(s.units))
	s.bestMiss = len(s.units) + 1
	s.search(0, 0)

	out := []genPlacement{}
	missing := map[uuid.UUID]int{}
	for u, c := range s.best {
		sub := in.Subjects[s.units[u].subject]
		if c < 0 {
			missing[sub.ID]++
			continue
		}
		out = append(out, genPlacement{Cell: in.Cells[c], Subject: sub.ID, Teacher: sub.Teacher})
	}
	slices.SortFunc(out, func(a, b genPlacement) int {
		return cmp.Or(cmp.Compare(a.Cell.Day, b.Cell.Day), cmp.Compare(a.Cell.Start, b.Cell.Start))
	})
	return out, missing
}

// search places unit u onwards; miss is how many earlier units were left out.
func (s *solver) search(u, miss int) bool {
	s.steps++
	if miss >= s.bestMiss {
		return false
	}
	if u == len(s.units) {
		s.bestMiss = miss
		s.best = slices.Clone(s.cur)
		return miss == 0
	}
	if s.steps > s.budget && s.best != nil {
		return true // out of time: keep the best found so far
	}
	si := s.units[u].subject
	for _, c := range s.candidates(si) {
		s.place(u, si, c)
		done := s.search(u+1, miss)
		s.unplace(si, c)
		if done {
			return true
		}
		if s.steps > s.budget && s.best != nil {
			return true
		}
	}
	// Leave this lesson out and carry on (counts against the result).
	s.cur[u] = -1
	return s.search(u+1, miss+1)
}

func (s *solver) teacherFits(si, c int) bool {
	cell := s.in.Cells[c]
	t := s.in.Subjects[si].Teacher
	if t == nil {
		return true
	}
	for _, b := range s.in.TeacherBusy[*t] {
		if b.Day == cell.Day && overlaps(b.Start, b.End, cell.Start, cell.End) {
			return false
		}
	}
	return true
}

func (s *solver) fits(si, c int) bool {
	if s.used[c] {
		return false
	}
	cell := s.in.Cells[c]
	if s.perDay[si][cell.Day] >= s.cap[si] {
		return false
	}
	for _, b := range s.in.RoomBusy {
		if b.Day == cell.Day && overlaps(b.Start, b.End, cell.Start, cell.End) {
			return false
		}
	}
	if !s.teacherFits(si, c) {
		return false
	}
	if t := s.in.Subjects[si].Teacher; t != nil {
		if m, ok := s.in.TeacherMax[*t]; ok && s.tLoad[*t][cell.Day] >= m {
			return false
		}
	}
	return true
}

// candidates lists the cells unit's subject may take, best first.
func (s *solver) candidates(si int) []int {
	type cand struct{ c, day, adj, load int }
	var cs []cand
	t := s.in.Subjects[si].Teacher
	sid := s.in.Subjects[si].ID
	for c := range s.in.Cells {
		if !s.fits(si, c) {
			continue
		}
		cell := s.in.Cells[c]
		adj := 0
		if row := s.grid[cell.Day]; row != nil {
			if row[cell.Index-1] == sid {
				adj++
			}
			if row[cell.Index+1] == sid {
				adj++
			}
		}
		load := 0
		if t != nil {
			load = s.tLoad[*t][cell.Day]
		}
		cs = append(cs, cand{c, s.perDay[si][cell.Day], adj, load})
	}
	slices.SortStableFunc(cs, func(a, b cand) int {
		return cmp.Or(cmp.Compare(a.day, b.day), cmp.Compare(a.adj, b.adj), cmp.Compare(a.load, b.load), cmp.Compare(a.c, b.c))
	})
	out := make([]int, len(cs))
	for i, x := range cs {
		out[i] = x.c
	}
	return out
}

func (s *solver) place(u, si, c int) {
	cell := s.in.Cells[c]
	s.cur[u] = c
	s.used[c] = true
	s.perDay[si][cell.Day]++
	if s.grid[cell.Day] == nil {
		s.grid[cell.Day] = map[int]uuid.UUID{}
	}
	s.grid[cell.Day][cell.Index] = s.in.Subjects[si].ID
	if t := s.in.Subjects[si].Teacher; t != nil {
		if s.tLoad[*t] == nil {
			s.tLoad[*t] = map[int16]int{}
		}
		s.tLoad[*t][cell.Day]++
	}
}

func (s *solver) unplace(si, c int) {
	cell := s.in.Cells[c]
	s.used[c] = false
	s.perDay[si][cell.Day]--
	delete(s.grid[cell.Day], cell.Index)
	if t := s.in.Subjects[si].Teacher; t != nil {
		s.tLoad[*t][cell.Day]--
	}
}
