package approvals

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/approval"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/clock"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/rbac"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Notice is an approval notification for a staff login.
type Notice struct {
	UserID                            uuid.UUID
	Name, Email, Ref, Link            string
	Title, TypeLabel, Step, Requester string
	Outcome, Note                     string
	Escalated                         bool
}

// Notifier tells approvers that something waits for them and requesters how it ended (in-app + email).
type Notifier interface {
	ApprovalPending(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, ns []Notice) error
	ApprovalDecided(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, ns []Notice) error
}

// Service runs approval workflows (H1, D104).
type Service struct {
	db        *pgxpool.Pool
	clock     clock.Clock
	notify    Notifier
	finishers map[string]approval.Finisher
}

// Register sets the module that completes requests of a type when they are decided from the inbox.
func (s *Service) Register(typ string, f approval.Finisher) { s.finishers[typ] = f }

func (s *Service) tx(ctx context.Context, p *auth.Principal, fn func(context.Context, pgx.Tx, *sqlc.Queries) error) error {
	return database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		return fn(ctx, tx, sqlc.New(tx))
	})
}

func (s *Service) audit(ctx context.Context, tx pgx.Tx, p *auth.Principal, action, entity string, id uuid.UUID,
	before, after any, m audit.Meta) error {
	return audit.Write(ctx, tx, audit.Entry{TenantID: p.TenantID, ActorID: &p.UserID, Action: action, EntityType: entity,
		EntityID: &id, Before: before, After: after}, m)
}

// today is the school's calendar date (UTC midnight).
func (s *Service) today(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) time.Time {
	loc := time.UTC
	if tz, err := q.ApTenantZone(ctx, tenantID); err == nil {
		if l, err := time.LoadLocation(tz); err == nil {
			loc = l
		}
	}
	n := s.clock.Now().In(loc)
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
}

// ── Workflows ───────────────────────────────────────────────────────────────

func (s *Service) labels(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, steps [][]Step) (map[uuid.UUID]string, map[uuid.UUID]string, error) {
	roles := map[uuid.UUID]string{}
	rs, err := q.ApRoleNames(ctx, tenantID)
	if err != nil {
		return nil, nil, err
	}
	for _, r := range rs {
		roles[r.ID] = r.Name
	}
	var ids []uuid.UUID
	for _, ss := range steps {
		for _, st := range ss {
			if st.UserID != nil {
				ids = append(ids, *st.UserID)
			}
		}
	}
	people := map[uuid.UUID]string{}
	if len(ids) > 0 {
		us, err := q.ApUserNames(ctx, ids)
		if err != nil {
			return nil, nil, err
		}
		for _, u := range us {
			people[u.ID] = u.FullName
		}
	}
	return roles, people, nil
}

func stepLabel(st Step, roles, people map[uuid.UUID]string) string {
	switch st.Approver {
	case ApproverRole:
		if st.RoleID != nil && roles[*st.RoleID] != "" {
			return roles[*st.RoleID]
		}
		return "A role that no longer exists"
	case ApproverManager:
		return "Reporting manager"
	default:
		if st.UserID != nil && people[*st.UserID] != "" {
			return people[*st.UserID]
		}
		return "A person who has left"
	}
}

func workflowOut(w sqlc.ApprovalWorkflow, roles, people map[uuid.UUID]string) Workflow {
	out := Workflow{ID: w.ID, RequestType: w.RequestType, Name: w.Name, Position: w.Position, IsActive: w.IsActive,
		EscalateAfterDays: w.EscalateAfterDays, EscalateRoleID: w.EscalateRoleID, UpdatedAt: w.UpdatedAt, Steps: []StepOut{}}
	_ = json.Unmarshal(w.Conditions, &out.Conditions)
	for _, st := range stepsOf(w.Steps) {
		out.Steps = append(out.Steps, StepOut{Step: st, Label: stepLabel(st, roles, people)})
	}
	if w.EscalateRoleID != nil {
		out.EscalateRoleName = roles[*w.EscalateRoleID]
	} else if w.EscalateAfterDays != nil {
		out.EscalateRoleName = "Owner"
	}
	return out
}

// Workflows lists the school's workflows by type and order.
func (s *Service) Workflows(ctx context.Context, p *auth.Principal) ([]Workflow, error) {
	out := []Workflow{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.ApWorkflows(ctx, p.TenantID)
		if err != nil {
			return err
		}
		all := make([][]Step, len(rows))
		for i, w := range rows {
			all[i] = stepsOf(w.Steps)
		}
		roles, people, err := s.labels(ctx, q, p.TenantID, all)
		if err != nil {
			return err
		}
		for _, w := range rows {
			out = append(out, workflowOut(w, roles, people))
		}
		return nil
	})
	return out, err
}

// SetupInfo is what the workflow form needs.
func (s *Service) SetupInfo(ctx context.Context, p *auth.Principal) (Setup, error) {
	out := Setup{Types: []TypeInfo{}, Roles: []Person{}, Staff: []Person{}}
	for _, t := range approval.Types {
		out.Types = append(out.Types, TypeInfo{Type: t, Label: TypeLabels[t], HasAmount: slices.Contains(amountTypes, t),
			HasDays: slices.Contains(daysTypes, t)})
	}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rs, err := q.ApRoleNames(ctx, p.TenantID)
		if err != nil {
			return err
		}
		for _, r := range rs {
			out.Roles = append(out.Roles, Person{r.ID, r.Name})
		}
		out.Roles = slices.DeleteFunc(out.Roles, func(x Person) bool { return x.Name == "Parent" || x.Name == "Student" })
		us, err := q.ApStaffUsers(ctx, p.TenantID)
		for _, u := range us {
			out.Staff = append(out.Staff, Person{u.ID, u.FullName})
		}
		return err
	})
	return out, err
}

// checkRefs makes sure roles and people in a workflow exist in the school.
func checkRefs(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, in WorkflowInput) error {
	for i, st := range in.Steps {
		f := "steps." + strconv.Itoa(i)
		if st.RoleID != nil {
			ok, err := q.ApRoleExists(ctx, sqlc.ApRoleExistsParams{TenantID: tenantID, ID: *st.RoleID})
			if err != nil {
				return err
			}
			if !ok {
				return fieldErr(f+".role_id", "exists", "That role doesn't exist.")
			}
		}
		if st.UserID != nil {
			_, err := q.ApActiveUser(ctx, sqlc.ApActiveUserParams{TenantID: tenantID, UserID: *st.UserID})
			if database.IsNoRows(err) {
				return fieldErr(f+".user_id", "exists", "Pick an active staff member.")
			}
			if err != nil {
				return err
			}
		}
	}
	if in.EscalateRoleID != nil {
		ok, err := q.ApRoleExists(ctx, sqlc.ApRoleExistsParams{TenantID: tenantID, ID: *in.EscalateRoleID})
		if err != nil {
			return err
		}
		if !ok {
			return fieldErr("escalate_role_id", "exists", "That role doesn't exist.")
		}
	}
	return nil
}

// SaveWorkflow creates (id nil) or replaces a workflow. Requests already under way keep the steps they started with.
func (s *Service) SaveWorkflow(ctx context.Context, p *auth.Principal, id *uuid.UUID, in WorkflowInput, m audit.Meta) (Workflow, error) {
	if err := validateWorkflow(&in); err != nil {
		return Workflow{}, err
	}
	conds, _ := json.Marshal(in.Conditions)
	steps, _ := json.Marshal(in.Steps)
	active := in.IsActive == nil || *in.IsActive
	var pos int32
	if in.Position != nil {
		pos = *in.Position
	}
	var out Workflow
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		if err := checkRefs(ctx, q, p.TenantID, in); err != nil {
			return err
		}
		var before any
		wid := uuid.Must(uuid.NewV7())
		if id == nil {
			n, err := q.ApWorkflowCount(ctx, p.TenantID)
			if err != nil {
				return err
			}
			if n >= maxWorkflows {
				return errTooMany
			}
			if err := q.ApInsertWorkflow(ctx, sqlc.ApInsertWorkflowParams{ID: wid, TenantID: p.TenantID,
				RequestType: in.RequestType, Name: in.Name, Position: pos, IsActive: active, Conditions: conds, Steps: steps,
				EscalateAfterDays: in.EscalateAfterDays, EscalateRoleID: in.EscalateRoleID, CreatedBy: &p.UserID}); err != nil {
				return err
			}
		} else {
			wid = *id
			cur, err := q.ApWorkflow(ctx, sqlc.ApWorkflowParams{TenantID: p.TenantID, ID: wid})
			if database.IsNoRows(err) {
				return errWorkflow
			}
			if err != nil {
				return err
			}
			before = map[string]any{"name": cur.Name, "type": cur.RequestType, "steps": json.RawMessage(cur.Steps),
				"conditions": json.RawMessage(cur.Conditions), "active": cur.IsActive}
			if in.Position == nil {
				pos = cur.Position
			}
			if err := q.ApUpdateWorkflow(ctx, sqlc.ApUpdateWorkflowParams{RequestType: in.RequestType, Name: in.Name,
				Position: pos, IsActive: active, Conditions: conds, Steps: steps, EscalateAfterDays: in.EscalateAfterDays,
				EscalateRoleID: in.EscalateRoleID, UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: wid}); err != nil {
				return err
			}
		}
		w, err := q.ApWorkflow(ctx, sqlc.ApWorkflowParams{TenantID: p.TenantID, ID: wid})
		if err != nil {
			return err
		}
		roles, people, err := s.labels(ctx, q, p.TenantID, [][]Step{stepsOf(w.Steps)})
		if err != nil {
			return err
		}
		out = workflowOut(w, roles, people)
		action := "approvals.workflow.update"
		if id == nil {
			action = "approvals.workflow.create"
		}
		return s.audit(ctx, tx, p, action, "approval_workflow", wid, before, out, m)
	})
	return out, err
}

// DeleteWorkflow removes a workflow; requests under way finish with the steps they started with.
func (s *Service) DeleteWorkflow(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		cur, err := q.ApWorkflow(ctx, sqlc.ApWorkflowParams{TenantID: p.TenantID, ID: id})
		if database.IsNoRows(err) {
			return errWorkflow
		}
		if err != nil {
			return err
		}
		if _, err := q.ApDeleteWorkflow(ctx, sqlc.ApDeleteWorkflowParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "approvals.workflow.delete", "approval_workflow", id,
			map[string]any{"name": cur.Name, "type": cur.RequestType}, nil, m)
	})
}

// ── Requests ────────────────────────────────────────────────────────────────

type reqRow struct {
	sqlc.ApprovalRequest
	RequesterName, BranchName string
}

func rowOf(r sqlc.ApListRow) reqRow {
	return reqRow{sqlc.ApprovalRequest{ID: r.ID, TenantID: r.TenantID, RequestType: r.RequestType, SubjectID: r.SubjectID,
		BranchID: r.BranchID, WorkflowID: r.WorkflowID, WorkflowName: r.WorkflowName, Title: r.Title,
		AmountMinor: r.AmountMinor, DaysHalves: r.DaysHalves, DepartmentID: r.DepartmentID, RequestedBy: r.RequestedBy,
		RequesterEmployeeID: r.RequesterEmployeeID, Link: r.Link, ApprovePerm: r.ApprovePerm, Steps: r.Steps,
		EscalateAfterDays: r.EscalateAfterDays, EscalateRoleID: r.EscalateRoleID, CurrentStep: r.CurrentStep,
		StepStartedAt: r.StepStartedAt, EscalatedAt: r.EscalatedAt, Status: r.Status, DecidedAt: r.DecidedAt,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}, r.RequesterName, r.BranchName}
}

// views builds request views. full resolves every waiting step's approvers (one request's page); otherwise only
// the current step's (lists).
func (s *Service) views(ctx context.Context, q *sqlc.Queries, p *auth.Principal, rows []reqRow, full bool) ([]Request, error) {
	out := make([]Request, 0, len(rows))
	if len(rows) == 0 {
		return out, nil
	}
	ids := make([]uuid.UUID, len(rows))
	all := make([][]Step, len(rows))
	for i, r := range rows {
		ids[i], all[i] = r.ID, stepsOf(r.Steps)
	}
	acts, err := q.ApActions(ctx, sqlc.ApActionsParams{TenantID: p.TenantID, RequestIds: ids})
	if err != nil {
		return nil, err
	}
	byReq := map[uuid.UUID][]sqlc.ApActionsRow{}
	for _, a := range acts {
		byReq[a.RequestID] = append(byReq[a.RequestID], a)
	}
	roles, people, err := s.labels(ctx, q, p.TenantID, all)
	if err != nil {
		return nil, err
	}
	now := s.clock.Now()
	res := s.resolverFor(ctx, q, p.TenantID)
	for i, r := range rows {
		steps := all[i]
		v := Request{ID: r.ID, RequestType: r.RequestType, TypeLabel: TypeLabels[r.RequestType], SubjectID: r.SubjectID,
			Title: r.Title, BranchID: r.BranchID, BranchName: r.BranchName, WorkflowName: r.WorkflowName,
			AmountMinor: r.AmountMinor, RequestedBy: r.RequestedBy, RequesterName: r.RequesterName, Link: r.Link,
			Status: r.Status, CurrentStep: int(r.CurrentStep), StepCount: len(steps), Steps: []StepView{},
			WaitingSince: r.StepStartedAt, CreatedAt: r.CreatedAt, DecidedAt: r.DecidedAt,
			Mine: r.RequestedBy != nil && *r.RequestedBy == p.UserID}
		if r.DaysHalves != nil {
			d := float64(*r.DaysHalves) / 2
			v.Days = &d
		}
		if r.Status == "pending" {
			v.EscalatesAt = escalatesAt(r.StepStartedAt, r.EscalateAfterDays)
			v.Escalated = escalated(r.ApprovalRequest, now)
			a, _, err := res.check(ctx, r.ApprovalRequest, p.UserID, now)
			if err != nil {
				return nil, err
			}
			v.CanAct, v.ActVia = a.ok, a.via
		}
		decided := map[int]sqlc.ApActionsRow{}
		for _, a := range byReq[r.ID] {
			decided[int(a.Step)] = a
		}
		for j, st := range steps {
			sv := StepView{Index: j, Label: stepLabel(st, roles, people), Approvers: []Person{}, Status: "waiting"}
			if a, ok := decided[j]; ok {
				sv.ActedBy, sv.OnBehalf, sv.Via, sv.Note = a.ActorName, a.BehalfName, a.Via, a.Note
				t := a.CreatedAt
				sv.ActedAt = &t
				switch a.Action {
				case "approve":
					sv.Status = "done"
				case "reject":
					sv.Status = "rejected"
				default:
					sv.Status = "withdrawn"
				}
			} else if r.Status == "pending" && j == int(r.CurrentStep) {
				sv.Status = "current"
			}
			if r.Status == "pending" && (sv.Status == "current" || full && sv.Status == "waiting") {
				us, err := res.approvers(ctx, r.ApprovalRequest, st)
				if err != nil {
					return nil, err
				}
				for _, u := range us {
					sv.Approvers = append(sv.Approvers, Person{u.ID, u.Name})
				}
			}
			v.Steps = append(v.Steps, sv)
		}
		out = append(out, v)
	}
	return out, nil
}

// Inbox is what waits for the caller to decide, plus the caller's own requests still waiting.
func (s *Service) Inbox(ctx context.Context, p *auth.Principal) (Inbox, error) {
	out := Inbox{Waiting: []Request{}, Mine: []Request{}}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.ApPending(ctx, p.TenantID)
		if err != nil {
			return err
		}
		rs := make([]reqRow, len(rows))
		for i, r := range rows {
			rs[i] = rowOf(sqlc.ApListRow(r))
		}
		vs, err := s.views(ctx, q, p, rs, false)
		if err != nil {
			return err
		}
		for _, v := range vs {
			if v.CanAct {
				out.Waiting = append(out.Waiting, v)
			}
			if v.Mine {
				out.Mine = append(out.Mine, v)
			}
		}
		return nil
	})
	return out, err
}

// RequestFilter narrows the request list.
type RequestFilter struct {
	Status, Type string
	Mine         bool
}

// Requests lists requests: all of them for workflow managers (in their branches), else the caller's own.
func (s *Service) Requests(ctx context.Context, p *auth.Principal, f RequestFilter) ([]Request, error) {
	arg := sqlc.ApListParams{TenantID: p.TenantID}
	if f.Status != "" {
		arg.Status = &f.Status
	}
	if f.Type != "" {
		arg.RequestType = &f.Type
	}
	if f.Mine || !p.Can(permManage) {
		arg.RequestedBy = &p.UserID
	}
	if len(p.BranchIDs) > 0 {
		arg.BranchIds = p.BranchIDs
	}
	var out []Request
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.ApList(ctx, arg)
		if err != nil {
			return err
		}
		rs := make([]reqRow, len(rows))
		for i, r := range rows {
			rs[i] = rowOf(r)
		}
		out, err = s.views(ctx, q, p, rs, false)
		return err
	})
	return out, err
}

// mayView: workflow managers, the requester, anyone who acted or may act now, and whoever holds the module's
// approve permission in the branch.
func (s *Service) mayView(ctx context.Context, q *sqlc.Queries, p *auth.Principal, r reqRow, v Request) bool {
	if p.Can(permManage) && (r.BranchID == nil || p.CanAccessBranch(*r.BranchID)) || v.Mine || v.CanAct {
		return true
	}
	if r.ApprovePerm != "" && p.Can(rbac.Permission(r.ApprovePerm)) && (r.BranchID == nil || p.CanAccessBranch(*r.BranchID)) {
		return true
	}
	acts, err := q.ApActions(ctx, sqlc.ApActionsParams{TenantID: p.TenantID, RequestIds: []uuid.UUID{r.ID}})
	return err == nil && slices.ContainsFunc(acts, func(a sqlc.ApActionsRow) bool {
		return a.ActorID != nil && *a.ActorID == p.UserID
	})
}

// GetRequest returns one request with every step's approvers.
func (s *Service) GetRequest(ctx context.Context, p *auth.Principal, id uuid.UUID) (Request, error) {
	var out Request
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		row, err := q.ApRequestRow(ctx, sqlc.ApRequestRowParams{TenantID: p.TenantID, ID: id})
		if database.IsNoRows(err) {
			return errRequest
		}
		if err != nil {
			return err
		}
		r := rowOf(sqlc.ApListRow(row))
		vs, err := s.views(ctx, q, p, []reqRow{r}, true)
		if err != nil {
			return err
		}
		if !s.mayView(ctx, q, p, r, vs[0]) {
			return errRequest
		}
		out = vs[0]
		return nil
	})
	return out, err
}

// Progress returns the latest approval of a subject (nil when it never went through a workflow).
func (s *Service) Progress(ctx context.Context, p *auth.Principal, typ string, subjectID uuid.UUID) (*Request, error) {
	var out *Request
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		latest, err := q.ApLatestOfSubject(ctx, sqlc.ApLatestOfSubjectParams{TenantID: p.TenantID, RequestType: typ, SubjectID: subjectID})
		if database.IsNoRows(err) {
			return nil
		}
		if err != nil {
			return err
		}
		row, err := q.ApRequestRow(ctx, sqlc.ApRequestRowParams{TenantID: p.TenantID, ID: latest.ID})
		if err != nil {
			return err
		}
		r := rowOf(sqlc.ApListRow(row))
		vs, err := s.views(ctx, q, p, []reqRow{r}, true)
		if err != nil {
			return err
		}
		if s.mayView(ctx, q, p, r, vs[0]) {
			out = &vs[0]
		}
		return nil
	})
	return out, err
}

// Act approves or rejects the current step from the inbox. When that decides the request, the owning module
// completes it in the same transaction (an error there, e.g. not enough leave left, undoes the decision).
func (s *Service) Act(ctx context.Context, p *auth.Principal, id uuid.UUID, approve bool, in DecisionInput, m audit.Meta) (Request, error) {
	note := strings.TrimSpace(in.Note)
	if !approve && note == "" {
		return Request{}, fieldErr("note", "required", "Say why it is rejected.")
	}
	var out Request
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		req, err := q.ApLockRequest(ctx, sqlc.ApLockRequestParams{TenantID: p.TenantID, ID: id})
		if database.IsNoRows(err) {
			return errRequest
		}
		if err != nil {
			return err
		}
		f := s.finishers[req.RequestType]
		if f == nil {
			return errNoFinisher
		}
		final, err := s.decide(ctx, tx, q, p, req, approve, note)
		if err != nil {
			return err
		}
		if final {
			if err := f.FinishApproval(ctx, tx, p, req.RequestType, req.SubjectID, approve, note); err != nil {
				return err
			}
		}
		row, err := q.ApRequestRow(ctx, sqlc.ApRequestRowParams{TenantID: p.TenantID, ID: id})
		if err != nil {
			return err
		}
		vs, err := s.views(ctx, q, p, []reqRow{rowOf(sqlc.ApListRow(row))}, true)
		if err != nil {
			return err
		}
		out = vs[0]
		return nil
	})
	return out, err
}

// ── Delegations ─────────────────────────────────────────────────────────────

func delegationOut(d sqlc.ApDelegationsRow, today time.Time) Delegation {
	return Delegation{ID: d.ID, UserID: d.UserID, UserName: d.UserName, DelegateID: d.DelegateID, DelegateName: d.DelegateName,
		StartsOn: d.StartsOn.Time.Format(time.DateOnly), EndsOn: d.EndsOn.Time.Format(time.DateOnly), Note: d.Note,
		Active: !today.Before(d.StartsOn.Time) && !today.After(d.EndsOn.Time)}
}

// Delegations lists current and future delegations: the caller's (given or received), or everyone's for managers.
func (s *Service) Delegations(ctx context.Context, p *auth.Principal, all bool) ([]Delegation, error) {
	out := []Delegation{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		today := s.today(ctx, q, p.TenantID)
		arg := sqlc.ApDelegationsParams{TenantID: p.TenantID, FromDate: pgtype.Date{Time: today, Valid: true}}
		if !all || !p.Can(permManage) {
			arg.UserID = &p.UserID
		}
		rows, err := q.ApDelegations(ctx, arg)
		for _, d := range rows {
			out = append(out, delegationOut(d, today))
		}
		return err
	})
	return out, err
}

// AddDelegation hands the caller's (or, for managers, someone's) approvals to a colleague for a date range.
func (s *Service) AddDelegation(ctx context.Context, p *auth.Principal, in DelegationInput, m audit.Meta) (Delegation, error) {
	from, err1 := time.Parse(time.DateOnly, in.StartsOn)
	to, err2 := time.Parse(time.DateOnly, in.EndsOn)
	switch {
	case err1 != nil:
		return Delegation{}, fieldErr("starts_on", "date", "Pick the first day.")
	case err2 != nil:
		return Delegation{}, fieldErr("ends_on", "date", "Pick the last day.")
	case to.Before(from):
		return Delegation{}, fieldErr("ends_on", "gte", "The last day can't be before the first.")
	case to.Sub(from) > 180*24*time.Hour:
		return Delegation{}, fieldErr("ends_on", "max", "Delegate for up to 180 days at a time.")
	case len([]rune(in.Note)) > 200:
		return Delegation{}, fieldErr("note", "max", "Keep the note under 200 characters.")
	}
	who := p.UserID
	if in.UserID != nil && *in.UserID != p.UserID {
		if !p.Can(permManage) {
			return Delegation{}, apperr.Forbidden()
		}
		who = *in.UserID
	}
	if in.DelegateID == who {
		return Delegation{}, fieldErr("delegate_id", "different", "Pick someone else to approve while away.")
	}
	var out Delegation
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		today := s.today(ctx, q, p.TenantID)
		if to.Before(today) {
			return fieldErr("ends_on", "future", "The last day has passed.")
		}
		if _, err := q.ApActiveUser(ctx, sqlc.ApActiveUserParams{TenantID: p.TenantID, UserID: in.DelegateID}); database.IsNoRows(err) {
			return fieldErr("delegate_id", "exists", "Pick an active staff member.")
		} else if err != nil {
			return err
		}
		if _, err := q.ApActiveUser(ctx, sqlc.ApActiveUserParams{TenantID: p.TenantID, UserID: who}); database.IsNoRows(err) {
			return fieldErr("user_id", "exists", "Pick an active staff member.")
		} else if err != nil {
			return err
		}
		f, t := pgtype.Date{Time: from, Valid: true}, pgtype.Date{Time: to, Valid: true}
		overlap, err := q.ApOverlappingDelegation(ctx, sqlc.ApOverlappingDelegationParams{TenantID: p.TenantID, UserID: who,
			StartsOn: f, EndsOn: t})
		if err != nil {
			return err
		}
		if overlap {
			return errOverlap
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.ApInsertDelegation(ctx, sqlc.ApInsertDelegationParams{ID: id, TenantID: p.TenantID, UserID: who,
			DelegateID: in.DelegateID, StartsOn: f, EndsOn: t, Note: strings.TrimSpace(in.Note), CreatedBy: &p.UserID}); err != nil {
			return err
		}
		rows, err := q.ApDelegations(ctx, sqlc.ApDelegationsParams{TenantID: p.TenantID, FromDate: f, UserID: &who})
		if err != nil {
			return err
		}
		for _, d := range rows {
			if d.ID == id {
				out = delegationOut(d, today)
			}
		}
		return s.audit(ctx, tx, p, "approvals.delegation.create", "approval_delegation", id, nil, out, m)
	})
	return out, err
}

// DeleteDelegation ends a delegation (its owner, the delegate or a manager).
func (s *Service) DeleteDelegation(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		d, err := q.ApDelegation(ctx, sqlc.ApDelegationParams{TenantID: p.TenantID, ID: id})
		if database.IsNoRows(err) {
			return errDelegation
		}
		if err != nil {
			return err
		}
		if d.UserID != p.UserID && d.DelegateID != p.UserID && !p.Can(permManage) {
			return errDelegation
		}
		if _, err := q.ApDeleteDelegation(ctx, sqlc.ApDeleteDelegationParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "approvals.delegation.delete", "approval_delegation", id,
			map[string]any{"user_id": d.UserID, "delegate_id": d.DelegateID}, nil, m)
	})
}

// ── Escalation ──────────────────────────────────────────────────────────────

type escalateArgs struct{}

func (escalateArgs) Kind() string { return "approvals.escalate" }

type escalateWorker struct {
	river.WorkerDefaults[escalateArgs]
	svc *Service
}

func (w *escalateWorker) Work(ctx context.Context, _ *river.Job[escalateArgs]) error {
	_, err := w.svc.Escalate(ctx)
	return err
}

const escalateEvery = time.Hour

// Escalate tells the escalation role about steps that waited past their workflow's days (once per step).
func (s *Service) Escalate(ctx context.Context) (int, error) {
	tenants, err := sqlc.New(s.db).ApLiveTenants(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	now := s.clock.Now()
	for _, t := range tenants {
		err := database.WithTenantTx(ctx, s.db, t.ID, func(ctx context.Context, tx pgx.Tx) error {
			q := sqlc.New(tx)
			rows, err := q.ApPending(ctx, t.ID)
			if err != nil {
				return err
			}
			for _, r := range rows {
				req := rowOf(sqlc.ApListRow(r)).ApprovalRequest
				if req.EscalatedAt != nil || !escalated(req, now) {
					continue
				}
				if err := q.ApMarkEscalated(ctx, sqlc.ApMarkEscalatedParams{Now: &now, TenantID: t.ID, ID: req.ID}); err != nil {
					return err
				}
				if err := s.notifyStep(ctx, tx, q, t.ID, req, true); err != nil {
					return err
				}
				n++
			}
			return nil
		})
		if err != nil {
			return n, err
		}
	}
	return n, nil
}
