package payroll

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/approval"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Reimbursement claims (P7, D111): staff claim back what they spent for the school, with receipts. A claim is
// approved (in full or in part) or rejected, then paid on the next payroll run as a non-taxable payslip line, or
// straight from Accounts.

const (
	permClaimOwn      = "payroll.claim.own"
	permClaimManage   = "payroll.claim.manage"
	permClaimApprove  = "payroll.claim.approve"
	ownerClaimReceipt = "claim_receipt"
	acctReimburse     = "staff_reimbursements"
	// CodeClaim is the payslip line of an approved claim paid with salary.
	CodeClaim = "CLAIM"
	// maxClaimMinor caps one claim.
	maxClaimMinor = 10_000_000_000
)

// ClaimCategories are what staff can claim for.
var ClaimCategories = []string{"travel", "meals", "supplies", "training", "medical", "phone", "other"}

var (
	errClaim       = apperr.NotFound("Claim")
	errReceipt     = apperr.NotFound("Receipt")
	errNoStaff     = apperr.Rule("no_employee_record", "Your login isn't linked to a staff record, so you can't claim expenses.")
	errOwnClaim    = apperr.ForbiddenCode("own_claim", "You can't decide your own claim.")
	errFilesOff    = apperr.Unavailable("files_unavailable", "File uploads aren't set up on this server.")
	errClaimStatus = apperr.Conflict("invalid_status", "Only a claim waiting for a decision can be changed.")
	errNotPayable  = apperr.Conflict("not_payable", "Only an approved claim that no payroll run carries can be paid from Accounts.")
)

// Upload is a signed upload slot for a receipt.
type Upload struct {
	FileID    uuid.UUID         `json:"file_id"`
	FileName  string            `json:"file_name"`
	Method    string            `json:"method"`
	URL       string            `json:"url"`
	Headers   map[string]string `json:"headers,omitempty"`
	ExpiresAt time.Time         `json:"expires_at"`
}

// Link is a short-lived download link.
type Link struct {
	FileName  string    `json:"file_name"`
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Files is what Payroll needs from Files (adapted in internal/app).
type Files interface {
	// CompleteInTx completes (or accepts an already ready) file of ownerType uploaded by uploader.
	CompleteInTx(ctx context.Context, tx pgx.Tx, tenantID, id uuid.UUID, ownerType string, uploader uuid.UUID) error
	// UploadFor registers a pending file for a user whose right to upload Payroll has checked.
	UploadFor(ctx context.Context, tenantID, uploader uuid.UUID, ownerType, fileName, mime string, size int64, m audit.Meta) (Upload, error)
	// Link signs a download of a ready file of ownerType.
	Link(ctx context.Context, tenantID, id uuid.UUID, ownerType string) (Link, error)
}

// SetFiles hands Payroll the file store for claim receipts.
func (s *Service) SetFiles(f Files) { s.files = f }

// Receipt is a file attached to a claim.
type Receipt struct {
	FileID    uuid.UUID `json:"file_id"`
	FileName  string    `json:"file_name"`
	Mime      string    `json:"mime"`
	SizeBytes int64     `json:"size_bytes"`
}

// Claim is a staff expense claim.
type Claim struct {
	ID           uuid.UUID `json:"id"`
	EmployeeID   uuid.UUID `json:"employee_id"`
	EmployeeName string    `json:"employee_name"`
	EmployeeCode string    `json:"employee_code"`
	Category     string    `json:"category"`
	Title        string    `json:"title"`
	ExpenseDate  Date      `json:"expense_date"`
	AmountMinor  int64     `json:"amount_minor"`
	Note         *string   `json:"note"`
	// State: submitted | approved (waiting to be paid) | in_payroll (on a run not yet paid) | paid | rejected | cancelled.
	State         string     `json:"state"`
	ApprovedMinor *int64     `json:"approved_minor"`
	PayVia        *string    `json:"pay_via"` // payroll | accounts
	DecidedAt     *time.Time `json:"decided_at"`
	DecisionNote  *string    `json:"decision_note"`
	PayrollRunID  *uuid.UUID `json:"payroll_run_id"`
	RunPeriod     *string    `json:"run_period"` // YYYY-MM of the run that pays it
	PaidOn        Date       `json:"paid_on"`
	PaidMode      *string    `json:"paid_mode"`
	PaymentRef    *string    `json:"payment_ref"`
	ReceiptCount  int32      `json:"receipt_count"`
	Receipts      []Receipt  `json:"receipts,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
}

type claimRequest struct {
	Category    string   `json:"category" validate:"required,oneof=travel meals supplies training medical phone other"`
	Title       string   `json:"title" validate:"required,max=120"`
	ExpenseDate string   `json:"expense_date" validate:"required,datetime=2006-01-02"`
	AmountMinor int64    `json:"amount_minor" validate:"required,gt=0,lte=10000000000"`
	Note        *string  `json:"note" validate:"omitempty,max=500"`
	Receipts    []string `json:"receipts" validate:"max=5,dive,uuid"`
}

type claimDecision struct {
	Approve       *bool   `json:"approve" validate:"required"`
	ApprovedMinor *int64  `json:"approved_minor" validate:"omitempty,gt=0"`
	PayVia        string  `json:"pay_via" validate:"omitempty,oneof=payroll accounts"`
	Note          *string `json:"note" validate:"omitempty,max=500"`
}

type claimPayment struct {
	PaidOn    string  `json:"paid_on" validate:"required,datetime=2006-01-02"`
	Mode      string  `json:"mode" validate:"required,oneof=bank cash"`
	Reference *string `json:"reference" validate:"omitempty,max=120"`
}

type receiptUpload struct {
	FileName  string `json:"file_name" validate:"required,max=255"`
	Mime      string `json:"mime" validate:"required,max=100"`
	SizeBytes int64  `json:"size_bytes" validate:"required,min=1"`
}

// ClaimState is what a stored claim shows: an approved claim on a run is in payroll until its payslip is paid.
func ClaimState(status string, onRun, slipPaid bool) string {
	if status == "approved" && onRun {
		if slipPaid {
			return "paid"
		}
		return "in_payroll"
	}
	return status
}

func claimOut(r sqlc.ClListRow) Claim {
	c := Claim{ID: r.ID, EmployeeID: r.EmployeeID, EmployeeName: r.EmployeeName, EmployeeCode: r.EmployeeCode,
		Category: r.Category, Title: r.Title, ExpenseDate: fromPG(r.ExpenseDate), AmountMinor: r.AmountMinor, Note: r.Note,
		State: ClaimState(r.Status, r.PayrollRunID != nil, r.SlipPaid), ApprovedMinor: r.ApprovedMinor, PayVia: r.PayVia,
		DecidedAt: r.DecidedAt, DecisionNote: r.DecisionNote, PayrollRunID: r.PayrollRunID, PaidOn: fromPG(r.PaidOn),
		PaidMode: r.PaidMode, PaymentRef: r.PaymentRef, ReceiptCount: r.Receipts, CreatedAt: r.CreatedAt}
	if r.RunPeriod.Valid {
		k := periodKey(r.RunPeriod.Time)
		c.RunPeriod = &k
	}
	if r.Status == "approved" && c.State == "paid" {
		c.PaidOn = fromPG(r.SlipPaidOn)
	}
	return c
}

// ClaimFilter narrows the claims list.
type ClaimFilter struct {
	State      string
	EmployeeID *uuid.UUID
}

// Claims lists claims of visible staff, newest first.
func (s *Service) Claims(ctx context.Context, p *auth.Principal, f ClaimFilter) ([]Claim, error) {
	out := []Claim{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.ClList(ctx, sqlc.ClListParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, EmployeeID: f.EmployeeID})
		for _, r := range rows {
			if c := claimOut(r); f.State == "" || c.State == f.State {
				out = append(out, c)
			}
		}
		return err
	})
	return out, err
}

// myEmployee is the caller's own staff record.
func myEmployee(ctx context.Context, q *sqlc.Queries, p *auth.Principal) (uuid.UUID, error) {
	id, err := q.PrMyEmployee(ctx, sqlc.PrMyEmployeeParams{TenantID: p.TenantID, UserID: &p.UserID})
	if database.IsNoRows(err) {
		return uuid.Nil, errNoStaff
	}
	return id, err
}

// MyClaims lists the caller's own claims.
func (s *Service) MyClaims(ctx context.Context, p *auth.Principal) ([]Claim, error) {
	out := []Claim{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		me, err := q.PrMyEmployee(ctx, sqlc.PrMyEmployeeParams{TenantID: p.TenantID, UserID: &p.UserID})
		if database.IsNoRows(err) {
			return nil
		} else if err != nil {
			return err
		}
		rows, err := q.ClList(ctx, sqlc.ClListParams{TenantID: p.TenantID, EmployeeID: &me})
		for _, r := range rows {
			out = append(out, claimOut(r))
		}
		return err
	})
	return out, err
}

// claim loads one claim with its receipts. mine limits it to the caller's own; otherwise branch access applies.
func (s *Service) claim(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID, mine bool) (Claim, error) {
	params := sqlc.ClListParams{TenantID: p.TenantID, ID: &id}
	if mine {
		me, err := myEmployee(ctx, q, p)
		if err != nil {
			return Claim{}, errClaim
		}
		params.EmployeeID = &me
	} else {
		params.BranchIds = p.BranchIDs
	}
	rows, err := q.ClList(ctx, params)
	if err != nil {
		return Claim{}, err
	}
	if len(rows) == 0 {
		return Claim{}, errClaim
	}
	c := claimOut(rows[0])
	rec, err := q.ClReceipts(ctx, sqlc.ClReceiptsParams{TenantID: p.TenantID, ClaimID: id})
	c.Receipts = make([]Receipt, len(rec))
	for i, r := range rec {
		c.Receipts[i] = Receipt(r)
	}
	return c, err
}

// Claim returns a claim with its receipts.
func (s *Service) Claim(ctx context.Context, p *auth.Principal, id uuid.UUID, mine bool) (Claim, error) {
	var out Claim
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = s.claim(ctx, q, p, id, mine)
		return err
	})
	return out, err
}

// ReceiptUpload gives the caller a slot to upload a receipt before they submit the claim.
func (s *Service) ReceiptUpload(ctx context.Context, p *auth.Principal, in receiptUpload, m audit.Meta) (Upload, error) {
	if s.files == nil {
		return Upload{}, errFilesOff
	}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		_, err := myEmployee(ctx, q, p)
		return err
	})
	if err != nil {
		return Upload{}, err
	}
	return s.files.UploadFor(ctx, p.TenantID, p.UserID, ownerClaimReceipt, in.FileName, in.Mime, in.SizeBytes, m)
}

// ReceiptLink signs a download of a claim's receipt.
func (s *Service) ReceiptLink(ctx context.Context, p *auth.Principal, id, fileID uuid.UUID, mine bool) (Link, error) {
	if s.files == nil {
		return Link{}, errFilesOff
	}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		c, err := s.claim(ctx, q, p, id, mine)
		if err != nil {
			return err
		}
		for _, r := range c.Receipts {
			if r.FileID == fileID {
				return nil
			}
		}
		return errReceipt
	})
	if err != nil {
		return Link{}, err
	}
	return s.files.Link(ctx, p.TenantID, fileID, ownerClaimReceipt)
}

// CheckClaimDate: an expense from the last 12 months, not in the future.
func CheckClaimDate(d, today time.Time) error {
	if d.After(today) {
		return fieldErr("expense_date", "future", "The expense date can't be in the future.")
	}
	if d.Before(today.AddDate(-1, 0, 0)) {
		return fieldErr("expense_date", "too_old", "Claims are for expenses in the last 12 months.")
	}
	return nil
}

// SubmitClaim files a claim for the caller with its receipts and sends it for approval.
func (s *Service) SubmitClaim(ctx context.Context, p *auth.Principal, in claimRequest, m audit.Meta) (Claim, error) {
	day, err := time.Parse(time.DateOnly, in.ExpenseDate)
	if err != nil {
		return Claim{}, fieldErr("expense_date", "date", "Must be a date (YYYY-MM-DD).")
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return Claim{}, fieldErr("title", "required", "Say what the expense was for.")
	}
	receipts := []uuid.UUID{}
	seen := map[uuid.UUID]bool{}
	for _, r := range in.Receipts {
		if id := uuid.MustParse(r); !seen[id] {
			seen[id] = true
			receipts = append(receipts, id)
		}
	}
	if len(receipts) > 0 && s.files == nil {
		return Claim{}, errFilesOff
	}
	var out Claim
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		me, err := myEmployee(ctx, q, p)
		if err != nil {
			return err
		}
		if err := CheckClaimDate(day, s.localToday(ctx, q, p.TenantID)); err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.ClInsert(ctx, sqlc.ClInsertParams{ID: id, TenantID: p.TenantID, EmployeeID: me, Category: in.Category,
			Title: title, ExpenseDate: pgDate(day), AmountMinor: in.AmountMinor, Note: trimPtr(in.Note), CreatedBy: &p.UserID}); err != nil {
			return err
		}
		for _, fid := range receipts {
			if err := s.files.CompleteInTx(ctx, tx, p.TenantID, fid, ownerClaimReceipt, p.UserID); err != nil {
				if apperr.As(err) != nil {
					return fieldErr("receipts", "not_found", "A receipt wasn't found; upload it again.")
				}
				return err
			}
			if err := q.ClAddReceipt(ctx, sqlc.ClAddReceiptParams{TenantID: p.TenantID, ClaimID: id, FileID: fid}); err != nil {
				return err
			}
		}
		c, err := s.lockClaim(ctx, q, p, id, false)
		if err != nil {
			return err
		}
		if s.approvals != nil {
			if _, err := s.approvals.Open(ctx, tx, p, claimSubject(c)); err != nil {
				return err
			}
		}
		if out, err = s.claim(ctx, q, p, id, true); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "payroll.claim.submit", "reimbursement_claim", id, &c.BranchID, nil,
			map[string]any{"category": in.Category, "title": title, "expense_date": in.ExpenseDate,
				"amount_minor": in.AmountMinor, "receipts": len(receipts)}, m)
	})
	return out, err
}

// lockClaim locks a claim; checkBranch applies the caller's branch access.
func (s *Service) lockClaim(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID, checkBranch bool) (sqlc.ClLockRow, error) {
	c, err := q.ClLock(ctx, sqlc.ClLockParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || (err == nil && checkBranch && !p.CanAccessBranch(c.BranchID)) {
		return c, errClaim
	}
	return c, err
}

// claimSubject describes a claim for approval workflows; the amount is what was claimed.
func claimSubject(c sqlc.ClLockRow) approval.Subject {
	amount, bid, emp := c.AmountMinor, c.BranchID, c.EmployeeID
	return approval.Subject{Type: approval.TypeClaim, ID: c.ID, BranchID: &bid,
		Title: "Expense claim · " + c.EmployeeName + " · " + c.Title, AmountMinor: &amount,
		RequesterUserID: c.UserID, RequesterEmployeeID: &emp, Link: "/payroll/claims?open=" + c.ID.String(),
		ApprovePerm: permClaimApprove}
}

// WithdrawClaim lets staff take back a claim no one has decided yet.
func (s *Service) WithdrawClaim(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (Claim, error) {
	var out Claim
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		me, err := myEmployee(ctx, q, p)
		if err != nil {
			return errClaim
		}
		c, err := s.lockClaim(ctx, q, p, id, false)
		if err != nil {
			return err
		}
		if c.EmployeeID != me {
			return errClaim
		}
		if c.Status != "submitted" {
			return apperr.Conflict("invalid_status", "Only a claim waiting for a decision can be withdrawn.")
		}
		if s.approvals != nil {
			if err := s.approvals.Withdraw(ctx, tx, p, approval.TypeClaim, id); err != nil {
				return err
			}
		}
		if err := q.ClCancel(ctx, sqlc.ClCancelParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		if out, err = s.claim(ctx, q, p, id, true); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "payroll.claim.withdraw", "reimbursement_claim", id, &c.BranchID,
			map[string]any{"status": "submitted"}, map[string]any{"status": "cancelled"}, m)
	})
	return out, err
}

// DecideClaim approves (all or part of the amount, paid with salary or from Accounts) or rejects a claim. Under an
// approval workflow the decision is a step; the claim is decided at the last one.
func (s *Service) DecideClaim(ctx context.Context, p *auth.Principal, id uuid.UUID, in claimDecision, m audit.Meta) (Claim, error) {
	approve := *in.Approve
	note := trimPtr(in.Note)
	if !approve && note == nil {
		return Claim{}, fieldErr("note", "required", "Say why the claim is rejected.")
	}
	var out Claim
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		c, err := s.lockClaim(ctx, q, p, id, true)
		if err != nil {
			return err
		}
		if c.Status != "submitted" {
			return errClaimStatus
		}
		if c.UserID != nil && *c.UserID == p.UserID {
			return errOwnClaim
		}
		amount, via, err := approvedTerms(c.AmountMinor, in)
		if err != nil {
			return err
		}
		if s.approvals != nil {
			res, err := s.approvals.Decide(ctx, tx, p, claimSubject(c), approve, deref(note))
			if err != nil {
				return err
			}
			if res.Workflow && !res.Final {
				out, err = s.claim(ctx, q, p, id, false)
				return err
			}
		}
		if err := s.finishClaim(ctx, tx, q, p, c, approve, amount, via, note, m); err != nil {
			return err
		}
		out, err = s.claim(ctx, q, p, id, false)
		return err
	})
	return out, err
}

// approvedTerms: the amount approved (default all of it, never more) and how it is paid (default with salary).
func approvedTerms(claimed int64, in claimDecision) (int64, string, error) {
	amount, via := claimed, in.PayVia
	if in.ApprovedMinor != nil {
		if *in.ApprovedMinor > claimed {
			return 0, "", fieldErr("approved_minor", "lte", "You can't approve more than was claimed.")
		}
		amount = *in.ApprovedMinor
	}
	if via == "" {
		via = "payroll"
	}
	return amount, via, nil
}

// finishClaim records the final decision and tells the claimant.
func (s *Service) finishClaim(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, c sqlc.ClLockRow,
	approve bool, amount int64, via string, note *string, m audit.Meta) error {
	params := sqlc.ClDecideParams{Status: "rejected", DecidedBy: &p.UserID, DecisionNote: note, TenantID: p.TenantID, ID: c.ID}
	after := map[string]any{"status": "rejected", "note": note}
	if approve {
		params.Status, params.ApprovedMinor, params.PayVia = "approved", &amount, &via
		after = map[string]any{"status": "approved", "approved_minor": amount, "pay_via": via, "note": note}
	}
	if err := q.ClDecide(ctx, params); err != nil {
		return err
	}
	if err := s.notifyClaim(ctx, tx, q, p, c, approve, amount, via, note, ""); err != nil {
		return err
	}
	action := "payroll.claim.reject"
	if approve {
		action = "payroll.claim.approve"
	}
	return s.audit(ctx, tx, p, action, "reimbursement_claim", c.ID, &c.BranchID, map[string]any{"status": c.Status}, after, m)
}

// ClaimOutcome is the sentence the claimant reads after "Your claim … ".
func ClaimOutcome(approve bool, amount, via string, note *string, paidOn string) string {
	switch {
	case paidOn != "":
		return "was paid on " + paidOn + "."
	case !approve:
		return "was not approved: " + deref(note)
	case via == "accounts":
		return "was approved for " + amount + "; Accounts will pay it."
	default:
		return "was approved for " + amount + " and will be paid with your next salary."
	}
}

// notifyClaim tells the claimant about a decision or payment of amount.
func (s *Service) notifyClaim(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, c sqlc.ClLockRow,
	approve bool, amount int64, via string, note *string, paidOn string) error {
	if s.notify == nil || c.UserID == nil {
		return nil
	}
	h, err := q.PrHeader(ctx, sqlc.PrHeaderParams{TenantID: p.TenantID, BranchID: c.BranchID})
	if err != nil {
		return err
	}
	outcome := ClaimOutcome(approve, formatMinor(amount, h.Currency), via, note, paidOn)
	return s.notify.ClaimUpdated(ctx, tx, p.TenantID, PayslipNotice{UserID: *c.UserID, Name: c.EmployeeName, Email: c.Email,
		Ref: c.ID.String() + ":" + strconv.FormatInt(s.clock.Now().UnixNano(), 36), Vars: map[string]string{
			"claim.title": c.Title, "claim.amount": formatMinor(c.AmountMinor, h.Currency), "claim.outcome": outcome}})
}

// PayClaim pays an approved claim from Accounts (bank or cash) and posts it as a staff reimbursement expense. A
// claim meant for payroll can be paid this way too while no run carries it.
func (s *Service) PayClaim(ctx context.Context, p *auth.Principal, id uuid.UUID, in claimPayment, m audit.Meta) (Claim, error) {
	paidOn, err := time.Parse(time.DateOnly, in.PaidOn)
	if err != nil {
		return Claim{}, fieldErr("paid_on", "date", "Must be a date (YYYY-MM-DD).")
	}
	var out Claim
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		c, err := s.lockClaim(ctx, q, p, id, true)
		if err != nil {
			return err
		}
		if c.Status != "approved" || c.PayrollRunID != nil || c.ApprovedMinor == nil {
			return errNotPayable
		}
		if paidOn.After(s.localToday(ctx, q, p.TenantID)) {
			return fieldErr("paid_on", "future", "The payment date can't be in the future.")
		}
		if err := q.ClSetPaid(ctx, sqlc.ClSetPaidParams{PaidOn: pgDate(paidOn), PaidMode: &in.Mode,
			PaymentRef: trimPtr(in.Reference), PaidBy: &p.UserID, TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		amount := *c.ApprovedMinor
		credit := acctBank
		if in.Mode == "cash" {
			credit = acctCash
		}
		if err := s.post(ctx, tx, p.TenantID, &p.UserID, GLEntry{BranchID: c.BranchID, On: paidOn, SourceType: srcPayroll,
			SourceID: &id, Memo: "Expense claim paid · " + c.EmployeeName + " · " + c.Title, Lines: []GLLine{
				{Key: acctReimburse, DebitMinor: amount}, {Key: credit, CreditMinor: amount}}}); err != nil {
			return err
		}
		if err := s.notifyClaim(ctx, tx, q, p, c, true, amount, "accounts", nil, paidOn.Format("2 Jan 2006")); err != nil {
			return err
		}
		if out, err = s.claim(ctx, q, p, id, false); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "payroll.claim.pay", "reimbursement_claim", id, &c.BranchID, map[string]any{"status": "approved"},
			map[string]any{"status": "paid", "paid_on": in.PaidOn, "mode": in.Mode, "reference": in.Reference, "amount_minor": amount}, m)
	})
	return out, err
}

// finishClaimApproval completes a claim decided from the approvals inbox: approved in full, paid with salary.
func (s *Service) finishClaimApproval(ctx context.Context, tx pgx.Tx, p *auth.Principal, id uuid.UUID, approve bool, note string) error {
	q := sqlc.New(tx)
	c, err := s.lockClaim(ctx, q, p, id, false)
	if err != nil {
		return err
	}
	if c.Status != "submitted" {
		return errClaimStatus
	}
	var n *string
	if note = strings.TrimSpace(note); note != "" {
		n = &note
	} else if !approve {
		r := "Rejected in the approval workflow."
		n = &r
	}
	return s.finishClaim(ctx, tx, q, p, c, approve, c.AmountMinor, "payroll", n, audit.Meta{})
}

// ── Payroll ──

// ClaimItem is an approved claim a run pays.
type ClaimItem struct {
	ID          uuid.UUID
	Title       string
	AmountMinor int64
}

// AddClaims puts approved claims on the slip as non-taxable earnings outside every pay base.
func (sl *Slip) AddClaims(items []ClaimItem) {
	for _, it := range items {
		if it.AmountMinor <= 0 {
			continue
		}
		sl.Lines = append(sl.Lines, Line{ComponentID: uuid.Nil, Code: CodeClaim, Name: "Reimbursement · " + it.Title,
			Kind: "earning", AmountMinor: it.AmountMinor})
		sl.GrossMinor += it.AmountMinor
		sl.NetMinor += it.AmountMinor
	}
}

// runClaims lets go of the claims a run carried and picks up every approved payroll claim of the branch's staff.
func runClaims(ctx context.Context, q *sqlc.Queries, tenantID, runID, branchID uuid.UUID) (map[uuid.UUID][]ClaimItem, error) {
	if err := q.ClRelease(ctx, sqlc.ClReleaseParams{TenantID: tenantID, PayrollRunID: &runID}); err != nil {
		return nil, err
	}
	rows, err := q.ClDue(ctx, sqlc.ClDueParams{TenantID: tenantID, BranchID: branchID})
	out := map[uuid.UUID][]ClaimItem{}
	for _, r := range rows {
		out[r.EmployeeID] = append(out[r.EmployeeID], ClaimItem{ID: r.ID, Title: r.Title, AmountMinor: r.ApprovedMinor})
	}
	return out, err
}

// linkClaims ties the claims paid on a payslip to it.
func linkClaims(ctx context.Context, q *sqlc.Queries, tenantID, runID, slipID uuid.UUID, items []ClaimItem) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(items))
	for i, it := range items {
		ids[i] = it.ID
	}
	return q.ClLink(ctx, sqlc.ClLinkParams{PayrollRunID: &runID, PayslipID: &slipID, TenantID: tenantID, Ids: ids})
}
