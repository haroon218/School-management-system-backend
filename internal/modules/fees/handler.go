package fees

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

type handler struct{ svc *Service }

type ctxFn[T any] func(context.Context, *auth.Principal, audit.Meta) (T, error)

func respond[T any](w http.ResponseWriter, r *http.Request, status int, fn ctxFn[T]) {
	out, err := fn(r.Context(), auth.MustPrincipal(r.Context()), audit.MetaFrom(r))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	if status == http.StatusNoContent {
		httpx.NoContent(w)
		return
	}
	httpx.JSON(w, status, out)
}

// body decodes + validates Req, then responds with fn(req).
func body[Req, T any](w http.ResponseWriter, r *http.Request, status int, fn func(context.Context, *auth.Principal, Req, audit.Meta) (T, error)) {
	var req Req
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	respond(w, r, status, func(ctx context.Context, p *auth.Principal, m audit.Meta) (T, error) { return fn(ctx, p, req, m) })
}

func pathID(r *http.Request, what string) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return uuid.Nil, apperr.NotFound(what)
	}
	return id, nil
}

// withID parses {id} and responds with fn(id).
func withID[T any](w http.ResponseWriter, r *http.Request, what string, status int, fn func(context.Context, *auth.Principal, uuid.UUID, audit.Meta) (T, error)) {
	id, err := pathID(r, what)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	respond(w, r, status, func(ctx context.Context, p *auth.Principal, m audit.Meta) (T, error) { return fn(ctx, p, id, m) })
}

// withIDBody parses {id} and the body and responds with fn(id, req).
func withIDBody[Req, T any](w http.ResponseWriter, r *http.Request, what string, status int, fn func(context.Context, *auth.Principal, uuid.UUID, Req, audit.Meta) (T, error)) {
	id, err := pathID(r, what)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	body(w, r, status, func(ctx context.Context, p *auth.Principal, req Req, m audit.Meta) (T, error) {
		return fn(ctx, p, id, req, m)
	})
}

func noValue(err error) (struct{}, error) { return struct{}{}, err }

func queryUUID(r *http.Request, key string) (*uuid.UUID, error) {
	s := r.URL.Query().Get(key)
	if s == "" {
		return nil, nil
	}
	id, err := uuid.Parse(s)
	if err != nil {
		return nil, apperr.BadRequest("invalid_"+key, key+" must be a UUID.")
	}
	return &id, nil
}

// ── Fee heads ────────────────────────────────────────────────────────────

func (h *handler) listHeads(w http.ResponseWriter, r *http.Request) {
	respond(w, r, http.StatusOK, func(ctx context.Context, p *auth.Principal, _ audit.Meta) ([]FeeHead, error) {
		return h.svc.ListHeads(ctx, p)
	})
}

func (h *handler) createHead(w http.ResponseWriter, r *http.Request) {
	body(w, r, http.StatusCreated, func(ctx context.Context, p *auth.Principal, in feeHeadRequest, m audit.Meta) (FeeHead, error) {
		return h.svc.SaveHead(ctx, p, nil, in, m)
	})
}

func (h *handler) seedHeads(w http.ResponseWriter, r *http.Request) {
	respond(w, r, http.StatusOK, func(ctx context.Context, p *auth.Principal, m audit.Meta) ([]FeeHead, error) {
		return h.svc.SeedDefaultHeads(ctx, p, m)
	})
}

func (h *handler) updateHead(w http.ResponseWriter, r *http.Request) {
	withIDBody(w, r, "Fee head", http.StatusOK, func(ctx context.Context, p *auth.Principal, id uuid.UUID, in feeHeadRequest, m audit.Meta) (FeeHead, error) {
		return h.svc.SaveHead(ctx, p, &id, in, m)
	})
}

func (h *handler) deleteHead(w http.ResponseWriter, r *http.Request) {
	withID(w, r, "Fee head", http.StatusNoContent, func(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (struct{}, error) {
		return noValue(h.svc.DeleteHead(ctx, p, id, m))
	})
}

// ── Structures ───────────────────────────────────────────────────────────

func (h *handler) listStructures(w http.ResponseWriter, r *http.Request) {
	var f StructureFilter
	var err error
	for key, dst := range map[string]**uuid.UUID{"branch_id": &f.BranchID, "academic_year_id": &f.AcademicYearID, "class_id": &f.ClassID} {
		if *dst, err = queryUUID(r, key); err != nil {
			httpx.Error(w, r, err)
			return
		}
	}
	respond(w, r, http.StatusOK, func(ctx context.Context, p *auth.Principal, _ audit.Meta) ([]StructureSummary, error) {
		return h.svc.ListStructures(ctx, p, f)
	})
}

func (h *handler) createStructure(w http.ResponseWriter, r *http.Request) {
	body(w, r, http.StatusCreated, h.svc.CreateStructure)
}

func (h *handler) getStructure(w http.ResponseWriter, r *http.Request) {
	withID(w, r, "Fee structure", http.StatusOK, func(ctx context.Context, p *auth.Principal, id uuid.UUID, _ audit.Meta) (Structure, error) {
		return h.svc.GetStructure(ctx, p, id)
	})
}

func (h *handler) updateStructure(w http.ResponseWriter, r *http.Request) {
	withIDBody(w, r, "Fee structure", http.StatusOK, h.svc.UpdateStructure)
}

func (h *handler) replaceLines(w http.ResponseWriter, r *http.Request) {
	withIDBody(w, r, "Fee structure", http.StatusOK, h.svc.ReplaceLines)
}

func (h *handler) deleteStructure(w http.ResponseWriter, r *http.Request) {
	withID(w, r, "Fee structure", http.StatusNoContent, func(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (struct{}, error) {
		return noValue(h.svc.DeleteStructure(ctx, p, id, m))
	})
}

// ── Installment plans ────────────────────────────────────────────────────

func (h *handler) createPlan(w http.ResponseWriter, r *http.Request) {
	withIDBody(w, r, "Fee structure", http.StatusCreated, func(ctx context.Context, p *auth.Principal, id uuid.UUID, in planRequest, m audit.Meta) (Plan, error) {
		return h.svc.SavePlan(ctx, p, &id, nil, in, m)
	})
}

func (h *handler) updatePlan(w http.ResponseWriter, r *http.Request) {
	withIDBody(w, r, "Installment plan", http.StatusOK, func(ctx context.Context, p *auth.Principal, id uuid.UUID, in planRequest, m audit.Meta) (Plan, error) {
		return h.svc.SavePlan(ctx, p, nil, &id, in, m)
	})
}

func (h *handler) deletePlan(w http.ResponseWriter, r *http.Request) {
	withID(w, r, "Installment plan", http.StatusNoContent, func(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (struct{}, error) {
		return noValue(h.svc.DeletePlan(ctx, p, id, m))
	})
}

// ── Discounts ────────────────────────────────────────────────────────────

func (h *handler) listDiscountTypes(w http.ResponseWriter, r *http.Request) {
	respond(w, r, http.StatusOK, func(ctx context.Context, p *auth.Principal, _ audit.Meta) ([]DiscountType, error) {
		return h.svc.ListDiscountTypes(ctx, p)
	})
}

func (h *handler) createDiscountType(w http.ResponseWriter, r *http.Request) {
	body(w, r, http.StatusCreated, func(ctx context.Context, p *auth.Principal, in discountTypeRequest, m audit.Meta) (DiscountType, error) {
		return h.svc.SaveDiscountType(ctx, p, nil, in, m)
	})
}

func (h *handler) updateDiscountType(w http.ResponseWriter, r *http.Request) {
	withIDBody(w, r, "Discount type", http.StatusOK, func(ctx context.Context, p *auth.Principal, id uuid.UUID, in discountTypeRequest, m audit.Meta) (DiscountType, error) {
		return h.svc.SaveDiscountType(ctx, p, &id, in, m)
	})
}

func (h *handler) deleteDiscountType(w http.ResponseWriter, r *http.Request) {
	withID(w, r, "Discount type", http.StatusNoContent, func(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (struct{}, error) {
		return noValue(h.svc.DeleteDiscountType(ctx, p, id, m))
	})
}

var discountStatuses = []string{"pending", "approved", "rejected", "revoked"}

func (h *handler) listStudentDiscounts(w http.ResponseWriter, r *http.Request) {
	f := StudentDiscountFilter{Status: r.URL.Query().Get("status")}
	if f.Status != "" && !containsStr(discountStatuses, f.Status) {
		httpx.Error(w, r, apperr.BadRequest("invalid_status", "status must be pending, approved, rejected or revoked."))
		return
	}
	var err error
	for key, dst := range map[string]**uuid.UUID{"student_id": &f.StudentID, "academic_year_id": &f.AcademicYearID} {
		if *dst, err = queryUUID(r, key); err != nil {
			httpx.Error(w, r, err)
			return
		}
	}
	respond(w, r, http.StatusOK, func(ctx context.Context, p *auth.Principal, _ audit.Meta) ([]StudentDiscount, error) {
		return h.svc.ListStudentDiscounts(ctx, p, f)
	})
}

func (h *handler) createStudentDiscount(w http.ResponseWriter, r *http.Request) {
	body(w, r, http.StatusCreated, h.svc.CreateStudentDiscount)
}

func (h *handler) decide(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		withIDBody(w, r, "Student discount", http.StatusOK, func(ctx context.Context, p *auth.Principal, id uuid.UUID, in decisionRequest, m audit.Meta) (StudentDiscount, error) {
			return h.svc.DecideStudentDiscount(ctx, p, id, action, in, m)
		})
	}
}

// ── Invoices ─────────────────────────────────────────────────────────────

func (h *handler) createBatch(w http.ResponseWriter, r *http.Request) {
	body(w, r, http.StatusAccepted, h.svc.CreateBatch)
}

func (h *handler) previewBatch(w http.ResponseWriter, r *http.Request) {
	body(w, r, http.StatusOK, h.svc.PreviewBatch)
}

func (h *handler) listBatches(w http.ResponseWriter, r *http.Request) {
	respond(w, r, http.StatusOK, func(ctx context.Context, p *auth.Principal, _ audit.Meta) ([]Batch, error) {
		return h.svc.ListBatches(ctx, p)
	})
}

func (h *handler) getBatch(w http.ResponseWriter, r *http.Request) {
	withID(w, r, "Invoice batch", http.StatusOK, func(ctx context.Context, p *auth.Principal, id uuid.UUID, _ audit.Meta) (Batch, error) {
		return h.svc.GetBatch(ctx, p, id)
	})
}

var invoiceStatuses = []string{"issued", "partially_paid", "paid", "void"}

func (h *handler) listInvoices(w http.ResponseWriter, r *http.Request) {
	f, err := invoiceFilter(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	page, err := httpx.ParsePage(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	items, meta, err := h.svc.ListInvoices(r.Context(), auth.MustPrincipal(r.Context()), f, page)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.List(w, items, meta)
}

func (h *handler) listInvoicesCSV(w http.ResponseWriter, r *http.Request) {
	f, err := invoiceFilter(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	p := auth.MustPrincipal(r.Context())
	httpx.ExportCSV(w, r, httpx.ExportName("invoices"), invoiceColumns,
		func(ctx context.Context, page httpx.PageParams) ([]InvoiceSummary, httpx.ListMeta, error) {
			return h.svc.ListInvoices(ctx, p, f, page)
		})
}

// invoiceFilter reads the list filters from the query.
func invoiceFilter(r *http.Request) (InvoiceFilter, error) {
	qs := r.URL.Query()
	f := InvoiceFilter{PeriodLabel: qs.Get("period"), Status: qs.Get("status"), Q: qs.Get("q"), Overdue: qs.Get("overdue") == "true"}
	if f.Status != "" && !containsStr(invoiceStatuses, f.Status) {
		return f, apperr.BadRequest("invalid_status", "status must be issued, partially_paid, paid or void.")
	}
	var err error
	for key, dst := range map[string]**uuid.UUID{
		"branch_id": &f.BranchID, "student_id": &f.StudentID, "batch_id": &f.BatchID, "academic_year_id": &f.AcademicYearID,
		"class_id": &f.ClassID, "section_id": &f.SectionID,
	} {
		if *dst, err = queryUUID(r, key); err != nil {
			return f, err
		}
	}
	return f, nil
}

func (h *handler) getInvoice(w http.ResponseWriter, r *http.Request) {
	withID(w, r, "Invoice", http.StatusOK, func(ctx context.Context, p *auth.Principal, id uuid.UUID, _ audit.Meta) (Invoice, error) {
		return h.svc.GetInvoice(ctx, p, id)
	})
}

func (h *handler) previewInvoice(w http.ResponseWriter, r *http.Request) {
	body(w, r, http.StatusOK, func(ctx context.Context, p *auth.Principal, in previewRequest, _ audit.Meta) (Preview, error) {
		return h.svc.PreviewInvoice(ctx, p, in)
	})
}

func (h *handler) voidInvoice(w http.ResponseWriter, r *http.Request) {
	withIDBody(w, r, "Invoice", http.StatusOK, h.svc.VoidInvoice)
}

// ── Payments ─────────────────────────────────────────────────────────────

func (h *handler) createPayment(w http.ResponseWriter, r *http.Request) {
	body(w, r, http.StatusCreated, func(ctx context.Context, p *auth.Principal, in paymentRequest, m audit.Meta) (Payment, error) {
		if in.IdempotencyKey == nil {
			if k := r.Header.Get("Idempotency-Key"); k != "" {
				in.IdempotencyKey = &k
			}
		}
		return h.svc.CreatePayment(ctx, p, in, m)
	})
}

func (h *handler) getPayment(w http.ResponseWriter, r *http.Request) {
	withID(w, r, "Payment", http.StatusOK, func(ctx context.Context, p *auth.Principal, id uuid.UUID, _ audit.Meta) (Payment, error) {
		return h.svc.GetPayment(ctx, p, id)
	})
}

func (h *handler) reversePayment(w http.ResponseWriter, r *http.Request) {
	withIDBody(w, r, "Payment", http.StatusOK, h.svc.ReversePayment)
}

var (
	paymentModes    = []string{"cash", "cheque", "bank_deposit", "bank_transfer", "card", "online", "wallet", "adjustment"}
	paymentStatuses = []string{"completed", "reversed"}
)

func (h *handler) listPayments(w http.ResponseWriter, r *http.Request) {
	f, err := paymentFilter(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	page, err := httpx.ParsePage(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	items, meta, err := h.svc.ListPayments(r.Context(), auth.MustPrincipal(r.Context()), f, page)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.List(w, items, meta)
}

func (h *handler) listPaymentsCSV(w http.ResponseWriter, r *http.Request) {
	f, err := paymentFilter(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	p := auth.MustPrincipal(r.Context())
	httpx.ExportCSV(w, r, httpx.ExportName("payments"), paymentColumns,
		func(ctx context.Context, page httpx.PageParams) ([]PaymentSummary, httpx.ListMeta, error) {
			return h.svc.ListPayments(ctx, p, f, page)
		})
}

// paymentFilter reads the list filters from the query.
func paymentFilter(r *http.Request) (PaymentFilter, error) {
	qs := r.URL.Query()
	f := PaymentFilter{Mode: qs.Get("mode"), Status: qs.Get("status"), Q: qs.Get("q")}
	if f.Mode != "" && !containsStr(paymentModes, f.Mode) {
		return f, apperr.BadRequest("invalid_mode", "Unknown payment mode.")
	}
	if f.Status != "" && !containsStr(paymentStatuses, f.Status) {
		return f, apperr.BadRequest("invalid_status", "status must be completed or reversed.")
	}
	var err error
	for key, dst := range map[string]**uuid.UUID{"branch_id": &f.BranchID, "student_id": &f.StudentID, "invoice_id": &f.InvoiceID} {
		if *dst, err = queryUUID(r, key); err != nil {
			return f, err
		}
	}
	for key, dst := range map[string]**time.Time{"from": &f.From, "to": &f.To} {
		if v := qs.Get(key); v != "" {
			d, err := time.Parse(time.DateOnly, v)
			if err != nil {
				return f, apperr.BadRequest("invalid_"+key, key+" must be a date (YYYY-MM-DD).")
			}
			if key == "to" {
				d = d.AddDate(0, 0, 1) // inclusive
			}
			*dst = &d
		}
	}
	return f, nil
}

func (h *handler) applyLateFees(w http.ResponseWriter, r *http.Request) {
	body(w, r, http.StatusOK, h.svc.ApplyLateFees)
}

func (h *handler) waiveFine(w http.ResponseWriter, r *http.Request) {
	withIDBody(w, r, "Invoice", http.StatusOK, h.svc.WaiveFine)
}

func (h *handler) studentLedger(w http.ResponseWriter, r *http.Request) {
	withID(w, r, "Student", http.StatusOK, func(ctx context.Context, p *auth.Principal, id uuid.UUID, _ audit.Meta) (Ledger, error) {
		return h.svc.StudentLedger(ctx, p, id)
	})
}

func (h *handler) familyLedger(w http.ResponseWriter, r *http.Request) {
	withID(w, r, "Guardian", http.StatusOK, func(ctx context.Context, p *auth.Principal, id uuid.UUID, _ audit.Meta) (Ledger, error) {
		return h.svc.FamilyLedger(ctx, p, id)
	})
}

func (h *handler) sendReminders(w http.ResponseWriter, r *http.Request) {
	body(w, r, http.StatusOK, h.svc.SendReminders)
}

func (h *handler) listDefaulters(w http.ResponseWriter, r *http.Request) {
	f, err := defaulterFilter(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	page, err := httpx.ParsePage(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	items, meta, err := h.svc.ListDefaulters(r.Context(), auth.MustPrincipal(r.Context()), f, page)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.List(w, items, meta)
}

func (h *handler) listDefaultersCSV(w http.ResponseWriter, r *http.Request) {
	f, err := defaulterFilter(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	p := auth.MustPrincipal(r.Context())
	httpx.ExportCSV(w, r, httpx.ExportName("fee-defaulters"), defaulterColumns,
		func(ctx context.Context, page httpx.PageParams) ([]Defaulter, httpx.ListMeta, error) {
			return h.svc.ListDefaulters(ctx, p, f, page)
		})
}

// defaulterFilter reads the list filters from the query.
func defaulterFilter(r *http.Request) (DefaulterFilter, error) {
	qs := r.URL.Query()
	f := DefaulterFilter{Q: qs.Get("q")}
	if v := qs.Get("min_days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 3650 {
			return f, apperr.BadRequest("invalid_min_days", "min_days must be a whole number of days (0–3650).")
		}
		f.MinDays = n
	}
	var err error
	for key, dst := range map[string]**uuid.UUID{
		"branch_id": &f.BranchID, "academic_year_id": &f.AcademicYearID, "class_id": &f.ClassID, "section_id": &f.SectionID,
	} {
		if *dst, err = queryUUID(r, key); err != nil {
			return f, err
		}
	}
	return f, nil
}

// ── Families ─────────────────────────────────────────────────────────────

func (h *handler) myFees(w http.ResponseWriter, r *http.Request) {
	id, err := queryUUID(r, "student_id")
	if err == nil && id == nil {
		err = apperr.BadRequest("student_id_required", "student_id is required.")
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	respond(w, r, http.StatusOK, func(ctx context.Context, p *auth.Principal, _ audit.Meta) (MyFees, error) {
		return h.svc.MyFees(ctx, p, *id)
	})
}

func (h *handler) myInvoice(w http.ResponseWriter, r *http.Request) {
	withID(w, r, "Invoice", http.StatusOK, func(ctx context.Context, p *auth.Principal, id uuid.UUID, _ audit.Meta) (Invoice, error) {
		return h.svc.MyInvoice(ctx, p, id)
	})
}

func (h *handler) myPayment(w http.ResponseWriter, r *http.Request) {
	withID(w, r, "Payment", http.StatusOK, func(ctx context.Context, p *auth.Principal, id uuid.UUID, _ audit.Meta) (Payment, error) {
		return h.svc.MyPayment(ctx, p, id)
	})
}
