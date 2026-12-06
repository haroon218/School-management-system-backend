// Command seed fills a fresh EDVORA deployment with a realistic demo school, through the public API, so every
// business rule (ledger postings, results, timetable checks…) applies exactly as it would for a real school.
//
//	go run ./cmd/seed -api https://api.example.com/api/v1 -db "$MIGRATION_DATABASE_URL"
//
// -db (the owner/migration connection) is used only to give the demo staff and parent accounts their password
// (invites are normally accepted from an email link) and to create the platform-console admin.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
)

var (
	flagAPI      = flag.String("api", "http://localhost:8080/api/v1", "API base URL, ending in /api/v1")
	flagDBHTTP   = flag.Bool("db-http", false, "reach -db over Neon's HTTPS SQL endpoint instead of port 5432")
	flagDB       = flag.String("db", os.Getenv("MIGRATION_DATABASE_URL"), "owner DB URL (activates demo accounts, creates the platform admin)")
	flagSlug     = flag.String("slug", "greenfield", "school address (slug)")
	flagPassword = flag.String("password", "Demo@12345", "password for every demo account")
	flagDomain   = flag.String("email-domain", "example.com", "domain for demo login emails")
)

var rng = rand.New(rand.NewPCG(2026, 12))

func logf(format string, a ...any) { fmt.Printf(format+"\n", a...) }

// seed holds the ids created along the way.
type seed struct {
	a        *api
	ctx      context.Context
	tz       *time.Location
	today    time.Time
	tenantID string
	branchID string
	yearID   string
	yearFrom time.Time
	roles    map[string]string // role code → id

	subjects map[string]string // code → id
	classes  []*class
	sections []*section
	teachers []*employee
	staff    map[string]*employee // principal, accountant, hr, receptionist
	students []*student
	accounts []account // demo logins to activate
	periods  []string  // bell-schedule teaching period ids
	feeHeads map[string]string
	houses   []string
	db       sqlDB  // owner connection (optional)
	hash     string // password hash for demo accounts
}

type class struct {
	def classDef
	id  string
	idx int
}

type section struct {
	id, name string
	class    *class
	teacher  map[string]*employee // subject code → teacher
	students []*student
}

type employee struct {
	id, userID, name, email, subject string
}

type student struct {
	id, enrollmentID, name string
	houseID                string
	section                *section
	guardianID             string
}

type account struct{ email, label string }

func main() {
	flag.Parse()
	start := time.Now()
	s := &seed{a: newAPI(*flagAPI), ctx: context.Background(), staff: map[string]*employee{}}
	s.tz, _ = time.LoadLocation("Asia/Karachi")
	if s.tz == nil {
		s.tz = time.FixedZone("PKT", 5*3600)
	}
	now := time.Now().In(s.tz)
	s.today = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, s.tz)

	if *flagDB != "" {
		conn, err := openDB(s.ctx, *flagDB, *flagDBHTTP)
		if err == nil {
			_, err = conn.text(s.ctx, "SELECT current_user::text")
		}
		if err != nil {
			logf("cannot connect to -db: %v", err)
			os.Exit(1)
		}
		defer conn.close(s.ctx)
		s.db = conn
		s.hash = must(auth.HashPassword(*flagPassword))
	}

	defer func() {
		if r := recover(); r != nil {
			logf("\nSEED FAILED: %v", r)
			os.Exit(1)
		}
	}()

	steps := []struct {
		name string
		fn   func()
	}{
		{"School and academic year", s.school},
		{"Subjects, classes and sections", s.academics},
		{"Staff and demo logins", s.people},
		{"Teaching assignments", s.assignments},
		{"Students and guardians", s.studentsStep},
		{"Timetable", s.timetable},
		{"Fees: setup and invoices", s.fees},
		{"Fees: payments", s.payments},
		{"Attendance", s.attendance},
		{"Exams and results", s.exams},
		{"Homework", s.homework},
		{"Notices and calendar", s.notices},
		{"Leave", s.leave},
		{"Admissions enquiries", s.enquiries},
		{"Campus life", s.campus},
		{"Activate demo accounts", s.activate},
	}
	for i, st := range steps {
		t := time.Now()
		logf("[%2d/%d] %s", i+1, len(steps), st.name)
		st.fn()
		logf("       done in %s", time.Since(t).Round(time.Millisecond))
	}

	logf("\nDemo school ready in %s (%d API calls).\n", time.Since(start).Round(time.Second), s.a.calls)
	logf("Sign in with any of these (password: %s):", *flagPassword)
	logf("  %-28s %s", "owner@"+*flagDomain, "Owner (everything)")
	for _, a := range s.accounts {
		logf("  %-28s %s", a.email, a.label)
	}
}

func (s *seed) email(local string) string { return local + "@" + *flagDomain }

func date(t time.Time) string { return t.Format("2006-01-02") }

func pick[T any](xs []T) T { return xs[rng.IntN(len(xs))] }

// phone returns a plausible Pakistani mobile number in E.164.
func phone() string { return fmt.Sprintf("+923%02d%07d", rng.IntN(50), rng.IntN(10_000_000)) }

func newKey() string { return uuid.NewString() }

func newUUIDv7() uuid.UUID { return uuid.Must(uuid.NewV7()) }

// ─────────────────────────────────────────────────────────────────────────────────────────────────

func (s *seed) school() {
	raw, err := s.a.do("POST", "/public/signup", obj{
		"school_name": "Greenfield Grammar School",
		"slug":        *flagSlug,
		"owner_name":  "Sana Malik",
		"email":       s.email("owner"),
		"phone":       "+923001234567",
		"password":    *flagPassword,
		"country":     "PK",
		"currency":    "PKR",
		"timezone":    "Asia/Karachi",
		"locale":      "en",
		"plan_code":   "growth",
	})
	if isStatus(err, 409) {
		panic(fmt.Sprintf("a school with slug %q or the owner email already exists. This seed only fills a fresh school: use -slug / -email-domain, or reset the database.", *flagSlug))
	}
	must(0, err)
	must(0, s.a.setTokens(raw))
	var sr struct {
		Tenant struct {
			ID string `json:"id"`
		} `json:"tenant"`
	}
	_ = json.Unmarshal(raw, &sr)
	s.tenantID = sr.Tenant.ID
	s.upgradePlan()

	br := s.a.list("/branches")
	s.branchID = str(br[0], "id")
	s.a.patch("/branches/"+s.branchID, obj{"name": "Main Campus", "phone": "+924235761234",
		"address": obj{"line1": "21-C, Main Boulevard", "city": "Lahore", "state": "Punjab"}})

	yr := s.a.list("/academic-years")[0]
	s.yearID = str(yr, "id")
	// Start the year on 1 August so the demo has a few months of history.
	y := s.today.Year()
	if s.today.Month() < time.August {
		y--
	}
	s.yearFrom = time.Date(y, time.August, 1, 0, 0, 0, 0, s.tz)
	yearTo := s.yearFrom.AddDate(1, 0, -1)
	s.a.patch("/academic-years/"+s.yearID, obj{"name": fmt.Sprintf("%d-%02d", y, (y+1)%100), "start_date": date(s.yearFrom), "end_date": date(yearTo)})
	s.a.put("/academic-years/"+s.yearID+"/terms", obj{"terms": []obj{
		{"name": "First term", "start_date": date(s.yearFrom), "end_date": date(time.Date(y, time.December, 22, 0, 0, 0, 0, s.tz))},
		{"name": "Second term", "start_date": date(time.Date(y+1, time.January, 7, 0, 0, 0, 0, s.tz)), "end_date": date(yearTo)},
	}})
	warn(func() error {
		_, e := s.a.object("PUT", "/branches/"+s.branchID+"/weekly-offs", obj{"weekdays": []int{0, 6}})
		return e
	}())

	s.roles = map[string]string{}
	for _, r := range s.a.list("/roles") {
		s.roles[str(r, "code")] = str(r, "id")
	}
	logf("       school %q, year %s → %s", *flagSlug, date(s.yearFrom), date(yearTo))
}

func (s *seed) academics() {
	s.subjects = map[string]string{}
	for _, sd := range subjects {
		mode := "marks"
		if sd.Type == "co_scholastic" {
			mode = "grade"
		}
		o := s.a.post("/subjects", obj{"name": sd.Name, "code": sd.Code, "type": sd.Type, "assessment_mode": mode, "color": sd.Color})
		s.subjects[sd.Code] = str(o, "id")
	}
	for _, h := range []struct{ n, c string }{{"Jinnah", "#2563eb"}, {"Iqbal", "#16a34a"}, {"Liaquat", "#dc2626"}, {"Sir Syed", "#d97706"}} {
		s.houses = append(s.houses, str(s.a.post("/houses", obj{"branch_id": s.branchID, "name": h.n, "color": h.c}), "id"))
	}
	bld := s.a.post("/buildings", obj{"branch_id": s.branchID, "name": "Main Block", "floors": 2})
	for i, cd := range classes {
		c := &class{def: cd, idx: i}
		c.id = str(s.a.post("/classes", obj{"branch_id": s.branchID, "name": cd.Name, "code": cd.Code, "sort": i + 1}), "id")
		s.classes = append(s.classes, c)

		lines := []obj{}
		for _, sd := range subjects {
			l := obj{"subject_id": s.subjects[sd.Code], "periods_per_week": sd.Periods}
			if sd.Type != "co_scholastic" {
				l["max_marks"], l["pass_marks"] = 100, 40
			}
			lines = append(lines, l)
		}
		s.a.put("/classes/"+c.id+"/curriculum", obj{"academic_year_id": s.yearID, "subjects": lines})

		for _, sn := range cd.Sections {
			room := s.a.post("/rooms", obj{"branch_id": s.branchID, "building_id": str(bld, "id"), "name": fmt.Sprintf("Room %d%s", i+1, sn),
				"code": fmt.Sprintf("R%d%s", i+1, sn), "type": "classroom", "capacity": 35})
			sec := &section{name: sn, class: c, teacher: map[string]*employee{}}
			sec.id = str(s.a.post("/sections", obj{"class_id": c.id, "academic_year_id": s.yearID, "name": sn, "capacity": 30, "room_id": str(room, "id")}), "id")
			s.sections = append(s.sections, sec)
		}
	}
	for _, r := range []obj{
		{"name": "Science Lab", "code": "LAB1", "type": "lab", "capacity": 30},
		{"name": "Computer Lab", "code": "LAB2", "type": "lab", "capacity": 30},
		{"name": "Assembly Hall", "code": "HALL", "type": "hall", "capacity": 300},
		{"name": "Library", "code": "LIB", "type": "library", "capacity": 40},
	} {
		r["branch_id"], r["building_id"] = s.branchID, str(bld, "id")
		s.a.post("/rooms", r)
	}
	logf("       %d subjects, %d classes, %d sections", len(subjects), len(s.classes), len(s.sections))
}

func (s *seed) people() {
	dept := func(name, code string, teaching bool) string {
		return str(s.a.ensure("/departments", obj{"name": name, "code": code, "is_teaching": teaching}), "id")
	}
	desig := func(name, code string, teaching bool) string {
		return str(s.a.ensure("/designations", obj{"name": name, "code": code, "is_teaching": teaching}), "id")
	}
	dAcad, dAdmin, dAcc := dept("Academics", "ACAD", true), dept("Administration", "ADMIN", false), dept("Accounts", "ACC", false)
	gTeacher, gSenior := desig("Teacher", "TCH", true), desig("Senior Teacher", "STCH", true)
	gPrincipal, gAccountant := desig("Principal", "PRIN", false), desig("Accountant", "ACCT", false)
	gHR, gRecep := desig("HR Officer", "HR", false), desig("Receptionist", "RECP", false)

	n := 0
	mk := func(first, last, gender, deptID, desigID string, teaching bool, roleCode, login, label string) *employee {
		n++
		e := &employee{name: first + " " + last}
		in := obj{"branch_id": s.branchID, "employee_code": fmt.Sprintf("EMP-%03d", n), "first_name": first, "last_name": last,
			"gender": gender, "phone": phone(), "department_id": deptID, "designation_id": desigID, "employment_type": "permanent",
			"is_teaching": teaching, "joining_date": date(s.yearFrom.AddDate(-1-rng.IntN(5), -rng.IntN(6), 0)),
			"dob":            date(time.Date(1975+rng.IntN(20), time.Month(1+rng.IntN(12)), 1+rng.IntN(27), 0, 0, 0, 0, s.tz)),
			"qualifications": []obj{{"degree": pick([]string{"M.A.", "M.Sc.", "B.Ed.", "M.Ed.", "MBA", "BS"}), "institute": pick([]string{"University of the Punjab", "GC University", "Kinnaird College", "LUMS", "UET Lahore"})}}}
		if login != "" {
			e.email = s.email(login)
			in["email"] = e.email
			roles := []obj{{"role_id": s.roles[roleCode]}}
			u := s.a.post("/users/invite", obj{"full_name": e.name, "email": e.email, "user_type": "staff", "roles": roles})
			e.userID = str(u, "user_id")
			if s.db != nil {
				s.activateAccount(e.email)
				in["user_id"] = e.userID
			}
			s.accounts = append(s.accounts, account{e.email, label})
		}
		e.id = str(s.a.post("/employees", in), "id")
		return e
	}

	s.staff["principal"] = mk("Farhan", "Qadir", "male", dAdmin, gPrincipal, false, "principal", "principal", "Principal")
	s.staff["accountant"] = mk("Nabeel", "Aslam", "male", dAcc, gAccountant, false, "accountant", "accountant", "Accountant")
	s.staff["hr"] = mk("Samina", "Farooq", "female", dAdmin, gHR, false, "hr_manager", "hr", "HR manager")
	s.staff["reception"] = mk("Hina", "Shah", "female", dAdmin, gRecep, false, "receptionist", "reception", "Receptionist")

	for i, t := range teachers {
		login, label, role := "", "", ""
		if i == 0 {
			login, label, role = "teacher", "Teacher & class teacher of Class 1-A (Ayesha Siddiqui)", "class_teacher"
		}
		g := gTeacher
		if i%4 == 0 {
			g = gSenior
		}
		e := mk(t.First, t.Last, t.Gender, dAcad, g, true, role, login, label)
		e.subject = t.Subject
		s.teachers = append(s.teachers, e)
	}
	logf("       %d staff, %d demo logins", n, len(s.accounts))
}

func (s *seed) assignments() {
	bySubject := map[string][]*employee{}
	for _, t := range s.teachers {
		bySubject[t.subject] = append(bySubject[t.subject], t)
	}
	for i, sec := range s.sections {
		for _, sd := range subjects {
			ts := bySubject[sd.Code]
			t := ts[i%len(ts)]
			sec.teacher[sd.Code] = t
			s.a.post("/teacher-assignments", obj{"section_id": sec.id, "subject_id": s.subjects[sd.Code], "employee_id": t.id, "role": "primary"})
		}
		// Class teacher: the i-th teacher, so Ayesha (the demo teacher) has Class 1-A.
		s.a.put("/sections/"+sec.id+"/class-teacher", obj{"employee_id": s.teachers[i%len(s.teachers)].id})
	}
}

func (s *seed) studentsStep() {
	admission := 0
	// The demo parent: Imran Khan with two children, Ahmed (Class 1-A) and Ayesha (Class 3-A).
	parentGuardian := ""
	for si, sec := range s.sections {
		for k := 0; k < studentsPerSection; k++ {
			admission++
			girl := rng.IntN(2) == 0
			first := pick(boyNames)
			gender := "male"
			if girl {
				first, gender = pick(girlNames), "female"
			}
			last := pick(familyNames)
			father := pick(fatherFirst) + " " + last
			guardian := obj{"relationship": "father", "is_primary_contact": true, "is_fee_payer": true, "can_pickup": true, "lives_with": true}

			demoParent := (si == 0 && k == 0) || (si == 4 && k == 0)
			sibling := !demoParent && k > 0 && k%6 == 0 && len(sec.students) > 0
			switch {
			case demoParent:
				last, father = "Khan", "Imran Khan"
				if si == 0 {
					first, gender = "Ahmed", "male"
				} else {
					first, gender = "Ayesha", "female"
				}
			case sibling:
				// A younger/older sibling of a student in an earlier section shares the guardian.
				prev := s.students[rng.IntN(len(s.students))]
				last = strings.Fields(prev.name)[len(strings.Fields(prev.name))-1]
				guardian["guardian_id"] = prev.guardianID
			}
			if _, ok := guardian["guardian_id"]; !ok {
				if demoParent && parentGuardian != "" {
					guardian["guardian_id"] = parentGuardian
				} else {
					g := obj{"full_name": father, "phone": phone(), "occupation": pick(occupations),
						"address": obj{"line1": fmt.Sprintf("House %d, %s", 10+rng.IntN(400), pick(areas)), "city": pick(cities)}}
					if demoParent {
						g["email"] = s.email("parent")
						g["phone"] = "+923211234567"
					}
					guardian["guardian"] = g
				}
			}
			dobYear := s.yearFrom.Year() - 6 - sec.class.idx
			in := obj{"branch_id": s.branchID, "first_name": first, "last_name": last, "gender": gender,
				"dob":         date(time.Date(dobYear, time.Month(1+rng.IntN(12)), 1+rng.IntN(27), 0, 0, 0, 0, s.tz)),
				"blood_group": pick([]string{"A+", "B+", "O+", "AB+", "A-", "B-", "O-"}),
				"religion":    "Islam", "nationality": "PK",
				"address":        obj{"line1": fmt.Sprintf("House %d, %s", 10+rng.IntN(400), pick(areas)), "city": "Lahore"},
				"admission_date": date(s.yearFrom.AddDate(-rng.IntN(4), 0, 0)),
				"enrollment":     obj{"academic_year_id": s.yearID, "class_id": sec.class.id, "section_id": sec.id, "roll_no": fmt.Sprint(k + 1), "enrolled_on": date(s.yearFrom)},
				"guardians":      []obj{guardian},
			}
			house := s.houses[len(s.students)%len(s.houses)]
			in["house_id"] = house
			o := s.a.post("/students", in)
			st := &student{id: str(o, "id"), name: first + " " + last, section: sec, houseID: house}
			st.enrollmentID = str(o, "enrollment", "id")
			if st.enrollmentID == "" {
				st.enrollmentID = str(o, "current_enrollment", "id")
			}
			for _, g := range arr(o, "guardians") {
				st.guardianID = str(g, "guardian_id")
				if st.guardianID == "" {
					st.guardianID = str(g, "id")
				}
			}
			if st.guardianID == "" {
				if gid, ok := guardian["guardian_id"].(string); ok {
					st.guardianID = gid
				}
			}
			if demoParent && parentGuardian == "" {
				parentGuardian = st.guardianID
			}
			sec.students = append(sec.students, st)
			s.students = append(s.students, st)
		}
	}
	if parentGuardian != "" {
		s.a.tryPost("/guardians/"+parentGuardian+"/portal-invite", nil)
		s.activateAccount(s.email("parent"))
		s.accounts = append(s.accounts, account{s.email("parent"), "Parent of Ahmed (1-A) and Ayesha (3-A) — parents' app & web"})
	}
	logf("       %d students", len(s.students))
}
