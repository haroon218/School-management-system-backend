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

func saleOf(r sqlc.SsListRow) Sale {
	return Sale{ID: r.ID, BranchID: r.BranchID, SaleNo: r.SaleNo, StoreID: r.StoreID, StoreName: r.StoreName,
		StudentID: r.StudentID, BuyerName: r.BuyerName, AdmissionNo: r.AdmissionNo, SaleDate: Date{r.SaleDate.Time},
		Payment: r.Payment, TotalMinor: r.TotalMinor, EntryID: r.EntryID, EntryNo: r.EntryNo, InvoiceID: r.InvoiceID,
		InvoiceNo: r.InvoiceNo, Notes: r.Notes, CreatedByName: r.CreatedByName, CreatedAt: r.CreatedAt, LineCount: r.Lines}
}

func (s *Service) sale(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Sale, error) {
	rows, err := q.SsList(ctx, sqlc.SsListParams{TenantID: p.TenantID, ID: &id, BranchIds: p.BranchIDs})
	if err != nil {
		return Sale{}, err
	}
	if len(rows) == 0 {
		return Sale{}, errSale
	}
	out := saleOf(rows[0])
	lines, err := q.SsLines(ctx, sqlc.SsLinesParams{TenantID: p.TenantID, SaleID: id})
	out.Lines = make([]SaleLine, len(lines))
	for i, l := range lines {
		out.Lines[i] = SaleLine(l)
	}
	return out, err
}

// Sales lists store sales, newest first.
func (s *Service) Sales(ctx context.Context, p *auth.Principal, f SaleFilter) ([]Sale, error) {
	out := []Sale{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.SsList(ctx, sqlc.SsListParams{TenantID: p.TenantID, StudentID: f.StudentID, StoreID: f.StoreID,
			Payment: f.Payment, FromDate: pgOpt(f.From), ToDate: pgOpt(f.To), Q: f.Q, BranchIds: p.BranchIDs})
		for _, r := range rows {
			out = append(out, saleOf(r))
		}
		return err
	})
	return out, err
}

// Sale returns a sale with its lines.
func (s *Service) Sale(ctx context.Context, p *auth.Principal, id uuid.UUID) (Sale, error) {
	var out Sale
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = s.sale(ctx, q, p, id)
		return err
	})
	return out, err
}

type pricedLine struct {
	item   Item
	dm     int64
	price  int64
	amount int64
}

// CreateSale sells saleable items from a store: the stock leaves through an issue entry and the total is
// taken in cash or invoiced to the student's fee account, all in one transaction.
func (s *Service) CreateSale(ctx context.Context, p *auth.Principal, in saleRequest, m audit.Meta) (Sale, error) {
	on, _ := time.Parse(time.DateOnly, in.SaleDate)
	var out Sale
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		studentID := uuidPtr(in.StudentID)
		buyer := trimPtr(in.BuyerName)
		var studentName string
		switch {
		case studentID != nil:
			st, err := q.SsStudent(ctx, sqlc.SsStudentParams{TenantID: p.TenantID, ID: *studentID})
			if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(st.BranchID) {
				return errStudent
			} else if err != nil {
				return err
			}
			studentName, buyer = st.FullName+" ("+st.AdmissionNo+")", nil
		case in.Payment == PayFeeLedger:
			return errLedgerBuyer
		case buyer == nil:
			return errBuyer
		default:
			studentName = *buyer
		}
		store, err := s.store(ctx, q, p, uuid.MustParse(in.StoreID))
		if err == errStore {
			return fieldErr("store_id", "not_found", "Choose a store.")
		} else if err != nil {
			return err
		}
		var lines []pricedLine
		var total int64
		var desc []string
		entryLines := make([]lineRequest, 0, len(in.Lines))
		for _, l := range in.Lines {
			it, err := s.item(ctx, q, p, uuid.MustParse(l.ItemID))
			if err == errItem {
				return fieldErr("lines", "item_not_found", "Choose items from the list.")
			} else if err != nil {
				return err
			}
			if !it.IsSaleable {
				return errNotSaleable
			}
			price := l.UnitPriceMinor
			if price == nil {
				price = it.SalePriceMinor
			}
			if price == nil {
				return errNoPrice
			}
			dm := milli(l.Qty)
			pl := pricedLine{item: it, dm: dm, price: *price, amount: lineAmount(dm, *price)}
			lines = append(lines, pl)
			total += pl.amount
			desc = append(desc, it.Name+" × "+strconv.FormatFloat(fromMilli(dm), 'f', -1, 64))
			entryLines = append(entryLines, lineRequest{ItemID: l.ItemID, Qty: l.Qty})
		}
		no, err := s.numbers.NextNumber(ctx, tx, p.TenantID, "store_sale", &store.BranchID)
		if err != nil {
			return err
		}
		issuedTo := studentName
		ref := no
		notes := "Store sale " + no
		entryID, _, err := s.postEntry(ctx, tx, q, p, entryRequest{Type: TypeIssue, StoreID: in.StoreID, EntryDate: in.SaleDate,
			IssuedTo: &issuedTo, Reference: &ref, Notes: &notes, Lines: entryLines})
		if err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		var invoiceID *uuid.UUID
		switch {
		case in.Payment == PayFeeLedger:
			inv, _, err := s.fees.ChargeStoreSale(ctx, tx, p.TenantID, &p.UserID, StoreCharge{StudentID: *studentID, SaleNo: no,
				Description: "School store " + no + ": " + strings.Join(desc, ", "), AmountMinor: total, On: on})
			if err != nil {
				return err
			}
			invoiceID = &inv
		case total > 0:
			if err := s.ledger.PostCashSale(ctx, tx, p.TenantID, &p.UserID, CashSale{BranchID: store.BranchID, SaleID: id,
				On: on, Memo: "School store " + no, AmountMinor: total}); err != nil {
				return err
			}
		}
		if err := q.SsInsert(ctx, sqlc.SsInsertParams{ID: id, TenantID: p.TenantID, BranchID: store.BranchID, SaleNo: no,
			StoreID: store.ID, StudentID: studentID, BuyerName: buyer, SaleDate: pgDay(on), Payment: in.Payment,
			TotalMinor: total, EntryID: entryID, InvoiceID: invoiceID, Notes: trimPtr(in.Notes),
			CreatedBy: &p.UserID}); err != nil {
			return err
		}
		for i, l := range lines {
			if err := q.SsInsertLine(ctx, sqlc.SsInsertLineParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID,
				SaleID: id, LineNo: int16(i + 1), ItemID: l.item.ID, Qty: fromMilli(l.dm), //nolint:gosec // ≤ 50
				UnitPriceMinor: l.price, AmountMinor: l.amount}); err != nil {
				return err
			}
		}
		if out, err = s.sale(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "store_sale", "inventory.sale.create", id, &store.BranchID, nil, out, m)
	})
	return out, err
}

// MyPurchases lists a guardian's children's store purchases.
func (s *Service) MyPurchases(ctx context.Context, p *auth.Principal) ([]MyPurchase, error) {
	out := []MyPurchase{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.SsMyPurchases(ctx, sqlc.SsMyPurchasesParams{TenantID: p.TenantID, UserID: &p.UserID})
		for _, r := range rows {
			out = append(out, MyPurchase{ID: r.ID, SaleNo: r.SaleNo, StudentID: *r.StudentID, StudentName: r.StudentName,
				SaleDate: Date{r.SaleDate.Time}, Payment: r.Payment, TotalMinor: r.TotalMinor, InvoiceNo: r.InvoiceNo})
		}
		return err
	})
	return out, err
}
