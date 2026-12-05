//go:build integration

package app

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

type achievementDTO struct {
	ID           uuid.UUID
	StudentName  string `json:"student_name"`
	Title        string
	Level        string
	Position     string
	EventTitle   string `json:"event_title"`
	ShowOnReport bool   `json:"show_on_report"`
}

type standingDTO struct {
	Name     string
	Points   int
	Students int
	Rank     int
}

type pointsDTO struct {
	ID          uuid.UUID
	Points      int
	StudentName string `json:"student_name"`
	CanRemove   bool   `json:"can_remove"`
}

func TestAchievements(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("honours-school", "owner@honours.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch := years[0].ID, years[0].BranchID
	roles := a.roles(tok)
	teacher, _ := a.inviteAndAccept(tok, "teacher@honours.test", roles["teacher"].ID)

	var red, blue, cls, sec struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/houses", tok, map[string]any{"branch_id": branch, "name": "Red", "color": "red"}, &red), 201, "red")
	expect(t, a.do("POST", "/houses", tok, map[string]any{"branch_id": branch, "name": "Blue", "color": "blue"}, &blue), 201, "blue")
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 6", "code": "G6"}, &cls), 201, "class")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": cls.ID, "academic_year_id": year, "name": "A"}, &sec), 201, "section")
	admit := func(name string, house uuid.UUID) studentDTO {
		var s studentDTO
		expect(t, a.do("POST", "/students", tok, map[string]any{
			"branch_id": branch, "first_name": name, "dob": "2014-01-01", "gender": "female", "admission_date": "2024-01-01",
			"house_id":   house,
			"enrollment": map[string]any{"academic_year_id": year, "class_id": cls.ID, "section_id": sec.ID},
			"guardians": []map[string]any{{"relationship": "mother",
				"guardian": map[string]any{"full_name": name + " Mum", "phone": "+92303" + name[:1] + "444444",
					"email": strings.ToLower(name) + ".mum@honours.test"}}},
		}, &s), 201, "admit "+name)
		return s
	}
	amna, sara := admit("Amna", red.ID), admit("Sara", blue.ID)

	// Achievements: only those who manage them record them; never in the future.
	today := time.Now().Format(time.DateOnly)
	ach := map[string]any{"student_id": amna.ID, "academic_year_id": year, "title": "Inter-school debate",
		"category": "leadership", "level": "inter_school", "position": "Runner-up", "achieved_on": today}
	expect(t, a.do("POST", "/achievements", teacher, ach, nil), 403, "teacher records")
	ach["achieved_on"] = time.Now().Add(72 * time.Hour).Format(time.DateOnly)
	expect(t, a.do("POST", "/achievements", tok, ach, nil), 422, "future")
	ach["achieved_on"] = today
	ach["academic_year_id"] = uuid.New()
	expect(t, a.do("POST", "/achievements", tok, ach, nil), 422, "not in year")
	ach["academic_year_id"] = year
	var debate achievementDTO
	expect(t, a.do("POST", "/achievements", tok, ach, &debate), 201, "record")
	if debate.StudentName != "Amna" || debate.Position != "Runner-up" || !debate.ShowOnReport {
		t.Fatalf("achievement: %+v", debate)
	}

	// Linked to a school event of the same branch and year.
	start := time.Now().Add(-48 * time.Hour).UTC().Truncate(time.Hour)
	var ev struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/events", tok, map[string]any{"academic_year_id": year, "title": "Sports day", "type": "sports_day",
		"starts_at": start, "ends_at": start.Add(6 * time.Hour)}, &ev), 201, "event")
	var race achievementDTO
	expect(t, a.do("POST", "/achievements", tok, map[string]any{"student_id": amna.ID, "academic_year_id": year,
		"title": "100 m sprint", "category": "sports", "level": "school", "position": "1st", "achieved_on": today,
		"event_id": ev.ID}, &race), 201, "with event")
	if race.EventTitle != "Sports day" {
		t.Fatalf("race: %+v", race)
	}
	expect(t, a.do("POST", "/achievements", tok, map[string]any{"student_id": sara.ID, "academic_year_id": year,
		"title": "Art fair", "category": "arts", "level": "district", "achieved_on": today, "event_id": uuid.New()}, nil), 422, "bad event")

	ach["position"], ach["show_on_report"] = "Winner", false
	expect(t, a.do("PUT", "/achievements/"+debate.ID.String(), tok, ach, &debate), 200, "update")
	if debate.Position != "Winner" || debate.ShowOnReport {
		t.Fatalf("updated: %+v", debate)
	}
	ach["student_id"] = sara.ID
	expect(t, a.do("PUT", "/achievements/"+debate.ID.String(), tok, ach, nil), 422, "move student")

	var list []achievementDTO
	expect(t, a.do("GET", "/achievements?student_id="+amna.ID.String(), teacher, nil, &list), 200, "teacher lists")
	if len(list) != 2 {
		t.Fatalf("list: %+v", list)
	}
	expect(t, a.do("GET", "/achievements?event_id="+ev.ID.String(), tok, nil, &list), 200, "by event")
	if len(list) != 1 || list[0].Title != "100 m sprint" {
		t.Fatalf("by event: %+v", list)
	}
	expect(t, a.do("GET", "/achievements?q=debate&level=inter_school", tok, nil, &list), 200, "search")
	if len(list) != 1 {
		t.Fatalf("search: %+v", list)
	}

	// The school event shows read-only on the calendar.
	var cal []struct {
		Type, Title, Source string
		Link                *string
	}
	expect(t, a.do("GET", "/calendar/events?from="+start.Add(-24*time.Hour).Format(time.DateOnly)+"&to="+today, tok, nil, &cal), 200, "calendar")
	found := false
	for _, c := range cal {
		if c.Source == "event" && c.Title == "Sports day" && c.Link != nil && *c.Link == "/events/"+ev.ID.String() {
			found = true
		}
	}
	if !found {
		t.Fatalf("calendar: %+v", cal)
	}

	// House points: teachers award; a student's points go to their own house.
	award := func(token string, house, student uuid.UUID, pts int, want int) uuid.UUID {
		t.Helper()
		body := map[string]any{"academic_year_id": year, "house_id": house, "points": pts, "reason": "Assembly"}
		if student != uuid.Nil {
			body["student_id"] = student
		}
		var out struct{ ID uuid.UUID }
		expect(t, a.do("POST", "/house-points", token, body, &out), want, "award")
		return out.ID
	}
	mine := award(teacher, red.ID, amna.ID, 10, 201)
	award(teacher, blue.ID, amna.ID, 10, 422)
	award(teacher, red.ID, uuid.Nil, 0, 422)
	award(teacher, uuid.New(), uuid.Nil, 5, 422)
	owners := award(tok, red.ID, uuid.Nil, -5, 201)
	award(tok, blue.ID, sara.ID, 20, 201)

	var st []standingDTO
	expect(t, a.do("GET", "/house-points/standings?academic_year_id="+year.String(), teacher, nil, &st), 200, "standings")
	if len(st) != 2 || st[0].Name != "Blue" || st[0].Points != 20 || st[0].Rank != 1 || st[1].Points != 5 ||
		st[1].Rank != 2 || st[1].Students != 1 {
		t.Fatalf("standings: %+v", st)
	}
	expect(t, a.do("GET", "/house-points/standings", tok, nil, nil), 400, "no year")

	var log []pointsDTO
	expect(t, a.do("GET", "/house-points?academic_year_id="+year.String()+"&house_id="+red.ID.String(), teacher, nil, &log), 200, "log")
	if len(log) != 2 {
		t.Fatalf("log: %+v", log)
	}
	for _, l := range log {
		if (l.ID == mine) != l.CanRemove {
			t.Fatalf("can remove: %+v", l)
		}
	}
	expect(t, a.do("DELETE", "/house-points/"+owners.String(), teacher, nil, nil), 403, "not yours")
	expect(t, a.do("DELETE", "/house-points/"+mine.String(), teacher, nil, nil), 204, "take back")
	expect(t, a.do("GET", "/house-points/standings?academic_year_id="+year.String(), tok, nil, &st), 200, "standings again")
	if st[1].Name != "Red" || st[1].Points != -5 {
		t.Fatalf("after removal: %+v", st)
	}

	// Families see their own child's achievements.
	expect(t, a.do("POST", "/guardians/"+amna.Guardians[0].GuardianID.String()+"/portal-invite", tok, nil, nil), 200, "invite")
	var sess struct {
		AccessToken string `json:"access_token"`
	}
	expect(t, a.do("POST", "/auth/accept-invite", "", map[string]string{"token": a.mail.lastToken(t, "amna.mum@honours.test"),
		"password": "parent-pass-1"}, &sess), 200, "accept")
	expect(t, a.do("GET", "/my/achievements?student_id="+amna.ID.String(), sess.AccessToken, nil, &list), 200, "family")
	if len(list) != 2 {
		t.Fatalf("family: %+v", list)
	}
	expect(t, a.do("GET", "/my/achievements?student_id="+sara.ID.String(), sess.AccessToken, nil, nil), 404, "not theirs")
	expect(t, a.do("GET", "/achievements", sess.AccessToken, nil, nil), 403, "staff list")

	expect(t, a.do("DELETE", "/achievements/"+race.ID.String(), tok, nil, nil), 204, "delete")
	expect(t, a.do("DELETE", "/achievements/"+race.ID.String(), tok, nil, nil), 404, "gone")
}
