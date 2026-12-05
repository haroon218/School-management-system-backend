//go:build integration

package app

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/clock"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/modules/school"
)

type branchDTO struct {
	ID     uuid.UUID
	Code   string
	IsMain bool `json:"is_main"`
	Status string
}

type yearDTO struct {
	ID        uuid.UUID
	BranchID  uuid.UUID `json:"branch_id"`
	Name      string
	Status    string
	StartDate string `json:"start_date"`
	Terms     []struct {
		Name     string
		Sequence int
	}
}

func expect(t *testing.T, rec *httptest.ResponseRecorder, code int, what string) {
	t.Helper()
	if rec.Code != code {
		t.Fatalf("%s: got %d want %d: %s", what, rec.Code, code, rec.Body)
	}
}

func TestSchoolSetup(t *testing.T) {
	a := newTestAPI(t)
	tok, tenantID := a.signup("setup-school", "owner@setup.test")

	// ── Profile ──
	var prof struct {
		Name, Timezone string
		BrandHue       *int `json:"brand_hue"`
		Contact        map[string]any
		Plan           struct{ Code string }
	}
	expect(t, a.do("GET", "/school", tok, nil, &prof), 200, "get profile")
	if prof.Plan.Code != "trial" || prof.Timezone != "Asia/Karachi" {
		t.Fatalf("profile: %+v", prof)
	}
	rec := a.do("PATCH", "/school", tok, map[string]any{
		"motto": "Learn", "brand_hue": 200, "contact": map[string]any{"phone": "+92 300 1234567", "address": map[string]any{"city": "Lahore"}},
	}, &prof)
	expect(t, rec, 200, "patch profile")
	if prof.BrandHue == nil || *prof.BrandHue != 200 || prof.Contact["phone"] != "+92 300 1234567" {
		t.Fatalf("patched profile: %+v", prof)
	}
	expect(t, a.do("PATCH", "/school", tok, map[string]any{"timezone": "Mars/Base"}, nil), 422, "bad timezone")

	// ── Branches + plan limit ──
	var branches []branchDTO
	expect(t, a.do("GET", "/branches", tok, nil, &branches), 200, "list branches")
	if len(branches) != 1 || !branches[0].IsMain {
		t.Fatalf("branches: %+v", branches)
	}
	mainID := branches[0].ID
	newBranch := map[string]any{"name": "North Campus", "code": "north"}
	expect(t, a.do("POST", "/branches", tok, newBranch, nil), 402, "trial plan allows one branch")
	if _, err := a.db.Pool.Exec(context.Background(),
		`UPDATE tenants SET plan_id = (SELECT id FROM plans WHERE code = 'growth') WHERE id = $1`, tenantID); err != nil {
		t.Fatal(err)
	}
	var north branchDTO
	expect(t, a.do("POST", "/branches", tok, newBranch, &north), 201, "create branch")
	if north.Code != "NORTH" {
		t.Fatalf("code not normalised: %+v", north)
	}
	expect(t, a.do("POST", "/branches", tok, map[string]any{"name": "Dup", "code": "NORTH"}, nil), 409, "duplicate code")
	expect(t, a.do("PATCH", "/branches/"+mainID.String(), tok, map[string]any{"status": "inactive"}, nil), 422, "main can't deactivate")

	// ── Academic years ──
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years?branch_id="+mainID.String(), tok, nil, &years), 200, "list years")
	if len(years) != 1 || years[0].Status != "active" {
		t.Fatalf("years: %+v", years)
	}
	current := years[0]
	var y yearDTO
	rec = a.do("POST", "/academic-years", tok, map[string]any{
		"branch_id": mainID, "name": "Next", "start_date": "2040-04-01", "end_date": "2041-03-31"}, &y)
	expect(t, rec, 201, "create year")
	if y.Status != "planned" {
		t.Fatalf("new year: %+v", y)
	}
	expect(t, a.do("POST", "/academic-years", tok, map[string]any{
		"branch_id": mainID, "name": "Overlap", "start_date": "2040-06-01", "end_date": "2041-05-31"}, nil), 422, "overlap")
	expect(t, a.do("POST", "/academic-years", tok, map[string]any{
		"branch_id": mainID, "name": "Backwards", "start_date": "2050-06-01", "end_date": "2050-01-01"}, nil), 422, "end before start")

	// Terms: must fit inside the year and not overlap; stored in date order.
	expect(t, a.do("PUT", "/academic-years/"+y.ID.String()+"/terms", tok, map[string]any{"terms": []map[string]any{
		{"name": "Fall", "start_date": "2040-09-01", "end_date": "2041-03-31"},
		{"name": "Spring", "start_date": "2040-04-01", "end_date": "2040-08-31"},
	}}, &y), 200, "set terms")
	if len(y.Terms) != 2 || y.Terms[0].Name != "Spring" || y.Terms[1].Sequence != 2 {
		t.Fatalf("terms: %+v", y.Terms)
	}
	expect(t, a.do("PUT", "/academic-years/"+y.ID.String()+"/terms", tok, map[string]any{"terms": []map[string]any{
		{"name": "A", "start_date": "2040-04-01", "end_date": "2040-10-01"},
		{"name": "B", "start_date": "2040-09-01", "end_date": "2041-03-31"},
	}}, nil), 422, "overlapping terms")
	expect(t, a.do("PATCH", "/academic-years/"+y.ID.String(), tok, map[string]any{"end_date": "2040-12-31"}, nil), 422, "terms outside new dates")

	// Activation: needs close_current while another year is active, then closes it.
	expect(t, a.do("POST", "/academic-years/"+y.ID.String()+"/activate", tok, nil, nil), 409, "active year exists")
	expect(t, a.do("POST", "/academic-years/"+y.ID.String()+"/activate", tok, map[string]any{"close_current": true}, &y), 200, "activate")
	var old yearDTO
	expect(t, a.do("GET", "/academic-years/"+current.ID.String(), tok, nil, &old), 200, "get old year")
	if y.Status != "active" || old.Status != "closed" {
		t.Fatalf("rollover: new=%s old=%s", y.Status, old.Status)
	}
	expect(t, a.do("PATCH", "/academic-years/"+old.ID.String(), tok, map[string]any{"name": "Renamed"}, nil), 422, "closed is read-only")
	expect(t, a.do("POST", "/academic-years/"+old.ID.String()+"/activate", tok, nil, nil), 422, "closed can't reopen")

	// ── Settings ──
	expect(t, a.do("PUT", "/settings/attendance.mode", tok, map[string]any{"value": "period"}, nil), 200, "set school value")
	expect(t, a.do("PUT", "/settings/attendance.mode", tok, map[string]any{"value": "daily", "branch_id": north.ID}, nil), 200, "branch override")
	expect(t, a.do("PUT", "/settings/attendance.mode", tok, map[string]any{"value": "weekly"}, nil), 422, "invalid value")
	expect(t, a.do("PUT", "/settings/school.week_start", tok, map[string]any{"value": "sunday", "branch_id": north.ID}, nil), 422, "school-level key")
	expect(t, a.do("PUT", "/settings/nope", tok, map[string]any{"value": 1}, nil), 404, "unknown key")
	setting := func(branch string) (string, string) {
		var list []struct {
			Key, Source string
			Value       json.RawMessage
		}
		path := "/settings"
		if branch != "" {
			path += "?branch_id=" + branch
		}
		expect(t, a.do("GET", path, tok, nil, &list), 200, "list settings")
		for _, s := range list {
			if s.Key == "attendance.mode" {
				return string(s.Value), s.Source
			}
		}
		t.Fatal("attendance.mode missing")
		return "", ""
	}
	if v, src := setting(north.ID.String()); v != `"daily"` || src != "branch" {
		t.Fatalf("north: %s %s", v, src)
	}
	if v, src := setting(mainID.String()); v != `"period"` || src != "school" {
		t.Fatalf("main: %s %s", v, src)
	}
	expect(t, a.do("DELETE", "/settings/attendance.mode?branch_id="+north.ID.String(), tok, nil, nil), 204, "reset override")
	if _, src := setting(north.ID.String()); src != "school" {
		t.Fatalf("after reset: %s", src)
	}

	// ── Number sequences ──
	var seqs []struct {
		ID        uuid.UUID
		BranchID  *uuid.UUID `json:"branch_id"`
		Kind      string
		NextValue int64 `json:"next_value"`
		Preview   string
	}
	expect(t, a.do("GET", "/number-sequences", tok, nil, &seqs), 200, "list sequences")
	if len(seqs) != 24 { // 12 kinds × 2 branches
		t.Fatalf("sequences: %d", len(seqs))
	}
	var inv uuid.UUID
	for _, s := range seqs {
		if s.Kind == "invoice" && s.BranchID != nil && *s.BranchID == mainID {
			inv = s.ID
			if s.Preview != "INV-00001" {
				t.Fatalf("main preview: %+v", s)
			}
		}
		if s.Kind == "invoice" && s.BranchID != nil && *s.BranchID == north.ID && s.Preview != "INV-NORTH-00001" {
			t.Fatalf("other branches carry their code so numbers stay unique: %+v", s)
		}
	}
	expect(t, a.do("PATCH", "/number-sequences/"+inv.String(), tok, map[string]any{"next_value": 100, "prefix": "MN-"}, nil), 200, "move forward")
	expect(t, a.do("PATCH", "/number-sequences/"+inv.String(), tok, map[string]any{"next_value": 50}, nil), 422, "never backwards")

	// NextNumber: concurrent callers get distinct numbers; a rolled-back caller gives its number back.
	svc := school.New(deps.Deps{DB: a.db.Pool, Clock: clock.System{}}).Service
	scope := school.NumberScope{TenantID: tenantID, Kind: "invoice", BranchID: &mainID}
	var mu sync.Mutex
	got := map[string]bool{}
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			err := database.WithTenantTx(context.Background(), a.db.Pool, tenantID, func(ctx context.Context, tx pgx.Tx) error {
				n, err := svc.NextNumber(ctx, tx, scope)
				mu.Lock()
				got[n] = true
				mu.Unlock()
				return err
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if len(got) != 10 || !got["MN-00100"] || !got["MN-00109"] {
		t.Fatalf("numbers: %v", got)
	}
	_ = database.WithTenantTx(context.Background(), a.db.Pool, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if n, _ := svc.NextNumber(ctx, tx, scope); n != "MN-00110" {
			t.Errorf("got %s", n)
		}
		return context.Canceled // roll back
	})
	_ = database.WithTenantTx(context.Background(), a.db.Pool, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if n, _ := svc.NextNumber(ctx, tx, scope); n != "MN-00110" {
			t.Errorf("rollback should return the number, got %s", n)
		}
		return nil
	})

	// ── Branch-scoped admin sees only their branch ──
	roles := a.roles(tok)
	var m member
	expect(t, a.do("POST", "/users/invite", tok, map[string]any{
		"full_name": "North Admin", "email": "north@setup.test", "user_type": "staff",
		"roles": []map[string]any{{"role_id": roles["branch_admin"].ID, "branch_id": north.ID}},
	}, &m), 201, "invite branch admin")
	var acc struct {
		AccessToken string `json:"access_token"`
	}
	expect(t, a.do("POST", "/auth/accept-invite", "", map[string]any{
		"token": a.mail.lastToken(t, "north@setup.test"), "password": "correct-horse-2"}, &acc), 200, "accept")
	var mine []branchDTO
	expect(t, a.do("GET", "/branches", acc.AccessToken, nil, &mine), 200, "scoped branches")
	if len(mine) != 1 || mine[0].ID != north.ID {
		t.Fatalf("scoped branches: %+v", mine)
	}
	expect(t, a.do("GET", "/branches/"+mainID.String(), acc.AccessToken, nil, nil), 404, "other branch hidden")
	expect(t, a.do("POST", "/academic-years", acc.AccessToken, map[string]any{
		"branch_id": mainID, "name": "X", "start_date": "2060-01-01", "end_date": "2060-12-31"}, nil), 403, "no manage permission")
	var scopedYears []yearDTO
	expect(t, a.do("GET", "/academic-years", acc.AccessToken, nil, &scopedYears), 200, "scoped years")
	if len(scopedYears) != 0 {
		t.Fatalf("north has no years yet, got %d", len(scopedYears))
	}
}
