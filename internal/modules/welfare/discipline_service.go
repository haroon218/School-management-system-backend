package welfare

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

func canSeeIncidents(p *auth.Principal) bool { return p.Can(permDiscView) || p.Can(permDiscManage) }

func pgDate(t *time.Time) pgtype.Date {
	if t == nil {
		return pgtype.Date{}
	}
	return pgtype.Date{Time: *t, Valid: true}
}

func incidentOf(r sqlc.DcIncidentsRow) Incident {
	return Incident{ID: r.ID, BranchID: r.BranchID, StudentID: r.StudentID, StudentName: r.StudentName,
		AdmissionNo: r.AdmissionNo, ClassName: r.ClassName, OccurredAt: r.OccurredAt, Category: r.Category,
		Severity: r.Severity, Location: r.Location, Description: r.Description, Witnesses: r.Witnesses, Status: r.Status,
		Resolution: r.Resolution, ResolvedAt: r.ResolvedAt, GuardianNotifiedAt: r.GuardianNotifiedAt,
		ReportedByName: r.ReportedByName, ActionCount: r.ActionCount, CreatedAt: r.CreatedAt, reportedBy: r.ReportedBy}
}

// incidents lists incidents in the caller's branches.
func (s *Service) incidents(ctx context.Context, q *sqlc.Queries, p *auth.Principal, arg sqlc.DcIncidentsParams) ([]Incident, error) {
	arg.TenantID, arg.BranchIds = p.TenantID, p.BranchIDs
	rows, err := q.DcIncidents(ctx, arg)
	out := make([]Incident, 0, len(rows))
	for _, r := range rows {
		out = append(out, incidentOf(r))
	}
	return out, err
}

// withActions fills in each incident's actions.
func (s *Service) withActions(ctx context.Context, q *sqlc.Queries, p *auth.Principal, list []Incident) error {
	if len(list) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(list))
	at := map[uuid.UUID]int{}
	for i, in := range list {
		ids[i], at[in.ID] = in.ID, i
		list[i].Actions = []Action{}
	}
	rows, err := q.DcActions(ctx, sqlc.DcActionsParams{TenantID: p.TenantID, IncidentIds: ids})
	for _, r := range rows {
		i := at[r.IncidentID]
		list[i].Actions = append(list[i].Actions, Action{ID: r.ID, Action: r.Action, Details: r.Details,
			StartsOn: Date{r.StartsOn.Time}, EndsOn: Date{r.EndsOn.Time}, TakenByName: r.TakenByName, CreatedAt: r.CreatedAt})
	}
	return err
}

// incident loads one incident with its actions. Staff who may only report see the ones they reported.
func (s *Service) incident(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Incident, error) {
	list, err := s.incidents(ctx, q, p, sqlc.DcIncidentsParams{ID: &id})
	if err != nil {
		return Incident{}, err
	}
	if len(list) == 0 || !canSeeIncidents(p) && (list[0].reportedBy == nil || *list[0].reportedBy != p.UserID) {
		return Incident{}, errIncident
	}
	err = s.withActions(ctx, q, p, list)
	return list[0], err
}

// Incidents is the register. Staff who may only report see their own reports.
func (s *Service) Incidents(ctx context.Context, p *auth.Principal, f IncidentFilter) ([]Incident, error) {
	var out []Incident
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		arg := sqlc.DcIncidentsParams{StudentID: f.StudentID, Status: f.Status, Severity: f.Severity,
			Category: f.Category, Q: f.Q}
		if !canSeeIncidents(p) {
			arg.ReportedBy = &p.UserID
		}
		if f.From != nil || f.To != nil {
			loc := s.zone(ctx, q, p.TenantID)
			if f.From != nil {
				from, _ := dayBounds(*f.From, loc)
				arg.FromAt = &from
			}
			if f.To != nil {
				_, to := dayBounds(*f.To, loc)
				arg.ToAt = &to
			}
		}
		var err error
		out, err = s.incidents(ctx, q, p, arg)
		return err
	})
	return out, err
}

// Incident is one incident with its actions.
func (s *Service) Incident(ctx context.Context, p *auth.Principal, id uuid.UUID) (Incident, error) {
	var out Incident
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = s.incident(ctx, q, p, id)
		return err
	})
	return out, err
}

// ReportIncident records an incident; with notify_guardian (manage only) the family is told straight away.
func (s *Service) ReportIncident(ctx context.Context, p *auth.Principal, in incidentRequest, m audit.Meta) (Incident, error) {
	if in.NotifyGuardian && !p.Can(permDiscManage) {
		return Incident{}, errNotifyForbidden
	}
	var out Incident
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		st, err := s.student(ctx, q, p, uuid.MustParse(in.StudentID))
		if err != nil {
			return err
		}
		if st.Status != "active" {
			return errNotActive
		}
		at, err := s.at(in.OccurredAt)
		if err != nil {
			return err
		}
		desc := squeeze(in.Description)
		if desc == "" {
			return fieldErr("description", "required", "Describe what happened.")
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.DcInsertIncident(ctx, sqlc.DcInsertIncidentParams{ID: id, TenantID: p.TenantID, BranchID: st.BranchID,
			StudentID: st.ID, OccurredAt: at, Category: in.Category, Severity: in.Severity, Location: trimPtr(in.Location),
			Description: desc, Witnesses: trimPtr(in.Witnesses), ReportedBy: &p.UserID}); err != nil {
			return err
		}
		if out, err = s.incident(ctx, q, p, id); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, p, "discipline_incident", "welfare.incident.report", id, &st.BranchID, nil, out, m); err != nil {
			return err
		}
		if in.NotifyGuardian {
			if err := s.notifyIncident(ctx, tx, q, p, out); err != nil {
				return err
			}
			out, err = s.incident(ctx, q, p, id)
		}
		return err
	})
	return out, err
}

// open loads an incident that may still be changed.
func (s *Service) open(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Incident, error) {
	in, err := s.incident(ctx, q, p, id)
	if err == nil && in.Status != "open" {
		err = errResolved
	}
	return in, err
}

// UpdateIncident corrects an open incident (the student can't change).
func (s *Service) UpdateIncident(ctx context.Context, p *auth.Principal, id uuid.UUID, in incidentRequest, m audit.Meta) (Incident, error) {
	var out Incident
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.open(ctx, q, p, id)
		if err != nil {
			return err
		}
		if in.StudentID != before.StudentID.String() {
			return fieldErr("student_id", "immutable", "An incident can't be moved to another student; delete it instead.")
		}
		at := before.OccurredAt
		if in.OccurredAt != nil {
			if at, err = s.at(in.OccurredAt); err != nil {
				return err
			}
		}
		desc := squeeze(in.Description)
		if desc == "" {
			return fieldErr("description", "required", "Describe what happened.")
		}
		if err := q.DcUpdateIncident(ctx, sqlc.DcUpdateIncidentParams{TenantID: p.TenantID, ID: id, OccurredAt: at,
			Category: in.Category, Severity: in.Severity, Location: trimPtr(in.Location), Description: desc,
			Witnesses: trimPtr(in.Witnesses)}); err != nil {
			return err
		}
		if out, err = s.incident(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "discipline_incident", "welfare.incident.update", id, &before.BranchID, before, out, m)
	})
	return out, err
}

// AddAction records a step taken (warning, detention, suspension …) on an open incident.
func (s *Service) AddAction(ctx context.Context, p *auth.Principal, id uuid.UUID, in actionRequest, m audit.Meta) (Incident, error) {
	var out Incident
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		inc, err := s.open(ctx, q, p, id)
		if err != nil {
			return err
		}
		from, to, err := actionDates(in.Action, in.StartsOn, in.EndsOn)
		if err != nil {
			return err
		}
		aid := uuid.Must(uuid.NewV7())
		if err := q.DcInsertAction(ctx, sqlc.DcInsertActionParams{ID: aid, TenantID: p.TenantID, IncidentID: id,
			Action: in.Action, Details: trimPtr(in.Details), StartsOn: pgDate(from), EndsOn: pgDate(to),
			TakenBy: &p.UserID}); err != nil {
			return err
		}
		if out, err = s.incident(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "discipline_action", "welfare.incident.action", aid, &inc.BranchID, nil,
			map[string]any{"incident_id": id, "action": in.Action, "starts_on": in.StartsOn, "ends_on": in.EndsOn}, m)
	})
	return out, err
}

// DeleteAction removes an action recorded by mistake (open incidents only).
func (s *Service) DeleteAction(ctx context.Context, p *auth.Principal, actionID uuid.UUID, m audit.Meta) (Incident, error) {
	var out Incident
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		a, err := q.DcAction(ctx, sqlc.DcActionParams{TenantID: p.TenantID, ID: actionID})
		if err != nil {
			if database.IsNoRows(err) {
				return errAction
			}
			return err
		}
		inc, err := s.open(ctx, q, p, a.IncidentID)
		if errors.Is(err, errIncident) {
			return errAction
		}
		if err != nil {
			return err
		}
		if err := q.DcDeleteAction(ctx, sqlc.DcDeleteActionParams{TenantID: p.TenantID, ID: actionID}); err != nil {
			return err
		}
		if out, err = s.incident(ctx, q, p, a.IncidentID); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "discipline_action", "welfare.incident.action_delete", actionID, &inc.BranchID, nil, nil, m)
	})
	return out, err
}

// Resolve closes an incident with a note on how it ended.
func (s *Service) Resolve(ctx context.Context, p *auth.Principal, id uuid.UUID, in resolveRequest, m audit.Meta) (Incident, error) {
	return s.setStatus(ctx, p, id, "resolved", squeeze(in.Resolution), m)
}

// Reopen puts a resolved incident back to open.
func (s *Service) Reopen(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (Incident, error) {
	return s.setStatus(ctx, p, id, "open", "", m)
}

func (s *Service) setStatus(ctx context.Context, p *auth.Principal, id uuid.UUID, status, resolution string, m audit.Meta) (Incident, error) {
	var out Incident
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.incident(ctx, q, p, id)
		if err != nil {
			return err
		}
		arg := sqlc.DcSetStatusParams{TenantID: p.TenantID, ID: id, Status: status}
		switch {
		case status == "resolved" && before.Status == "resolved":
			return errAlreadyResolved
		case status == "open" && before.Status == "open":
			return errNotResolved
		case status == "resolved":
			if resolution == "" {
				return fieldErr("resolution", "required", "Say how the incident was resolved.")
			}
			now := s.clock.Now()
			arg.Resolution, arg.ResolvedAt, arg.ResolvedBy = &resolution, &now, &p.UserID
		}
		if err := q.DcSetStatus(ctx, arg); err != nil {
			return err
		}
		if out, err = s.incident(ctx, q, p, id); err != nil {
			return err
		}
		action := "welfare.incident.resolve"
		if status == "open" {
			action = "welfare.incident.reopen"
		}
		return s.audit(ctx, tx, p, "discipline_incident", action, id, &before.BranchID,
			map[string]any{"status": before.Status}, map[string]any{"status": status, "resolution": resolution}, m)
	})
	return out, err
}

// notifyIncident tells the student's guardians and stamps the incident (the family can then see it).
func (s *Service) notifyIncident(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, in Incident) error {
	if in.GuardianNotifiedAt != nil {
		return errAlreadyNotified
	}
	loc := s.zone(ctx, q, p.TenantID)
	if s.notify != nil {
		if err := s.notify.IncidentReported(ctx, tx, p.TenantID, IncidentNotice{StudentID: in.StudentID,
			IncidentID: in.ID, Date: in.OccurredAt.In(loc).Format("Mon, 2 Jan 2006"),
			Category: IncidentCategories[in.Category], Severity: in.Severity, Summary: summary(in.Description)}); err != nil {
			return err
		}
	}
	now := s.clock.Now()
	return q.DcMarkNotified(ctx, sqlc.DcMarkNotifiedParams{TenantID: p.TenantID, ID: in.ID, NotifiedAt: &now,
		NotifiedBy: &p.UserID})
}

// NotifyGuardians tells the family about an incident (once).
func (s *Service) NotifyGuardians(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (Incident, error) {
	var out Incident
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		in, err := s.incident(ctx, q, p, id)
		if err != nil {
			return err
		}
		if err := s.notifyIncident(ctx, tx, q, p, in); err != nil {
			return err
		}
		if out, err = s.incident(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "discipline_incident", "welfare.incident.notify", id, &in.BranchID, nil, nil, m)
	})
	return out, err
}

// DeleteIncident removes an incident recorded by mistake, unless the family has been told.
func (s *Service) DeleteIncident(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		in, err := s.incident(ctx, q, p, id)
		if err != nil {
			return err
		}
		if in.GuardianNotifiedAt != nil {
			return errNotifiedDelete
		}
		if err := q.DcDeleteIncident(ctx, sqlc.DcDeleteIncidentParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "discipline_incident", "welfare.incident.delete", id, &in.BranchID, in, nil, m)
	})
}

// ── Behaviour points ──

// Award gives the same points to one student or a group (e.g. a whole section).
func (s *Service) Award(ctx context.Context, p *auth.Principal, in pointsRequest, m audit.Meta) (AwardResult, error) {
	ids := uniqueIDs(in.StudentIDs)
	out := AwardResult{Students: len(ids), Points: in.Points}
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		reason := squeeze(in.Reason)
		if reason == "" {
			return fieldErr("reason", "required", "Say what the points are for.")
		}
		loc := s.zone(ctx, q, p.TenantID)
		day := s.today(loc)
		if in.AwardedOn != nil && *in.AwardedOn != "" {
			d, _ := time.Parse(time.DateOnly, *in.AwardedOn)
			if d.After(day) {
				return errFutureDate
			}
			day = d
		}
		for _, id := range ids {
			st, err := s.student(ctx, q, p, id)
			if err != nil {
				return err
			}
			if st.Status != "active" {
				return errNotActive
			}
			if err := q.DcInsertPoints(ctx, sqlc.DcInsertPointsParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID,
				BranchID: st.BranchID, StudentID: st.ID, Points: in.Points, Reason: reason,
				AwardedOn: pgtype.Date{Time: day, Valid: true}, AwardedBy: &p.UserID}); err != nil {
				return err
			}
		}
		return s.audit(ctx, tx, p, "behaviour_points", "welfare.points.award", ids[0], nil, nil,
			map[string]any{"student_ids": ids, "points": in.Points, "reason": reason, "awarded_on": day.Format(time.DateOnly)}, m)
	})
	return out, err
}

func (s *Service) pointsOf(p *auth.Principal, rows []sqlc.DcPointsRow) []PointsEntry {
	out := make([]PointsEntry, 0, len(rows))
	now := s.clock.Now()
	for _, r := range rows {
		mine := r.AwardedBy != nil && *r.AwardedBy == p.UserID && now.Sub(r.CreatedAt) < pointsUndoWindow
		out = append(out, PointsEntry{ID: r.ID, StudentID: r.StudentID, StudentName: r.StudentName,
			AdmissionNo: r.AdmissionNo, Points: r.Points, Reason: r.Reason, AwardedOn: Date{r.AwardedOn.Time},
			AwardedByName: r.AwardedByName, CanRemove: mine || p.Can(permDiscManage), CreatedAt: r.CreatedAt})
	}
	return out
}

// Points is the points log for a student, class or section and a date range.
func (s *Service) Points(ctx context.Context, p *auth.Principal, f PointsFilter) ([]PointsEntry, error) {
	var out []PointsEntry
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.DcPoints(ctx, sqlc.DcPointsParams{TenantID: p.TenantID, BranchIds: p.BranchIDs,
			StudentID: f.StudentID, ClassID: f.ClassID, SectionID: f.SectionID, FromOn: pgDate(f.From), ToOn: pgDate(f.To)})
		out = s.pointsOf(p, rows)
		return err
	})
	return out, err
}

// Board totals points per student of a class or section.
func (s *Service) Board(ctx context.Context, p *auth.Principal, f PointsFilter) ([]BoardRow, error) {
	if f.ClassID == nil && f.SectionID == nil {
		return nil, errBoardScope
	}
	out := []BoardRow{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.DcBoard(ctx, sqlc.DcBoardParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, ClassID: f.ClassID,
			SectionID: f.SectionID, FromOn: pgDate(f.From), ToOn: pgDate(f.To)})
		for _, r := range rows {
			out = append(out, BoardRow{StudentID: r.StudentID, Name: r.FullName, AdmissionNo: r.AdmissionNo,
				ClassName: r.ClassName, SectionName: r.SectionName,
				Totals: Totals{Merits: r.Merits, Demerits: r.Demerits, Net: r.Net}})
		}
		return err
	})
	return out, err
}

// RemovePoints takes points back: the giver within a day, or anyone who manages discipline.
func (s *Service) RemovePoints(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		e, err := q.DcPointsEntry(ctx, sqlc.DcPointsEntryParams{TenantID: p.TenantID, ID: id})
		if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(e.BranchID) {
			return errPoints
		}
		if err != nil {
			return err
		}
		mine := e.AwardedBy != nil && *e.AwardedBy == p.UserID && s.clock.Now().Sub(e.CreatedAt) < pointsUndoWindow
		if !mine && !p.Can(permDiscManage) {
			return errPointsLocked
		}
		if err := q.DcDeletePoints(ctx, sqlc.DcDeletePointsParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "behaviour_points", "welfare.points.remove", id, &e.BranchID,
			map[string]any{"student_id": e.StudentID, "points": e.Points}, nil, m)
	})
}

func (s *Service) behaviour(ctx context.Context, q *sqlc.Queries, p *auth.Principal, st sqlc.WfStudentRow,
	pointsSince *time.Time, incidents bool, notifiedOnly bool) (Behaviour, error) {
	out := Behaviour{Student: cardOf(st), Points: []PointsEntry{}, Incidents: []Incident{}}
	t, err := q.DcTotals(ctx, sqlc.DcTotalsParams{TenantID: p.TenantID, StudentID: st.ID})
	if err != nil {
		return out, err
	}
	out.Totals = Totals{Merits: t.Merits, Demerits: t.Demerits, Net: t.Net}
	rows, err := q.DcPoints(ctx, sqlc.DcPointsParams{TenantID: p.TenantID, StudentID: &st.ID, FromOn: pgDate(pointsSince)})
	if err != nil {
		return out, err
	}
	if len(rows) > 50 {
		rows = rows[:50]
	}
	out.Points = s.pointsOf(p, rows)
	if !incidents {
		return out, nil
	}
	rowsI, err := q.DcIncidents(ctx, sqlc.DcIncidentsParams{TenantID: p.TenantID, StudentID: &st.ID, NotifiedOnly: notifiedOnly})
	if err != nil {
		return out, err
	}
	for _, r := range rowsI {
		out.Incidents = append(out.Incidents, incidentOf(r))
	}
	return out, s.withActions(ctx, q, p, out.Incidents)
}

// StudentBehaviour is a student's points and (for those who may see them) incidents.
func (s *Service) StudentBehaviour(ctx context.Context, p *auth.Principal, studentID uuid.UUID) (Behaviour, error) {
	var out Behaviour
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		st, err := s.student(ctx, q, p, studentID)
		if err != nil {
			return err
		}
		out, err = s.behaviour(ctx, q, p, st, nil, canSeeIncidents(p), false)
		return err
	})
	return out, err
}

// MyBehaviour is a child's record for their guardian: points from the last 90 days (totals cover all) and the
// incidents the school has told them about, without witnesses or staff names.
func (s *Service) MyBehaviour(ctx context.Context, p *auth.Principal, studentID uuid.UUID) (Behaviour, error) {
	var out Behaviour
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
		since := s.today(s.zone(ctx, q, p.TenantID)).AddDate(0, 0, -familyPointsDays)
		if out, err = s.behaviour(ctx, q, p, st, &since, true, true); err != nil {
			return err
		}
		out.Student.MedicalNotes = ""
		for i := range out.Points {
			out.Points[i].AwardedByName, out.Points[i].CanRemove = "", false
		}
		for i := range out.Incidents {
			in := &out.Incidents[i]
			in.Witnesses, in.ReportedByName = "", ""
			for j := range in.Actions {
				in.Actions[j].TakenByName = ""
			}
		}
		return nil
	})
	return out, err
}
