package exams

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

func TestCheckSessions(t *testing.T) {
	ok := []Session{{Name: " Morning ", Start: "09:00", End: "12:00"}, {Name: "Afternoon", Start: "13:00", End: "15:30"}}
	if errs := checkSessions(ok); len(errs) != 0 {
		t.Fatalf("valid sessions: %v", errs)
	}
	if ok[0].Name != "Morning" {
		t.Fatalf("name not trimmed: %q", ok[0].Name)
	}
	bad := []Session{
		{Name: "", Start: "09:00", End: "12:00"},
		{Name: "B", Start: "9am", End: "12:00"},
		{Name: "C", Start: "12:00", End: "11:00"},
		{Name: "c", Start: "11:00", End: "13:00"},
	}
	codes := map[string]bool{}
	for _, e := range checkSessions(bad) {
		codes[e.Field+":"+e.Code] = true
	}
	for _, want := range []string{"sessions[0].name:required", "sessions[1].start:format", "sessions[2].end:after",
		"sessions[3].name:duplicate", "sessions[3].start:overlap"} {
		if !codes[want] {
			t.Errorf("missing %s in %v", want, codes)
		}
	}
	if errs := checkSessions(make([]Session, 5)); len(errs) != 1 || errs[0].Code != "max" {
		t.Fatalf("five sessions: %v", errs)
	}
}

func students(class uuid.UUID, n int) []seatStudent {
	out := make([]seatStudent, n)
	for i := range out {
		out[i] = seatStudent{enrollment: uuid.New(), class: class}
	}
	return out
}

func TestArrangeSeats(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	room1, room2 := uuid.New(), uuid.New()
	all := append(students(a, 6), students(b, 6)...)

	// Mixed, no gaps: 3 rows × 4 cols; columns alternate classes.
	got, short := arrangeSeats([]seatRoom{{room1, 3, 4}}, all, true, false)
	if short != 0 || len(got) != 12 {
		t.Fatalf("placed %d short %d", len(got), short)
	}
	classAt := map[[2]int]uuid.UUID{}
	cls := map[uuid.UUID]uuid.UUID{}
	for _, s := range all {
		cls[s.enrollment] = s.class
	}
	seatNos := map[int]bool{}
	for _, p := range got {
		classAt[[2]int{p.row, p.col}] = cls[p.enrollment]
		if seatNos[p.seatNo] {
			t.Fatalf("seat %d used twice", p.seatNo)
		}
		seatNos[p.seatNo] = true
		if p.seatNo != (p.row-1)*4+p.col {
			t.Fatalf("seat no %d at r%d c%d", p.seatNo, p.row, p.col)
		}
	}
	for r := 1; r <= 3; r++ {
		for c := 1; c < 4; c++ {
			if classAt[[2]int{r, c}] == classAt[[2]int{r, c + 1}] {
				t.Fatalf("row %d cols %d/%d share a class", r, c, c+1)
			}
		}
	}

	// Gaps halve a room: 3×4 with gaps seats 6, so 12 students need the second room.
	got, short = arrangeSeats([]seatRoom{{room1, 3, 4}, {room2, 3, 4}}, all, false, true)
	if short != 0 || len(got) != 12 {
		t.Fatalf("gap: placed %d short %d", len(got), short)
	}
	for _, p := range got {
		if p.col%2 == 0 {
			t.Fatalf("gap seat used at col %d", p.col)
		}
	}
	if got[0].room != room1 || got[11].room != room2 {
		t.Fatal("rooms filled out of order")
	}
	// Unmixed keeps order: the first room's first column is class A's first three.
	for i := 0; i < 3; i++ {
		if got[i].enrollment != all[i].enrollment || got[i].col != 1 || got[i].row != i+1 {
			t.Fatalf("unmixed order broken at %d", i)
		}
	}

	// Short of seats.
	if _, short = arrangeSeats([]seatRoom{{room1, 2, 2}}, all, true, false); short != 8 {
		t.Fatalf("short = %d", short)
	}

	// One class with mix on behaves like unmixed.
	one := students(a, 4)
	got, _ = arrangeSeats([]seatRoom{{room1, 2, 2}}, one, true, false)
	if len(got) != 4 || got[3].enrollment != one[3].enrollment {
		t.Fatal("single class mix")
	}
}

func TestSeatOrder(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	rows := []sqlc.ExExamStudentsRow{
		{EnrollmentID: uuid.New(), ClassID: a, SectionName: "A", RollNo: "10", FullName: "Zed", AdmissionNo: "5"},
		{EnrollmentID: uuid.New(), ClassID: a, SectionName: "A", RollNo: "2", FullName: "Amy", AdmissionNo: "9"},
		{EnrollmentID: uuid.New(), ClassID: b, SectionName: "A", RollNo: "1", FullName: "Bob", AdmissionNo: "1"},
	}
	got := seatOrder(rows, "roll")
	if got[0].enrollment != rows[1].EnrollmentID || got[2].enrollment != rows[2].EnrollmentID {
		t.Fatal("roll order: roll 2 before roll 10, classes kept in order")
	}
	got = seatOrder(rows, "admission")
	if got[0].enrollment != rows[0].EnrollmentID {
		t.Fatal("admission order")
	}
	got = seatOrder(rows, "name")
	if got[0].enrollment != rows[1].EnrollmentID {
		t.Fatal("name order")
	}
}

func TestPickStaff(t *testing.T) {
	r1, r2 := uuid.New(), uuid.New()
	plans := []*sittingPlan{
		{key: sittingKey{"2026-12-10", "09:00", "12:00"}, rooms: []uuid.UUID{r1, r2}},
		{key: sittingKey{"2026-12-11", "09:00", "12:00"}, rooms: []uuid.UUID{r1, r2}},
		{key: sittingKey{"2026-12-12", "09:00", "12:00"}, rooms: []uuid.UUID{r1}},
	}
	ali, bea, cal := IDName{uuid.New(), "Ali"}, IDName{uuid.New(), "Bea"}, IDName{uuid.New(), "Cal"}
	pool := []IDName{cal, bea, ali}
	none := func(uuid.UUID, *sittingPlan) bool { return false }
	got, short := pickStaff(plans, pool, 1, none)
	if short != 0 {
		t.Fatalf("short %d", short)
	}
	duties := map[uuid.UUID]int{}
	for _, sp := range plans {
		seen := map[uuid.UUID]bool{}
		for _, room := range sp.rooms {
			for _, s := range got[sp][room] {
				if seen[s.ID] {
					t.Fatal("same person twice in one sitting")
				}
				seen[s.ID] = true
				duties[s.ID]++
			}
		}
	}
	// Five duties over three people: 2, 2, 1.
	if duties[ali.ID]+duties[bea.ID]+duties[cal.ID] != 5 || duties[ali.ID] > 2 || duties[bea.ID] > 2 || duties[cal.ID] > 2 {
		t.Fatalf("unfair: %v", duties)
	}
	if got[plans[0]][r1][0] != ali {
		t.Fatal("ties go by name")
	}
	// Busy elsewhere and too few people: both rooms come up short (counted once per room).
	busy := func(id uuid.UUID, sp *sittingPlan) bool { return id == ali.ID && sp == plans[0] }
	got, short = pickStaff(plans[:1], []IDName{ali, bea}, 2, busy)
	if short != 2 || len(got[plans[0]][r1]) != 1 || got[plans[0]][r1][0] != bea {
		t.Fatalf("short %d, r1 %v", short, got[plans[0]][r1])
	}
}

func TestRoomCapacityChecks(t *testing.T) {
	hall, c1, c2 := uuid.New(), uuid.New(), uuid.New()
	d := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	timed := []slotPaper{
		{id: uuid.New(), classID: c1, date: d, start: "09:00", end: "12:00", room: hall, roomName: "Hall", capacity: 50},
		{id: uuid.New(), classID: c2, date: d, start: "10:00", end: "11:00", room: hall, roomName: "Hall", capacity: 50},
		{id: uuid.New(), classID: c2, date: d.AddDate(0, 0, 1), start: "09:00", end: "12:00", room: hall, roomName: "Hall", capacity: 50},
	}
	got := roomCapacityChecks(timed, map[uuid.UUID]int{c1: 30, c2: 25})
	if len(got) != 1 || len(got[0].PaperIDs) != 2 || got[0].Kind != "room_capacity" {
		t.Fatalf("checks: %+v", got)
	}
	if got := roomCapacityChecks(timed, map[uuid.UUID]int{c1: 20, c2: 25}); len(got) != 0 {
		t.Fatalf("fits: %+v", got)
	}
}

func TestGroupMyExams(t *testing.T) {
	x := uuid.New()
	rows := []sqlc.ExStudentExamPapersRow{
		{ExamID: x, ExamName: "Final", SubjectName: "English", RoomName: "Hall", SeatNo: 14},
		{ExamID: x, ExamName: "Final", SubjectName: "Maths", RoomName: "Hall", SeatNo: 14},
	}
	got := groupMyExams(rows)
	if len(got) != 1 || len(got[0].Papers) != 2 || got[0].SeatNo != 14 || got[0].SeatRoom != "Hall" {
		t.Fatalf("%+v", got)
	}
}
