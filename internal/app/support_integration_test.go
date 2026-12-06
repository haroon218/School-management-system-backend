//go:build integration

package app

import (
	"net/http"
	"testing"
)

type ticketDTO struct {
	ID       string
	Number   int64
	Subject  string
	Status   string
	Priority string
	Unread   bool
	Messages int64
	School   *struct{ Name, Slug string }
	Assignee *struct{ ID, Name string }
	Thread   []struct {
		FromPlatform bool `json:"from_platform"`
		Author, Body string
	}
}

func TestSupportTickets(t *testing.T) {
	a := newTestAPI(t)
	owner, _ := a.signup("help-school", "owner@help.test")
	other, _ := a.signup("other-school", "owner@other.test")
	admin := a.platformAdmin("pat@help.test")

	// Validation, then a ticket with its first message.
	expect(t, a.do("POST", "/support/tickets", owner, map[string]any{"subject": " ", "category": "problem", "body": "x"}, nil),
		http.StatusUnprocessableEntity, "blank subject")
	expect(t, a.do("POST", "/support/tickets", owner, map[string]any{"subject": "x", "category": "rant", "body": "x"}, nil),
		http.StatusUnprocessableEntity, "bad category")
	var tk ticketDTO
	expect(t, a.do("POST", "/support/tickets", owner, map[string]any{
		"subject": "Fee report totals look wrong", "category": "problem", "priority": "urgent",
		"body": "The March collection report is off by one invoice.",
	}, &tk), http.StatusCreated, "open")
	if tk.Number < 1001 || tk.Status != "open" || len(tk.Thread) != 1 || tk.Thread[0].Author != "Owner help-school" {
		t.Fatalf("ticket: %+v", tk)
	}
	path := "/support/tickets/" + tk.ID

	// Another school can't see it; schools can't use the console.
	expect(t, a.do("GET", path, other, nil, nil), http.StatusNotFound, "other school")
	expect(t, a.do("GET", "/platform/support/tickets", owner, nil, nil), http.StatusForbidden, "school on console")

	// The console inbox shows it unread and urgent.
	var in struct {
		Items  []ticketDTO
		Counts map[string]int64
		Agents []struct{ ID, Name string }
	}
	expect(t, a.do("GET", "/platform/support/tickets", admin, nil, &in), 200, "inbox")
	if len(in.Items) != 1 || !in.Items[0].Unread || in.Items[0].School.Slug != "help-school" ||
		in.Counts["open"] != 1 || in.Counts["urgent"] != 1 || in.Counts["unread"] != 1 || len(in.Agents) != 1 {
		t.Fatalf("inbox: %+v", in)
	}
	expect(t, a.do("GET", "/platform/support/tickets?q=nothing", admin, nil, &in), 200, "search")
	if len(in.Items) != 0 {
		t.Fatalf("search: %+v", in.Items)
	}
	cpath := "/platform/support/tickets/" + tk.ID
	expect(t, a.do("GET", cpath, admin, nil, &tk), 200, "console read")
	expect(t, a.do("GET", "/platform/support/tickets?status=unread", admin, nil, &in), 200, "unread")
	if len(in.Items) != 0 {
		t.Fatal("reading should clear the console's unread flag")
	}

	// The reply goes back to the school and assigns the agent.
	expect(t, a.do("POST", cpath+"/messages", admin, map[string]any{"body": "Thanks — we found a rounding issue and fixed it."}, &tk), 200, "answer")
	if tk.Status != "answered" || tk.Assignee == nil || tk.Assignee.Name != "Pat Platform" || !tk.Thread[1].FromPlatform {
		t.Fatalf("answered: %+v", tk)
	}
	var mine struct{ Items []ticketDTO }
	expect(t, a.do("GET", "/support/tickets", owner, nil, &mine), 200, "school list")
	if len(mine.Items) != 1 || !mine.Items[0].Unread || mine.Items[0].Messages != 2 {
		t.Fatalf("school list: %+v", mine)
	}
	expect(t, a.do("GET", path, owner, nil, &tk), 200, "school read")
	expect(t, a.do("GET", "/support/tickets", owner, nil, &mine), 200, "school list again")
	if mine.Items[0].Unread {
		t.Fatal("reading should clear the school's unread flag")
	}

	// Resolve, then a reply reopens it.
	expect(t, a.do("POST", path+"/resolve", owner, nil, &tk), 200, "resolve")
	if tk.Status != "resolved" {
		t.Fatalf("resolve: %+v", tk)
	}
	expect(t, a.do("POST", path+"/messages", owner, map[string]any{"body": "It's back in April's report."}, &tk), 200, "reopen")
	if tk.Status != "open" || len(tk.Thread) != 3 {
		t.Fatalf("reopen: %+v", tk)
	}

	// Triage: priority down, unassign, then resolve from the console. Only agents can be assigned.
	expect(t, a.do("PUT", cpath, admin, map[string]any{"assigned_to": tk.ID}, nil), http.StatusUnprocessableEntity, "not an agent")
	expect(t, a.do("PUT", cpath, admin, map[string]any{"priority": "normal", "unassign": true, "status": "resolved"}, &tk), 200, "triage")
	if tk.Priority != "normal" || tk.Assignee != nil || tk.Status != "resolved" {
		t.Fatalf("triage: %+v", tk)
	}
	expect(t, a.do("GET", "/platform/support/tickets", admin, nil, &in), 200, "active inbox")
	if len(in.Items) != 0 || in.Counts["resolved"] != 1 {
		t.Fatalf("active inbox: %+v", in)
	}
	expect(t, a.do("GET", "/platform/support/tickets/"+in.Agents[0].ID, admin, nil, nil), http.StatusNotFound, "unknown ticket")
}
