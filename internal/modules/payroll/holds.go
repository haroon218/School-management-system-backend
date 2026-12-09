package payroll

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Holds, pay modes and payments per payslip (P5, D109). A held payslip is left out of the run's payment and bank
// file until it is released; a payslip can be paid in parts, each part a payment with its own date, mode and
// reference posted to the ledger; a run can only be locked once every payslip is paid in full.

var (
	errHasPayments = apperr.Conflict("has_payments", "Salaries have been paid from this run, so it can't be reopened.")
	errOutstanding = apperr.Conflict("pay_outstanding", "Pay or release every held payslip before locking the run.")
	errSlipHeld    = apperr.Conflict("payslip_held", "This payslip is on hold; release it first.")
	errSlipPaid    = apperr.Conflict("payslip_paid", "This payslip is already paid in full.")
	errNoBank      = apperr.Rule("no_bank_account", "Add the staff member's bank account on their salary page first.")
)

// SlipPayment is one payment against a payslip.
type SlipPayment struct {
	ID            uuid.UUID `json:"id"`
	AmountMinor   int64     `json:"amount_minor"`
	PaidOn        Date      `json:"paid_on"`
	Mode          string    `json:"mode"`
	Reference     *string   `json:"reference"`
	CreatedByName string    `json:"created_by_name"`
	CreatedAt     time.Time `json:"created_at"`
}

type holdRequest struct {
	Reason *string `json:"reason" validate:"omitempty,max=300"`
}

type payModeRequest struct {
	PayMode string `json:"pay_mode" validate:"required,oneof=bank cash cheque"`
}

type slipPayRequest struct {
	AmountMinor *int64  `json:"amount_minor" validate:"omitempty,min=1"` // default: all that's still owed
	PaidOn      string  `json:"paid_on" validate:"required,datetime=2006-01-02"`
	Mode        *string `json:"mode" validate:"omitempty,oneof=bank cash cheque"` // default: the payslip's pay mode
	Reference   *string `json:"reference" validate:"omitempty,max=120"`
}

func slipPayments(ctx context.Context, q *sqlc.Queries, tenantID, slipID uuid.UUID) ([]SlipPayment, error) {
	rows, err := q.PpBySlip(ctx, sqlc.PpBySlipParams{TenantID: tenantID, PayslipID: slipID})
	if err != nil {
		return nil, err
	}
	out := make([]SlipPayment, len(rows))
	for i, r := range rows {
		out[i] = SlipPayment{ID: r.ID, AmountMinor: r.AmountMinor, PaidOn: fromPG(r.PaidOn), Mode: r.Mode,
			Reference: r.Reference, CreatedByName: r.CreatedByName, CreatedAt: r.CreatedAt}
	}
	return out, nil
}

func (s *Service) recordPayment(ctx context.Context, q *sqlc.Queries, p *auth.Principal, runID, slipID uuid.UUID,
	amount int64, on time.Time, mode string, ref *string) error {
	if err := q.PpInsert(ctx, sqlc.PpInsertParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID, PayrollRunID: runID,
		PayslipID: slipID, AmountMinor: amount, PaidOn: pgDate(on), Mode: mode, Reference: ref, CreatedBy: &p.UserID}); err != nil {
		return err
	}
	return q.PpAddPaid(ctx, sqlc.PpAddPaidParams{AmountMinor: amount, TenantID: p.TenantID, ID: slipID})
}

// checkSettled refuses when any payslip of the run still owes pay (held or partly paid).
func (s *Service) checkSettled(ctx context.Context, q *sqlc.Queries, p *auth.Principal, runID uuid.UUID) error {
	slips, err := q.PrPayslips(ctx, sqlc.PrPayslipsParams{TenantID: p.TenantID, PayrollRunID: runID})
	if err != nil {
		return err
	}
	for _, sl := range slips {
		if sl.PaidMinor < sl.NetMinor {
			return errOutstanding
		}
	}
	return nil
}

// slipAction loads and locks a run and one of its payslips for a change.
func (s *Service) slipAction(ctx context.Context, q *sqlc.Queries, p *auth.Principal, runID, slipID uuid.UUID,
	statuses ...string) (sqlc.PayrollRun, sqlc.PpLockSlipRow, error) {
	r, err := s.loadRun(ctx, q, p, runID)
	if err != nil {
		return r, sqlc.PpLockSlipRow{}, err
	}
	sl, err := q.PpLockSlip(ctx, sqlc.PpLockSlipParams{TenantID: p.TenantID, ID: slipID})
	if database.IsNoRows(err) || (err == nil && sl.PayrollRunID != runID) {
		return r, sl, errPayslip
	} else if err != nil {
		return r, sl, err
	}
	for _, st := range statuses {
		if r.Status == st {
			return r, sl, nil
		}
	}
	return r, sl, apperr.Conflict("invalid_status", "A run that is "+r.Status+" can't change this payslip.")
}

// HoldPayslip keeps a payslip out of the run's payment until it is released.
func (s *Service) HoldPayslip(ctx context.Context, p *auth.Principal, runID, slipID uuid.UUID, in holdRequest, hold bool,
	m audit.Meta) (Payslip, error) {
	var out Payslip
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, sl, err := s.slipAction(ctx, q, p, runID, slipID, "computed", "approved", "paid")
		if err != nil {
			return err
		}
		if hold && sl.PaidMinor >= sl.NetMinor {
			return errSlipPaid
		}
		params := sqlc.PpSetHoldParams{Held: hold, TenantID: p.TenantID, ID: slipID}
		if hold {
			now := s.clock.Now()
			params.HoldReason, params.HeldAt, params.HeldBy = trimPtr(in.Reason), &now, &p.UserID
		}
		if err := q.PpSetHold(ctx, params); err != nil {
			return err
		}
		action := "payroll.payslip.release"
		if hold {
			action = "payroll.payslip.hold"
		}
		if out, _, err = s.payslip(ctx, q, p, slipID); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, action, "payslip", slipID, &r.BranchID, map[string]any{"held": sl.Held},
			map[string]any{"held": hold, "reason": in.Reason, "employee": sl.EmployeeName}, m)
	})
	return out, err
}

// SetPayMode changes how one payslip is paid (bank, cash or cheque) before it's paid in full.
func (s *Service) SetPayMode(ctx context.Context, p *auth.Principal, runID, slipID uuid.UUID, in payModeRequest,
	m audit.Meta) (Payslip, error) {
	var out Payslip
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, sl, err := s.slipAction(ctx, q, p, runID, slipID, "computed", "approved", "paid")
		if err != nil {
			return err
		}
		if sl.PaidMinor >= sl.NetMinor && sl.NetMinor > 0 {
			return errSlipPaid
		}
		params := sqlc.PpSetModeParams{PayMode: in.PayMode, TenantID: p.TenantID, ID: slipID}
		acct, err := q.PpAccount(ctx, sqlc.PpAccountParams{TenantID: p.TenantID, EmployeeID: sl.EmployeeID})
		switch {
		case err == nil:
			params.AccountTitle = acct.AccountTitle
			if in.PayMode == "bank" {
				params.BankName, params.AccountNumber = acct.BankName, acct.AccountNumber
			}
		case !database.IsNoRows(err):
			return err
		}
		if in.PayMode == "bank" && (params.BankName == nil || params.AccountNumber == nil) {
			return errNoBank
		}
		if err := q.PpSetMode(ctx, params); err != nil {
			return err
		}
		if out, _, err = s.payslip(ctx, q, p, slipID); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "payroll.payslip.pay_mode", "payslip", slipID, &r.BranchID,
			map[string]any{"pay_mode": sl.PayMode}, map[string]any{"pay_mode": in.PayMode, "employee": sl.EmployeeName}, m)
	})
	return out, err
}

// PaySlip records a payment (all or part of what's owed) against one payslip of an approved or paid run.
func (s *Service) PaySlip(ctx context.Context, p *auth.Principal, runID, slipID uuid.UUID, in slipPayRequest,
	m audit.Meta) (Payslip, error) {
	on, err := time.Parse(time.DateOnly, in.PaidOn)
	if err != nil {
		return Payslip{}, fieldErr("paid_on", "date", "Must be a date (YYYY-MM-DD).")
	}
	var out Payslip
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, sl, err := s.slipAction(ctx, q, p, runID, slipID, "approved", "paid")
		if err != nil {
			return err
		}
		if sl.Held {
			return errSlipHeld
		}
		due := sl.NetMinor - sl.PaidMinor
		if due <= 0 {
			return errSlipPaid
		}
		amount := due
		if in.AmountMinor != nil {
			amount = *in.AmountMinor
		}
		if amount > due {
			return fieldErr("amount_minor", "max", "That's more than the "+decimal(due)+" still owed.")
		}
		if on.Before(r.Period.Time) {
			return fieldErr("paid_on", "after", "The payment date can't be before the month starts.")
		}
		mode := sl.PayMode
		if in.Mode != nil {
			mode = *in.Mode
		}
		if err := s.recordPayment(ctx, q, p, r.ID, slipID, amount, on, mode, trimPtr(in.Reference)); err != nil {
			return err
		}
		var bank, cash int64
		if mode == "cash" {
			cash = amount
		} else {
			bank = amount
		}
		if err := s.post(ctx, tx, p.TenantID, &p.UserID, GLEntry{BranchID: r.BranchID, On: on, SourceType: srcPayroll,
			SourceID: &r.ID, Memo: "Salary paid · " + sl.EmployeeName + " · " + PeriodLabel(r.Period.Time),
			Lines: PayLines(bank, cash)}); err != nil {
			return err
		}
		if out, _, err = s.payslip(ctx, q, p, slipID); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "payroll.payslip.pay", "payslip", slipID, &r.BranchID, map[string]any{"paid_minor": sl.PaidMinor},
			map[string]any{"amount_minor": amount, "paid_on": in.PaidOn, "mode": mode, "reference": in.Reference,
				"employee": sl.EmployeeName}, m)
	})
	return out, err
}

func slipIDs(r *http.Request) (uuid.UUID, uuid.UUID, error) {
	id, err := urlID(r, "id", errRun)
	if err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	pid, err := urlID(r, "payslipId", errPayslip)
	if err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	return *id, *pid, nil
}

func (h *handler) holdPayslip(hold bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, pid, err := slipIDs(r)
		if err != nil {
			httpx.Error(w, r, err)
			return
		}
		var in holdRequest
		if hold && r.ContentLength != 0 && !httpx.DecodeAndValidate(w, r, &in) {
			return
		}
		out, err := h.svc.HoldPayslip(r.Context(), auth.MustPrincipal(r.Context()), id, pid, in, hold, audit.MetaFrom(r))
		reply(w, r, http.StatusOK, out, err)
	}
}

func (h *handler) setPayMode(w http.ResponseWriter, r *http.Request) {
	id, pid, err := slipIDs(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in payModeRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.SetPayMode(r.Context(), auth.MustPrincipal(r.Context()), id, pid, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) paySlip(w http.ResponseWriter, r *http.Request) {
	id, pid, err := slipIDs(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in slipPayRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.PaySlip(r.Context(), auth.MustPrincipal(r.Context()), id, pid, in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}
