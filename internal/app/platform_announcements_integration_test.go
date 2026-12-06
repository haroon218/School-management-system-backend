//go:build integration

package app

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestPlatformAnnouncements(t *testing.T) {
	a := newTestAPI(t)
	owner, _ := a.signup("ann-school", "owner@ann.test")
	admin := a.platformAdmin("pat@ann.test")

	type ann struct {
		ID         string
		State      string
		Dismissals int64
		CreatedBy  *string `json:"created_by"`
	}
	type notice struct {
		ID          string
		Title       string
		Dismissible bool
	}
	post := func(body map[string]any) ann {
		var out ann
		expect(t, a.do("POST", "/platform/announcements", admin, body, &out), http.StatusCreated, "create")
		return out
	}
	// Schools can't post.
	expect(t, a.do("POST", "/platform/announcements", owner, map[string]any{"title": "x", "body": "y", "tone": "info", "audience": "staff"}, nil), 403, "school posts")
	// The end must follow the start.
	now := time.Now().UTC()
	expect(t, a.do("POST", "/platform/announcements", admin, map[string]any{
		"title": "x", "body": "y", "tone": "info", "audience": "staff",
		"starts_at": now, "ends_at": now.Add(-time.Hour),
	}, nil), http.StatusUnprocessableEntity, "window")

	info := post(map[string]any{"title": "New gradebook", "body": "Weighted terms are here.", "tone": "info", "audience": "staff"})
	if info.State != "live" || info.CreatedBy == nil || *info.CreatedBy != "Pat Platform" {
		t.Fatalf("info: %+v", info)
	}
	crit := post(map[string]any{"title": "Maintenance tonight", "body": "Down 01:00–02:00 PKT.", "tone": "critical", "audience": "admins"})
	later := post(map[string]any{"title": "Next week", "body": "Soon.", "tone": "warning", "audience": "staff", "starts_at": now.Add(48 * time.Hour)})
	if later.State != "scheduled" {
		t.Fatalf("scheduled: %+v", later)
	}

	var ns []notice
	expect(t, a.do("GET", "/platform-announcements", owner, nil, &ns), 200, "notices")
	if len(ns) != 2 || ns[0].ID != crit.ID || ns[0].Dismissible || !ns[1].Dismissible {
		t.Fatalf("notices: %+v", ns)
	}
	// Critical ones can't be dismissed; others go away for this user.
	rec := a.do("POST", "/platform-announcements/"+crit.ID+"/dismiss", owner, nil, nil)
	expect(t, rec, http.StatusUnprocessableEntity, "dismiss critical")
	if !strings.Contains(rec.Body.String(), "not_dismissible") {
		t.Fatalf("code: %s", rec.Body)
	}
	expect(t, a.do("POST", "/platform-announcements/"+info.ID+"/dismiss", owner, nil, nil), http.StatusNoContent, "dismiss")
	expect(t, a.do("POST", "/platform-announcements/"+info.ID+"/dismiss", owner, nil, nil), http.StatusNoContent, "dismiss twice")
	expect(t, a.do("GET", "/platform-announcements", owner, nil, &ns), 200, "after dismiss")
	if len(ns) != 1 || ns[0].ID != crit.ID {
		t.Fatalf("after dismiss: %+v", ns)
	}

	// The console sees reach and can edit or archive.
	var all []ann
	expect(t, a.do("GET", "/platform/announcements", admin, nil, &all), 200, "list")
	if len(all) != 3 || all[0].ID != later.ID {
		t.Fatalf("list: %+v", all)
	}
	for _, x := range all {
		if x.ID == info.ID && x.Dismissals != 1 {
			t.Fatalf("dismissals: %+v", x)
		}
	}
	var arch ann
	expect(t, a.do("POST", "/platform/announcements/"+crit.ID+"/archive", admin, nil, &arch), 200, "archive")
	if arch.State != "archived" {
		t.Fatalf("archive: %+v", arch)
	}
	expect(t, a.do("PUT", "/platform/announcements/"+crit.ID, admin, map[string]any{"title": "x", "body": "y", "tone": "info", "audience": "staff"}, nil), 404, "edit archived")
	expect(t, a.do("GET", "/platform-announcements", owner, nil, &ns), 200, "after archive")
	if len(ns) != 0 {
		t.Fatalf("after archive: %+v", ns)
	}
	// The console session itself has no school notices.
	expect(t, a.do("GET", "/platform-announcements", admin, nil, &ns), 200, "console notices")
	if len(ns) != 0 {
		t.Fatalf("console: %+v", ns)
	}
}
