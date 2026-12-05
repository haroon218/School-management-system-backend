//go:build integration

package app

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

type healthDTO struct {
	Student struct {
		Name       string
		BloodGroup string `json:"blood_group"`
	}
	Allergies    []string
	Conditions   []string
	Medications  string
	Vaccinations []struct {
		ID      uuid.UUID
		Vaccine string
		Dose    string
	}
	Visits []struct {
		Complaint      string
		Outcome        string
		Notes          string
		AttendedByName string `json:"attended_by_name"`
	}
}

func TestHealth(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("health-school", "owner@health.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch := years[0].ID, years[0].BranchID
	roles := a.roles(tok)
	teacherTok, _ := a.inviteAndAccept(tok, "t@health.test", roles["teacher"].ID)
	deskTok, _ := a.inviteAndAccept(tok, "desk@health.test", roles["receptionist"].ID)

	var cls struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 4", "code": "G4"}, &cls), 201, "class")
	var ali studentDTO
	expect(t, a.do("POST", "/students", tok, map[string]any{
		"branch_id": branch, "first_name": "Ali", "dob": "2017-01-01", "gender": "male", "admission_date": "2024-01-01",
		"blood_group": "B+",
		"enrollment":  map[string]any{"academic_year_id": year, "class_id": cls.ID},
		"guardians": []map[string]any{{"relationship": "father",
			"guardian": map[string]any{"full_name": "Raza", "phone": "+923001111111", "email": "raza@health.test"}}},
	}, &ali), 201, "admit")
	sid := ali.ID.String()

	// Profile: managers edit; a teacher can see the banner but not the record.
	expect(t, a.do("PUT", "/welfare/health/"+sid, teacherTok, map[string]any{"allergies": []string{"Peanuts"}}, nil), 403, "teacher edits")
	var h healthDTO
	expect(t, a.do("PUT", "/welfare/health/"+sid, tok, map[string]any{"allergies": []string{" Peanuts", "peanuts", "Bee stings"},
		"conditions": []string{"Asthma"}, "medications": "Inhaler before sport"}, &h), 200, "profile")
	if len(h.Allergies) != 2 || h.Allergies[1] != "Bee stings" || h.Student.BloodGroup != "B+" || h.Medications != "Inhaler before sport" {
		t.Fatalf("profile: %+v", h)
	}
	var alert struct {
		HasAlert  bool `json:"has_alert"`
		Allergies []string
	}
	expect(t, a.do("GET", "/welfare/students/"+sid+"/alert", teacherTok, nil, &alert), 200, "banner")
	if !alert.HasAlert || len(alert.Allergies) != 2 {
		t.Fatalf("alert: %+v", alert)
	}
	expect(t, a.do("GET", "/welfare/health/"+sid, teacherTok, nil, nil), 403, "teacher reads record")
	var alerts []struct{ Name string }
	expect(t, a.do("GET", "/welfare/alerts?class_id="+cls.ID.String(), teacherTok, nil, &alerts), 200, "class alerts")
	if len(alerts) != 1 || alerts[0].Name != "Ali" {
		t.Fatalf("alerts: %+v", alerts)
	}

	// Vaccinations: one per vaccine and dose, never in the future.
	vac := map[string]any{"vaccine": "MMR", "dose": "1", "given_on": "2018-02-01"}
	expect(t, a.do("POST", "/welfare/health/"+sid+"/vaccinations", tok, vac, &h), 201, "vaccine")
	expect(t, a.do("POST", "/welfare/health/"+sid+"/vaccinations", tok, map[string]any{"vaccine": "mmr", "dose": "1",
		"given_on": "2018-03-01"}, nil), 409, "same dose")
	expect(t, a.do("POST", "/welfare/health/"+sid+"/vaccinations", tok, map[string]any{"vaccine": "Polio", "dose": "1",
		"given_on": time.Now().AddDate(0, 0, 3).Format(time.DateOnly)}, nil), 422, "future")
	if len(h.Vaccinations) != 1 {
		t.Fatalf("vaccinations: %+v", h.Vaccinations)
	}

	// Infirmary: the desk can't record; a student goes home only once a guardian knows.
	visit := map[string]any{"student_id": ali.ID, "complaint": "Headache", "temperature_dc": 381, "outcome": "sent_home",
		"notes": "Staff-only remark"}
	expect(t, a.do("POST", "/welfare/infirmary", deskTok, visit, nil), 403, "desk records")
	expect(t, a.do("POST", "/welfare/infirmary", tok, visit, nil), 422, "not informed")
	visit["guardian_informed"] = true
	var v struct {
		ID       uuid.UUID
		Outcome  string
		HasAlert bool `json:"has_alert"`
	}
	expect(t, a.do("POST", "/welfare/infirmary", tok, visit, &v), 201, "visit")
	if v.Outcome != "sent_home" || !v.HasAlert {
		t.Fatalf("visit: %+v", v)
	}
	var today []struct{ Complaint string }
	expect(t, a.do("GET", "/welfare/infirmary", tok, nil, &today), 200, "today")
	if len(today) != 1 {
		t.Fatalf("today: %+v", today)
	}
	expect(t, a.do("PUT", "/welfare/infirmary/"+v.ID.String(), tok, map[string]any{"student_id": uuid.New(),
		"complaint": "x"}, nil), 422, "move to another student")

	// The family sees the record without staff notes.
	expect(t, a.do("POST", "/guardians/"+ali.Guardians[0].GuardianID.String()+"/portal-invite", tok, nil, nil), 200, "portal invite")
	var sess struct {
		AccessToken string `json:"access_token"`
	}
	expect(t, a.do("POST", "/auth/accept-invite", "", map[string]string{"token": a.mail.lastToken(t, "raza@health.test"),
		"password": "parent-pass-1"}, &sess), 200, "accept")
	var mine healthDTO
	expect(t, a.do("GET", "/my/health?student_id="+sid, sess.AccessToken, nil, &mine), 200, "my health")
	if len(mine.Allergies) != 2 || len(mine.Visits) != 1 || mine.Visits[0].Notes != "" || mine.Visits[0].AttendedByName != "" ||
		len(mine.Vaccinations) != 1 {
		t.Fatalf("family view: %+v", mine)
	}
	expect(t, a.do("GET", "/my/health?student_id="+uuid.NewString(), sess.AccessToken, nil, nil), 404, "not my child")

	expect(t, a.do("DELETE", "/welfare/vaccinations/"+h.Vaccinations[0].ID.String(), tok, nil, nil), 204, "delete dose")
}
