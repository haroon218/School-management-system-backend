package approvals

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/haroon218/school-management-system-backend/internal/core/approval"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// The Gate side of the service: modules call these inside their own transaction (D104).
var _ approval.Gate = (*Service)(nil)

type user struct {
	ID          uuid.UUID
	Name, Email string
}

type userRow = struct {
	ID       uuid.UUID `json:"id"`
	FullName string    `json:"full_name"`
	Email    string    `json:"email"`
}

func usersOf[T ~userRow](rows []T) []user {
	out := make([]user, len(rows))
	for i, r := range rows {
		u := userRow(r)
		out[i] = user{ID: u.ID, Name: u.FullName, Email: u.Email}
	}
	return out
}

func without(us []user, id *uuid.UUID) []user {
	if id == nil {
		return us
	}
	return slices.DeleteFunc(slices.Clone(us), func(u user) bool { return u.ID == *id })
}

func hasUser(us []user, id uuid.UUID) bool {
	return slices.ContainsFunc(us, func(u user) bool { return u.ID == id })
}

// resolver finds approvers, caching lookups for the length of one call.
type resolver struct {
	q        *sqlc.Queries
	tenantID uuid.UUID
	cache    map[string][]user
	dels     []sqlc.ApActiveDelegationsRow
	loaded   bool
	today    time.Time
}

func newResolver(q *sqlc.Queries, tenantID uuid.UUID, today time.Time) *resolver {
	return &resolver{q: q, tenantID: tenantID, cache: map[string][]user{}, today: today}
}

func (r *resolver) memo(ctx context.Context, key string, fn func() ([]user, error)) ([]user, error) {
	if us, ok := r.cache[key]; ok {
		return us, nil
	}
	us, err := fn()
	if err != nil {
		return nil, err
	}
	r.cache[key] = us
	return us, nil
}

func idKey(id *uuid.UUID) string {
	if id == nil {
		return "-"
	}
	return id.String()
}

func (r *resolver) role(ctx context.Context, roleID uuid.UUID, branch *uuid.UUID) ([]user, error) {
	return r.memo(ctx, "role:"+roleID.String()+":"+idKey(branch), func() ([]user, error) {
		rows, err := r.q.ApRoleUsers(ctx, sqlc.ApRoleUsersParams{TenantID: r.tenantID, RoleID: roleID, BranchID: branch})
		return usersOf(rows), err
	})
}

func (r *resolver) perm(ctx context.Context, perm string, branch *uuid.UUID) ([]user, error) {
	return r.memo(ctx, "perm:"+perm+":"+idKey(branch), func() ([]user, error) {
		rows, err := r.q.ApPermUsers(ctx, sqlc.ApPermUsersParams{TenantID: r.tenantID, Perm: perm, BranchID: branch})
		return usersOf(rows), err
	})
}

func (r *resolver) owners(ctx context.Context) ([]user, error) {
	return r.memo(ctx, "owners", func() ([]user, error) {
		rows, err := r.q.ApOwners(ctx, r.tenantID)
		return usersOf(rows), err
	})
}

func (r *resolver) manager(ctx context.Context, employeeID *uuid.UUID) ([]user, error) {
	if employeeID == nil {
		return nil, nil
	}
	return r.memo(ctx, "mgr:"+employeeID.String(), func() ([]user, error) {
		u, err := r.q.ApManager(ctx, sqlc.ApManagerParams{TenantID: r.tenantID, EmployeeID: *employeeID})
		if database.IsNoRows(err) {
			return nil, nil
		}
		return []user{{u.ID, u.FullName, u.Email}}, err
	})
}

func (r *resolver) person(ctx context.Context, id *uuid.UUID) ([]user, error) {
	if id == nil {
		return nil, nil
	}
	return r.memo(ctx, "user:"+id.String(), func() ([]user, error) {
		u, err := r.q.ApActiveUser(ctx, sqlc.ApActiveUserParams{TenantID: r.tenantID, UserID: *id})
		if database.IsNoRows(err) {
			return nil, nil
		}
		return []user{{u.ID, u.FullName, u.Email}}, err
	})
}

func (r *resolver) delegations(ctx context.Context) ([]sqlc.ApActiveDelegationsRow, error) {
	if r.loaded {
		return r.dels, nil
	}
	rows, err := r.q.ApActiveDelegations(ctx, sqlc.ApActiveDelegationsParams{TenantID: r.tenantID,
		Today: pgtype.Date{Time: r.today, Valid: true}})
	r.dels, r.loaded = rows, err == nil
	return rows, err
}

// approvers resolves who approves a step. The requester never approves their own request. When nobody is left
// (no reporting manager, the person left, the role is empty) the step falls to whoever holds the module's approve
// permission in the branch, then to the owners; an owner's own request falls to the owners as a last resort.
func (r *resolver) approvers(ctx context.Context, req sqlc.ApprovalRequest, st Step) ([]user, error) {
	var us []user
	var err error
	switch st.Approver {
	case ApproverRole:
		if st.RoleID != nil {
			us, err = r.role(ctx, *st.RoleID, req.BranchID)
		}
	case ApproverManager:
		us, err = r.manager(ctx, req.RequesterEmployeeID)
	case ApproverPerson:
		us, err = r.person(ctx, st.UserID)
	}
	if err != nil {
		return nil, err
	}
	if us = without(us, req.RequestedBy); len(us) > 0 {
		return us, nil
	}
	if req.ApprovePerm != "" {
		if us, err = r.perm(ctx, req.ApprovePerm, req.BranchID); err != nil {
			return nil, err
		}
		if us = without(us, req.RequestedBy); len(us) > 0 {
			return us, nil
		}
	}
	owners, err := r.owners(ctx)
	if err != nil {
		return nil, err
	}
	if us = without(owners, req.RequestedBy); len(us) > 0 {
		return us, nil
	}
	return owners, nil
}

// escalation is who may also act once a step has waited past the workflow's escalation days.
func (r *resolver) escalation(ctx context.Context, req sqlc.ApprovalRequest) ([]user, error) {
	var us []user
	var err error
	if req.EscalateRoleID != nil {
		us, err = r.role(ctx, *req.EscalateRoleID, req.BranchID)
	} else {
		us, err = r.owners(ctx)
	}
	return without(us, req.RequestedBy), err
}

// actor says whether and how a user may act on a request's current step.
type actor struct {
	ok     bool
	via    string // direct | delegate | escalation
	behalf *uuid.UUID
}

func stepsOf(raw []byte) []Step {
	var st []Step
	_ = json.Unmarshal(raw, &st)
	return st
}

func escalated(req sqlc.ApprovalRequest, now time.Time) bool {
	at := escalatesAt(req.StepStartedAt, req.EscalateAfterDays)
	return at != nil && !now.Before(*at)
}

// check works out whether userID may act on the current step, and returns the step's approvers.
func (r *resolver) check(ctx context.Context, req sqlc.ApprovalRequest, userID uuid.UUID, now time.Time) (actor, []user, error) {
	steps := stepsOf(req.Steps)
	if req.Status != "pending" || int(req.CurrentStep) >= len(steps) {
		return actor{}, nil, nil
	}
	us, err := r.approvers(ctx, req, steps[req.CurrentStep])
	if err != nil {
		return actor{}, nil, err
	}
	if hasUser(us, userID) {
		return actor{ok: true, via: "direct"}, us, nil
	}
	dels, err := r.delegations(ctx)
	if err != nil {
		return actor{}, nil, err
	}
	for _, d := range dels {
		if d.DelegateID == userID && hasUser(us, d.UserID) && (req.RequestedBy == nil || *req.RequestedBy != userID) {
			id := d.UserID
			return actor{ok: true, via: "delegate", behalf: &id}, us, nil
		}
	}
	if escalated(req, now) {
		es, err := r.escalation(ctx, req)
		if err != nil {
			return actor{}, nil, err
		}
		if hasUser(es, userID) {
			return actor{ok: true, via: "escalation"}, us, nil
		}
	}
	return actor{}, us, nil
}

// notifyTargets is the step's approvers plus anyone they delegated to today.
func (r *resolver) notifyTargets(ctx context.Context, us []user) ([]user, error) {
	dels, err := r.delegations(ctx)
	if err != nil {
		return nil, err
	}
	out := slices.Clone(us)
	for _, d := range dels {
		if hasUser(us, d.UserID) && !hasUser(out, d.DelegateID) {
			out = append(out, user{ID: d.DelegateID, Name: d.DelegateName})
		}
	}
	return out, nil
}

// ── Gate ─────────────────────────────────────────────────────────────────────

func (s *Service) resolverFor(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) *resolver {
	return newResolver(q, tenantID, s.today(ctx, q, tenantID))
}

// fill completes the subject's requester facts from the caller and their employee record.
func fill(ctx context.Context, q *sqlc.Queries, p *auth.Principal, sub approval.Subject) approval.Subject {
	if sub.RequesterUserID == nil {
		id := p.UserID
		sub.RequesterUserID = &id
	}
	if sub.RequesterEmployeeID == nil && *sub.RequesterUserID != uuid.Nil {
		if e, err := q.ApEmployeeOfUser(ctx, sqlc.ApEmployeeOfUserParams{TenantID: p.TenantID, UserID: sub.RequesterUserID}); err == nil {
			sub.RequesterEmployeeID = &e.ID
		}
	}
	if sub.DepartmentID == nil && sub.RequesterEmployeeID != nil {
		if d, err := q.ApEmployeeDept(ctx, sqlc.ApEmployeeDeptParams{TenantID: p.TenantID, ID: *sub.RequesterEmployeeID}); err == nil {
			sub.DepartmentID = d
		}
	}
	return sub
}

// Open starts the approval of a subject when a workflow matches; a pending one with the same facts is kept,
// one with changed facts (amount, days, branch) restarts from the first step.
func (s *Service) Open(ctx context.Context, tx pgx.Tx, p *auth.Principal, sub approval.Subject) (bool, error) {
	q := sqlc.New(tx)
	sub = fill(ctx, q, p, sub)
	cur, err := q.ApLivePending(ctx, sqlc.ApLivePendingParams{TenantID: p.TenantID, RequestType: sub.Type, SubjectID: sub.ID})
	switch {
	case err == nil:
		if sameFacts(cur.AmountMinor, cur.DaysHalves, cur.BranchID, sub) {
			return true, nil
		}
		if err := s.close(ctx, tx, q, p, cur, "withdrawn", "system", "The request changed, so its approval started again."); err != nil {
			return false, err
		}
	case !database.IsNoRows(err):
		return false, err
	}
	wfs, err := q.ApWorkflowsOfType(ctx, sqlc.ApWorkflowsOfTypeParams{TenantID: p.TenantID, RequestType: sub.Type})
	if err != nil {
		return false, err
	}
	for _, w := range wfs {
		var c Conditions
		if err := json.Unmarshal(w.Conditions, &c); err != nil || !matches(c, sub) {
			continue
		}
		req := sqlc.ApInsertRequestParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID, RequestType: sub.Type,
			SubjectID: sub.ID, BranchID: sub.BranchID, WorkflowID: &w.ID, WorkflowName: w.Name, Title: sub.Title,
			AmountMinor: sub.AmountMinor, DaysHalves: sub.DaysHalves, DepartmentID: sub.DepartmentID,
			RequestedBy: sub.RequesterUserID, RequesterEmployeeID: sub.RequesterEmployeeID, Link: sub.Link,
			ApprovePerm: sub.ApprovePerm, Steps: w.Steps, EscalateAfterDays: w.EscalateAfterDays,
			EscalateRoleID: w.EscalateRoleID, StepStartedAt: s.clock.Now()}
		if err := q.ApInsertRequest(ctx, req); err != nil {
			return false, err
		}
		row, err := q.ApRequest(ctx, sqlc.ApRequestParams{TenantID: p.TenantID, ID: req.ID})
		if err != nil {
			return false, err
		}
		return true, s.notifyStep(ctx, tx, q, p.TenantID, row, false)
	}
	return false, nil
}

// Decide records an approval or rejection made through the owning module.
func (s *Service) Decide(ctx context.Context, tx pgx.Tx, p *auth.Principal, sub approval.Subject, approve bool, note string) (approval.Outcome, error) {
	q := sqlc.New(tx)
	cur, err := q.ApLivePending(ctx, sqlc.ApLivePendingParams{TenantID: p.TenantID, RequestType: sub.Type, SubjectID: sub.ID})
	if database.IsNoRows(err) {
		// Sent before the workflow existed, or never opened: open it now (the requester is unknown here unless the
		// module says, so the caller is not taken as the requester).
		if sub.RequesterUserID == nil {
			sub.RequesterUserID = &uuid.Nil
		}
		ok, err := s.Open(ctx, tx, p, sub)
		if err != nil || !ok {
			return approval.Outcome{Final: true}, err
		}
		cur, err = q.ApLivePending(ctx, sqlc.ApLivePendingParams{TenantID: p.TenantID, RequestType: sub.Type, SubjectID: sub.ID})
		if err != nil {
			return approval.Outcome{}, err
		}
	} else if err != nil {
		return approval.Outcome{}, err
	}
	final, err := s.decide(ctx, tx, q, p, cur, approve, note)
	return approval.Outcome{Workflow: true, Final: final}, err
}

// Withdraw ends a pending approval because its subject was cancelled or deleted.
func (s *Service) Withdraw(ctx context.Context, tx pgx.Tx, p *auth.Principal, typ string, id uuid.UUID) error {
	q := sqlc.New(tx)
	cur, err := q.ApLivePending(ctx, sqlc.ApLivePendingParams{TenantID: p.TenantID, RequestType: typ, SubjectID: id})
	if database.IsNoRows(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.close(ctx, tx, q, p, cur, "withdrawn", "direct", "")
}

// Governed reports whether a pending approval exists for the subject.
func (s *Service) Governed(ctx context.Context, tx pgx.Tx, p *auth.Principal, typ string, id uuid.UUID) (bool, error) {
	_, err := sqlc.New(tx).ApLivePending(ctx, sqlc.ApLivePendingParams{TenantID: p.TenantID, RequestType: typ, SubjectID: id})
	if database.IsNoRows(err) {
		return false, nil
	}
	return err == nil, err
}

// decide records the caller's decision on the current step; final reports whether the request is now decided.
func (s *Service) decide(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, req sqlc.ApprovalRequest,
	approve bool, note string) (bool, error) {
	if req.Status != "pending" {
		return false, errDecided
	}
	if len([]rune(note)) > maxNote {
		return false, fieldErr("note", "max", "Keep the note under 500 characters.")
	}
	now := s.clock.Now()
	r := s.resolverFor(ctx, q, p.TenantID)
	a, _, err := r.check(ctx, req, p.UserID, now)
	if err != nil {
		return false, err
	}
	if !a.ok {
		if req.RequestedBy != nil && *req.RequestedBy == p.UserID {
			return false, errOwnRequest
		}
		return false, errNotYourStep
	}
	action := "reject"
	if approve {
		action = "approve"
	}
	if err := q.ApInsertAction(ctx, sqlc.ApInsertActionParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID,
		RequestID: req.ID, Step: req.CurrentStep, Action: action, ActorID: &p.UserID, OnBehalfOf: a.behalf,
		Via: a.via, Note: note}); err != nil {
		return false, err
	}
	steps := stepsOf(req.Steps)
	final := !approve || int(req.CurrentStep)+1 >= len(steps)
	if err := audit.Write(ctx, tx, audit.Entry{TenantID: p.TenantID, ActorID: &p.UserID, Action: "approvals.step." + action,
		EntityType: "approval_request", EntityID: &req.ID, BranchID: req.BranchID,
		After: map[string]any{"type": req.RequestType, "subject_id": req.SubjectID, "step": req.CurrentStep + 1,
			"via": a.via, "note": note, "final": final}}, audit.Meta{}); err != nil {
		return false, err
	}
	if final {
		status := "rejected"
		if approve {
			status = "approved"
		}
		if err := q.ApClose(ctx, sqlc.ApCloseParams{Status: status, Now: &now, TenantID: p.TenantID, ID: req.ID}); err != nil {
			return false, err
		}
		return true, s.notifyDecided(ctx, tx, q, req, status, note)
	}
	if err := q.ApAdvance(ctx, sqlc.ApAdvanceParams{Now: now, TenantID: p.TenantID, ID: req.ID}); err != nil {
		return false, err
	}
	next, err := q.ApRequest(ctx, sqlc.ApRequestParams{TenantID: p.TenantID, ID: req.ID})
	if err != nil {
		return false, err
	}
	return false, s.notifyStep(ctx, tx, q, p.TenantID, next, false)
}

// close ends a pending request without a decision on a step (withdrawn).
func (s *Service) close(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, req sqlc.ApprovalRequest,
	status, via, note string) error {
	now := s.clock.Now()
	if err := q.ApInsertAction(ctx, sqlc.ApInsertActionParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID,
		RequestID: req.ID, Step: req.CurrentStep, Action: "withdraw", ActorID: &p.UserID, Via: via, Note: note}); err != nil {
		return err
	}
	return q.ApClose(ctx, sqlc.ApCloseParams{Status: status, Now: &now, TenantID: p.TenantID, ID: req.ID})
}

// ── Notifications ───────────────────────────────────────────────────────────

func stepText(req sqlc.ApprovalRequest) string {
	n := len(stepsOf(req.Steps))
	return "step " + strconv.Itoa(int(req.CurrentStep)+1) + " of " + strconv.Itoa(n)
}

func (s *Service) notifyStep(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, tenantID uuid.UUID, req sqlc.ApprovalRequest, escalation bool) error {
	if s.notify == nil {
		return nil
	}
	r := s.resolverFor(ctx, q, tenantID)
	var us []user
	var err error
	if escalation {
		us, err = r.escalation(ctx, req)
	} else {
		steps := stepsOf(req.Steps)
		if int(req.CurrentStep) >= len(steps) {
			return nil
		}
		if us, err = r.approvers(ctx, req, steps[req.CurrentStep]); err == nil {
			us, err = r.notifyTargets(ctx, us)
		}
	}
	if err != nil || len(us) == 0 {
		return err
	}
	requester := ""
	if req.RequestedBy != nil && *req.RequestedBy != uuid.Nil {
		if rows, err := q.ApUserNames(ctx, []uuid.UUID{*req.RequestedBy}); err == nil && len(rows) == 1 {
			requester = rows[0].FullName
		}
	}
	ref := req.ID.String() + ":" + strconv.Itoa(int(req.CurrentStep))
	if escalation {
		ref += ":esc"
	}
	ns := make([]Notice, len(us))
	for i, u := range us {
		ns[i] = Notice{UserID: u.ID, Name: u.Name, Email: u.Email, Ref: ref, Link: "/approvals", Title: req.Title,
			TypeLabel: TypeLabels[req.RequestType], Step: stepText(req), Requester: requester, Escalated: escalation}
	}
	return s.notify.ApprovalPending(ctx, tx, tenantID, ns)
}

func (s *Service) notifyDecided(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, req sqlc.ApprovalRequest, status, note string) error {
	if s.notify == nil || req.RequestedBy == nil || *req.RequestedBy == uuid.Nil {
		return nil
	}
	u, err := q.ApActiveUser(ctx, sqlc.ApActiveUserParams{TenantID: req.TenantID, UserID: *req.RequestedBy})
	if database.IsNoRows(err) {
		return nil
	}
	if err != nil {
		return err
	}
	link := req.Link
	if link == "" {
		link = "/approvals"
	}
	return s.notify.ApprovalDecided(ctx, tx, req.TenantID, []Notice{{UserID: u.ID, Name: u.FullName, Email: u.Email,
		Ref: req.ID.String() + ":" + status, Link: link, Title: req.Title, TypeLabel: TypeLabels[req.RequestType],
		Outcome: status, Note: note}})
}
