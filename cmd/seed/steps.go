package main

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// ─────────────────────────────── Timetable ───────────────────────────────

func (s *seed) timetable() {
	periods := []obj{}
	slots := [][2]string{{"08:00", "08:40"}, {"08:40", "09:20"}, {"09:20", "10:00"}, {"10:00", "10:30"}, {"10:30", "11:10"}, {"11:10", "11:50"}, {"11:50", "12:30"}, {"12:30", "13:10"}}
	p := 0
	for i, sl := range slots {
		if i == 3 {
			periods = append(periods, obj{"name": "Break", "start_time": sl[0], "end_time": sl[1], "is_break": true})
			continue
		}
		p++
		periods = append(periods, obj{"name": fmt.Sprintf("Period %d", p), "start_time": sl[0], "end_time": sl[1]})
	}
	bs := s.a.post("/timetable/bell-schedules", obj{"branch_id": s.branchID, "academic_year_id": s.yearID, "name": "Regular day", "weekdays": []int{1, 2, 3, 4, 5}, "periods": periods})
	for _, per := range arr(bs, "periods") {
		if per["is_break"] != true {
			s.periods = append(s.periods, str(per, "id"))
		}
	}

	// A couple of teacher limits, so the "Teacher limits" screen has something to show.
	if len(s.periods) > 0 {
		warn(func() error {
			_, e := s.a.object("PUT", "/timetable/teacher-constraints/"+s.teachers[10].id, obj{"academic_year_id": s.yearID, "max_periods_per_day": 5,
				"note": "Leads Zuhr prayers; keep the last period free.", "unavailable": []obj{{"weekday": 5, "period_id": s.periods[len(s.periods)-1]}}})
			return e
		}())
		warn(func() error {
			_, e := s.a.object("PUT", "/timetable/teacher-constraints/"+s.teachers[11].id, obj{"academic_year_id": s.yearID, "max_periods_per_day": 4, "note": "Part-time: mornings preferred."})
			return e
		}())
	}

	ok := 0
	for _, sec := range s.sections {
		r, err := s.a.object("POST", "/timetable/sections/"+sec.id+"/generate", obj{"mode": "replace"})
		if err != nil {
			warn(err)
			continue
		}
		if un := arr(r, "unplaced"); len(un) > 0 {
			logf("       %s-%s: %d lessons could not be placed", sec.class.def.Name, sec.name, len(un))
		}
		if _, err := s.a.object("POST", "/timetable/sections/"+sec.id+"/publish", obj{"effective_from": date(s.yearFrom)}); err != nil {
			warn(err)
			continue
		}
		ok++
	}
	logf("       %d/%d section timetables generated and published", ok, len(s.sections))
}

// ─────────────────────────────── Fees ───────────────────────────────

// months returns every month from the start of the year up to and including the current one.
func (s *seed) months() []time.Time {
	var out []time.Time
	for m := s.yearFrom; !m.After(s.today); m = m.AddDate(0, 1, 0) {
		out = append(out, m)
	}
	return out
}

func (s *seed) fees() {
	s.a.tryPost("/fee-heads/defaults", nil)
	s.feeHeads = map[string]string{}
	heads := s.a.list("/fee-heads")
	find := func(words ...string) string {
		for _, h := range heads {
			n := strings.ToLower(str(h, "name") + " " + str(h, "code"))
			for _, w := range words {
				if strings.Contains(n, w) {
					return str(h, "id")
				}
			}
		}
		return ""
	}
	s.feeHeads["tuition"] = find("tuition")
	if s.feeHeads["tuition"] == "" {
		s.feeHeads["tuition"] = str(s.a.post("/fee-heads", obj{"name": "Tuition Fee", "code": "TUITION", "frequency": "monthly"}), "id")
	}
	s.feeHeads["annual"] = find("annual")
	if s.feeHeads["annual"] == "" {
		s.feeHeads["annual"] = str(s.a.post("/fee-heads", obj{"name": "Annual Charges", "code": "ANNUAL", "frequency": "yearly"}), "id")
	}
	s.feeHeads["exam"] = find("exam")
	if s.feeHeads["exam"] == "" {
		s.feeHeads["exam"] = str(s.a.post("/fee-heads", obj{"name": "Examination Fee", "code": "EXAM", "frequency": "term"}), "id")
	}

	for _, c := range s.classes {
		s.a.post("/fee-structures", obj{"branch_id": s.branchID, "academic_year_id": s.yearID, "class_id": c.id,
			"name": c.def.Name + " fee plan", "is_active": true,
			"lines": []obj{
				{"fee_head_id": s.feeHeads["tuition"], "amount_minor": c.def.TuitionRs * 100, "frequency": "monthly", "due_day": 10},
				{"fee_head_id": s.feeHeads["annual"], "amount_minor": int64(8000_00), "frequency": "yearly", "due_day": 10},
				{"fee_head_id": s.feeHeads["exam"], "amount_minor": int64(1500_00), "frequency": "term", "due_day": 10},
			}})
	}

	// Discounts: automatic sibling discount, and a scholarship given to a few students.
	s.a.tryPost("/discount-types", obj{"name": "Sibling discount", "code": "SIBLING", "kind": "percentage", "percent": 10,
		"applies_to_fee_head_ids": []string{s.feeHeads["tuition"]}, "rule": "sibling", "rule_config": obj{"2": 10, "3": 15}, "is_active": true})
	sch := s.a.tryPost("/discount-types", obj{"name": "Merit scholarship", "code": "MERIT", "kind": "percentage", "percent": 50,
		"applies_to_fee_head_ids": []string{s.feeHeads["tuition"]}, "rule": "manual", "requires_approval": false, "is_active": true})
	if id := str(sch, "id"); id != "" {
		for i := 3; i < len(s.students); i += 37 {
			s.a.tryPost("/student-discounts", obj{"student_id": s.students[i].id, "discount_type_id": id, "academic_year_id": s.yearID,
				"percent": 50, "valid_from": date(s.yearFrom), "reason": "Top position in last year's final exams"})
		}
	}

	for _, m := range s.months() {
		b := s.a.post("/invoice-batches", obj{"kind": "monthly", "month": m.Format("2006-01"), "issue_date": date(m),
			"due_date": date(m.AddDate(0, 0, 9)), "branch_id": s.branchID, "academic_year_id": s.yearID})
		id := str(b, "id")
		status := ""
		for i := 0; i < 120 && id != ""; i++ {
			st := s.a.get("/invoice-batches/" + id)
			status = str(st, "status")
			if status == "completed" || status == "done" || status == "failed" || status == "succeeded" || status == "partial" {
				break
			}
			time.Sleep(time.Second)
		}
		logf("       %s invoices: %s", m.Format("Jan 2006"), status)
	}
}

func (s *seed) payments() {
	paid, total := 0, 0
	for i, st := range s.students {
		invs := s.a.list("/invoices?student_id=" + st.id + "&academic_year_id=" + s.yearID + "&limit=50")
		// Oldest first.
		for a, b := 0, len(invs)-1; a < b; a, b = a+1, b-1 {
			invs[a], invs[b] = invs[b], invs[a]
		}
		total += len(invs)
		// Payment habits: most pay on time; some are a month or two behind; a few are long-standing defaulters.
		unpaid := 0
		switch r := (i*7 + 3) % 20; {
		case r < 2:
			unpaid = 3 + i%2 // 90+ days
		case r < 5:
			unpaid = 2
		case r < 11:
			unpaid = 1 // this month not paid yet
		}
		for k, inv := range invs {
			if k >= len(invs)-unpaid {
				break
			}
			bal := num(inv, "balance_minor")
			if bal == 0 {
				bal = num(inv, "total_minor") - num(inv, "paid_minor")
			}
			if bal <= 0 {
				continue
			}
			due, _ := time.ParseInLocation("2006-01-02", str(inv, "due_date"), s.tz)
			if due.IsZero() {
				due = s.today
			}
			when := due.AddDate(0, 0, -rng.IntN(8))
			if when.After(s.today) {
				when = s.today
			}
			when = notFuture(when.Add(time.Duration(9+rng.IntN(5))*time.Hour + time.Duration(rng.IntN(60))*time.Minute))
			mode := pick([]string{"cash", "cash", "cash", "bank_deposit", "bank_transfer", "cheque"})
			_, err := s.a.object("POST", "/payments", obj{"student_id": st.id, "amount_minor": bal, "mode": mode,
				"paid_at": when.Format(time.RFC3339), "idempotency_key": newKey(),
				"allocations": []obj{{"invoice_id": str(inv, "id"), "amount_minor": bal}}})
			if err != nil {
				warn(err)
				continue
			}
			paid++
		}
	}
	logf("       %d of %d invoices paid", paid, total)
}

// ─────────────────────────────── Attendance ───────────────────────────────

func (s *seed) schoolDays(back int) []time.Time {
	var out []time.Time
	from := s.today.AddDate(0, 0, -back)
	if from.Before(s.yearFrom) {
		from = s.yearFrom
	}
	for d := from; !d.After(s.today); d = d.AddDate(0, 0, 1) {
		if wd := d.Weekday(); wd != time.Saturday && wd != time.Sunday {
			out = append(out, d)
		}
	}
	return out
}

func (s *seed) attendance() {
	days := s.schoolDays(45)
	n := 0
	for _, d := range days {
		for _, sec := range s.sections {
			recs := []obj{}
			for _, st := range sec.students {
				r := rng.IntN(100)
				switch {
				case r < 4:
					recs = append(recs, obj{"student_id": st.id, "status": "absent"})
				case r < 7:
					recs = append(recs, obj{"student_id": st.id, "status": "late"})
				case r < 8:
					recs = append(recs, obj{"student_id": st.id, "status": "leave", "remarks": "Family function"})
				}
			}
			if _, err := s.a.object("PUT", "/attendance/sections/"+sec.id, obj{"date": date(d), "default_status": "present", "records": recs}); err != nil {
				warn(err)
				continue
			}
			n++
		}
		recs := []obj{}
		for _, t := range s.teachers {
			if rng.IntN(100) < 3 {
				recs = append(recs, obj{"employee_id": t.id, "status": "late"})
			}
		}
		warn(func() error {
			_, e := s.a.object("PUT", "/staff-attendance", obj{"branch_id": s.branchID, "date": date(d), "default_status": "present", "records": recs})
			return e
		}())
	}
	logf("       %d registers over %d school days", n, len(days))
}

// ─────────────────────────────── Exams ───────────────────────────────

func (s *seed) exams() {
	s.a.tryPost("/exams/grading-scales", obj{"name": "Standard grades", "type": "grade", "is_default": true, "bands": []obj{
		{"min_percent": 90, "max_percent": 100, "grade": "A+", "remark": "Outstanding"},
		{"min_percent": 80, "max_percent": 89.99, "grade": "A", "remark": "Excellent"},
		{"min_percent": 70, "max_percent": 79.99, "grade": "B", "remark": "Very good"},
		{"min_percent": 60, "max_percent": 69.99, "grade": "C", "remark": "Good"},
		{"min_percent": 50, "max_percent": 59.99, "grade": "D", "remark": "Satisfactory"},
		{"min_percent": 40, "max_percent": 49.99, "grade": "E", "remark": "Needs improvement"},
		{"min_percent": 0, "max_percent": 39.99, "grade": "F", "remark": "Fail", "is_fail": true},
	}})
	types := map[string]obj{}
	for _, t := range s.a.list("/exams/assessment-types") {
		types[str(t, "code")] = t
	}
	for _, d := range []struct {
		name, code string
		w          int
	}{{"Mid-term", "midterm", 30}, {"Final term", "final", 70}} {
		if _, ok := types[d.code]; !ok {
			types[d.code] = s.a.post("/exams/assessment-types", obj{"name": d.name, "code": d.code, "default_weight": d.w})
		}
	}
	mt := types["midterm"]
	classIDs := []string{}
	for _, c := range s.classes {
		classIDs = append(classIDs, c.id)
	}
	start := time.Date(s.yearFrom.Year(), time.October, 13, 0, 0, 0, 0, s.tz)
	ex := s.a.post("/exams", obj{"branch_id": s.branchID, "academic_year_id": s.yearID, "assessment_type_id": str(mt, "id"),
		"name": "Mid-term examination", "start_date": date(start), "end_date": date(start.AddDate(0, 0, 9)),
		"class_ids": classIDs, "with_papers": true})
	exID := str(ex, "id")
	// Date sheet: one subject a day on school days, 9:00–11:30.
	var days []time.Time
	for d := start; len(days) < len(subjects); d = d.AddDate(0, 0, 1) {
		if d.Weekday() != time.Saturday && d.Weekday() != time.Sunday {
			days = append(days, d)
		}
	}
	subjIdx := map[string]int{}
	for i, sd := range subjects {
		subjIdx[s.subjects[sd.Code]] = i
	}
	papers := []obj{}
	for _, p := range arr(s.a.get("/exams/"+exID), "paper_list") {
		np := obj{"class_id": str(p, "class_id"), "subject_id": str(p, "subject_id"), "date": date(days[subjIdx[str(p, "subject_id")]]),
			"start_time": "09:00", "end_time": "11:30", "max_marks": p["max_marks"], "pass_marks": p["pass_marks"]}
		papers = append(papers, np)
	}
	s.a.put("/exams/"+exID+"/papers", obj{"papers": papers})
	for _, st := range []string{"scheduled", "ongoing", "marks_entry"} {
		s.a.post("/exams/"+exID+"/status", obj{"status": st})
	}

	ability := map[string]float64{}
	for _, st := range s.students {
		ability[st.id] = clamp(62+rng.NormFloat64()*14, 30, 97)
	}
	subjByID := map[string]subjectDef{}
	for _, sd := range subjects {
		subjByID[s.subjects[sd.Code]] = sd
	}
	detail := s.a.get("/exams/" + exID)
	sheets := 0
	for _, p := range arr(detail, "paper_list") {
		classID, pid := str(p, "class_id"), str(p, "id")
		sd := subjByID[str(p, "subject_id")]
		for _, sec := range s.sections {
			if sec.class.id != classID {
				continue
			}
			sheet, err := s.a.object("GET", "/exams/papers/"+pid+"/sections/"+sec.id, nil)
			if err != nil {
				warn(err)
				continue
			}
			roster := arr(sheet, "students")
			recs := []obj{}
			for _, r := range roster {
				eid := str(r, "enrollment_id")
				if eid == "" {
					continue
				}
				pct := clamp(ability[str(r, "student_id")]+rng.NormFloat64()*9, 18, 100)
				if sd.Type == "co_scholastic" {
					recs = append(recs, obj{"enrollment_id": eid, "grade": gradeFor(pct)})
					continue
				}
				if rng.IntN(150) == 0 {
					recs = append(recs, obj{"enrollment_id": eid, "is_absent": true})
					continue
				}
				recs = append(recs, obj{"enrollment_id": eid, "marks_obtained": math.Round(pct)})
			}
			if _, err := s.a.object("PUT", "/exams/papers/"+pid+"/sections/"+sec.id, obj{"records": recs, "submit": true}); err != nil {
				warn(err)
				continue
			}
			sheets++
		}
	}
	s.a.tryPost("/exams/"+exID+"/approve-all", nil)
	s.a.tryPost("/exams/"+exID+"/results/compute", nil)
	s.a.tryPost("/exams/"+exID+"/results/publish", nil)
	logf("       %d mark sheets entered; results computed and published", sheets)

	// The final exam is planned for later in the year.
	s.a.tryPost("/exams", obj{"branch_id": s.branchID, "academic_year_id": s.yearID, "assessment_type_id": str(types["final"], "id"),
		"name": "Final examination", "start_date": date(time.Date(s.yearFrom.Year()+1, time.May, 18, 0, 0, 0, 0, s.tz)),
		"end_date": date(time.Date(s.yearFrom.Year()+1, time.May, 29, 0, 0, 0, 0, s.tz)), "class_ids": classIDs, "with_papers": true})
}

func clamp(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

func gradeFor(p float64) string {
	switch {
	case p >= 90:
		return "A+"
	case p >= 80:
		return "A"
	case p >= 70:
		return "B"
	case p >= 60:
		return "C"
	default:
		return "D"
	}
}

// ─────────────────────────────── Homework ───────────────────────────────

func (s *seed) homework() {
	tasks := map[string][]string{
		"ENG":  {"Write a paragraph on “My Favourite Season”", "Learn spellings of Unit 6", "Reading comprehension: The Honest Woodcutter"},
		"MATH": {"Exercise 5.2: questions 1–10", "Practise times tables 6 to 9", "Word problems on fractions, page 64"},
		"SCI":  {"Draw and label the parts of a plant", "Make a list of five magnetic objects at home"},
		"URD":  {"مضمون: میرا اسکول", "سبق نمبر 7 کے سوالات کے جوابات"},
	}
	n := 0
	for _, sec := range s.sections {
		for code, ts := range tasks {
			for k, t := range ts[:2] {
				assigned := s.today.AddDate(0, 0, -2*k-1)
				for assigned.Weekday() == time.Saturday || assigned.Weekday() == time.Sunday {
					assigned = assigned.AddDate(0, 0, -1)
				}
				due := assigned.AddDate(0, 0, 3).Add(8 * time.Hour)
				if _, err := s.a.object("POST", "/homework", obj{"section_id": sec.id, "subject_id": s.subjects[code], "title": t,
					"assigned_on": date(assigned), "due_at": due.Format(time.RFC3339), "max_marks": 10, "allow_late": true, "publish": true}); err != nil {
					warn(err)
					continue
				}
				n++
			}
		}
	}
	logf("       %d homework tasks", n)
}

// ─────────────────────────────── Notices & calendar ───────────────────────────────

func (s *seed) notices() {
	for _, nt := range notices {
		a, err := s.a.object("POST", "/announcements", obj{"branch_id": s.branchID, "title": nt.Title, "body": nt.Body,
			"audience": obj{"all_guardians": true, "all_staff": true}, "requires_ack": nt.Ack})
		if err != nil {
			warn(err)
			continue
		}
		s.a.tryPost("/announcements/"+str(a, "id")+"/publish", nil)
	}
	y := s.yearFrom.Year()
	d := func(m time.Month, day int) string { return date(time.Date(y, m, day, 0, 0, 0, 0, s.tz)) }
	events := []obj{
		{"type": "holiday", "title": "Independence Day", "start_date": d(time.August, 14), "end_date": d(time.August, 14), "is_working_day": false},
		{"type": "exam", "title": "Mid-term exams", "start_date": d(time.October, 13), "end_date": d(time.October, 22), "is_working_day": true},
		{"type": "holiday", "title": "Iqbal Day", "start_date": d(time.November, 9), "end_date": d(time.November, 9), "is_working_day": false},
		{"type": "ptm", "title": "Parent-teacher meeting", "start_date": d(time.December, 11), "end_date": d(time.December, 11), "is_working_day": true},
		{"type": "event", "title": "Annual sports day", "start_date": d(time.December, 17), "end_date": d(time.December, 17), "is_working_day": true},
		{"type": "vacation", "title": "Winter vacation", "start_date": d(time.December, 23), "end_date": date(time.Date(y+1, time.January, 6, 0, 0, 0, 0, s.tz)), "is_working_day": false},
		{"type": "holiday", "title": "Pakistan Day", "start_date": date(time.Date(y+1, time.March, 23, 0, 0, 0, 0, s.tz)), "end_date": date(time.Date(y+1, time.March, 23, 0, 0, 0, 0, s.tz)), "is_working_day": false},
	}
	for _, e := range events {
		e["branch_id"], e["academic_year_id"], e["all_day"] = s.branchID, s.yearID, true
		s.a.tryPost("/calendar/events", e)
	}
}

// ─────────────────────────────── Leave ───────────────────────────────

func (s *seed) leave() {
	cl := ""
	for _, t := range s.a.list("/leave/types") {
		if strings.Contains(strings.ToLower(str(t, "name")), "casual") {
			cl = str(t, "id")
		}
	}
	if cl == "" {
		cl = str(s.a.tryPost("/leave/types", obj{"name": "Casual leave", "code": "CASUAL", "yearly_quota": 10, "is_paid": true, "is_active": true}), "id")
	}
	if cl == "" {
		return
	}
	for i, t := range []*employee{s.teachers[5], s.teachers[9], s.teachers[13], s.teachers[2]} {
		from := s.today.AddDate(0, 0, 1)
		if i == 3 {
			from = s.today.AddDate(0, 0, 4)
		}
		for from.Weekday() == time.Saturday || from.Weekday() == time.Sunday {
			from = from.AddDate(0, 0, 1)
		}
		r, err := s.a.object("POST", "/leave/requests", obj{"employee_id": t.id, "leave_type_id": cl, "from_date": date(from), "to_date": date(from),
			"reason": pick([]string{"Family wedding", "Personal work", "Medical appointment", "Child's school event"})})
		if err != nil {
			warn(err)
			continue
		}
		if i < 3 {
			s.a.tryPost("/leave/requests/"+str(r, "id")+"/approve", obj{})
		}
	}
}

// ─────────────────────────────── Admissions ───────────────────────────────

func (s *seed) enquiries() {
	for i, e := range enquiryNames {
		o, err := s.a.object("POST", "/admissions/enquiries", obj{"branch_id": s.branchID, "academic_year_id": s.yearID, "class_id": s.classes[i%len(s.classes)].id,
			"student_name": e.Student, "gender": e.Gender, "guardian_name": e.Guardian, "phone": phone(), "source": e.Source,
			"next_follow_up": date(s.today.AddDate(0, 0, 1+i)), "notes": "Interested in admission for next session."})
		if err != nil {
			warn(err)
			continue
		}
		if e.Status != "new" {
			s.a.tryPost("/admissions/enquiries/"+str(o, "id")+"/status", obj{"status": "contacted"})
			if e.Status == "visited" {
				s.a.tryPost("/admissions/enquiries/"+str(o, "id")+"/status", obj{"status": "visited"})
			}
		}
	}
}

// ─────────────────────────────── Campus life ───────────────────────────────

func (s *seed) campus() {
	// House points (houses were created with the classes; each student belongs to one).
	for i := 0; i < 28; i++ {
		st := s.students[(i*17+3)%len(s.students)]
		if st.houseID == "" {
			continue
		}
		s.a.tryPost("/house-points", obj{"academic_year_id": s.yearID, "house_id": st.houseID, "points": 5 + rng.IntN(16),
			"reason":     pick([]string{"Won the inter-house quiz", "Best class display board", "Cleanliness drive", "Debate competition", "Helping a classmate"}),
			"awarded_on": date(s.today.AddDate(0, 0, -rng.IntN(60))), "student_id": st.id})
	}

	// Library.
	books := []struct{ t, a, c string }{
		{"The Jungle Book", "Rudyard Kipling", "Fiction"}, {"Charlotte's Web", "E. B. White", "Fiction"},
		{"Matilda", "Roald Dahl", "Fiction"}, {"The Little Prince", "Antoine de Saint-Exupéry", "Fiction"},
		{"Children's Encyclopedia of Science", "DK", "Reference"}, {"Oxford Student Atlas", "Oxford University Press", "Reference"},
		{"Stories of the Prophets", "Ibn Kathir", "Islamic Studies"}, {"Allama Iqbal for Children", "Various", "Biography"},
		{"Quaid-e-Azam: A Life", "Hector Bolitho", "Biography"}, {"Amar Bail", "Umera Ahmed", "Urdu"},
		{"Bachon Ki Kahaniyan", "Ishtiaq Ahmed", "Urdu"}, {"Mathematics Puzzles", "Martin Gardner", "Mathematics"},
	}
	var copies []string
	for i, b := range books {
		bk := s.a.tryPost("/library/books", obj{"title": b.t, "authors": []string{b.a}, "category": b.c, "language": map[bool]string{true: "Urdu", false: "English"}[b.c == "Urdu"],
			"copies": obj{"branch_id": s.branchID, "count": 3, "rack": fmt.Sprintf("R%d", 1+i/4), "price_minor": int64(600_00 + rng.IntN(15)*100_00), "acquired_on": date(s.yearFrom.AddDate(-1, 0, 0)), "source": "purchase"}})
		if id := str(bk, "id"); id != "" {
			d := s.a.get("/library/books/" + id)
			for _, c := range arr(d, "copies") {
				copies = append(copies, str(c, "id"))
			}
		}
	}
	for i := 0; i < 10 && i < len(copies); i++ {
		st := s.students[(i*13+5)%len(s.students)]
		due := s.today.AddDate(0, 0, 14-rng.IntN(20))
		s.a.tryPost("/library/issues", obj{"copy_id": copies[i*3%len(copies)], "student_id": st.id, "due_on": date(due)})
	}

	// Transport.
	van := s.a.tryPost("/transport/vehicles", obj{"branch_id": s.branchID, "reg_no": "LEA-4521", "type": "bus", "make_model": "Hino Coaster", "capacity": 30,
		"insurance_expiry": date(s.today.AddDate(0, 0, 20)), "fitness_expiry": date(s.today.AddDate(0, 5, 0)), "status": "active"})
	s.a.tryPost("/transport/vehicles", obj{"branch_id": s.branchID, "reg_no": "LEB-7733", "type": "van", "make_model": "Toyota Hiace", "capacity": 14,
		"insurance_expiry": date(s.today.AddDate(0, 8, 0)), "fitness_expiry": date(s.today.AddDate(0, 0, 12)), "status": "active"})
	route := s.a.tryPost("/transport/routes", obj{"academic_year_id": s.yearID, "name": "Route 1 — Johar Town", "code": "R1", "vehicle_id": str(van, "id"), "status": "active"})
	if rid := str(route, "id"); rid != "" {
		var stops []string
		for i, st := range []struct{ n, p, d string }{{"Emporium Mall", "07:05", "13:45"}, {"Expo Centre", "07:15", "13:35"}, {"Khokhar Chowk", "07:25", "13:25"}, {"Akbar Chowk", "07:35", "13:15"}} {
			s.a.tryPost("/transport/routes/"+rid+"/stops", obj{"name": st.n, "pickup_time": st.p, "drop_time": st.d, "fee_minor": int64(2500_00 + i*250_00)})
		}
		for _, st := range arr(s.a.get("/transport/routes/"+rid), "stops") {
			stops = append(stops, str(st, "id"))
		}
		for i := 0; i < 16 && len(stops) > 0; i++ {
			st := s.students[(i*11+2)%len(s.students)]
			s.a.tryPost("/transport/assignments", obj{"student_id": st.id, "stop_id": stops[i%len(stops)], "direction": "both", "from_date": date(s.yearFrom)})
		}
	}

	// Activities and an upcoming event.
	for i, a := range []struct{ n, t string }{{"Science Club", "club"}, {"Cricket Team", "sport"}, {"Debating Society", "academic"}, {"Art Club", "art"}} {
		o := s.a.tryPost("/activities", obj{"academic_year_id": s.yearID, "name": a.n, "type": a.t, "incharge_employee_id": s.teachers[(i*4+1)%len(s.teachers)].id,
			"venue": pick([]string{"Science Lab", "School ground", "Assembly Hall", "Room 6A"}), "schedule": []obj{{"weekday": 3 + i%2, "start": "13:15", "end": "14:00"}}, "capacity": 25})
		if id := str(o, "id"); id != "" {
			ids := []string{}
			for k := 0; k < 12; k++ {
				ids = append(ids, s.students[(k*9+i*5)%len(s.students)].id)
			}
			s.a.tryPost("/activities/"+id+"/members", obj{"student_ids": ids, "joined_on": date(s.yearFrom.AddDate(0, 1, 0))})
		}
	}
	sports := time.Date(s.yearFrom.Year(), time.December, 17, 9, 0, 0, 0, s.tz)
	s.a.tryPost("/events", obj{"academic_year_id": s.yearID, "title": "Annual Sports Day", "type": "sports_day", "venue": "School ground",
		"starts_at": sports.Format(time.RFC3339), "ends_at": sports.Add(4 * time.Hour).Format(time.RFC3339), "organiser_employee_id": s.teachers[1].id,
		"budget_minor": int64(150000_00), "requires_consent": true, "consent_note": "Your child will take part in track events.", "consent_due": date(sports.AddDate(0, 0, -3))})

	// Front office.
	for i, v := range []struct{ n, p string }{{"Kashif Mehmood", "admission"}, {"Zahid Hussain", "parent"}, {"TCS courier", "delivery"}, {"Nasir Ali", "vendor"}} {
		s.a.tryPost("/front-office/visitors", obj{"branch_id": s.branchID, "name": v.n, "phone": phone(), "purpose": v.p, "people": 1,
			"in_at": notFuture(s.today.Add(time.Duration(8+i)*time.Hour + 20*time.Minute)).Format(time.RFC3339)})
	}
	s.a.tryPost("/front-office/complaints", obj{"branch_id": s.branchID, "source": "phone", "raised_by_name": "Rizwan Saeed", "raised_by_phone": phone(),
		"category": "transport", "subject": "Van arrives late at Khokhar Chowk", "description": "The van reached the stop at 7:45 three days this week; children were late for assembly.", "priority": "normal"})
	s.a.tryPost("/front-office/complaints", obj{"branch_id": s.branchID, "source": "walk_in", "raised_by_name": "Amir Shah", "raised_by_phone": phone(),
		"category": "facilities", "subject": "Water cooler on the first floor is not working", "description": "Students on the first floor have no drinking water since Monday.", "priority": "high"})

	// Health.
	for i := 0; i < 6; i++ {
		st := s.students[(i*23+7)%len(s.students)]
		warn(func() error {
			_, e := s.a.object("PUT", "/welfare/health/"+st.id, obj{"allergies": []string{pick([]string{"Peanuts", "Dust", "Penicillin", "Eggs"})},
				"conditions": []string{}, "emergency_notes": "Inhaler kept with the class teacher."})
			return e
		}())
	}
}

// ─────────────────────────────── Accounts activation ───────────────────────────────

// activateAccount gives an invited demo account its password and an active membership, exactly as accepting the
// invite email would. It needs the owner DB connection (-db).
func (s *seed) activateAccount(email string) {
	if s.db == nil {
		return
	}
	uid, err := s.db.text(s.ctx, `UPDATE users SET password_hash = $1 WHERE lower(email::text) = lower($2) RETURNING id::text`, s.hash, email)
	if err != nil {
		warn(fmt.Errorf("activate %s: %w", email, err))
		return
	}
	err = s.db.exec(s.ctx, `UPDATE tenant_memberships SET status = 'active', joined_at = coalesce(joined_at, now()) WHERE user_id = $1 AND status = 'invited'`, uid)
	warn(err)
	err = s.db.exec(s.ctx, `UPDATE auth_tokens SET used_at = now() WHERE user_id = $1 AND purpose = 'invite' AND used_at IS NULL`, uid)
	warn(err)
}

// activate is the final step: it lists the platform-console login.
func (s *seed) activate() {
	if s.db == nil {
		logf("       -db not set: demo staff/parent invites stay pending (only the owner can sign in)")
		return
	}
	s.accounts = append(s.accounts, account{s.email("platform"), "EDVORA platform console (your team only)"})
}

// ensurePlatformAdmin creates the platform-console admin account (directly in the DB: there is no API for it).
func (s *seed) ensurePlatformAdmin() string {
	conn := s.db
	email := s.email("platform")
	n := must(conn.text(s.ctx, `SELECT count(*)::text FROM users WHERE lower(email::text) = lower($1)`, email))
	if n == "0" {
		uid := newUUIDv7()
		err := conn.exec(s.ctx, `INSERT INTO users (id, email, password_hash, full_name) VALUES ($1, $2, $3, 'EDVORA Admin')`, uid, email, s.hash)
		must(0, err)
		err = conn.exec(s.ctx, `INSERT INTO platform_admins (id, user_id, role) VALUES ($1, $2, 'super_admin')`, newUUIDv7(), uid)
		must(0, err)
	}
	return email
}

// upgradePlan moves the demo school to the Enterprise plan (every module on), as the platform admin.
func (s *seed) upgradePlan() {
	if s.db == nil || s.tenantID == "" {
		logf("       -db not set: the school stays on the sign-up plan (campus modules off)")
		return
	}
	email := s.ensurePlatformAdmin()
	p := newAPI(s.a.base)
	raw, err := p.do("POST", "/auth/login", obj{"login": email, "password": *flagPassword})
	must(0, err)
	must(0, p.setTokens(raw))
	p.put("/platform/tenants/"+s.tenantID+"/plan", obj{"plan_code": "enterprise", "billing_cycle": "yearly"})
	s.a.calls += p.calls
	// New token so the owner's permissions include the newly enabled modules.
	must(0, s.a.doRefresh())
}

// notFuture keeps a back-dated time in the past (the API rejects future payment and visitor times):
// a time later than now moves back a day.
func notFuture(t time.Time) time.Time {
	if t.After(time.Now().Add(-time.Minute)) {
		return t.AddDate(0, 0, -1)
	}
	return t
}
