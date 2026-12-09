package inventory

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Vendors lists active vendors to order from (kept in Accounts).
func (s *Service) Vendors(ctx context.Context, p *auth.Principal, q string) ([]Vendor, error) {
	out := []Vendor{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, db *sqlc.Queries) error {
		rows, err := db.PoVendors(ctx, sqlc.PoVendorsParams{TenantID: p.TenantID, Q: strings.TrimSpace(q)})
		for _, r := range rows {
			out = append(out, Vendor{ID: r.ID, Name: r.Name, Phone: r.Phone})
		}
		return err
	})
	return out, err
}

func poOf(r sqlc.PoListRow) PurchaseOrder {
	o := PurchaseOrder{ID: r.ID, BranchID: r.BranchID, PONo: r.PoNo, VendorID: r.VendorID, VendorName: r.VendorName,
		StoreID: r.StoreID, StoreName: r.StoreName, OrderDate: Date{r.OrderDate.Time}, Status: r.Status, Notes: r.Notes,
		CreatedByName: r.CreatedByName, OrderedAt: r.OrderedAt, ClosedAt: r.ClosedAt, CreatedAt: r.CreatedAt,
		LineCount: r.Lines, TotalMinor: r.TotalMinor, ReceivedMinor: r.ReceivedMinor}
	if r.ExpectedDate.Valid {
		o.ExpectedDate = &Date{r.ExpectedDate.Time}
	}
	return o
}

func (s *Service) order(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (PurchaseOrder, error) {
	rows, err := q.PoList(ctx, sqlc.PoListParams{TenantID: p.TenantID, ID: &id, BranchIds: p.BranchIDs})
	if err != nil {
		return PurchaseOrder{}, err
	}
	if len(rows) == 0 {
		return PurchaseOrder{}, errPO
	}
	o := poOf(rows[0])
	lines, err := q.PoLines(ctx, sqlc.PoLinesParams{TenantID: p.TenantID, PoID: id})
	if err != nil {
		return o, err
	}
	o.Lines = make([]POLine, len(lines))
	for i, l := range lines {
		pending := fromMilli(max(milli(l.Qty)-milli(l.ReceivedQty), 0))
		o.Lines[i] = POLine{LineNo: l.LineNo, ItemID: l.ItemID, ItemName: l.ItemName, UnitSymbol: l.UnitSymbol,
			Decimals: l.Decimals, Qty: l.Qty, UnitCostMinor: l.UnitCostMinor,
			ValueMinor: divRound(milli(l.Qty)*l.UnitCostMinor, 1000), ReceivedQty: l.ReceivedQty, PendingQty: pending}
	}
	recs, err := q.PoReceipts(ctx, sqlc.PoReceiptsParams{TenantID: p.TenantID, PoID: &id})
	o.Receipts = make([]Receipt, len(recs))
	for i, r := range recs {
		o.Receipts[i] = Receipt{EntryID: r.ID, EntryNo: r.EntryNo, ReceivedOn: Date{r.EntryDate.Time}, Reference: r.Reference,
			ValueMinor: r.ValueMinor, BillID: r.BillID, BillNumber: r.BillNumber, BillStatus: r.BillStatus,
			CreatedByName: r.CreatedByName, CreatedAt: r.CreatedAt}
	}
	return o, err
}

// PurchaseOrders lists orders, newest first.
func (s *Service) PurchaseOrders(ctx context.Context, p *auth.Principal, f POFilter) ([]PurchaseOrder, error) {
	out := []PurchaseOrder{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.PoList(ctx, sqlc.PoListParams{TenantID: p.TenantID, VendorID: f.VendorID, StoreID: f.StoreID,
			Status: f.Status, Q: f.Q, BranchIds: p.BranchIDs})
		for _, r := range rows {
			out = append(out, poOf(r))
		}
		return err
	})
	return out, err
}

// PurchaseOrder returns an order with its lines and receipts.
func (s *Service) PurchaseOrder(ctx context.Context, p *auth.Principal, id uuid.UUID) (PurchaseOrder, error) {
	var out PurchaseOrder
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = s.order(ctx, q, p, id)
		return err
	})
	return out, err
}

// poIn is a checked order request.
type poIn struct {
	store    Store
	vendorID uuid.UUID
	date     time.Time
	expected *time.Time
	lines    []poLineRequest
}

func (s *Service) checkPO(ctx context.Context, q *sqlc.Queries, p *auth.Principal, in poRequest) (poIn, error) {
	var out poIn
	out.date, _ = time.Parse(time.DateOnly, in.OrderDate)
	if v := trimPtr(in.ExpectedDate); v != nil {
		d, _ := time.Parse(time.DateOnly, *v)
		if d.Before(out.date) {
			return out, errExpectedDate
		}
		out.expected = &d
	}
	out.vendorID = uuid.MustParse(in.VendorID)
	v, err := q.PoVendor(ctx, sqlc.PoVendorParams{TenantID: p.TenantID, ID: out.vendorID})
	if database.IsNoRows(err) || err == nil && !v.IsActive {
		return out, errVendor
	} else if err != nil {
		return out, err
	}
	out.store, err = s.store(ctx, q, p, uuid.MustParse(in.StoreID))
	if err == errStore {
		return out, fieldErr("store_id", "not_found", "Choose a store.")
	} else if err != nil {
		return out, err
	}
	if !out.store.Active {
		return out, errInactive
	}
	seen := map[string]bool{}
	for _, l := range in.Lines {
		key := strings.ToLower(l.ItemID)
		if seen[key] {
			return out, errDuplicateLine
		}
		seen[key] = true
		it, err := s.item(ctx, q, p, uuid.MustParse(l.ItemID))
		if err == errItem {
			return out, fieldErr("lines", "item_not_found", "Choose items from the list.")
		} else if err != nil {
			return out, err
		}
		if !it.Active {
			return out, errInactive
		}
		if milli(l.Qty) <= 0 {
			return out, errQty
		}
		if !it.Decimals && !whole(l.Qty) {
			return out, errWholeOnly
		}
	}
	out.lines = in.Lines
	return out, nil
}

func (s *Service) writePOLines(ctx context.Context, q *sqlc.Queries, tenantID, poID uuid.UUID, lines []poLineRequest) error {
	for i, l := range lines {
		if err := q.PoInsertLine(ctx, sqlc.PoInsertLineParams{ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, PoID: poID,
			LineNo: int16(i + 1), ItemID: uuid.MustParse(l.ItemID), Qty: fromMilli(milli(l.Qty)), //nolint:gosec // ≤ 100
			UnitCostMinor: l.UnitCostMinor}); err != nil {
			return err
		}
	}
	return nil
}

// CreatePurchaseOrder raises an order as a draft (or ordered with place), numbered PO- per branch.
func (s *Service) CreatePurchaseOrder(ctx context.Context, p *auth.Principal, in poRequest, m audit.Meta) (PurchaseOrder, error) {
	var out PurchaseOrder
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		c, err := s.checkPO(ctx, q, p, in)
		if err != nil {
			return err
		}
		no, err := s.numbers.NextNumber(ctx, tx, p.TenantID, "purchase_order", &c.store.BranchID)
		if err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		arg := sqlc.PoInsertParams{ID: id, TenantID: p.TenantID, BranchID: c.store.BranchID, PoNo: no, VendorID: c.vendorID,
			StoreID: c.store.ID, OrderDate: pgDay(c.date), ExpectedDate: pgOpt(c.expected), Status: PODraft,
			Notes: trimPtr(in.Notes), CreatedBy: &p.UserID}
		if err := q.PoInsert(ctx, arg); err != nil {
			return err
		}
		if err := s.writePOLines(ctx, q, p.TenantID, id, c.lines); err != nil {
			return err
		}
		if in.Place {
			if _, err := s.placePO(ctx, tx, q, p, id); err != nil {
				return err
			}
		}
		if out, err = s.order(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "purchase_order", "inventory.po.create", id, &c.store.BranchID, nil, out, m)
	})
	return out, err
}

// lockPO locks an order the caller can see.
func (s *Service) lockPO(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.PoLockRow, error) {
	o, err := q.PoLock(ctx, sqlc.PoLockParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(o.BranchID) {
		return o, errPO
	}
	return o, err
}

// UpdatePurchaseOrder replaces an order that nothing has been received against (draft or ordered).
func (s *Service) UpdatePurchaseOrder(ctx context.Context, p *auth.Principal, id uuid.UUID, in poRequest, m audit.Meta) (PurchaseOrder, error) {
	var out PurchaseOrder
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		o, err := s.lockPO(ctx, q, p, id)
		if err != nil {
			return err
		}
		if o.Status != PODraft && o.Status != POOrdered {
			return errPOState
		}
		before, err := s.order(ctx, q, p, id)
		if err != nil {
			return err
		}
		c, err := s.checkPO(ctx, q, p, in)
		if err != nil {
			return err
		}
		if c.store.BranchID != o.BranchID {
			return fieldErr("store_id", "other_branch", "Choose a store at the order's branch.")
		}
		if err := q.PoUpdate(ctx, sqlc.PoUpdateParams{VendorID: c.vendorID, StoreID: c.store.ID, BranchID: c.store.BranchID,
			OrderDate: pgDay(c.date), ExpectedDate: pgOpt(c.expected), Notes: trimPtr(in.Notes), TenantID: p.TenantID,
			ID: id}); err != nil {
			return err
		}
		if err := q.PoDeleteLines(ctx, sqlc.PoDeleteLinesParams{TenantID: p.TenantID, PoID: id}); err != nil {
			return err
		}
		if err := s.writePOLines(ctx, q, p.TenantID, id, c.lines); err != nil {
			return err
		}
		if in.Place && o.Status == PODraft {
			if _, err := s.placePO(ctx, tx, q, p, id); err != nil {
				return err
			}
		} else if o.Status == PODraft {
			if err := s.refreshApproval(ctx, tx, q, p, id); err != nil {
				return err
			}
		}
		if out, err = s.order(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "purchase_order", "inventory.po.update", id, &o.BranchID, before, out, m)
	})
	return out, err
}

// DeletePurchaseOrder removes a draft.
func (s *Service) DeletePurchaseOrder(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		o, err := s.lockPO(ctx, q, p, id)
		if err != nil {
			return err
		}
		if o.Status != PODraft {
			return errPOState
		}
		if err := s.withdrawPO(ctx, tx, p, id); err != nil {
			return err
		}
		if err := q.PoDelete(ctx, sqlc.PoDeleteParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "purchase_order", "inventory.po.delete", id, &o.BranchID,
			map[string]any{"po_no": o.PoNo}, nil, m)
	})
}

// poMoves says which statuses each action leaves from and where it goes.
var poMoves = map[string]struct {
	from []string
	to   string
}{
	"place":  {[]string{PODraft}, POOrdered},
	"cancel": {[]string{PODraft, POOrdered}, POCancelled},
	"close":  {[]string{POPartial}, POClosed},
}

// POAction places, cancels or closes (short) an order.
func (s *Service) POAction(ctx context.Context, p *auth.Principal, id uuid.UUID, action string, m audit.Meta) (PurchaseOrder, error) {
	mv := poMoves[action]
	var out PurchaseOrder
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		o, err := s.lockPO(ctx, q, p, id)
		if err != nil {
			return err
		}
		ok := false
		for _, f := range mv.from {
			ok = ok || o.Status == f
		}
		if !ok {
			return errPOState
		}
		to := mv.to
		switch action {
		case "place":
			governed, err := s.placePO(ctx, tx, q, p, id)
			if err != nil {
				return err
			}
			if governed {
				// Sent for approval: stays a draft until the workflow's last step approves (H1).
				action, to = "submit", PODraft
			}
		case "cancel":
			if err := s.withdrawPO(ctx, tx, p, id); err != nil {
				return err
			}
			fallthrough
		default:
			if err := q.PoSetStatus(ctx, sqlc.PoSetStatusParams{Status: mv.to, TenantID: p.TenantID, ID: id}); err != nil {
				return err
			}
		}
		if out, err = s.order(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "purchase_order", "inventory.po."+action, id, &o.BranchID,
			map[string]any{"status": o.Status}, map[string]any{"status": to}, m)
	})
	return out, err
}

// Receive records goods arriving against an order: a "receive" stock entry into the order's store at the
// order's cost (unless given), the received quantities, the order's new status and a pending vendor bill.
func (s *Service) Receive(ctx context.Context, p *auth.Principal, id uuid.UUID, in receiveRequest, m audit.Meta) (PurchaseOrder, error) {
	on, _ := time.Parse(time.DateOnly, in.ReceivedOn)
	var out PurchaseOrder
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		o, err := s.lockPO(ctx, q, p, id)
		if err != nil {
			return err
		}
		if o.Status != POOrdered && o.Status != POPartial {
			return errPOState
		}
		before, err := s.order(ctx, q, p, id)
		if err != nil {
			return err
		}
		if on.Before(before.OrderDate.Time) {
			return errBeforeOrder
		}
		onOrder := map[uuid.UUID]POLine{}
		for _, l := range before.Lines {
			onOrder[l.ItemID] = l
		}
		entry := entryRequest{Type: TypeReceive, StoreID: o.StoreID.String(), EntryDate: in.ReceivedOn,
			Reference: trimPtr(in.Reference), Notes: trimPtr(in.Notes)}
		if entry.Notes == nil {
			n := "Against " + o.PoNo
			entry.Notes = &n
		}
		for _, l := range in.Lines {
			ol, ok := onOrder[uuid.MustParse(l.ItemID)]
			if !ok {
				return errNotOnOrder
			}
			if milli(l.Qty) > milli(ol.PendingQty) {
				return errOverReceipt
			}
			cost := ol.UnitCostMinor
			if l.UnitCostMinor != nil {
				cost = *l.UnitCostMinor
			}
			entry.Lines = append(entry.Lines, lineRequest{ItemID: l.ItemID, Qty: l.Qty, UnitCostMinor: &cost})
		}
		entryID, _, err := s.postEntry(ctx, tx, q, p, entry)
		if err != nil {
			return err
		}
		for _, l := range in.Lines {
			if err := q.PoAddReceived(ctx, sqlc.PoAddReceivedParams{Qty: fromMilli(milli(l.Qty)), TenantID: p.TenantID,
				PoID: id, ItemID: uuid.MustParse(l.ItemID)}); err != nil {
				return err
			}
		}
		lines, err := q.PoLines(ctx, sqlc.PoLinesParams{TenantID: p.TenantID, PoID: id})
		if err != nil {
			return err
		}
		ordered, received := make([]int64, len(lines)), make([]int64, len(lines))
		for i, l := range lines {
			ordered[i], received[i] = milli(l.Qty), milli(l.ReceivedQty)
		}
		if st := receivedStatus(ordered, received); st != o.Status {
			if err := q.PoSetStatus(ctx, sqlc.PoSetStatusParams{Status: st, TenantID: p.TenantID, ID: id}); err != nil {
				return err
			}
		}
		moved, err := q.IvEntryLines(ctx, sqlc.IvEntryLinesParams{TenantID: p.TenantID, EntryID: entryID, StoreID: o.StoreID})
		if err != nil {
			return err
		}
		bill := PurchaseBill{BranchID: o.BranchID, VendorID: o.VendorID, OrderID: id, On: on,
			Reference: strings.TrimSpace(deref(in.Reference)), Memo: "Goods received against " + o.PoNo}
		if bill.Reference == "" {
			bill.Reference = o.PoNo
		}
		for _, mv := range moved {
			bill.Lines = append(bill.Lines, PurchaseBillLine{
				Description: mv.ItemName + " × " + strconv.FormatFloat(mv.Qty, 'f', -1, 64) + " " + mv.UnitSymbol,
				AmountMinor: mv.ValueMinor})
		}
		billID, _, err := s.bills.RaisePurchaseBill(ctx, tx, p.TenantID, &p.UserID, bill)
		if err != nil {
			return err
		}
		link := sqlc.PoLinkEntryParams{PurchaseOrderID: &id, TenantID: p.TenantID, ID: entryID}
		if billID != uuid.Nil {
			link.BillID = &billID
		}
		if err := q.PoLinkEntry(ctx, link); err != nil {
			return err
		}
		if out, err = s.order(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "purchase_order", "inventory.po.receive", id, &o.BranchID, nil,
			map[string]any{"entry_id": entryID, "status": out.Status, "received_minor": out.ReceivedMinor}, m)
	})
	return out, err
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
