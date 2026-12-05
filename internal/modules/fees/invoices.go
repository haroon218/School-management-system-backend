package fees

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// ── API types ────────────────────────────────────────────────────────────

type periodRequest struct {
	Kind           string  `json:"kind" validate:"required,oneof=monthly installment"`
	Month          *string `json:"month" validate:"omitempty,datetime=2006-01"`         // monthly
	InstallmentSeq *int    `json:"installment_seq" validate:"omitempty,min=1,max=24"`   // installment
	IssueDate      *string `json:"issue_date" validate:"omitempty,datetime=2006-01-02"` // default today
	DueDate        *string `json:"due_date" validate:"omitempty,datetime=2006-01-02"`   // monthly override
}

type batchRequest struct {
	BranchID       string   `json:"branch_id" validate:"required,uuid"`
	AcademicYearID string   `json:"academic_year_id" validate:"required,uuid"`
	ClassIDs       []string `json:"class_ids" validate:"max=100,dive,uuid"`
	SectionIDs     []string `json:"section_ids" validate:"max=200,dive,uuid"`
	periodRequest
}

type previewRequest struct {
	StudentID      string `json:"student_id" validate:"required,uuid"`
	AcademicYearID string `json:"academic_year_id" validate:"required,uuid"`
	periodRequest
}

type voidRequest struct {
	Reason string `json:"reason" validate:"required,min=3,max=500"`
}

type batchScope struct {
	ClassIDs   []uuid.UUID `json:"class_ids,omitempty"`
	SectionIDs []uuid.UUID `json:"section_ids,omitempty"`
}

// Skipped explains why a student got no invoice in a batch.
type Skipped struct {
	StudentID   uuid.UUID `json:"student_id"`
	StudentName string    `json:"student_name"`
	Reason      string    `json:"reason"` // already_invoiced | no_fee_structure | billed_monthly | billed_by_installment | nothing_due | no_such_installment
}

// Batch is an invoice generation run.
type Batch struct {
	ID             uuid.UUID  `json:"id"`
	BranchID       uuid.UUID  `json:"branch_id"`
	AcademicYearID uuid.UUID  `json:"academic_year_id"`
	Kind           string     `json:"kind"`
	PeriodLabel    string     `json:"period_label"`
	IssueDate      Date       `json:"issue_date"`
	Scope          batchScope `json:"scope"`
	Status         string     `json:"status"`
	TotalInvoices  int32      `json:"total_invoices"`
	TotalNetMinor  int64      `json:"total_net_minor"`
	Skipped        []Skipped  `json:"skipped"`
	Error          *string    `json:"error"`
	CreatedBy      *uuid.UUID `json:"created_by"`
	CreatedAt      time.Time  `json:"created_at"`
	FinishedAt     *time.Time `json:"finished_at"`
}

// InvoiceSummary is a row in the invoice list.
type InvoiceSummary struct {
	ID             uuid.UUID  `json:"id"`
	BranchID       uuid.UUID  `json:"branch_id"`
	AcademicYearID uuid.UUID  `json:"academic_year_id"`
	StudentID      uuid.UUID  `json:"student_id"`
	StudentName    string     `json:"student_name"`
	AdmissionNo    string     `json:"admission_no"`
	BatchID        *uuid.UUID `json:"batch_id"`
	Number         string     `json:"number"`
	PeriodLabel    string     `json:"period_label"`
	IssueDate      Date       `json:"issue_date"`
	DueDate        Date       `json:"due_date"`
	GrossMinor     int64      `json:"gross_minor"`
	DiscountMinor  int64      `json:"discount_minor"`
	FineMinor      int64      `json:"fine_minor"`
	NetMinor       int64      `json:"net_minor"`
	PaidMinor      int64      `json:"paid_minor"`
	BalanceMinor   int64      `json:"balance_minor"`
	Status         string     `json:"status"`
	CreatedAt      time.Time  `json:"created_at"`
}

// InvoiceLine is a billed fee.
type InvoiceLine struct {
	ID                uuid.UUID         `json:"id,omitempty"`
	FeeHeadID         uuid.UUID         `json:"fee_head_id"`
	FeeHeadCode       string            `json:"fee_head_code,omitempty"`
	Description       string            `json:"description"`
	GrossMinor        int64             `json:"gross_minor"`
	DiscountMinor     int64             `json:"discount_minor"`
	NetMinor          int64             `json:"net_minor"`
	DiscountBreakdown []AppliedDiscount `json:"discount_breakdown"`
}

// Invoice is an invoice with lines.
type Invoice struct {
	InvoiceSummary
	EnrollmentID   uuid.UUID     `json:"enrollment_id"`
	FeeStructureID *uuid.UUID    `json:"fee_structure_id"`
	VoidedReason   *string       `json:"voided_reason"`
	VoidedBy       *uuid.UUID    `json:"voided_by"`
	VoidedAt       *time.Time    `json:"voided_at"`
	Lines          []InvoiceLine `json:"lines"`
	Fines          []InvoiceFine `json:"fines"`
}

// Preview is what an invoice would look like, without issuing it.
type Preview struct {
	StudentID      uuid.UUID     `json:"student_id"`
	FeeStructureID *uuid.UUID    `json:"fee_structure_id"`
	PeriodLabel    string        `json:"period_label"`
	IssueDate      *Date         `json:"issue_date"`
	DueDate        *Date         `json:"due_date"`
	GrossMinor     int64         `json:"gross_minor"`
	DiscountMinor  int64         `json:"discount_minor"`
	NetMinor       int64         `json:"net_minor"`
	Lines          []InvoiceLine `json:"lines"`
	SkipReason     string        `json:"skip_reason,omitempty"`
}

var (
	errBatchFound   = apperr.NotFound("Invoice batch")
	errInvoiceFound = apperr.NotFound("Invoice")
	errVoidPaid     = apperr.Rule("invoice_has_payments", "Only unpaid issued invoices can be voided; reverse the payments or issue a credit note.")
)

func (s *Service) parsePeriod(ctx context.Context, tenantID uuid.UUID, in periodRequest) (period, error) {
	pd := period{kind: in.Kind}
	if in.IssueDate == nil {
		pd.issue = s.today(ctx, tenantID)
	} else {
		pd.issue, _ = time.Parse(time.DateOnly, *in.IssueDate)
	}
	switch in.Kind {
	case "monthly":
		if in.Month == nil {
			return pd, fieldErr("month", "required", "Choose the month to bill (YYYY-MM).")
		}
		pd.month, _ = time.Parse("2006-01", *in.Month)
		if in.DueDate != nil {
			d, _ := time.Parse(time.DateOnly, *in.DueDate)
			pd.due = &d
		}
	default:
		if in.InstallmentSeq == nil {
			return pd, fieldErr("installment_seq", "required", "Choose the installment to bill.")
		}
		pd.seq = *in.InstallmentSeq
	}
	return pd, nil
}

// ── Batches ──────────────────────────────────────────────────────────────

func batchOut(r sqlc.GetInvoiceBatchRow) Batch {
	b := Batch{
		ID: r.ID, BranchID: r.BranchID, AcademicYearID: r.AcademicYearID, Kind: r.Kind, PeriodLabel: r.PeriodLabel,
		IssueDate: Date{r.IssueDate.Time}, Status: r.Status, TotalInvoices: r.TotalInvoices, TotalNetMinor: r.TotalNetMinor,
		Error: r.Error, CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt, FinishedAt: r.FinishedAt, Skipped: []Skipped{},
	}
	_ = json.Unmarshal(r.Scope, &b.Scope)
	_ = json.Unmarshal(r.Skipped, &b.Skipped)
	return b
}

// CreateBatch queues invoice generation for a branch (optionally some classes/sections).
func (s *Service) CreateBatch(ctx context.Context, p *auth.Principal, in batchRequest, m audit.Meta) (Batch, error) {
	branchID, _ := uuid.Parse(in.BranchID)
	yearID, _ := uuid.Parse(in.AcademicYearID)
	if !p.CanAccessBranch(branchID) {
		return Batch{}, errBranchScope
	}
	pd, err := s.parsePeriod(ctx, p.TenantID, in.periodRequest)
	if err != nil {
		return Batch{}, err
	}
	scope := batchScope{}
	for _, c := range in.ClassIDs {
		scope.ClassIDs = append(scope.ClassIDs, uuid.MustParse(c))
	}
	for _, c := range in.SectionIDs {
		scope.SectionIDs = append(scope.SectionIDs, uuid.MustParse(c))
	}
	var out Batch
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		bc, err := s.newBillingContext(ctx, q, p.TenantID, branchID, yearID)
		if err != nil {
			return err
		}
		if err := bc.checkPeriod(pd); err != nil {
			return err
		}
		arg := sqlc.InsertInvoiceBatchParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID, BranchID: branchID, AcademicYearID: yearID, Kind: pd.kind,
			PeriodLabel: pd.label(), IssueDate: pgDate(pd.issue), CreatedBy: &p.UserID,
		}
		arg.Scope, _ = json.Marshal(scope)
		if pd.kind == "monthly" {
			arg.Month = pgDate(pd.month)
			if pd.due != nil {
				arg.DueDate = pgDate(*pd.due)
			}
		} else {
			seq := int16(pd.seq) //nolint:gosec // ≤ 24
			arg.InstallmentSeq = &seq
		}
		if err := q.InsertInvoiceBatch(ctx, arg); err != nil {
			return err
		}
		if err := s.jobs.InsertTx(ctx, tx, batchArgs{TenantID: p.TenantID, BatchID: arg.ID}, &river.InsertOpts{MaxAttempts: 5}); err != nil {
			return err
		}
		r, err := q.GetInvoiceBatch(ctx, sqlc.GetInvoiceBatchParams{TenantID: p.TenantID, ID: arg.ID})
		if err != nil {
			return err
		}
		out = batchOut(r)
		return s.audit(ctx, tx, p, "fees.invoice_batch.create", "invoice_batch", arg.ID, &branchID, nil, out, m)
	})
	return out, err
}

// GetBatch returns a batch.
func (s *Service) GetBatch(ctx context.Context, p *auth.Principal, id uuid.UUID) (Batch, error) {
	var out Batch
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		r, err := q.GetInvoiceBatch(ctx, sqlc.GetInvoiceBatchParams{TenantID: p.TenantID, ID: id})
		if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(r.BranchID)) {
			return errBatchFound
		}
		out = batchOut(r)
		return err
	})
	return out, err
}

// ListBatches returns the 50 latest batches.
func (s *Service) ListBatches(ctx context.Context, p *auth.Principal) ([]Batch, error) {
	arg := sqlc.ListInvoiceBatchesParams{TenantID: p.TenantID}
	if len(p.BranchIDs) > 0 {
		arg.BranchIds = p.BranchIDs
	}
	out := []Batch{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.ListInvoiceBatches(ctx, arg)
		for _, r := range rows {
			out = append(out, batchOut(sqlc.GetInvoiceBatchRow(r)))
		}
		return err
	})
	return out, err
}

type batchArgs struct {
	TenantID uuid.UUID `json:"tenant_id"`
	BatchID  uuid.UUID `json:"batch_id"`
}

func (batchArgs) Kind() string { return "fees.invoice_batch" }

type batchWorker struct {
	river.WorkerDefaults[batchArgs]
	svc *Service
}

func (w *batchWorker) Timeout(*river.Job[batchArgs]) time.Duration { return 30 * time.Minute }

func (w *batchWorker) Work(ctx context.Context, job *river.Job[batchArgs]) error {
	err := w.svc.runBatch(ctx, job.Args)
	if err != nil && job.Attempt >= job.MaxAttempts {
		msg := "Generation stopped because of an internal error; run the batch again (already issued invoices are kept)."
		now := w.svc.clock.Now()
		_ = database.WithTenantTx(ctx, w.svc.db, job.Args.TenantID, func(ctx context.Context, tx pgx.Tx) error {
			return sqlc.New(tx).FinishInvoiceBatch(ctx, sqlc.FinishInvoiceBatchParams{
				Status: "failed", Skipped: []byte("[]"), Error: &msg, FinishedAt: &now, TenantID: job.Args.TenantID, ID: job.Args.BatchID,
			})
		})
	}
	return err
}

var errBatchStale = errors.New("batch not runnable")

// runBatch issues one invoice per billable student, each in its own transaction, so a retry resumes where it
// stopped (already-invoiced students are skipped by the period's unique key).
func (s *Service) runBatch(ctx context.Context, a batchArgs) error {
	var (
		b   sqlc.GetInvoiceBatchRow
		bc  *billingContext
		ens []sqlc.BillableEnrollmentsRow
		p   = &auth.Principal{TenantID: a.TenantID}
		pd  period
	)
	err := database.WithTenantTx(ctx, s.db, a.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		var err error
		if b, err = q.GetInvoiceBatch(ctx, sqlc.GetInvoiceBatchParams{TenantID: a.TenantID, ID: a.BatchID}); err != nil {
			return err
		}
		if n, err := q.StartInvoiceBatch(ctx, sqlc.StartInvoiceBatchParams{TenantID: a.TenantID, ID: a.BatchID}); err != nil {
			return err
		} else if n == 0 {
			return errBatchStale
		}
		if b.CreatedBy != nil {
			p.UserID = *b.CreatedBy
		}
		if bc, err = s.newBillingContext(ctx, q, a.TenantID, b.BranchID, b.AcademicYearID); err != nil {
			return err
		}
		var scope batchScope
		_ = json.Unmarshal(b.Scope, &scope)
		pd = period{kind: b.Kind, month: b.Month.Time, issue: b.IssueDate.Time}
		if b.InstallmentSeq != nil {
			pd.seq = int(*b.InstallmentSeq)
		}
		if b.DueDate.Valid {
			pd.due = &b.DueDate.Time
		}
		ens, err = q.BillableEnrollments(ctx, sqlc.BillableEnrollmentsParams{
			TenantID: a.TenantID, AcademicYearID: b.AcademicYearID, BranchID: b.BranchID,
			ClassIds: nilIfEmpty(scope.ClassIDs), SectionIds: nilIfEmpty(scope.SectionIDs),
		})
		return err
	})
	if errors.Is(err, errBatchStale) {
		return nil
	}
	if err != nil {
		var ae *apperr.Error
		if errors.As(err, &ae) { // e.g. the year was closed meanwhile: a business failure, not worth retrying
			return s.finishBatch(ctx, a, "failed", 0, 0, []Skipped{}, &ae.Message)
		}
		return err
	}
	var count int32
	var total int64
	skipped := []Skipped{}
	for _, e := range ens {
		err := database.WithTenantTx(ctx, s.db, a.TenantID, func(ctx context.Context, tx pgx.Tx) error {
			q := sqlc.New(tx)
			d, reason, err := s.build(ctx, q, p, bc, e, pd)
			if err != nil {
				return err
			}
			if d == nil {
				if reason != "already_invoiced" {
					skipped = append(skipped, Skipped{StudentID: e.StudentID, StudentName: e.FullName, Reason: reason})
				}
				return nil
			}
			if _, err := s.issue(ctx, tx, q, p, bc, d, &a.BatchID); err != nil {
				return err
			}
			count, total = count+1, total+d.totals.NetMinor
			return nil
		})
		if err != nil {
			return err
		}
	}
	// Totals count every invoice of this batch, including ones issued by an earlier attempt.
	return s.finishBatch(ctx, a, "done", count, total, skipped, nil)
}

func (s *Service) finishBatch(ctx context.Context, a batchArgs, status string, count int32, total int64, skipped []Skipped, msg *string) error {
	raw, _ := json.Marshal(skipped)
	now := s.clock.Now()
	return database.WithTenantTx(ctx, s.db, a.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		if status == "done" {
			t, err := q.BatchTotals(ctx, sqlc.BatchTotalsParams{TenantID: a.TenantID, BatchID: &a.BatchID})
			if err != nil {
				return err
			}
			count, total = t.Invoices, t.NetMinor
		}
		return q.FinishInvoiceBatch(ctx, sqlc.FinishInvoiceBatchParams{
			Status: status, TotalInvoices: count, TotalNetMinor: total, Skipped: raw, Error: msg, FinishedAt: &now,
			TenantID: a.TenantID, ID: a.BatchID,
		})
	})
}

func nilIfEmpty(ids []uuid.UUID) []uuid.UUID {
	if len(ids) == 0 {
		return nil
	}
	return ids
}

// ── Preview ──────────────────────────────────────────────────────────────

// PreviewInvoice computes a student's invoice for a period without issuing it.
func (s *Service) PreviewInvoice(ctx context.Context, p *auth.Principal, in previewRequest) (Preview, error) {
	studentID, _ := uuid.Parse(in.StudentID)
	yearID, _ := uuid.Parse(in.AcademicYearID)
	pd, err := s.parsePeriod(ctx, p.TenantID, in.periodRequest)
	if err != nil {
		return Preview{}, err
	}
	out := Preview{StudentID: studentID, PeriodLabel: pd.label(), Lines: []InvoiceLine{}}
	err = s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		st, err := q.FeesStudent(ctx, sqlc.FeesStudentParams{TenantID: p.TenantID, ID: studentID})
		if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(st.BranchID)) {
			return fieldErr("student_id", "exists", "Student not found.")
		}
		if err != nil {
			return err
		}
		bc, err := s.newBillingContext(ctx, q, p.TenantID, st.BranchID, yearID)
		if err != nil {
			return err
		}
		if err := bc.checkPeriod(pd); err != nil {
			return err
		}
		ens, err := q.BillableEnrollments(ctx, sqlc.BillableEnrollmentsParams{
			TenantID: p.TenantID, AcademicYearID: yearID, BranchID: st.BranchID, StudentID: &studentID,
		})
		if err != nil {
			return err
		}
		if len(ens) == 0 {
			out.SkipReason = "not_enrolled"
			return nil
		}
		d, reason, err := s.build(ctx, q, p, bc, ens[0], pd)
		if err != nil || d == nil {
			out.SkipReason = reason
			return err
		}
		out.FeeStructureID = &d.structureID
		out.IssueDate, out.DueDate = &Date{d.issue}, &Date{d.due}
		out.GrossMinor, out.DiscountMinor, out.NetMinor = d.totals.GrossMinor, d.totals.DiscountMinor, d.totals.NetMinor
		for _, l := range d.lines {
			out.Lines = append(out.Lines, InvoiceLine{
				FeeHeadID: l.FeeHeadID, Description: l.Description, GrossMinor: l.GrossMinor, DiscountMinor: l.DiscountMinor,
				NetMinor: l.NetMinor, DiscountBreakdown: l.Breakdown,
			})
		}
		return nil
	})
	return out, err
}

// BatchPreviewClass is one class's share of a batch preview.
type BatchPreviewClass struct {
	ClassID       uuid.UUID `json:"class_id"`
	Invoices      int       `json:"invoices"`
	GrossMinor    int64     `json:"gross_minor"`
	DiscountMinor int64     `json:"discount_minor"`
	NetMinor      int64     `json:"net_minor"`
}

// BatchPreview is what a batch would issue, computed without writing anything.
type BatchPreview struct {
	PeriodLabel     string              `json:"period_label"`
	IssueDate       Date                `json:"issue_date"`
	Students        int                 `json:"students"`
	Invoices        int                 `json:"invoices"`
	AlreadyInvoiced int                 `json:"already_invoiced"`
	GrossMinor      int64               `json:"gross_minor"`
	DiscountMinor   int64               `json:"discount_minor"`
	NetMinor        int64               `json:"net_minor"`
	Classes         []BatchPreviewClass `json:"classes"`
	Skipped         []Skipped           `json:"skipped"`
}

// PreviewBatch computes the totals a batch would issue for the same request, per class, without issuing.
func (s *Service) PreviewBatch(ctx context.Context, p *auth.Principal, in batchRequest, _ audit.Meta) (BatchPreview, error) {
	branchID, _ := uuid.Parse(in.BranchID)
	yearID, _ := uuid.Parse(in.AcademicYearID)
	if !p.CanAccessBranch(branchID) {
		return BatchPreview{}, errBranchScope
	}
	pd, err := s.parsePeriod(ctx, p.TenantID, in.periodRequest)
	if err != nil {
		return BatchPreview{}, err
	}
	var classIDs, sectionIDs []uuid.UUID
	for _, c := range in.ClassIDs {
		classIDs = append(classIDs, uuid.MustParse(c))
	}
	for _, c := range in.SectionIDs {
		sectionIDs = append(sectionIDs, uuid.MustParse(c))
	}
	out := BatchPreview{PeriodLabel: pd.label(), IssueDate: Date{pd.issue}, Classes: []BatchPreviewClass{}, Skipped: []Skipped{}}
	err = s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		bc, err := s.newBillingContext(ctx, q, p.TenantID, branchID, yearID)
		if err != nil {
			return err
		}
		if err := bc.checkPeriod(pd); err != nil {
			return err
		}
		ens, err := q.BillableEnrollments(ctx, sqlc.BillableEnrollmentsParams{
			TenantID: p.TenantID, AcademicYearID: yearID, BranchID: branchID,
			ClassIds: nilIfEmpty(classIDs), SectionIds: nilIfEmpty(sectionIDs),
		})
		if err != nil {
			return err
		}
		out.Students = len(ens)
		byClass := map[uuid.UUID]int{}
		for _, e := range ens {
			d, reason, err := s.build(ctx, q, p, bc, e, pd)
			if err != nil {
				return err
			}
			if d == nil {
				if reason == "already_invoiced" {
					out.AlreadyInvoiced++
				} else {
					out.Skipped = append(out.Skipped, Skipped{StudentID: e.StudentID, StudentName: e.FullName, Reason: reason})
				}
				continue
			}
			i, ok := byClass[e.ClassID]
			if !ok {
				i = len(out.Classes)
				byClass[e.ClassID] = i
				out.Classes = append(out.Classes, BatchPreviewClass{ClassID: e.ClassID})
			}
			c := &out.Classes[i]
			c.Invoices++
			c.GrossMinor += d.totals.GrossMinor
			c.DiscountMinor += d.totals.DiscountMinor
			c.NetMinor += d.totals.NetMinor
			out.Invoices++
			out.GrossMinor += d.totals.GrossMinor
			out.DiscountMinor += d.totals.DiscountMinor
			out.NetMinor += d.totals.NetMinor
		}
		return nil
	})
	return out, err
}

// ── Invoices ─────────────────────────────────────────────────────────────

// InvoiceFilter narrows the invoice list.
type InvoiceFilter struct {
	BranchID, StudentID, BatchID, AcademicYearID, ClassID, SectionID *uuid.UUID
	PeriodLabel, Status, Q                                           string
	Overdue                                                          bool // due date passed with a balance left
}

func deref(v *int64) int64 {
	if v == nil {
		return 0
	}
	return *v
}

// ListInvoices returns invoices newest first (keyset-paginated).
func (s *Service) ListInvoices(ctx context.Context, p *auth.Principal, f InvoiceFilter, page httpx.PageParams) ([]InvoiceSummary, httpx.ListMeta, error) {
	arg := sqlc.ListInvoicesParams{
		TenantID: p.TenantID, BranchID: f.BranchID, StudentID: f.StudentID, BatchID: f.BatchID, AcademicYearID: f.AcademicYearID,
		ClassID: f.ClassID, SectionID: f.SectionID,
		Lim: int32(page.Limit + 1), //nolint:gosec // ≤ 101
	}
	if f.Overdue {
		arg.OverdueOn = pgDate(s.today(ctx, p.TenantID))
	}
	if len(p.BranchIDs) > 0 {
		arg.BranchIds = p.BranchIDs
	}
	for _, x := range []struct {
		v   string
		dst **string
	}{{f.PeriodLabel, &arg.PeriodLabel}, {f.Status, &arg.Status}, {f.Q, &arg.Q}} {
		if x.v != "" {
			v := x.v
			*x.dst = &v
		}
	}
	if page.Cursor != nil {
		arg.CursorTs, arg.CursorID = &page.Cursor.T, &page.Cursor.ID
	}
	out := []InvoiceSummary{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.ListInvoices(ctx, arg)
		for _, r := range rows {
			out = append(out, InvoiceSummary{
				ID: r.ID, BranchID: r.BranchID, AcademicYearID: r.AcademicYearID, StudentID: r.StudentID, StudentName: r.StudentName,
				AdmissionNo: r.AdmissionNo, BatchID: r.BatchID, Number: r.Number, PeriodLabel: r.PeriodLabel,
				IssueDate: Date{r.IssueDate.Time}, DueDate: Date{r.DueDate.Time}, GrossMinor: r.GrossMinor,
				DiscountMinor: r.DiscountMinor, FineMinor: r.FineMinor, NetMinor: r.NetMinor, PaidMinor: r.PaidMinor,
				BalanceMinor: deref(r.BalanceMinor), Status: r.Status, CreatedAt: r.CreatedAt,
			})
		}
		return err
	})
	if err != nil {
		return nil, httpx.ListMeta{}, err
	}
	meta := httpx.ListMeta{Limit: page.Limit}
	if len(out) > page.Limit {
		out = out[:page.Limit]
		last := out[len(out)-1]
		meta.HasMore, meta.NextCursor = true, httpx.Cursor{T: last.CreatedAt, ID: last.ID}.Encode()
	}
	return out, meta, nil
}

// GetInvoice returns an invoice with its lines.
func (s *Service) GetInvoice(ctx context.Context, p *auth.Principal, id uuid.UUID) (Invoice, error) {
	var out Invoice
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = loadInvoice(ctx, q, p, id)
		return err
	})
	return out, err
}

func loadInvoice(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Invoice, error) {
	r, err := q.GetInvoice(ctx, sqlc.GetInvoiceParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(r.BranchID)) {
		return Invoice{}, errInvoiceFound
	}
	if err != nil {
		return Invoice{}, err
	}
	out := Invoice{
		InvoiceSummary: InvoiceSummary{
			ID: r.ID, BranchID: r.BranchID, AcademicYearID: r.AcademicYearID, StudentID: r.StudentID, StudentName: r.StudentName,
			AdmissionNo: r.AdmissionNo, BatchID: r.BatchID, Number: r.Number, PeriodLabel: r.PeriodLabel,
			IssueDate: Date{r.IssueDate.Time}, DueDate: Date{r.DueDate.Time}, GrossMinor: r.GrossMinor,
			DiscountMinor: r.DiscountMinor, FineMinor: r.FineMinor, NetMinor: r.NetMinor, PaidMinor: r.PaidMinor,
			BalanceMinor: deref(r.BalanceMinor), Status: r.Status, CreatedAt: r.CreatedAt,
		},
		EnrollmentID: r.EnrollmentID, FeeStructureID: r.FeeStructureID, VoidedReason: r.VoidedReason, VoidedBy: r.VoidedBy,
		VoidedAt: r.VoidedAt, Lines: []InvoiceLine{}, Fines: []InvoiceFine{},
	}
	fines, err := q.ListInvoiceFines(ctx, sqlc.ListInvoiceFinesParams{TenantID: p.TenantID, InvoiceID: id})
	if err != nil {
		return out, err
	}
	for _, f := range fines {
		out.Fines = append(out.Fines, InvoiceFine(f))
	}
	lines, err := q.ListInvoiceLines(ctx, sqlc.ListInvoiceLinesParams{TenantID: p.TenantID, InvoiceID: id})
	if err != nil {
		return out, err
	}
	for _, l := range lines {
		il := InvoiceLine{
			ID: l.ID, FeeHeadID: l.FeeHeadID, FeeHeadCode: l.FeeHeadCode, Description: l.Description, GrossMinor: l.GrossMinor,
			DiscountMinor: l.DiscountMinor, NetMinor: l.NetMinor, DiscountBreakdown: []AppliedDiscount{},
		}
		_ = json.Unmarshal(l.DiscountBreakdown, &il.DiscountBreakdown)
		out.Lines = append(out.Lines, il)
	}
	return out, nil
}

// VoidInvoice cancels an unpaid issued invoice (the period can then be invoiced again).
func (s *Service) VoidInvoice(ctx context.Context, p *auth.Principal, id uuid.UUID, in voidRequest, m audit.Meta) (Invoice, error) {
	var out Invoice
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := loadInvoice(ctx, q, p, id)
		if err != nil {
			return err
		}
		now := s.clock.Now()
		reason := in.Reason
		n, err := q.VoidInvoice(ctx, sqlc.VoidInvoiceParams{Reason: &reason, VoidedBy: &p.UserID, VoidedAt: &now, TenantID: p.TenantID, ID: id})
		if err != nil {
			return err
		}
		if n == 0 {
			return errVoidPaid
		}
		if err := s.post(ctx, tx, p.TenantID, &p.UserID, GLEntry{BranchID: before.BranchID, On: s.today(ctx, p.TenantID),
			SourceType: srcInvoice, SourceID: &id, Memo: "Invoice " + before.Number + " voided", Lines: []GLLine{
				dr(acctFeeIncome, before.GrossMinor), dr(acctFineIncome, before.FineMinor),
				cr(acctDiscounts, before.DiscountMinor), cr(acctReceivable, before.NetMinor)}}); err != nil {
			return err
		}
		if out, err = loadInvoice(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "fees.invoice.void", "invoice", id, &before.BranchID, before.InvoiceSummary, out.InvoiceSummary, m)
	})
	return out, err
}
