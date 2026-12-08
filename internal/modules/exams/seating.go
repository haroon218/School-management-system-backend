package exams

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// E3 (D096): exam sessions, date sheet checks and publishing, seating plans and the invigilation roster.

var (
	errNoSeatingRooms = apperr.Conflict("no_seating_rooms", "Add the rooms students sit in first.")
	errSeatingClosed  = apperr.Conflict("seating_closed", "Seating can only change before marks entry starts.")
	errNoStudents     = apperr.Conflict("no_students", "No students sit this exam yet.")
	errNoTimedPapers  = apperr.Conflict("no_timed_papers", "Give papers a date and time before planning invigilation.")
)

// ── Sessions ────────────────────────────────────────────────────────────

// Session is a named sitting the date sheet picks times from ("Morning 09:00–12:00").
type Session struct {
	Name  string `json:"name"`
	Start string `json:"start"`
	End   string `json:"end"`
}

func parseSessions(b []byte) []Session {
	out := []Session{}
	_ = json.Unmarshal(b, &out)
	if out == nil {
		out = []Session{}
	}
	return out
}

func sessionsJSON(ss []Session) string {
	if len(ss) == 0 {
		return ""
	}
	b, _ := json.Marshal(ss)
	return string(b)
}

// checkSessions: up to 4, named (unique, ≤ 30 characters), HH:MM, ending after they start, not overlapping.
func checkSessions(ss []Session) []apperr.FieldError {
	var errs []apperr.FieldError
	if len(ss) > 4 {
		return []apperr.FieldError{fe("sessions", "max", "Keep to four sessions a day.")}
	}
	names := map[string]bool{}
	for i := range ss {
		f := fmt.Sprintf("sessions[%d]", i)
		ss[i].Name = strings.TrimSpace(ss[i].Name)
		n := strings.ToLower(ss[i].Name)
		switch {
		case n == "" || utf8.RuneCountInString(n) > 30:
			errs = append(errs, fe(f+".name", "required", "Name the session (up to 30 characters)."))
		case names[n]:
			errs = append(errs, fe(f+".name", "duplicate", "Two sessions have this name."))
		}
		names[n] = true
		st, ok1 := hhmm(ss[i].Start)
		et, ok2 := hhmm(ss[i].End)
		if !ok1 || !ok2 {
			errs = append(errs, fe(f+".start", "format", "Use HH:MM times."))
			continue
		}
		if et <= st {
			errs = append(errs, fe(f+".end", "after", "A session must end after it starts."))
			continue
		}
		for j := 0; j < i; j++ {
			if overlaps(ss[j].Start, ss[j].End, ss[i].Start, ss[i].End) {
				errs = append(errs, fe(f+".start", "overlap", fmt.Sprintf("Overlaps %s.", ss[j].Name)))
			}
		}
	}
	return errs
}

// ── Publishing the date sheet ───────────────────────────────────────────

// DateSheetNotice tells a student's guardians that a date sheet is out.
type DateSheetNotice struct {
	StudentID uuid.UUID
	ExamName  string
	StartsOn  string
	Papers    int
}

// notifyDateSheet tells the guardians of everyone sitting the exam. ref de-duplicates.
func (s *Service) notifyDateSheet(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, examID uuid.UUID, ref string) (int, error) {
	if s.notify == nil {
		return 0, nil
	}
	x, err := q.ExGet(ctx, sqlc.ExGetParams{TenantID: p.TenantID, ID: examID})
	if err != nil {
		return 0, err
	}
	students, err := q.ExExamStudents(ctx, sqlc.ExExamStudentsParams{TenantID: p.TenantID, ExamID: examID})
	if err != nil {
		return 0, err
	}
	papers, err := q.ExPapers(ctx, sqlc.ExPapersParams{TenantID: p.TenantID, ExamID: examID})
	if err != nil {
		return 0, err
	}
	perClass := map[uuid.UUID]int{}
	for _, pp := range papers {
		perClass[pp.ClassID]++
	}
	starts := ""
	if x.StartDate.Valid {
		starts = x.StartDate.Time.Format("Mon 2 Jan")
	}
	notices := make([]DateSheetNotice, 0, len(students))
	for _, st := range students {
		notices = append(notices, DateSheetNotice{StudentID: st.StudentID, ExamName: x.Name, StartsOn: starts,
			Papers: perClass[st.ClassID]})
	}
	if len(notices) == 0 {
		return 0, nil
	}
	return len(notices), s.notify.DateSheetPublished(ctx, tx, p.TenantID, ref, notices)
}

// NotifyDateSheet re-sends the date sheet to families (after changes); at most once a day per exam.
func (s *Service) NotifyDateSheet(ctx context.Context, p *auth.Principal, examID uuid.UUID, m audit.Meta) (int, error) {
	var n int
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		x, err := s.exam(ctx, q, p, examID)
		if err != nil {
			return err
		}
		if x.Status == StatusDraft {
			return apperr.Conflict("date_sheet_draft", "Schedule the exam before sending its date sheet.")
		}
		today, _ := s.today(ctx, q, p.TenantID)
		if n, err = s.notifyDateSheet(ctx, tx, q, p, examID, fmt.Sprintf("date-sheet:%s:%s", examID, today.Format(time.DateOnly))); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "exams.date_sheet.notify", "exam", examID, &x.BranchID, nil, map[string]any{"students": n}, m)
	})
	return n, err
}

// ── Date sheet checks ───────────────────────────────────────────────────

// Check is a warning about the date sheet or seating; nothing blocks saving.
type Check struct {
	Kind     string      `json:"kind"` // same_day | room_capacity | room_busy | no_time | seating_short | unseated | no_invigilator
	Message  string      `json:"message"`
	PaperIDs []uuid.UUID `json:"paper_ids"`
}

type slotPaper struct {
	id         uuid.UUID
	classID    uuid.UUID
	label      string
	date       time.Time
	start, end string
	room       uuid.UUID
	roomName   string
	capacity   int
}

// DateSheetChecks lists what may go wrong on exam days: a class with two papers a day, a room holding more
// students than it seats or booked by another exam, papers without times or invigilators, seats short.
func (s *Service) DateSheetChecks(ctx context.Context, p *auth.Principal, examID uuid.UUID) ([]Check, error) {
	out := []Check{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		x, err := s.exam(ctx, q, p, examID)
		if err != nil {
			return err
		}
		papers, err := q.ExPapers(ctx, sqlc.ExPapersParams{TenantID: p.TenantID, ExamID: examID})
		if err != nil {
			return err
		}
		students, err := q.ExExamStudents(ctx, sqlc.ExExamStudentsParams{TenantID: p.TenantID, ExamID: examID})
		if err != nil {
			return err
		}
		rooms, err := q.ExRooms(ctx, sqlc.ExRoomsParams{TenantID: p.TenantID, BranchID: x.BranchID})
		if err != nil {
			return err
		}
		invs, err := q.ExInvigilators(ctx, sqlc.ExInvigilatorsParams{TenantID: p.TenantID, ExamID: examID})
		if err != nil {
			return err
		}
		seatRooms, err := q.ExSeatingRooms(ctx, sqlc.ExSeatingRoomsParams{TenantID: p.TenantID, ExamID: examID})
		if err != nil {
			return err
		}
		seats, err := q.ExSeats(ctx, sqlc.ExSeatsParams{TenantID: p.TenantID, ExamID: examID})
		if err != nil {
			return err
		}
		capOf := map[uuid.UUID]int{}
		for _, r := range rooms {
			if r.Capacity != nil {
				capOf[r.ID] = int(*r.Capacity)
			}
		}
		strength := map[uuid.UUID]int{}
		for _, st := range students {
			strength[st.ClassID]++
		}
		hasInv := map[uuid.UUID]bool{}
		for _, v := range invs {
			hasInv[v.ExamPaperID] = true
		}
		var timed []slotPaper
		var dates []pgtype.Date
		var roomIDs []uuid.UUID
		var noTime, noInv []uuid.UUID
		byClassDay := map[string][]sqlc.ExPapersRow{}
		for _, pp := range papers {
			if !pp.Date.Valid {
				continue
			}
			k := pp.ClassID.String() + pp.Date.Time.Format(time.DateOnly)
			byClassDay[k] = append(byClassDay[k], pp)
			if pp.StartTime == "" {
				noTime = append(noTime, pp.ID)
				continue
			}
			if !hasInv[pp.ID] {
				noInv = append(noInv, pp.ID)
			}
			sp := slotPaper{id: pp.ID, classID: pp.ClassID, label: pp.ClassName + " " + pp.SubjectName, date: pp.Date.Time,
				start: pp.StartTime, end: pp.EndTime, room: nilIfZero(pp.RoomID), roomName: pp.RoomName}
			if sp.room != uuid.Nil {
				sp.capacity = capOf[sp.room]
				roomIDs = append(roomIDs, sp.room)
			}
			timed = append(timed, sp)
			dates = append(dates, pp.Date)
		}
		// A class with more than one paper on a day.
		keys := make([]string, 0, len(byClassDay))
		for k := range byClassDay {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			list := byClassDay[k]
			if len(list) < 2 {
				continue
			}
			ids := make([]uuid.UUID, len(list))
			names := make([]string, len(list))
			for i, pp := range list {
				ids[i], names[i] = pp.ID, pp.SubjectName
			}
			out = append(out, Check{Kind: "same_day", PaperIDs: ids, Message: fmt.Sprintf("%s sits %d papers on %s (%s).",
				list[0].ClassName, len(list), list[0].Date.Time.Format("Mon 2 Jan"), strings.Join(names, ", "))})
		}
		out = append(out, roomCapacityChecks(timed, strength)...)
		// A room another exam uses at the same time.
		if len(roomIDs) > 0 {
			others, err := q.ExOtherRoomPapers(ctx, sqlc.ExOtherRoomPapersParams{TenantID: p.TenantID, ExamID: examID,
				RoomIds: roomIDs, Dates: dates})
			if err != nil {
				return err
			}
			for _, sp := range timed {
				for _, o := range others {
					if o.RoomID != nil && *o.RoomID == sp.room && o.Date.Time.Equal(sp.date) && overlaps(o.StartTime, o.EndTime, sp.start, sp.end) {
						out = append(out, Check{Kind: "room_busy", PaperIDs: []uuid.UUID{sp.id}, Message: fmt.Sprintf(
							"%s: %s is booked for %s %s (%s) at the same time.", sp.label, sp.roomName, o.ClassName, o.SubjectName, o.ExamName)})
					}
				}
			}
		}
		if len(noTime) > 0 {
			out = append(out, Check{Kind: "no_time", PaperIDs: noTime,
				Message: fmt.Sprintf("%d %s a date but no time.", len(noTime), pick(len(noTime), "paper has", "papers have"))})
		}
		if len(noInv) > 0 {
			out = append(out, Check{Kind: "no_invigilator", PaperIDs: noInv,
				Message: fmt.Sprintf("%d timed %s no invigilator.", len(noInv), pick(len(noInv), "paper has", "papers have"))})
		}
		// Seating: enough seats, and everyone seated.
		if len(seatRooms) > 0 {
			gap := seatingOptions(x.Seating).Gap
			total := 0
			for _, r := range seatRooms {
				total += len(usableSeats(int(r.Rows), int(r.Cols), gap))
			}
			if total < len(students) {
				out = append(out, Check{Kind: "seating_short", PaperIDs: []uuid.UUID{}, Message: fmt.Sprintf(
					"The seating rooms hold %d but %d students sit the exam.", total, len(students))})
			}
			if len(seats) > 0 && len(seats) < len(students) {
				out = append(out, Check{Kind: "unseated", PaperIDs: []uuid.UUID{}, Message: fmt.Sprintf(
					"%d %s no seat; generate the seating plan again.", len(students)-len(seats),
					pick(len(students)-len(seats), "student has", "students have"))})
			}
		}
		return nil
	})
	return out, err
}

// roomCapacityChecks: classes sitting in one room at overlapping times must fit its capacity.
func roomCapacityChecks(timed []slotPaper, strength map[uuid.UUID]int) []Check {
	var out []Check
	seen := map[uuid.UUID]bool{}
	for i, a := range timed {
		if a.room == uuid.Nil || a.capacity == 0 || seen[a.id] {
			continue
		}
		group := []slotPaper{a}
		classes := map[uuid.UUID]bool{a.classID: true}
		for _, b := range timed[i+1:] {
			if b.room == a.room && b.date.Equal(a.date) && overlaps(a.start, a.end, b.start, b.end) {
				group = append(group, b)
				classes[b.classID] = true
			}
		}
		n := 0
		for c := range classes {
			n += strength[c]
		}
		if n <= a.capacity {
			continue
		}
		ids := make([]uuid.UUID, len(group))
		for j, g := range group {
			ids[j] = g.id
			seen[g.id] = true
		}
		out = append(out, Check{Kind: "room_capacity", PaperIDs: ids, Message: fmt.Sprintf(
			"%s seats %d but %d students sit there on %s at %s.", a.roomName, a.capacity, n, a.date.Format("Mon 2 Jan"), a.start)})
	}
	return out
}

func pick(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// ── Seating ─────────────────────────────────────────────────────────────

// SeatingOptions steer the generator.
type SeatingOptions struct {
	Mix   bool   `json:"mix"`   // neighbouring columns hold different classes
	Gap   bool   `json:"gap"`   // leave every other seat in a row empty
	Order string `json:"order"` // roll | name | admission
}

func seatingOptions(b []byte) SeatingOptions {
	o := SeatingOptions{Mix: true, Order: "roll"}
	_ = json.Unmarshal(b, &o)
	if o.Order == "" {
		o.Order = "roll"
	}
	return o
}

// SeatingRoomInput adds a room to the plan with its grid.
type SeatingRoomInput struct {
	RoomID uuid.UUID `json:"room_id"`
	Rows   int       `json:"rows"`
	Cols   int       `json:"cols"`
}

// Seat is one student's place.
type Seat struct {
	SeatNo       int       `json:"seat_no"`
	Row          int       `json:"row"`
	Col          int       `json:"col"`
	EnrollmentID uuid.UUID `json:"enrollment_id"`
	StudentID    uuid.UUID `json:"student_id"`
	FullName     string    `json:"full_name"`
	AdmissionNo  string    `json:"admission_no"`
	RollNo       string    `json:"roll_no"`
	ClassID      uuid.UUID `json:"class_id"`
	ClassName    string    `json:"class_name"`
	SectionName  string    `json:"section_name"`
}

// SeatingRoom is a room of the plan with its seats.
type SeatingRoom struct {
	RoomID   uuid.UUID `json:"room_id"`
	Name     string    `json:"name"`
	Code     string    `json:"code"`
	Capacity *int32    `json:"capacity"`
	Rows     int       `json:"rows"`
	Cols     int       `json:"cols"`
	Usable   int       `json:"usable"` // seats the plan may use (half with gaps)
	Seats    []Seat    `json:"seats"`
}

// Seating is an exam's seating plan.
type Seating struct {
	Options  SeatingOptions `json:"options"`
	Rooms    []SeatingRoom  `json:"rooms"`
	Students int            `json:"students"`
	Seated   int            `json:"seated"`
	Editable bool           `json:"editable"`
}

func seatingEditable(status string) bool {
	return status == StatusDraft || status == StatusScheduled || status == StatusOngoing
}

// GetSeating returns the plan: rooms, seats and how many sit the exam.
func (s *Service) GetSeating(ctx context.Context, p *auth.Principal, examID uuid.UUID) (Seating, error) {
	var out Seating
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		x, err := s.exam(ctx, q, p, examID)
		if err != nil {
			return err
		}
		out, err = s.seating(ctx, q, p, x)
		return err
	})
	return out, err
}

func (s *Service) seating(ctx context.Context, q *sqlc.Queries, p *auth.Principal, x sqlc.ExGetRow) (Seating, error) {
	out := Seating{Options: seatingOptions(x.Seating), Rooms: []SeatingRoom{},
		Editable: seatingEditable(x.Status) && x.YearStatus != "closed"}
	rooms, err := q.ExSeatingRooms(ctx, sqlc.ExSeatingRoomsParams{TenantID: p.TenantID, ExamID: x.ID})
	if err != nil {
		return out, err
	}
	students, err := q.ExExamStudents(ctx, sqlc.ExExamStudentsParams{TenantID: p.TenantID, ExamID: x.ID})
	if err != nil {
		return out, err
	}
	seats, err := q.ExSeats(ctx, sqlc.ExSeatsParams{TenantID: p.TenantID, ExamID: x.ID})
	if err != nil {
		return out, err
	}
	out.Students = len(students)
	who := map[uuid.UUID]sqlc.ExExamStudentsRow{}
	for _, st := range students {
		who[st.EnrollmentID] = st
	}
	idx := map[uuid.UUID]int{}
	for i, r := range rooms {
		idx[r.ID] = i
		out.Rooms = append(out.Rooms, SeatingRoom{RoomID: r.RoomID, Name: r.RoomName, Code: r.RoomCode, Capacity: r.Capacity,
			Rows: int(r.Rows), Cols: int(r.Cols), Usable: len(usableSeats(int(r.Rows), int(r.Cols), out.Options.Gap)),
			Seats: []Seat{}})
	}
	for _, st := range seats {
		i, ok := idx[st.SeatingRoomID]
		w, known := who[st.EnrollmentID]
		if !ok || !known {
			continue // the student has left since the plan was made
		}
		out.Seated++
		out.Rooms[i].Seats = append(out.Rooms[i].Seats, Seat{SeatNo: int(st.SeatNo), Row: int(st.RowNo), Col: int(st.ColNo),
			EnrollmentID: w.EnrollmentID, StudentID: w.StudentID, FullName: w.FullName, AdmissionNo: w.AdmissionNo,
			RollNo: w.RollNo, ClassID: w.ClassID, ClassName: w.ClassName, SectionName: w.SectionName})
	}
	return out, nil
}

// SaveSeatingRooms replaces the plan's rooms (in order); seats are cleared.
func (s *Service) SaveSeatingRooms(ctx context.Context, p *auth.Principal, examID uuid.UUID, rooms []SeatingRoomInput, m audit.Meta) (Seating, error) {
	var out Seating
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		x, err := s.exam(ctx, q, p, examID)
		if err != nil {
			return err
		}
		if !seatingEditable(x.Status) || x.YearStatus == "closed" {
			return errSeatingClosed
		}
		var errs []apperr.FieldError
		if len(rooms) > 40 {
			errs = append(errs, fe("rooms", "max", "Use at most 40 rooms."))
		}
		seen := map[uuid.UUID]bool{}
		ids := make([]uuid.UUID, 0, len(rooms))
		for i, r := range rooms {
			f := fmt.Sprintf("rooms[%d]", i)
			if seen[r.RoomID] {
				errs = append(errs, fe(f+".room_id", "duplicate", "This room is listed twice."))
			}
			seen[r.RoomID] = true
			ids = append(ids, r.RoomID)
			if r.Rows < 1 || r.Rows > 50 {
				errs = append(errs, fe(f+".rows", "range", "Rows run from 1 to 50."))
			}
			if r.Cols < 1 || r.Cols > 30 {
				errs = append(errs, fe(f+".cols", "range", "Seats in a row run from 1 to 30."))
			}
		}
		if errs != nil {
			return apperr.Validation(errs)
		}
		if err := s.checkRefs(ctx, q, p, x.BranchID, nil, ids); err != nil {
			return err
		}
		if err := q.ExDeleteSeats(ctx, sqlc.ExDeleteSeatsParams{TenantID: p.TenantID, ExamID: examID}); err != nil {
			return err
		}
		if err := q.ExDeleteSeatingRooms(ctx, sqlc.ExDeleteSeatingRoomsParams{TenantID: p.TenantID, ExamID: examID}); err != nil {
			return err
		}
		arg := sqlc.ExInsertSeatingRoomsParams{TenantID: p.TenantID, ExamID: examID}
		for i, r := range rooms {
			arg.Ids = append(arg.Ids, newID())
			arg.RoomIds = append(arg.RoomIds, r.RoomID)
			arg.Rows = append(arg.Rows, int32(r.Rows))
			arg.Cols = append(arg.Cols, int32(r.Cols))
			arg.Positions = append(arg.Positions, int32(i))
		}
		if len(rooms) > 0 {
			if err := q.ExInsertSeatingRooms(ctx, arg); err != nil {
				return err
			}
		}
		if out, err = s.seating(ctx, q, p, x); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "exams.seating.rooms", "exam", examID, &x.BranchID, nil, map[string]any{"rooms": len(rooms)}, m)
	})
	return out, err
}

// seatStudent and seatRoom are the generator's inputs.
type seatStudent struct {
	enrollment uuid.UUID
	class      uuid.UUID
	key        string // sort key within a class
}

type seatRoom struct {
	id         uuid.UUID
	rows, cols int
}

type placed struct {
	room                 uuid.UUID
	enrollment           uuid.UUID
	seatNo, row, col     int
}

// usableSeats lists a room's seats in fill order: down each column (front to back), column by column.
// With gaps only every other column is used, so no two students sit side by side.
func usableSeats(rows, cols int, gap bool) [][2]int {
	var out [][2]int
	for c := 1; c <= cols; c++ {
		if gap && c%2 == 0 {
			continue
		}
		for r := 1; r <= rows; r++ {
			out = append(out, [2]int{r, c})
		}
	}
	return out
}

// arrangeSeats places students room by room. Students arrive in class order; with mix on, each column is
// filled from a different class in turn so neighbours sit different papers. Seat numbers run across each row.
func arrangeSeats(rooms []seatRoom, students []seatStudent, mix bool, gap bool) ([]placed, int) {
	// Queues per class, in first-seen order.
	var order []uuid.UUID
	queues := map[uuid.UUID][]seatStudent{}
	for _, st := range students {
		if _, ok := queues[st.class]; !ok {
			order = append(order, st.class)
		}
		queues[st.class] = append(queues[st.class], st)
	}
	var out []placed
	next := 0 // the class whose turn it is
	flat := students
	for _, r := range rooms {
		seats := usableSeats(r.rows, r.cols, gap)
		for i := 0; i < len(seats); {
			if len(out) == len(students) {
				return out, 0
			}
			col := seats[i][1]
			// The run of seats in this column.
			j := i
			for j < len(seats) && seats[j][1] == col {
				j++
			}
			if !mix || len(order) < 2 {
				for k := i; k < j && len(flat) > 0; k++ {
					st := flat[0]
					flat = flat[1:]
					out = append(out, placed{room: r.id, enrollment: st.enrollment, row: seats[k][0], col: seats[k][1],
						seatNo: (seats[k][0]-1)*r.cols + seats[k][1]})
				}
				i = j
				continue
			}
			// Mixed: this column takes the next class that still has students.
			var cls uuid.UUID
			for tries := 0; tries < len(order); tries++ {
				c := order[(next+tries)%len(order)]
				if len(queues[c]) > 0 {
					cls = c
					next = (next + tries + 1) % len(order)
					break
				}
			}
			for k := i; k < j && len(queues[cls]) > 0; k++ {
				st := queues[cls][0]
				queues[cls] = queues[cls][1:]
				out = append(out, placed{room: r.id, enrollment: st.enrollment, row: seats[k][0], col: seats[k][1],
					seatNo: (seats[k][0]-1)*r.cols + seats[k][1]})
			}
			i = j
		}
	}
	return out, len(students) - len(out)
}

// GenerateSeating seats everyone sitting the exam in the plan's rooms, replacing earlier seats.
func (s *Service) GenerateSeating(ctx context.Context, p *auth.Principal, examID uuid.UUID, opts SeatingOptions, m audit.Meta) (Seating, error) {
	var out Seating
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		x, err := s.exam(ctx, q, p, examID)
		if err != nil {
			return err
		}
		if !seatingEditable(x.Status) || x.YearStatus == "closed" {
			return errSeatingClosed
		}
		if !slices.Contains([]string{"roll", "name", "admission"}, opts.Order) {
			return apperr.Validation([]apperr.FieldError{fe("order", "oneof", "Order seats by roll, name or admission number.")})
		}
		rooms, err := q.ExSeatingRooms(ctx, sqlc.ExSeatingRoomsParams{TenantID: p.TenantID, ExamID: examID})
		if err != nil {
			return err
		}
		if len(rooms) == 0 {
			return errNoSeatingRooms
		}
		rows, err := q.ExExamStudents(ctx, sqlc.ExExamStudentsParams{TenantID: p.TenantID, ExamID: examID})
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return errNoStudents
		}
		students := seatOrder(rows, opts.Order)
		var sr []seatRoom
		for _, r := range rooms {
			sr = append(sr, seatRoom{id: r.ID, rows: int(r.Rows), cols: int(r.Cols)})
		}
		seats, short := arrangeSeats(sr, students, opts.Mix, opts.Gap)
		if short > 0 {
			return apperr.Conflict("seating_short", fmt.Sprintf("%d students sit the exam but the rooms seat %d. Add a room or more rows.",
				len(students), len(students)-short))
		}
		if err := q.ExDeleteSeats(ctx, sqlc.ExDeleteSeatsParams{TenantID: p.TenantID, ExamID: examID}); err != nil {
			return err
		}
		arg := sqlc.ExInsertSeatsParams{TenantID: p.TenantID, ExamID: examID}
		for _, st := range seats {
			arg.Ids = append(arg.Ids, newID())
			arg.SeatingRoomIds = append(arg.SeatingRoomIds, st.room)
			arg.EnrollmentIds = append(arg.EnrollmentIds, st.enrollment)
			arg.SeatNos = append(arg.SeatNos, int32(st.seatNo))
			arg.RowNos = append(arg.RowNos, int32(st.row))
			arg.ColNos = append(arg.ColNos, int32(st.col))
		}
		if err := q.ExInsertSeats(ctx, arg); err != nil {
			return err
		}
		b, _ := json.Marshal(opts)
		if err := q.ExSetSeating(ctx, sqlc.ExSetSeatingParams{TenantID: p.TenantID, ID: examID, Seating: string(b), UserID: &p.UserID}); err != nil {
			return err
		}
		x.Seating = b
		if out, err = s.seating(ctx, q, p, x); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "exams.seating.generate", "exam", examID, &x.BranchID, nil,
			map[string]any{"students": len(seats), "rooms": len(rooms), "options": opts}, m)
	})
	return out, err
}

// ClearSeating removes every seat (rooms stay).
func (s *Service) ClearSeating(ctx context.Context, p *auth.Principal, examID uuid.UUID, m audit.Meta) (Seating, error) {
	var out Seating
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		x, err := s.exam(ctx, q, p, examID)
		if err != nil {
			return err
		}
		if !seatingEditable(x.Status) || x.YearStatus == "closed" {
			return errSeatingClosed
		}
		if err := q.ExDeleteSeats(ctx, sqlc.ExDeleteSeatsParams{TenantID: p.TenantID, ExamID: examID}); err != nil {
			return err
		}
		if out, err = s.seating(ctx, q, p, x); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "exams.seating.clear", "exam", examID, &x.BranchID, nil, nil, m)
	})
	return out, err
}

// seatOrder keeps class order (and section order within a class) and sorts students within it.
func seatOrder(rows []sqlc.ExExamStudentsRow, order string) []seatStudent {
	out := make([]seatStudent, len(rows))
	for i, r := range rows {
		k := fmt.Sprintf("%s|%012s|%s", r.SectionName, r.RollNo, strings.ToLower(r.FullName))
		switch order {
		case "name":
			k = strings.ToLower(r.FullName) + "|" + r.AdmissionNo
		case "admission":
			k = fmt.Sprintf("%020s", r.AdmissionNo)
		}
		out[i] = seatStudent{enrollment: r.EnrollmentID, class: r.ClassID, key: k}
	}
	// Rows already come in class order; sort within each class.
	return sortWithinClass(out)
}

// sortWithinClass sorts each class's run by key, keeping the runs in place.
func sortWithinClass(in []seatStudent) []seatStudent {
	for i := 0; i < len(in); {
		j := i
		for j < len(in) && in[j].class == in[i].class {
			j++
		}
		slices.SortStableFunc(in[i:j], func(a, b seatStudent) int { return strings.Compare(a.key, b.key) })
		i = j
	}
	return in
}

// ── Invigilation roster ─────────────────────────────────────────────────

// Duty is one room of one sitting.
type Duty struct {
	RoomID   uuid.UUID `json:"room_id"`
	RoomName string    `json:"room_name"`
	Students int       `json:"students"`
	Staff    []IDName  `json:"staff"`
}

// Sitting is the papers that run at one time.
type Sitting struct {
	Date   Date     `json:"date"`
	Start  string   `json:"start"`
	End    string   `json:"end"`
	Papers []string `json:"papers"`
	Rooms  []Duty   `json:"rooms"`
}

// StaffLoad counts a person's duties in this exam.
type StaffLoad struct {
	EmployeeID uuid.UUID `json:"employee_id"`
	FullName   string    `json:"full_name"`
	Duties     int       `json:"duties"`
}

// Roster is the invigilation plan for an exam.
type Roster struct {
	Sittings []Sitting   `json:"sittings"`
	Load     []StaffLoad `json:"load"`
	Short    int         `json:"short"` // room-sittings with fewer invigilators than asked (after auto-assign)
}

type sittingKey struct {
	date       string
	start, end string
}

type sittingPlan struct {
	key    sittingKey
	date   time.Time
	papers []sqlc.ExPapersRow
	rooms  []uuid.UUID
	names  map[uuid.UUID]string
	count  map[uuid.UUID]int
	// papersIn lists, per room, the papers whose students sit there.
	papersIn map[uuid.UUID][]sqlc.ExPapersRow
}

// sittings groups timed papers by date and time and works out the rooms each sitting uses: the seating plan's
// rooms holding students of those classes, or else the papers' own rooms.
func (s *Service) sittings(ctx context.Context, q *sqlc.Queries, p *auth.Principal, examID uuid.UUID) ([]*sittingPlan, error) {
	papers, err := q.ExPapers(ctx, sqlc.ExPapersParams{TenantID: p.TenantID, ExamID: examID})
	if err != nil {
		return nil, err
	}
	seatRooms, err := q.ExSeatingRooms(ctx, sqlc.ExSeatingRoomsParams{TenantID: p.TenantID, ExamID: examID})
	if err != nil {
		return nil, err
	}
	seats, err := q.ExSeats(ctx, sqlc.ExSeatsParams{TenantID: p.TenantID, ExamID: examID})
	if err != nil {
		return nil, err
	}
	students, err := q.ExExamStudents(ctx, sqlc.ExExamStudentsParams{TenantID: p.TenantID, ExamID: examID})
	if err != nil {
		return nil, err
	}
	classOf := map[uuid.UUID]uuid.UUID{}
	for _, st := range students {
		classOf[st.EnrollmentID] = st.ClassID
	}
	roomOfSeating := map[uuid.UUID]uuid.UUID{}
	roomName := map[uuid.UUID]string{}
	for _, r := range seatRooms {
		roomOfSeating[r.ID] = r.RoomID
		roomName[r.RoomID] = r.RoomName
	}
	// class → room → students seated there
	classRooms := map[uuid.UUID]map[uuid.UUID]int{}
	for _, st := range seats {
		c, ok := classOf[st.EnrollmentID]
		if !ok {
			continue
		}
		room := roomOfSeating[st.SeatingRoomID]
		if classRooms[c] == nil {
			classRooms[c] = map[uuid.UUID]int{}
		}
		classRooms[c][room]++
	}
	strength := map[uuid.UUID]int{}
	for _, st := range students {
		strength[st.ClassID]++
	}
	var out []*sittingPlan
	byKey := map[sittingKey]*sittingPlan{}
	for _, pp := range papers {
		if !pp.Date.Valid || pp.StartTime == "" {
			continue
		}
		k := sittingKey{pp.Date.Time.Format(time.DateOnly), pp.StartTime, pp.EndTime}
		sp := byKey[k]
		if sp == nil {
			sp = &sittingPlan{key: k, date: pp.Date.Time, names: map[uuid.UUID]string{}, count: map[uuid.UUID]int{},
				papersIn: map[uuid.UUID][]sqlc.ExPapersRow{}}
			byKey[k] = sp
			out = append(out, sp)
		}
		sp.papers = append(sp.papers, pp)
		add := func(room uuid.UUID, name string, n int) {
			if _, ok := sp.count[room]; !ok {
				sp.rooms = append(sp.rooms, room)
				sp.names[room] = name
			}
			sp.count[room] += n
			sp.papersIn[room] = append(sp.papersIn[room], pp)
		}
		if rooms := classRooms[pp.ClassID]; len(rooms) > 0 {
			ids := make([]uuid.UUID, 0, len(rooms))
			for r := range rooms {
				ids = append(ids, r)
			}
			slices.SortFunc(ids, func(a, b uuid.UUID) int { return strings.Compare(roomName[a], roomName[b]) })
			for _, r := range ids {
				add(r, roomName[r], rooms[r])
			}
		} else if pp.RoomID != nil {
			add(*pp.RoomID, pp.RoomName, strength[pp.ClassID])
		}
	}
	slices.SortFunc(out, func(a, b *sittingPlan) int {
		return strings.Compare(a.key.date+a.key.start, b.key.date+b.key.start)
	})
	return out, nil
}

// GetRoster shows who invigilates where at each sitting, and each person's load.
func (s *Service) GetRoster(ctx context.Context, p *auth.Principal, examID uuid.UUID) (Roster, error) {
	var out Roster
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if _, err := s.exam(ctx, q, p, examID); err != nil {
			return err
		}
		var err error
		out, err = s.roster(ctx, q, p, examID)
		return err
	})
	return out, err
}

func (s *Service) roster(ctx context.Context, q *sqlc.Queries, p *auth.Principal, examID uuid.UUID) (Roster, error) {
	out := Roster{Sittings: []Sitting{}, Load: []StaffLoad{}}
	plans, err := s.sittings(ctx, q, p, examID)
	if err != nil {
		return out, err
	}
	invs, err := q.ExInvigilators(ctx, sqlc.ExInvigilatorsParams{TenantID: p.TenantID, ExamID: examID})
	if err != nil {
		return out, err
	}
	byPaper := map[uuid.UUID][]sqlc.ExInvigilatorsRow{}
	for _, v := range invs {
		byPaper[v.ExamPaperID] = append(byPaper[v.ExamPaperID], v)
	}
	load := map[uuid.UUID]*StaffLoad{}
	for _, sp := range plans {
		st := Sitting{Date: Date{sp.date}, Start: sp.key.start, End: sp.key.end, Papers: []string{}, Rooms: []Duty{}}
		for _, pp := range sp.papers {
			st.Papers = append(st.Papers, pp.ClassName+" "+pp.SubjectName)
		}
		for _, room := range sp.rooms {
			d := Duty{RoomID: room, RoomName: sp.names[room], Students: sp.count[room], Staff: []IDName{}}
			seen := map[uuid.UUID]bool{}
			for _, pp := range sp.papersIn[room] {
				for _, v := range byPaper[pp.ID] {
					// An invigilator with no room supervises the paper's own room.
					if seen[v.EmployeeID] || (v.RoomID != nil && *v.RoomID != room) || (v.RoomID == nil && nilIfZero(pp.RoomID) != room) {
						continue
					}
					seen[v.EmployeeID] = true
					d.Staff = append(d.Staff, IDName{ID: v.EmployeeID, Name: v.FullName})
					if load[v.EmployeeID] == nil {
						load[v.EmployeeID] = &StaffLoad{EmployeeID: v.EmployeeID, FullName: v.FullName}
					}
					load[v.EmployeeID].Duties++
				}
			}
			st.Rooms = append(st.Rooms, d)
		}
		out.Sittings = append(out.Sittings, st)
	}
	for _, l := range load {
		out.Load = append(out.Load, *l)
	}
	slices.SortFunc(out.Load, func(a, b StaffLoad) int {
		if a.Duties != b.Duties {
			return b.Duties - a.Duties
		}
		return strings.Compare(a.FullName, b.FullName)
	})
	return out, nil
}

// AutoInvigilateInput picks the staff pool and how many per room.
type AutoInvigilateInput struct {
	StaffIDs []uuid.UUID `json:"staff_ids"`
	PerRoom  int         `json:"per_room"`
}

// pickStaff chooses per-room invigilators for each sitting from the pool: fewest duties first (then name), never
// twice in one sitting, never while busy elsewhere. It returns room assignments and the number of short rooms.
func pickStaff(plans []*sittingPlan, pool []IDName, perRoom int, busy func(staff uuid.UUID, sp *sittingPlan) bool) (map[*sittingPlan]map[uuid.UUID][]IDName, int) {
	duties := map[uuid.UUID]int{}
	out := map[*sittingPlan]map[uuid.UUID][]IDName{}
	short := 0
	for _, sp := range plans {
		used := map[uuid.UUID]bool{}
		out[sp] = map[uuid.UUID][]IDName{}
		for _, room := range sp.rooms {
			for n := 0; n < perRoom; n++ {
				best := -1
				for i, c := range pool {
					if used[c.ID] || busy(c.ID, sp) {
						continue
					}
					if best < 0 || duties[c.ID] < duties[pool[best].ID] ||
						(duties[c.ID] == duties[pool[best].ID] && c.Name < pool[best].Name) {
						best = i
					}
				}
				if best < 0 {
					short++
					break
				}
				c := pool[best]
				used[c.ID] = true
				duties[c.ID]++
				out[sp][room] = append(out[sp][room], c)
			}
		}
	}
	return out, short
}

// AutoInvigilate replaces every invigilator of the exam with a fair roster from the pool.
func (s *Service) AutoInvigilate(ctx context.Context, p *auth.Principal, examID uuid.UUID, in AutoInvigilateInput, m audit.Meta) (Roster, error) {
	var out Roster
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		x, err := s.exam(ctx, q, p, examID)
		if err != nil {
			return err
		}
		if x.YearStatus == "closed" {
			return errYearClosed
		}
		var errs []apperr.FieldError
		if in.PerRoom < 1 || in.PerRoom > 3 {
			errs = append(errs, fe("per_room", "range", "Put one to three invigilators in a room."))
		}
		if len(in.StaffIDs) == 0 || len(in.StaffIDs) > 300 {
			errs = append(errs, fe("staff_ids", "required", "Pick the staff who can invigilate."))
		}
		if errs != nil {
			return apperr.Validation(errs)
		}
		if err := s.checkRefs(ctx, q, p, x.BranchID, in.StaffIDs, nil); err != nil {
			return err
		}
		plans, err := s.sittings(ctx, q, p, examID)
		if err != nil {
			return err
		}
		if len(plans) == 0 {
			return errNoTimedPapers
		}
		staff, err := q.ExStaff(ctx, sqlc.ExStaffParams{TenantID: p.TenantID, BranchID: x.BranchID})
		if err != nil {
			return err
		}
		want := map[uuid.UUID]bool{}
		for _, id := range in.StaffIDs {
			want[id] = true
		}
		var pool []IDName
		for _, st := range staff {
			if want[st.ID] {
				pool = append(pool, IDName{ID: st.ID, Name: st.FullName})
			}
		}
		var dates []pgtype.Date
		for _, sp := range plans {
			dates = append(dates, pgtype.Date{Time: sp.date, Valid: true})
		}
		others, err := q.ExOtherInvigilations(ctx, sqlc.ExOtherInvigilationsParams{TenantID: p.TenantID,
			EmployeeIds: in.StaffIDs, ExamID: examID, Dates: dates})
		if err != nil {
			return err
		}
		busy := func(id uuid.UUID, sp *sittingPlan) bool {
			for _, o := range others {
				if o.EmployeeID == id && o.Date.Time.Equal(sp.date) && overlaps(o.StartTime, o.EndTime, sp.key.start, sp.key.end) {
					return true
				}
			}
			return false
		}
		picked, short := pickStaff(plans, pool, in.PerRoom, busy)
		if err := q.ExDeleteInvigilators(ctx, sqlc.ExDeleteInvigilatorsParams{TenantID: p.TenantID, ExamID: examID}); err != nil {
			return err
		}
		arg := sqlc.ExInsertInvigilatorsParams{TenantID: p.TenantID, ExamID: examID}
		type pe struct{ paper, emp uuid.UUID }
		done := map[pe]bool{}
		for _, sp := range plans {
			for _, room := range sp.rooms {
				for _, st := range picked[sp][room] {
					for _, pp := range sp.papersIn[room] {
						if done[pe{pp.ID, st.ID}] {
							continue
						}
						done[pe{pp.ID, st.ID}] = true
						arg.Ids = append(arg.Ids, newID())
						arg.ClassIds = append(arg.ClassIds, pp.ClassID)
						arg.SubjectIds = append(arg.SubjectIds, pp.SubjectID)
						arg.EmployeeIds = append(arg.EmployeeIds, st.ID)
						arg.RoomIds = append(arg.RoomIds, room)
					}
				}
			}
		}
		if len(arg.Ids) > 0 {
			if err := q.ExInsertInvigilators(ctx, arg); err != nil {
				return err
			}
		}
		if out, err = s.roster(ctx, q, p, examID); err != nil {
			return err
		}
		out.Short = short
		return s.audit(ctx, tx, p, "exams.invigilation.auto", "exam", examID, &x.BranchID, nil,
			map[string]any{"staff": len(pool), "per_room": in.PerRoom, "short": short}, m)
	})
	return out, err
}

// ── Families ────────────────────────────────────────────────────────────

// MyPaper is a paper on a child's date sheet.
type MyPaper struct {
	Subject string `json:"subject"`
	Date    *Date  `json:"date"`
	Start   string `json:"start"`
	End     string `json:"end"`
	Room    string `json:"room"`
}

// MyExam is a date sheet as a family sees it, with the child's seat.
type MyExam struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Status    string    `json:"status"`
	StartDate *Date     `json:"start_date"`
	EndDate   *Date     `json:"end_date"`
	ClassName string    `json:"class_name"`
	SeatNo    int       `json:"seat_no"` // 0 = no seat yet
	SeatRoom  string    `json:"seat_room"`
	Papers    []MyPaper `json:"papers"`
}

// MyExams lists a guardian's child's date sheets (every exam past draft), latest first.
func (s *Service) MyExams(ctx context.Context, p *auth.Principal, studentID uuid.UUID) ([]MyExam, error) {
	out := []MyExam{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		ok, err := q.ResGuardianOf(ctx, sqlc.ResGuardianOfParams{TenantID: p.TenantID, StudentID: studentID, UserID: &p.UserID})
		if err != nil {
			return err
		}
		if !ok {
			return apperr.NotFound("Student")
		}
		rows, err := q.ExStudentExamPapers(ctx, sqlc.ExStudentExamPapersParams{TenantID: p.TenantID, StudentID: studentID})
		if err != nil {
			return err
		}
		out = groupMyExams(rows)
		return nil
	})
	return out, err
}

func groupMyExams(rows []sqlc.ExStudentExamPapersRow) []MyExam {
	out := []MyExam{}
	idx := map[uuid.UUID]int{}
	for _, r := range rows {
		i, ok := idx[r.ExamID]
		if !ok {
			i = len(out)
			idx[r.ExamID] = i
			out = append(out, MyExam{ID: r.ExamID, Name: r.ExamName, Status: r.ExamStatus, StartDate: dateOf(r.StartDate),
				EndDate: dateOf(r.EndDate), ClassName: r.ClassName, Papers: []MyPaper{}})
		}
		// A seat means the seating room replaces each paper's room.
		room := r.RoomName
		if r.SeatNo > 0 {
			out[i].SeatNo, out[i].SeatRoom = int(r.SeatNo), r.RoomName
		}
		out[i].Papers = append(out[i].Papers, MyPaper{Subject: r.SubjectName, Date: dateOf(r.Date), Start: r.StartTime,
			End: r.EndTime, Room: room})
	}
	return out
}
