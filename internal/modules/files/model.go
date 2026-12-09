package files

import (
	"path"
	"slices"
	"strings"
	"unicode"

	"github.com/haroon218/school-management-system-backend/internal/core/rbac"
)

const mb = 1 << 20

var (
	imageTypes = []string{"image/jpeg", "image/png", "image/webp"}
	docTypes   = []string{"application/pdf", "image/jpeg", "image/png", "image/webp"}
)

// ownerType is what a file is for: who may upload / see it and what it may be. SVG and HTML are never
// accepted (they can carry scripts).
type ownerType struct {
	upload, view rbac.Permission
	maxBytes     int64
	mimes        []string
}

// ownerTypes is the closed registry. Modules that attach files (documents, photos, imports) add theirs here.
var ownerTypes = map[string]ownerType{
	"student_document": {"students.student.update", "students.student.view", 10 * mb, docTypes},
	// Applicant documents; on enrolment they are retagged as the new student's documents (D045).
	"application_document": {"admissions.application.manage", "admissions.application.view", 10 * mb, docTypes},
	"student_photo":        {"students.student.update", "students.student.view", 2 * mb, imageTypes},
	"employee_document":    {"hr.employee.manage", "hr.employee.view", 10 * mb, docTypes},
	"employee_photo":       {"hr.employee.manage", "hr.employee.view", 2 * mb, imageTypes},
	"import":               {"students.student.export", "students.student.export", 5 * mb, []string{"text/csv", "application/vnd.ms-excel"}},
	"school_logo":          {"school.profile.update", "school.branch.view", 1 * mb, imageTypes},
	// Recipients download notice attachments through /my/notices/{id}/attachments/{fileId}.
	"announcement": {"comms.announcement.manage", "comms.announcement.view", 10 * mb, docTypes},
	// Homework handouts; families download them through /my/homework (D056).
	"homework": {"learning.homework.assign", "learning.homework.view", 10 * mb, docTypes},
	// Work handed in. Guardians upload through /my/homework (Learning checks the child); staff read through /homework.
	"homework_submission": {"learning.homework.manage", "learning.homework.view", 10 * mb, docTypes},
	// Study material files; families download them through /my/materials (D057).
	"study_material": {"learning.content.assign", "learning.content.view", 20 * mb, docTypes},
	// Event gallery photos; organisers upload through /events/{id}/photos and families see shared ones through
	// /my/events (D068).
	// Receipts on staff expense claims (P7, D111): staff upload them through /my/claims.
	"claim_receipt": {"payroll.claim.manage", "payroll.claim.manage", 10 * mb, docTypes},
	"event_photo":   {"activities.events.manage", "activities.view", 5 * mb, imageTypes},
}

// uploadPerms / viewPerms are the any-of route guards; the service then checks the owner type's own permission.
func permsOf(picks ...func(ownerType) rbac.Permission) []rbac.Permission {
	seen := map[rbac.Permission]bool{}
	var out []rbac.Permission
	for _, pick := range picks {
		for _, t := range ownerTypes {
			if p := pick(t); !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	slices.Sort(out)
	return out
}

func uploadPerm(t ownerType) rbac.Permission { return t.upload }
func viewPerm(t ownerType) rbac.Permission   { return t.view }

// safeName keeps a readable, header-safe file name: path stripped, control and quote characters dropped.
func safeName(name string) string {
	name = path.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`"<>:|?*/\`, r) {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		return "file"
	}
	if r := []rune(name); len(r) > 120 {
		ext := path.Ext(name)
		if len(ext) > 10 {
			ext = ""
		}
		name = string(r[:120-len([]rune(ext))]) + ext
	}
	return name
}
