package welfare

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/clock"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Service is student welfare: health (D065), discipline and behaviour points (D066).
type Service struct {
	db     *pgxpool.Pool
	clock  clock.Clock
	notify Notifier
}

func (s *Service) tx(ctx context.Context, p *auth.Principal, fn func(context.Context, pgx.Tx, *sqlc.Queries) error) error {
	return database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		return fn(ctx, tx, sqlc.New(tx))
	})
}

func (s *Service) audit(ctx context.Context, tx pgx.Tx, p *auth.Principal, entity, action string, id uuid.UUID,
	branchID *uuid.UUID, before, after any, m audit.Meta) error {
	return audit.Write(ctx, tx, audit.Entry{TenantID: p.TenantID, ActorID: &p.UserID, Action: action, EntityType: entity,
		EntityID: &id, BranchID: branchID, Before: before, After: after}, m)
}

func (s *Service) zone(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) *time.Location {
	if tz, err := q.WfTenantZone(ctx, tenantID); err == nil {
		if l, err := time.LoadLocation(tz); err == nil {
			return l
		}
	}
	return time.UTC
}

func (s *Service) today(loc *time.Location) time.Time {
	n := s.clock.Now().In(loc)
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
}

// student loads a student the staff member may see.
func (s *Service) student(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.WfStudentRow, error) {
	st, err := q.WfStudent(ctx, sqlc.WfStudentParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(st.BranchID) {
		return st, errStudent
	}
	return st, err
}

func cardOf(st sqlc.WfStudentRow) StudentCard {
	return StudentCard{ID: st.ID, Name: st.FullName, AdmissionNo: st.AdmissionNo, ClassName: st.ClassName,
		BloodGroup: st.BloodGroup, MedicalNotes: st.MedicalNotes}
}

func visitOf(r sqlc.WfVisitsRow) Visit {
	return Visit{ID: r.ID, BranchID: r.BranchID, StudentID: r.StudentID, StudentName: r.StudentName,
		AdmissionNo: r.AdmissionNo, HasAlert: r.HasAlert, VisitedAt: r.VisitedAt, Complaint: r.Complaint,
		TemperatureDC: r.TemperatureDc, Treatment: r.Treatment, MedicationGiven: r.MedicationGiven, Outcome: r.Outcome,
		GuardianInformed: r.GuardianInformed, Notes: r.Notes, AttendedByName: r.AttendedByName}
}

// health assembles the record; visitsSince limits the visits (families see the last 90 days).
func (s *Service) health(ctx context.Context, q *sqlc.Queries, p *auth.Principal, st sqlc.WfStudentRow, visitsSince *time.Time) (Health, error) {
	out := Health{Student: cardOf(st), Allergies: []string{}, Conditions: []string{}, Vaccinations: []Vaccination{},
		Visits: []Visit{}}
	prof, err := q.WfProfile(ctx, sqlc.WfProfileParams{TenantID: p.TenantID, StudentID: st.ID})
	switch {
	case err == nil:
		out.Allergies, out.Conditions = nonNil(prof.Allergies), nonNil(prof.Conditions)
		out.Medications, out.DietaryNotes, out.DoctorName = prof.Medications, prof.DietaryNotes, prof.DoctorName
		out.DoctorPhone, out.EmergencyNotes, out.UpdatedAt = prof.DoctorPhone, prof.EmergencyNotes, &prof.UpdatedAt
	case !database.IsNoRows(err):
		return out, err
	}
	vs, err := q.WfVaccinations(ctx, sqlc.WfVaccinationsParams{TenantID: p.TenantID, StudentID: st.ID})
	if err != nil {
		return out, err
	}
	for _, v := range vs {
		out.Vaccinations = append(out.Vaccinations, Vaccination{ID: v.ID, Vaccine: v.Vaccine, Dose: v.Dose,
			GivenOn: Date{v.GivenOn.Time}, Notes: v.Notes})
	}
	visits, err := q.WfVisits(ctx, sqlc.WfVisitsParams{TenantID: p.TenantID, StudentID: &st.ID, FromAt: visitsSince})
	for i, v := range visits {
		if i == 20 {
			break
		}
		out.Visits = append(out.Visits, visitOf(v))
	}
	return out, err
}

func nonNil(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

// Health is a student's whole health record for staff.
func (s *Service) Health(ctx context.Context, p *auth.Principal, studentID uuid.UUID) (Health, error) {
	var out Health
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		st, err := s.student(ctx, q, p, studentID)
		if err != nil {
			return err
		}
		out, err = s.health(ctx, q, p, st, nil)
		return err
	})
	return out, err
}

// SaveProfile replaces the medical profile (allergies and conditions are cleaned lists).
func (s *Service) SaveProfile(ctx context.Context, p *auth.Principal, studentID uuid.UUID, in profileRequest, m audit.Meta) (Health, error) {
	var out Health
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		st, err := s.student(ctx, q, p, studentID)
		if err != nil {
			return err
		}
		before, err := s.health(ctx, q, p, st, nil)
		if err != nil {
			return err
		}
		allergies, err := cleanList("allergies", in.Allergies)
		if err != nil {
			return err
		}
		conditions, err := cleanList("conditions", in.Conditions)
		if err != nil {
			return err
		}
		if err := q.WfUpsertProfile(ctx, sqlc.WfUpsertProfileParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID,
			StudentID: st.ID, Allergies: allergies, Conditions: conditions, Medications: trimPtr(in.Medications),
			DietaryNotes: trimPtr(in.DietaryNotes), DoctorName: trimPtr(in.DoctorName), DoctorPhone: trimPtr(in.DoctorPhone),
			EmergencyNotes: trimPtr(in.EmergencyNotes), UpdatedBy: &p.UserID}); err != nil {
			return err
		}
		if out, err = s.health(ctx, q, p, st, nil); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "medical_profile", "welfare.health.profile", st.ID, &st.BranchID,
			profileAudit(before), profileAudit(out), m)
	})
	return out, err
}

func profileAudit(h Health) map[string]any {
	return map[string]any{"allergies": h.Allergies, "conditions": h.Conditions, "medications": h.Medications,
		"dietary_notes": h.DietaryNotes, "doctor_name": h.DoctorName, "doctor_phone": h.DoctorPhone,
		"emergency_notes": h.EmergencyNotes}
}

// Alert is the allergy/condition banner for a student profile.
func (s *Service) Alert(ctx context.Context, p *auth.Principal, studentID uuid.UUID) (Alert, error) {
	out := Alert{Allergies: []string{}, Conditions: []string{}}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		st, err := s.student(ctx, q, p, studentID)
		if err != nil {
			return err
		}
		prof, err := q.WfProfile(ctx, sqlc.WfProfileParams{TenantID: p.TenantID, StudentID: st.ID})
		if database.IsNoRows(err) {
			return nil
		}
		out.Allergies, out.Conditions, out.Medications = nonNil(prof.Allergies), nonNil(prof.Conditions), prof.Medications
		out.HasAlert = len(out.Allergies) > 0 || len(out.Conditions) > 0
		return err
	})
	return out, err
}

// Alerts lists students with allergies or conditions (a class or section, or everyone the caller can see).
func (s *Service) Alerts(ctx context.Context, p *auth.Principal, classID, sectionID *uuid.UUID, q string) ([]AlertRow, error) {
	out := []AlertRow{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, qs *sqlc.Queries) error {
		rows, err := qs.WfAlerts(ctx, sqlc.WfAlertsParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, ClassID: classID,
			SectionID: sectionID, Q: q})
		for _, r := range rows {
			out = append(out, AlertRow{StudentID: r.ID, Name: r.FullName, AdmissionNo: r.AdmissionNo, ClassName: r.ClassName,
				SectionName: r.SectionName, Allergies: nonNil(r.Allergies), Conditions: nonNil(r.Conditions),
				Medications: r.Medications})
		}
		return err
	})
	return out, err
}

// AddVaccination records a dose (once per vaccine and dose).
func (s *Service) AddVaccination(ctx context.Context, p *auth.Principal, studentID uuid.UUID, in vaccinationRequest, m audit.Meta) (Health, error) {
	var out Health
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		st, err := s.student(ctx, q, p, studentID)
		if err != nil {
			return err
		}
		day, _ := time.Parse(time.DateOnly, in.GivenOn)
		if day.After(s.today(s.zone(ctx, q, p.TenantID))) {
			return errFutureDate
		}
		vaccine := squeeze(in.Vaccine)
		if vaccine == "" {
			return fieldErr("vaccine", "required", "Enter the vaccine.")
		}
		id := uuid.Must(uuid.NewV7())
		err = q.WfInsertVaccination(ctx, sqlc.WfInsertVaccinationParams{ID: id, TenantID: p.TenantID, StudentID: st.ID,
			Vaccine: vaccine, Dose: squeeze(in.Dose), GivenOn: pgtype.Date{Time: day, Valid: true},
			Notes: trimPtr(in.Notes), RecordedBy: &p.UserID})
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return errDuplicateDose
		}
		if err != nil {
			return err
		}
		if out, err = s.health(ctx, q, p, st, nil); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "vaccination", "welfare.vaccination.add", id, &st.BranchID, nil,
			map[string]any{"student_id": st.ID, "vaccine": vaccine, "dose": squeeze(in.Dose), "given_on": in.GivenOn}, m)
	})
	return out, err
}

// DeleteVaccination removes a dose recorded by mistake.
func (s *Service) DeleteVaccination(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		v, err := q.WfVaccination(ctx, sqlc.WfVaccinationParams{TenantID: p.TenantID, ID: id})
		if database.IsNoRows(err) {
			return errVaccination
		}
		if err != nil {
			return err
		}
		st, err := s.student(ctx, q, p, v.StudentID)
		if errors.Is(err, errStudent) {
			return errVaccination
		}
		if err != nil {
			return err
		}
		if err := q.WfDeleteVaccination(ctx, sqlc.WfDeleteVaccinationParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "vaccination", "welfare.vaccination.delete", id, &st.BranchID, nil, nil, m)
	})
}

// Visits lists the infirmary log for a day (default today) or a student's history.
func (s *Service) Visits(ctx context.Context, p *auth.Principal, f VisitFilter) ([]Visit, error) {
	out := []Visit{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		arg := sqlc.WfVisitsParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, StudentID: f.StudentID,
			Outcome: f.Outcome, Q: f.Q}
		if f.StudentID == nil || f.Date != nil {
			loc := s.zone(ctx, q, p.TenantID)
			day := s.today(loc)
			if f.Date != nil {
				day = *f.Date
			}
			from, to := dayBounds(day, loc)
			arg.FromAt, arg.ToAt = &from, &to
		}
		rows, err := q.WfVisits(ctx, arg)
		for _, r := range rows {
			out = append(out, visitOf(r))
		}
		return err
	})
	return out, err
}

func (s *Service) visit(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Visit, error) {
	rows, err := q.WfVisits(ctx, sqlc.WfVisitsParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, ID: &id})
	if err != nil {
		return Visit{}, err
	}
	if len(rows) == 0 {
		return Visit{}, errVisit
	}
	return visitOf(rows[0]), nil
}

func (s *Service) at(t *time.Time) (time.Time, error) {
	now := s.clock.Now()
	if t == nil {
		return now, nil
	}
	if t.After(now.Add(clockSkew)) {
		return now, errFuture
	}
	return *t, nil
}

// RecordVisit logs a student's visit to the infirmary.
func (s *Service) RecordVisit(ctx context.Context, p *auth.Principal, in visitRequest, m audit.Meta) (Visit, error) {
	var out Visit
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		st, err := s.student(ctx, q, p, uuid.MustParse(in.StudentID))
		if err != nil {
			return err
		}
		if st.Status != "active" {
			return errNotActive
		}
		arg, err := s.visitArgs(in)
		if err != nil {
			return err
		}
		arg.ID, arg.TenantID, arg.BranchID, arg.StudentID, arg.AttendedBy = uuid.Must(uuid.NewV7()), p.TenantID, st.BranchID, st.ID, &p.UserID
		if err := q.WfInsertVisit(ctx, arg); err != nil {
			return err
		}
		if out, err = s.visit(ctx, q, p, arg.ID); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "infirmary_visit", "welfare.infirmary.record", arg.ID, &st.BranchID, nil, out, m)
	})
	return out, err
}

func (s *Service) visitArgs(in visitRequest) (sqlc.WfInsertVisitParams, error) {
	at, err := s.at(in.VisitedAt)
	if err != nil {
		return sqlc.WfInsertVisitParams{}, err
	}
	outcome, err := visitDecision(in.Outcome, in.GuardianInformed)
	if err != nil {
		return sqlc.WfInsertVisitParams{}, err
	}
	complaint := squeeze(in.Complaint)
	if complaint == "" {
		return sqlc.WfInsertVisitParams{}, fieldErr("complaint", "required", "Enter why the student came.")
	}
	return sqlc.WfInsertVisitParams{VisitedAt: at, Complaint: complaint, TemperatureDc: in.TemperatureDC,
		Treatment: trimPtr(in.Treatment), MedicationGiven: trimPtr(in.MedicationGiven), Outcome: outcome,
		GuardianInformed: in.GuardianInformed, Notes: trimPtr(in.Notes)}, nil
}

// UpdateVisit corrects a visit (the student can't change).
func (s *Service) UpdateVisit(ctx context.Context, p *auth.Principal, id uuid.UUID, in visitRequest, m audit.Meta) (Visit, error) {
	var out Visit
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.visit(ctx, q, p, id)
		if err != nil {
			return err
		}
		if in.StudentID != before.StudentID.String() {
			return fieldErr("student_id", "immutable", "A visit can't be moved to another student; delete it instead.")
		}
		a, err := s.visitArgs(in)
		if err != nil {
			return err
		}
		if err := q.WfUpdateVisit(ctx, sqlc.WfUpdateVisitParams{TenantID: p.TenantID, ID: id, VisitedAt: a.VisitedAt,
			Complaint: a.Complaint, TemperatureDc: a.TemperatureDc, Treatment: a.Treatment, MedicationGiven: a.MedicationGiven,
			Outcome: a.Outcome, GuardianInformed: a.GuardianInformed, Notes: a.Notes}); err != nil {
			return err
		}
		if out, err = s.visit(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "infirmary_visit", "welfare.infirmary.update", id, &before.BranchID, before, out, m)
	})
	return out, err
}

// DeleteVisit removes a visit recorded by mistake.
func (s *Service) DeleteVisit(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.visit(ctx, q, p, id)
		if err != nil {
			return err
		}
		if err := q.WfDeleteVisit(ctx, sqlc.WfDeleteVisitParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "infirmary_visit", "welfare.infirmary.delete", id, &before.BranchID, before, nil, m)
	})
}

// MyHealth is a child's health record for their guardian: profile, vaccinations and the last 90 days of visits,
// without staff notes.
func (s *Service) MyHealth(ctx context.Context, p *auth.Principal, studentID uuid.UUID) (Health, error) {
	var out Health
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		ok, err := q.WfGuardianOf(ctx, sqlc.WfGuardianOfParams{TenantID: p.TenantID, StudentID: studentID, UserID: &p.UserID})
		if err != nil {
			return err
		}
		if !ok {
			return errStudent
		}
		st, err := q.WfStudent(ctx, sqlc.WfStudentParams{TenantID: p.TenantID, ID: studentID})
		if database.IsNoRows(err) {
			return errStudent
		}
		if err != nil {
			return err
		}
		since := s.clock.Now().AddDate(0, 0, -familyVisitDays)
		if out, err = s.health(ctx, q, p, st, &since); err != nil {
			return err
		}
		for i := range out.Visits {
			out.Visits[i].Notes, out.Visits[i].AttendedByName = "", ""
		}
		return nil
	})
	return out, err
}
