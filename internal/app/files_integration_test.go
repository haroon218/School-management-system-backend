//go:build integration

package app

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

type uploadDTO struct {
	File struct {
		ID       uuid.UUID
		FileName string `json:"file_name"`
		Status   string
	}
	Upload struct {
		Method  string
		URL     string
		Headers map[string]string
	}
}

func TestFileUploads(t *testing.T) {
	a := newTestAPI(t)
	tok, tenantID := a.signup("file-school", "owner@file.test")

	req := map[string]any{"owner_type": "student_document", "file_name": `..\birth "cert".pdf`, "mime": "application/pdf", "size_bytes": 2048}
	var up uploadDTO
	expect(t, a.do("POST", "/files/uploads", tok, req, &up), 201, "create upload")
	key := strings.TrimPrefix(up.Upload.URL, "memory://put/")
	if up.File.Status != "pending" || up.Upload.Method != "PUT" || up.Upload.Headers["Content-Type"] != "application/pdf" ||
		!strings.HasPrefix(key, "tenants/"+tenantID.String()+"/student_document/") || up.File.FileName != "birth cert.pdf" {
		t.Fatalf("upload: %+v", up)
	}
	id := up.File.ID.String()

	// Rules: type, size, purpose.
	bad := func(field string, v any) map[string]any {
		m := map[string]any{"owner_type": "student_photo", "file_name": "p.png", "mime": "image/png", "size_bytes": 100}
		m[field] = v
		return m
	}
	expect(t, a.do("POST", "/files/uploads", tok, bad("mime", "image/svg+xml"), nil), 422, "svg")
	expect(t, a.do("POST", "/files/uploads", tok, bad("size_bytes", 3<<20), nil), 422, "too big")
	expect(t, a.do("POST", "/files/uploads", tok, bad("owner_type", "anything"), nil), 422, "owner type")

	// Not uploaded yet → can't complete or download; wrong size → rejected and must re-upload.
	expect(t, a.do("GET", "/files/"+id, tok, nil, nil), 422, "download pending")
	expect(t, a.do("POST", "/files/"+id+"/complete", tok, nil, nil), 422, "complete missing")
	a.store.Put(key, 999)
	expect(t, a.do("POST", "/files/"+id+"/complete", tok, nil, nil), 422, "size mismatch")
	a.store.Put(key, 2048)
	var f struct{ Status string }
	expect(t, a.do("POST", "/files/"+id+"/complete", tok, nil, &f), 200, "complete")
	if f.Status != "ready" {
		t.Fatalf("complete: %+v", f)
	}
	expect(t, a.do("POST", "/files/"+id+"/complete", tok, nil, nil), 200, "complete is idempotent")
	var dl struct {
		Download struct{ Method, URL string }
	}
	expect(t, a.do("GET", "/files/"+id, tok, nil, &dl), 200, "download")
	if dl.Download.URL != "memory://get/"+key {
		t.Fatalf("download: %+v", dl)
	}

	// Permissions: a teacher (students.student.view) can download student documents but not upload; an accountant
	// can't see them at all.
	roles := a.roles(tok)
	teacherTok, _ := a.inviteAndAccept(tok, "t@file.test", roles["teacher"].ID)
	expect(t, a.do("GET", "/files/"+id, teacherTok, nil, nil), 200, "teacher downloads")
	expect(t, a.do("POST", "/files/uploads", teacherTok, req, nil), 403, "teacher can't upload")
	accTok, _ := a.inviteAndAccept(tok, "acc@file.test", roles["accountant"].ID)
	var accUp uploadDTO
	expect(t, a.do("POST", "/files/uploads", accTok, map[string]any{
		"owner_type": "import", "file_name": "x.csv", "mime": "text/csv", "size_bytes": 10}, &accUp), 403, "accountant can't import")

	// Another tenant never sees it.
	otherTok, _ := a.signup("file-other", "owner@other.test")
	expect(t, a.do("GET", "/files/"+id, otherTok, nil, nil), 404, "cross tenant")

	expect(t, a.do("DELETE", "/files/"+id, tok, nil, nil), 204, "delete")
	expect(t, a.do("GET", "/files/"+id, tok, nil, nil), 404, "deleted")
}

func TestSchoolLogo(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("logo-school", "owner@logo.test")

	upload := func(ownerType string) string {
		var up uploadDTO
		expect(t, a.do("POST", "/files/uploads", tok, map[string]any{
			"owner_type": ownerType, "file_name": "logo.png", "mime": "image/png", "size_bytes": 500}, &up), 201, "upload")
		a.store.Put(strings.TrimPrefix(up.Upload.URL, "memory://put/"), 500)
		return up.File.ID.String()
	}
	logo := upload("school_logo")
	expect(t, a.do("PATCH", "/school", tok, map[string]any{"logo_file_id": logo}, nil), 422, "logo not completed")
	expect(t, a.do("POST", "/files/"+logo+"/complete", tok, nil, nil), 200, "complete")
	var prof struct {
		LogoFileID *string `json:"logo_file_id"`
	}
	expect(t, a.do("PATCH", "/school", tok, map[string]any{"logo_file_id": logo}, &prof), 200, "set logo")
	if prof.LogoFileID == nil || *prof.LogoFileID != logo {
		t.Fatalf("logo: %+v", prof)
	}
	expect(t, a.do("DELETE", "/files/"+logo, tok, nil, nil), 409, "logo in use")

	photo := upload("student_photo")
	expect(t, a.do("POST", "/files/"+photo+"/complete", tok, nil, nil), 200, "complete photo")
	expect(t, a.do("PATCH", "/school", tok, map[string]any{"logo_file_id": photo}, nil), 422, "wrong owner type")

	expect(t, a.do("PATCH", "/school", tok, map[string]any{"logo_file_id": ""}, &prof), 200, "clear logo")
	if prof.LogoFileID != nil {
		t.Fatalf("cleared: %+v", prof)
	}
	expect(t, a.do("DELETE", "/files/"+logo, tok, nil, nil), 204, "delete after clearing")
}

// uploadReady uploads a small PDF for ownerType through the real upload + complete flow and returns its id.
func (a *testAPI) uploadReady(t *testing.T, tok, ownerType, name string) uuid.UUID {
	t.Helper()
	var up uploadDTO
	expect(t, a.do("POST", "/files/uploads", tok, map[string]any{"owner_type": ownerType, "file_name": name,
		"mime": "application/pdf", "size_bytes": 400}, &up), 201, "upload "+name)
	a.store.Put(strings.TrimPrefix(up.Upload.URL, "memory://put/"), 400)
	expect(t, a.do("POST", "/files/"+up.File.ID.String()+"/complete", tok, nil, nil), 200, "complete "+name)
	return up.File.ID
}
