package exams

import (
	"bytes"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"html/template"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"rsc.io/qr"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Admit cards (E4, D097): one card per student and exam with photo, seat, the papers and instructions, a
// verification QR, and an optional hold for fee defaulters that the office can release student by student.

// Dues is Exams' view of Fees (wired in internal/app): which students owe overdue fees (admit card holds), and
// billing a recheck fee (E9). ChargeRecheck returns charged=false when the student has nothing to bill against.
type Dues interface {
	OverdueByStudent(ctx context.Context, p *auth.Principal, studentIDs []uuid.UUID) (map[uuid.UUID]int64, error)
	ChargeRecheck(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, by *uuid.UUID, c RecheckCharge) (invoiceID uuid.UUID, invoiceNo string, charged bool, err error)
}

var (
	errAdmitDraft = apperr.Conflict("admit_draft", "Schedule the exam before printing admit cards.")
	errAdmitNone  = apperr.Conflict("admit_none", "No admit cards to print: every card here is held for overdue fees.")
	errAdmitHeld  = apperr.Conflict("admit_card_held", "This admit card is held until overdue fees are paid. Please contact the school office.")
	errAdmitCode  = apperr.NotFound("Admit card")
)

// AdmitStudent is one row of the admit card list.
type AdmitStudent struct {
	EnrollmentID   uuid.UUID `json:"enrollment_id"`
	StudentID      uuid.UUID `json:"student_id"`
	FullName       string    `json:"full_name"`
	AdmissionNo    string    `json:"admission_no"`
	RollNo         string    `json:"roll_no"`
	ClassID        uuid.UUID `json:"class_id"`
	ClassName      string    `json:"class_name"`
	SectionID      uuid.UUID `json:"section_id"`
	SectionName    string    `json:"section_name"`
	SeatNo         int       `json:"seat_no"`
	SeatRoom       string    `json:"seat_room"`
	HasPhoto       bool      `json:"has_photo"`
	OverdueMinor   int64     `json:"overdue_minor"`
	Held           bool      `json:"held"`
	Released       bool      `json:"released"`
	ReleasedReason string    `json:"released_reason"`
}

// AdmitCards is an exam's admit card overview.
type AdmitCards struct {
	Instructions    string         `json:"instructions"`
	BlockDefaulters bool           `json:"block_defaulters"`
	Ready           bool           `json:"ready"` // the date sheet is out (not draft)
	Editable        bool           `json:"editable"`
	Held            int            `json:"held"`
	Students        []AdmitStudent `json:"students"`
}

// AdmitFilter narrows the list or the PDF.
type AdmitFilter struct {
	ClassID, SectionID *uuid.UUID
}

// DefaultAdmitInstructions print when an exam has none of its own.
const DefaultAdmitInstructions = "Bring this card to every paper; it may be checked at the door.\n" +
	"Be seated 15 minutes before the paper starts.\n" +
	"Mobile phones, smart watches and notes are not allowed in the exam room.\n" +
	"Bring your own pens, pencils, ruler and calculator where allowed."

func admitHeld(block bool, overdue int64, released bool) bool {
	return block && overdue > 0 && !released
}

func (s *Service) admitRows(ctx context.Context, q *sqlc.Queries, p *auth.Principal, x sqlc.ExGetRow, f AdmitFilter,
	studentID *uuid.UUID) ([]sqlc.ExAdmitStudentsRow, map[uuid.UUID]int64, error) {
	rows, err := q.ExAdmitStudents(ctx, sqlc.ExAdmitStudentsParams{TenantID: p.TenantID, ExamID: x.ID,
		ClassID: f.ClassID, SectionID: f.SectionID, StudentID: studentID})
	if err != nil {
		return nil, nil, err
	}
	dues := map[uuid.UUID]int64{}
	if x.BlockDefaulters && s.dues != nil && len(rows) > 0 {
		ids := make([]uuid.UUID, len(rows))
		for i, r := range rows {
			ids[i] = r.StudentID
		}
		if dues, err = s.dues.OverdueByStudent(ctx, p, ids); err != nil {
			return nil, nil, err
		}
	}
	return rows, dues, nil
}

// ListAdmitCards lists who gets a card, with seats and holds.
func (s *Service) ListAdmitCards(ctx context.Context, p *auth.Principal, examID uuid.UUID, f AdmitFilter) (AdmitCards, error) {
	out := AdmitCards{Students: []AdmitStudent{}}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		x, err := s.exam(ctx, q, p, examID)
		if err != nil {
			return err
		}
		ins, err := q.ExAdmitInstructions(ctx, sqlc.ExAdmitInstructionsParams{TenantID: p.TenantID, ID: examID})
		if err != nil {
			return err
		}
		rows, dues, err := s.admitRows(ctx, q, p, x, f, nil)
		if err != nil {
			return err
		}
		out.Instructions, out.BlockDefaulters = ins, x.BlockDefaulters
		out.Ready = x.Status != StatusDraft
		out.Editable = x.YearStatus != "closed" && x.Status != StatusLocked
		for _, r := range rows {
			st := AdmitStudent{EnrollmentID: r.EnrollmentID, StudentID: r.StudentID, FullName: r.FullName,
				AdmissionNo: r.AdmissionNo, RollNo: r.RollNo, ClassID: r.ClassID, ClassName: r.ClassName,
				SectionID: r.SectionID, SectionName: r.SectionName, SeatNo: int(r.SeatNo), SeatRoom: r.SeatRoom,
				HasPhoto: r.PhotoKey != "", OverdueMinor: dues[r.StudentID], Released: (r.ReleasedAt != nil),
				ReleasedReason: r.ReleasedReason}
			st.Held = admitHeld(x.BlockDefaulters, st.OverdueMinor, st.Released)
			if st.Held {
				out.Held++
			}
			out.Students = append(out.Students, st)
		}
		return nil
	})
	return out, err
}

// SetAdmitInstructions saves the instructions printed on the exam's cards ("" restores the defaults).
func (s *Service) SetAdmitInstructions(ctx context.Context, p *auth.Principal, examID uuid.UUID, text string, m audit.Meta) error {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if len(text) > 2000 {
		return apperr.Validation([]apperr.FieldError{{Field: "instructions", Code: "max", Message: "Keep the instructions under 2000 characters."}})
	}
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		x, err := s.exam(ctx, q, p, examID)
		if err != nil {
			return err
		}
		if err := s.admitEditable(x); err != nil {
			return err
		}
		if err := q.ExSetAdmitInstructions(ctx, sqlc.ExSetAdmitInstructionsParams{TenantID: p.TenantID, ID: examID,
			Instructions: text, UserID: &p.UserID}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "exams.admit.instructions", "exam", examID, &x.BranchID, nil, map[string]any{"length": len(text)}, m)
	})
}

func (s *Service) admitEditable(x sqlc.ExGetRow) error {
	if x.YearStatus == "closed" {
		return errYearClosed
	}
	if x.Status == StatusLocked {
		return apperr.Conflict("exam_locked", "This exam is locked.")
	}
	return nil
}

// ReleaseAdmitCards lets held cards through (release=true, with a reason) or puts the hold back.
func (s *Service) ReleaseAdmitCards(ctx context.Context, p *auth.Principal, examID uuid.UUID, enrollments []uuid.UUID,
	release bool, reason string, m audit.Meta) (int, error) {
	reason = strings.TrimSpace(reason)
	if release && (len(reason) < 3 || len(reason) > 300) {
		return 0, apperr.Validation([]apperr.FieldError{{Field: "reason", Code: "required", Message: "Say why the card is released (3–300 characters)."}})
	}
	var n int64
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		x, err := s.exam(ctx, q, p, examID)
		if err != nil {
			return err
		}
		if err := s.admitEditable(x); err != nil {
			return err
		}
		if err := s.ensureAdmitCards(ctx, q, p.TenantID, examID, enrollments); err != nil {
			return err
		}
		if release {
			n, err = q.ExAdmitRelease(ctx, sqlc.ExAdmitReleaseParams{TenantID: p.TenantID, ExamID: examID,
				EnrollmentIds: enrollments, UserID: &p.UserID, Reason: &reason})
		} else {
			n, err = q.ExAdmitUnrelease(ctx, sqlc.ExAdmitUnreleaseParams{TenantID: p.TenantID, ExamID: examID, EnrollmentIds: enrollments})
		}
		if err != nil {
			return err
		}
		action := "exams.admit.release"
		if !release {
			action = "exams.admit.hold"
		}
		return s.audit(ctx, tx, p, action, "exam", examID, &x.BranchID, nil,
			map[string]any{"enrollments": enrollments, "reason": reason, "changed": n}, m)
	})
	return int(n), err
}

// ensureAdmitCards gives every enrollment a card with a verification code; existing cards keep theirs.
func (s *Service) ensureAdmitCards(ctx context.Context, q *sqlc.Queries, tenantID, examID uuid.UUID, enrollments []uuid.UUID) error {
	if len(enrollments) == 0 {
		return nil
	}
	ids, codes := make([]uuid.UUID, len(enrollments)), make([]string, len(enrollments))
	for i := range enrollments {
		ids[i], codes[i] = uuid.Must(uuid.NewV7()), admitCode()
	}
	return q.ExAdmitEnsure(ctx, sqlc.ExAdmitEnsureParams{TenantID: tenantID, ExamID: examID, Ids: ids,
		EnrollmentIds: enrollments, Codes: codes})
}

// admitCode is 10 characters without look-alikes (0/O, 1/I/L).
func admitCode() string {
	const alphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"
	b := make([]byte, 10)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}

// ── PDF ─────────────────────────────────────────────────────────────────

// AdmitPaper is a line of a card's timetable.
type AdmitPaper struct {
	Date    *Date
	Start   string
	End     string
	Subject string
	Room    string
}

// AdmitCard is one printed card.
type AdmitCard struct {
	School       ReportSchool
	ExamName     string
	YearName     string
	FullName     string
	AdmissionNo  string
	RollNo       string
	Class        string
	Guardian     string
	DOB          *Date
	SeatNo       int
	SeatRoom     string
	PhotoURL     string
	Papers       []AdmitPaper
	Instructions []string
	Code         string
	VerifyURL    string
	QR           template.URL
}

//go:embed admit_card.html
var admitCardHTML string

var admitCardTmpl = template.Must(template.New("admit").Funcs(template.FuncMap{
	"date": func(d *Date, layout string) string {
		if d == nil {
			return ""
		}
		return d.Format(layout)
	},
}).Parse(admitCardHTML))

// RenderAdmitCards renders cards to HTML (two to an A4 page).
func RenderAdmitCards(cards []AdmitCard) ([]byte, error) {
	var b bytes.Buffer
	err := admitCardTmpl.Execute(&b, cards)
	return b.Bytes(), err
}

func (s *Service) verifyAdmitURL(slug, code string) string {
	return strings.TrimRight(s.appURL, "/") + "/verify-admit/" + slug + "/" + code
}

func qrURI(text string) template.URL {
	c, err := qr.Encode(text, qr.M)
	if err != nil {
		return ""
	}
	c.Scale = 3
	return template.URL("data:image/png;base64," + base64.StdEncoding.EncodeToString(c.PNG())) //nolint:gosec // our own PNG
}

// admitCards builds the printable cards of an exam; held cards are left out and counted.
func (s *Service) admitCards(ctx context.Context, q *sqlc.Queries, p *auth.Principal, x sqlc.ExGetRow, f AdmitFilter,
	studentID *uuid.UUID) ([]AdmitCard, int, error) {
	if x.Status == StatusDraft {
		return nil, 0, errAdmitDraft
	}
	rows, dues, err := s.admitRows(ctx, q, p, x, f, studentID)
	if err != nil {
		return nil, 0, err
	}
	ens := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ens[i] = r.EnrollmentID
	}
	if err := s.ensureAdmitCards(ctx, q, p.TenantID, x.ID, ens); err != nil {
		return nil, 0, err
	}
	// Codes for cards made just now.
	if rows, err = q.ExAdmitStudents(ctx, sqlc.ExAdmitStudentsParams{TenantID: p.TenantID, ExamID: x.ID,
		ClassID: f.ClassID, SectionID: f.SectionID, StudentID: studentID}); err != nil {
		return nil, 0, err
	}
	h, err := q.RcHeader(ctx, sqlc.RcHeaderParams{TenantID: p.TenantID, BranchID: x.BranchID, AcademicYearID: x.AcademicYearID})
	if err != nil {
		return nil, 0, err
	}
	school := ReportSchool{Name: h.SchoolName, Motto: h.Motto, Affiliation: h.Affiliation, Branch: h.BranchName,
		Address: formatAddress(h.Address), Phone: h.Phone, Email: h.Email, PrincipalName: h.PrincipalName}
	slug, err := q.ExTenantSlug(ctx, p.TenantID)
	if err != nil {
		return nil, 0, err
	}
	ins, err := q.ExAdmitInstructions(ctx, sqlc.ExAdmitInstructionsParams{TenantID: p.TenantID, ID: x.ID})
	if err != nil {
		return nil, 0, err
	}
	if ins == "" {
		ins = DefaultAdmitInstructions
	}
	var lines []string
	for _, l := range strings.Split(ins, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	prows, err := q.ExAdmitPapers(ctx, sqlc.ExAdmitPapersParams{TenantID: p.TenantID, ExamID: x.ID})
	if err != nil {
		return nil, 0, err
	}
	papers := map[uuid.UUID][]AdmitPaper{}
	for _, r := range prows {
		papers[r.ClassID] = append(papers[r.ClassID], AdmitPaper{Date: dateOf(r.Date), Start: r.StartTime, End: r.EndTime,
			Subject: r.SubjectName, Room: r.RoomName})
	}
	var out []AdmitCard
	held := 0
	for _, r := range rows {
		if admitHeld(x.BlockDefaulters, dues[r.StudentID], (r.ReleasedAt != nil)) {
			held++
			continue
		}
		class := r.ClassName
		if r.SectionName != "" {
			class += " " + r.SectionName
		}
		ps := papers[r.ClassID]
		if r.SeatNo > 0 {
			seated := make([]AdmitPaper, len(ps))
			for i, pp := range ps {
				pp.Room = r.SeatRoom
				seated[i] = pp
			}
			ps = seated
		}
		c := AdmitCard{School: school, ExamName: x.Name, YearName: x.YearName, FullName: r.FullName,
			AdmissionNo: r.AdmissionNo, RollNo: r.RollNo, Class: class, Guardian: r.GuardianName, DOB: dateOf(r.Dob),
			SeatNo: int(r.SeatNo), SeatRoom: r.SeatRoom, Papers: ps, Instructions: lines, Code: r.Code,
			VerifyURL: s.verifyAdmitURL(slug, r.Code)}
		c.QR = qrURI(c.VerifyURL)
		if r.PhotoKey != "" && s.store != nil {
			if u, err := s.store.PresignGet(ctx, r.PhotoKey, "photo", 15*time.Minute); err == nil {
				c.PhotoURL = u
			}
		}
		out = append(out, c)
	}
	return out, held, nil
}

// AdmitCardsPDF prints an exam's cards (optionally one class or section). Held cards are skipped.
func (s *Service) AdmitCardsPDF(ctx context.Context, p *auth.Principal, examID uuid.UUID, f AdmitFilter) ([]byte, string, error) {
	var cards []AdmitCard
	var name string
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		x, err := s.exam(ctx, q, p, examID)
		if err != nil {
			return err
		}
		name = x.Name
		cards, _, err = s.admitCards(ctx, q, p, x, f, nil)
		return err
	})
	if err != nil {
		return nil, "", err
	}
	if len(cards) == 0 {
		return nil, "", errAdmitNone
	}
	b, err := s.renderAdmit(ctx, cards)
	part := "Admit cards"
	if f.ClassID != nil || f.SectionID != nil {
		part += " " + cards[0].Class
	}
	return b, fileName(name, part), err
}

// MyAdmitCardPDF is a guardian's download of their child's card.
func (s *Service) MyAdmitCardPDF(ctx context.Context, p *auth.Principal, examID, studentID uuid.UUID) ([]byte, string, error) {
	var cards []AdmitCard
	var held int
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		ok, err := q.ResGuardianOf(ctx, sqlc.ResGuardianOfParams{TenantID: p.TenantID, StudentID: studentID, UserID: &p.UserID})
		if err != nil {
			return err
		}
		if !ok {
			return apperr.NotFound("Student")
		}
		x, err := q.ExGet(ctx, sqlc.ExGetParams{TenantID: p.TenantID, ID: examID})
		if database.IsNoRows(err) || (err == nil && x.Status == StatusDraft) {
			return errExam
		}
		if err != nil {
			return err
		}
		cards, held, err = s.admitCards(ctx, q, p, x, AdmitFilter{}, &studentID)
		return err
	})
	if err != nil {
		return nil, "", err
	}
	if held > 0 {
		return nil, "", errAdmitHeld
	}
	if len(cards) == 0 {
		return nil, "", errExam
	}
	b, err := s.renderAdmit(ctx, cards)
	return b, fileName(cards[0].ExamName, "Admit card", cards[0].FullName), err
}

func (s *Service) renderAdmit(ctx context.Context, cards []AdmitCard) ([]byte, error) {
	html, err := RenderAdmitCards(cards)
	if err != nil {
		return nil, err
	}
	return s.htmlToPDF(ctx, html)
}

// ── Public verification ─────────────────────────────────────────────────

// AdmitVerification is what the QR on a card shows anyone who scans it.
type AdmitVerification struct {
	SchoolName  string `json:"school_name"`
	BranchName  string `json:"branch_name"`
	ExamName    string `json:"exam_name"`
	StartDate   *Date  `json:"start_date"`
	EndDate     *Date  `json:"end_date"`
	StudentName string `json:"student_name"`
	RollNo      string `json:"roll_no"`
	ClassName   string `json:"class_name"`
	SeatNo      int    `json:"seat_no"`
	SeatRoom    string `json:"seat_room"`
	Status      string `json:"status"` // valid
}

// VerifyAdmitCard looks a card up by school slug and code (no login).
func (s *Service) VerifyAdmitCard(ctx context.Context, slug, code string) (AdmitVerification, error) {
	var out AdmitVerification
	code = strings.ToUpper(strings.TrimSpace(code))
	if len(code) != 10 {
		return out, errAdmitCode
	}
	t, err := sqlc.New(s.db).ExPublicTenant(ctx, slug)
	if database.IsNoRows(err) {
		return out, errAdmitCode
	}
	if err != nil {
		return out, err
	}
	err = database.WithTenantTx(ctx, s.db, t.ID, func(ctx context.Context, tx pgx.Tx) error {
		r, err := sqlc.New(tx).ExAdmitVerify(ctx, sqlc.ExAdmitVerifyParams{TenantID: t.ID, Code: code})
		if database.IsNoRows(err) {
			return errAdmitCode
		}
		if err != nil {
			return err
		}
		class := r.ClassName
		if r.SectionName != "" {
			class += " " + r.SectionName
		}
		out = AdmitVerification{SchoolName: t.Name, BranchName: r.BranchName, ExamName: r.ExamName,
			StartDate: dateOf(r.StartDate), EndDate: dateOf(r.EndDate), StudentName: r.FullName, RollNo: r.RollNo,
			ClassName: class, SeatNo: int(r.SeatNo), SeatRoom: r.SeatRoom, Status: "valid"}
		return nil
	})
	return out, err
}
