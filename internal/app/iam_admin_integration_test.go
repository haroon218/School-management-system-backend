//go:build integration

package app

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
)

type member struct {
	ID     uuid.UUID
	UserID uuid.UUID `json:"user_id"`
	Status string
	Roles  []struct {
		RoleID uuid.UUID `json:"role_id"`
		Code   string
	}
}

type role struct {
	ID          uuid.UUID
	Code        string
	Permissions []string
	MemberCount int `json:"member_count"`
}

func (a *testAPI) roles(token string) map[string]role {
	a.t.Helper()
	var list []role
	if rec := a.do("GET", "/roles", token, nil, &list); rec.Code != http.StatusOK {
		a.t.Fatalf("list roles: %d %s", rec.Code, rec.Body)
	}
	out := map[string]role{}
	for _, r := range list {
		out[r.Code] = r
	}
	return out
}

// inviteAndAccept invites email with the given role and returns the invitee's access token.
func (a *testAPI) inviteAndAccept(ownerTok, email string, roleID uuid.UUID) (string, member) {
	a.t.Helper()
	var m member
	rec := a.do("POST", "/users/invite", ownerTok, map[string]any{
		"full_name": "Invitee " + email, "email": email, "user_type": "staff",
		"roles": []map[string]any{{"role_id": roleID}},
	}, &m)
	if rec.Code != http.StatusCreated || m.Status != "invited" {
		a.t.Fatalf("invite %s: %d %s", email, rec.Code, rec.Body)
	}
	token := a.mail.lastToken(a.t, email)

	var preview struct {
		NeedsPassword bool `json:"needs_password"`
	}
	if rec := a.do("GET", "/public/invite?token="+token, "", nil, &preview); rec.Code != http.StatusOK || !preview.NeedsPassword {
		a.t.Fatalf("preview: %d %s", rec.Code, rec.Body)
	}
	// Missing password for a new account → 422, and the token must stay usable.
	if rec := a.do("POST", "/auth/accept-invite", "", map[string]string{"token": token}, nil); rec.Code != http.StatusUnprocessableEntity {
		a.t.Fatalf("accept without password: want 422, got %d", rec.Code)
	}
	var sess struct {
		AccessToken string `json:"access_token"`
	}
	if rec := a.do("POST", "/auth/accept-invite", "", map[string]string{"token": token, "password": "invitee-pass-1"}, &sess); rec.Code != http.StatusOK {
		a.t.Fatalf("accept: %d %s", rec.Code, rec.Body)
	}
	if rec := a.do("POST", "/auth/accept-invite", "", map[string]string{"token": token, "password": "invitee-pass-1"}, nil); rec.Code != http.StatusUnprocessableEntity {
		a.t.Fatalf("token reuse: want 422, got %d", rec.Code)
	}
	return sess.AccessToken, m
}

func TestUsersRolesAndInvites(t *testing.T) {
	api := newTestAPI(t)
	ownerTok, _ := api.signup("school-iam", "owner@iam.test")
	roles := api.roles(ownerTok)

	// Invite a principal and a teacher; both accept.
	principalTok, principal := api.inviteAndAccept(ownerTok, "principal@iam.test", roles["principal"].ID)
	teacherTok, teacher := api.inviteAndAccept(ownerTok, "teacher@iam.test", roles["teacher"].ID)

	// Invitees can sign in with the password they chose.
	if rec := api.do("POST", "/auth/login", "", map[string]string{"login": "teacher@iam.test", "password": "invitee-pass-1"}, nil); rec.Code != http.StatusOK {
		t.Fatalf("invitee login: %d", rec.Code)
	}

	// Users list shows all three, active.
	var users []member
	if rec := api.do("GET", "/users?status=active", ownerTok, nil, &users); rec.Code != http.StatusOK || len(users) != 3 {
		t.Fatalf("list users: %d, %d users", rec.Code, len(users))
	}

	// RBAC: a teacher can't list users at all.
	if rec := api.do("GET", "/users", teacherTok, nil, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("teacher listing users: want 403, got %d", rec.Code)
	}

	// Escalation: the principal can't hand out the Owner role…
	rec := api.do("POST", "/users/invite", principalTok, map[string]any{
		"full_name": "Sneaky", "email": "sneaky@iam.test", "user_type": "staff",
		"roles": []map[string]any{{"role_id": roles["owner"].ID}},
	}, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("principal granting owner: want 403, got %d %s", rec.Code, rec.Body)
	}
	// …can't suspend the owner, but can suspend the teacher.
	var owners []member
	api.do("GET", "/users?role_id="+roles["owner"].ID.String(), ownerTok, nil, &owners)
	if len(owners) != 1 {
		t.Fatalf("want 1 owner, got %d", len(owners))
	}
	if rec := api.do("PATCH", "/users/"+owners[0].ID.String()+"/status", principalTok, map[string]string{"status": "suspended"}, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("principal suspending owner: want 403, got %d", rec.Code)
	}
	if rec := api.do("PATCH", "/users/"+teacher.ID.String()+"/status", principalTok, map[string]string{"status": "suspended"}, nil); rec.Code != http.StatusOK {
		t.Fatalf("suspend teacher: %d %s", rec.Code, rec.Body)
	}
	// A suspended member can't sign in to this school.
	if rec := api.do("POST", "/auth/login", "", map[string]string{"login": "teacher@iam.test", "password": "invitee-pass-1"}, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("suspended login: want 403, got %d", rec.Code)
	}

	// Last owner: the owner can't drop their own Owner role.
	rec = api.do("PUT", "/users/"+owners[0].ID.String()+"/roles", ownerTok, map[string]any{
		"roles": []map[string]any{{"role_id": roles["principal"].ID}},
	}, nil)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("removing last owner: want 422, got %d %s", rec.Code, rec.Body)
	}
	// Promoting the principal to owner, then the original owner can step down.
	if rec := api.do("PUT", "/users/"+principal.ID.String()+"/roles", ownerTok, map[string]any{
		"roles": []map[string]any{{"role_id": roles["owner"].ID}},
	}, nil); rec.Code != http.StatusOK {
		t.Fatalf("promote: %d %s", rec.Code, rec.Body)
	}
	if rec := api.do("PUT", "/users/"+owners[0].ID.String()+"/roles", ownerTok, map[string]any{
		"roles": []map[string]any{{"role_id": roles["principal"].ID}},
	}, nil); rec.Code != http.StatusOK {
		t.Fatalf("step down: %d %s", rec.Code, rec.Body)
	}

	// Custom roles: create, can't touch Owner, can't delete while in use.
	var custom role
	if rec := api.do("POST", "/roles", ownerTok, map[string]any{
		"name": "Exam Officer", "permissions": []string{"students.student.view", "academics.structure.view"},
	}, &custom); rec.Code != http.StatusCreated || custom.Code != "custom_exam_officer" || len(custom.Permissions) != 2 {
		t.Fatalf("create role: %d %+v", rec.Code, custom)
	}
	if rec := api.do("POST", "/roles", ownerTok, map[string]any{"name": "Exam Officer", "permissions": []string{}}, nil); rec.Code != http.StatusConflict {
		t.Fatalf("duplicate role: want 409, got %d", rec.Code)
	}
	if rec := api.do("PATCH", "/roles/"+roles["owner"].ID.String(), ownerTok, map[string]any{"permissions": []string{}}, nil); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("editing owner role: want 422, got %d", rec.Code)
	}
	if rec := api.do("POST", "/roles", ownerTok, map[string]any{"name": "Bad", "permissions": []string{"platform.tenant.manage"}}, nil); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("platform permission in tenant role: want 422, got %d", rec.Code)
	}
	if rec := api.do("DELETE", "/roles/"+roles["teacher"].ID.String(), ownerTok, nil, nil); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("deleting system role: want 422, got %d", rec.Code)
	}
	if rec := api.do("DELETE", "/roles/"+custom.ID.String(), ownerTok, nil, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete custom role: %d %s", rec.Code, rec.Body)
	}

	// Cancel a pending invite.
	var pending member
	api.do("POST", "/users/invite", ownerTok, map[string]any{
		"full_name": "Later", "email": "later@iam.test", "user_type": "guardian",
		"roles": []map[string]any{{"role_id": roles["parent"].ID}},
	}, &pending)
	if rec := api.do("DELETE", "/users/"+pending.ID.String()+"/invite", ownerTok, nil, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("cancel invite: %d %s", rec.Code, rec.Body)
	}
	if rec := api.do("POST", "/auth/accept-invite", "", map[string]string{"token": api.mail.lastToken(t, "later@iam.test"), "password": "whatever-1"}, nil); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("accepting a cancelled invite: want 422, got %d", rec.Code)
	}

	// Audit trail records it all.
	var logs []struct{ Action string }
	if rec := api.do("GET", "/audit-logs?action=iam.&limit=100", ownerTok, nil, &logs); rec.Code != http.StatusOK || len(logs) < 8 {
		t.Fatalf("audit logs: %d, %d entries", rec.Code, len(logs))
	}

	// Permission catalog for the role editor.
	var groups []struct{ Module string }
	if rec := api.do("GET", "/permissions", ownerTok, nil, &groups); rec.Code != http.StatusOK || len(groups) < 5 {
		t.Fatalf("permissions: %d %d", rec.Code, len(groups))
	}
}

func TestInviteExistingAccountAcrossSchools(t *testing.T) {
	api := newTestAPI(t)
	ownerA, _ := api.signup("school-x", "x@iam.test")
	ownerB, _ := api.signup("school-y", "y@iam.test")
	rolesB := api.roles(ownerB)

	// Owner of school X is invited to school Y as a teacher: no password needed.
	api.do("POST", "/users/invite", ownerB, map[string]any{
		"full_name": "X Owner", "email": "x@iam.test", "user_type": "staff",
		"roles": []map[string]any{{"role_id": rolesB["teacher"].ID}},
	}, nil)
	token := api.mail.lastToken(t, "x@iam.test")
	var preview struct {
		NeedsPassword bool `json:"needs_password"`
	}
	api.do("GET", "/public/invite?token="+token, "", nil, &preview)
	if preview.NeedsPassword {
		t.Fatal("existing account should not need a password")
	}
	if rec := api.do("POST", "/auth/accept-invite", "", map[string]string{"token": token}, nil); rec.Code != http.StatusOK {
		t.Fatalf("accept: %d %s", rec.Code, rec.Body)
	}
	var me struct {
		Tenants []struct{ Slug string }
	}
	api.do("GET", "/me", ownerA, nil, &me)
	if len(me.Tenants) != 2 {
		t.Fatalf("user should now belong to 2 schools, got %d", len(me.Tenants))
	}
	// Re-inviting an existing member is a conflict.
	if rec := api.do("POST", "/users/invite", ownerB, map[string]any{
		"full_name": "X Owner", "email": "x@iam.test", "user_type": "staff",
		"roles": []map[string]any{{"role_id": rolesB["teacher"].ID}},
	}, nil); rec.Code != http.StatusConflict {
		t.Fatalf("re-invite member: want 409, got %d", rec.Code)
	}
}
