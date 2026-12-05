package inventory

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// sign says which way an entry type moves stock in its (first) store: +1 in, −1 out, 0 = as given (adjust).
func sign(entryType string) int64 {
	switch entryType {
	case TypeReceive, TypeReturn:
		return 1
	case TypeIssue, TypeTransfer:
		return -1
	}
	return 0
}

type plannedLine struct {
	item Item
	dm   int64
	cost *int64
}

// planLines checks the lines against the items and the entry type, in item order (a stable lock order).
func (s *Service) planLines(ctx context.Context, q *sqlc.Queries, p *auth.Principal, in entryRequest) ([]plannedLine, error) {
	seen := map[string]bool{}
	out := make([]plannedLine, 0, len(in.Lines))
	for _, l := range in.Lines {
		key := strings.ToLower(l.ItemID)
		if seen[key] {
			return nil, errDuplicateLine
		}
		seen[key] = true
		it, err := s.item(ctx, q, p, uuid.MustParse(l.ItemID))
		if err == errItem {
			return nil, fieldErr("lines", "item_not_found", "Choose items from the list.")
		}
		if err != nil {
			return nil, err
		}
		if !it.Active {
			return nil, errInactive
		}
		dm := milli(l.Qty)
		if dm == 0 || sign(in.Type) != 0 && dm < 0 {
			return nil, errQty
		}
		if !it.Decimals && dm%1000 != 0 {
			return nil, errWholeOnly
		}
		if sg := sign(in.Type); sg != 0 {
			dm *= sg
		}
		var cost *int64
		if dm > 0 {
			cost = l.UnitCostMinor
		}
		out = append(out, plannedLine{item: it, dm: dm, cost: cost})
	}
	slices.SortFunc(out, func(a, b plannedLine) int { return strings.Compare(a.item.ID.String(), b.item.ID.String()) })
	return out, nil
}

// applied is what a movement did to a balance.
type applied struct {
	value, unitCost int64
	balance         int64
}

// apply moves stock of an item in a store and records the movement. inValue, when set, is the exact value
// coming in (the other side of a transfer).
func (s *Service) apply(ctx context.Context, q *sqlc.Queries, p *auth.Principal, entryID, storeID, itemID uuid.UUID,
	on time.Time, dm int64, cost *int64, inValue *int64) (applied, error) {
	if err := q.IvEnsureBalance(ctx, sqlc.IvEnsureBalanceParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID,
		StoreID: storeID, ItemID: itemID}); err != nil {
		return applied{}, err
	}
	b, err := q.IvLockBalance(ctx, sqlc.IvLockBalanceParams{TenantID: p.TenantID, StoreID: storeID, ItemID: itemID})
	if err != nil {
		return applied{}, err
	}
	st := stockState{Milli: milli(b.Qty), Value: b.ValueMinor}
	var next stockState
	var v, uc int64
	if inValue != nil {
		v = *inValue
		next = stockState{st.Milli + dm, st.Value + v}
		uc = divRound(v*1000, dm)
	} else if next, v, uc, err = move(st, dm, cost); err != nil {
		return applied{}, err
	}
	if err := q.IvSetBalance(ctx, sqlc.IvSetBalanceParams{Qty: fromMilli(next.Milli), ValueMinor: next.Value,
		TenantID: p.TenantID, StoreID: storeID, ItemID: itemID}); err != nil {
		return applied{}, err
	}
	if err := q.IvInsertMovement(ctx, sqlc.IvInsertMovementParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID,
		EntryID: entryID, StoreID: storeID, ItemID: itemID, MovedOn: pgDay(on), Qty: fromMilli(dm), UnitCostMinor: uc,
		ValueMinor: v, BalanceQty: fromMilli(next.Milli)}); err != nil {
		return applied{}, err
	}
	return applied{value: v, unitCost: uc, balance: next.Milli}, nil
}

// CreateEntry records a stock entry and moves the stock, all or nothing.
func (s *Service) CreateEntry(ctx context.Context, p *auth.Principal, in entryRequest, m audit.Meta) (Entry, error) {
	var out Entry
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		id, branchID, err := s.postEntry(ctx, tx, q, p, in)
		if err != nil {
			return err
		}
		if out, err = s.entry(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "stock_entry", "inventory.stock."+in.Type, id, &branchID, nil, out, m)
	})
	return out, err
}

// postEntry checks and records a stock entry inside tx, returning its id and branch.
func (s *Service) postEntry(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, in entryRequest) (uuid.UUID, uuid.UUID, error) {
	date, _ := time.Parse(time.DateOnly, in.EntryDate)
	if date.After(s.today(ctx, q, p.TenantID)) {
		return uuid.Nil, uuid.Nil, errFutureDate
	}
	st, err := s.store(ctx, q, p, uuid.MustParse(in.StoreID))
	if err == errStore {
		return uuid.Nil, uuid.Nil, fieldErr("store_id", "not_found", "Choose a store.")
	}
	if err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	if !st.Active {
		return uuid.Nil, uuid.Nil, errInactive
	}
	toStore := uuidPtr(in.ToStoreID)
	switch {
	case in.Type == TypeTransfer:
		if toStore == nil || *toStore == st.ID {
			return uuid.Nil, uuid.Nil, errTransferTarget
		}
		to, err := s.store(ctx, q, p, *toStore)
		if err == errStore {
			return uuid.Nil, uuid.Nil, errTransferTarget
		}
		if err != nil {
			return uuid.Nil, uuid.Nil, err
		}
		if !to.Active {
			return uuid.Nil, uuid.Nil, errInactive
		}
	case toStore != nil:
		return uuid.Nil, uuid.Nil, fieldErr("to_store_id", "unexpected", "Only a transfer goes to another store.")
	}
	emp := uuidPtr(in.IssuedToEmployeeID)
	issuedTo := trimPtr(in.IssuedTo)
	if emp != nil {
		if _, err := q.IvKeeper(ctx, sqlc.IvKeeperParams{TenantID: p.TenantID, ID: *emp}); database.IsNoRows(err) {
			return uuid.Nil, uuid.Nil, fieldErr("issued_to_employee_id", "not_found", "Choose an employee.")
		} else if err != nil {
			return uuid.Nil, uuid.Nil, err
		}
		issuedTo = nil
	}
	if in.Type == TypeIssue && emp == nil && issuedTo == nil {
		return uuid.Nil, uuid.Nil, errIssuedTo
	}
	if in.Type == TypeAdjust && trimPtr(in.Notes) == nil {
		return uuid.Nil, uuid.Nil, errAdjustReason
	}
	lines, err := s.planLines(ctx, q, p, in)
	if err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	no, err := s.numbers.NextNumber(ctx, tx, p.TenantID, "stock_entry", &st.BranchID)
	if err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	id := uuid.Must(uuid.NewV7())
	if err := q.IvInsertEntry(ctx, sqlc.IvInsertEntryParams{ID: id, TenantID: p.TenantID, BranchID: st.BranchID,
		EntryNo: no, Type: in.Type, StoreID: st.ID, ToStoreID: toStore, EntryDate: pgDay(date),
		IssuedToEmployeeID: emp, IssuedTo: issuedTo, Reference: trimPtr(in.Reference), Notes: trimPtr(in.Notes),
		CreatedBy: &p.UserID}); err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	for _, l := range lines {
		a, err := s.apply(ctx, q, p, id, st.ID, l.item.ID, date, l.dm, l.cost, nil)
		if err != nil {
			return uuid.Nil, uuid.Nil, err
		}
		if toStore != nil {
			v := -a.value
			if _, err := s.apply(ctx, q, p, id, *toStore, l.item.ID, date, -l.dm, nil, &v); err != nil {
				return uuid.Nil, uuid.Nil, err
			}
		}
	}
	return id, st.BranchID, nil
}

func entryOf(r sqlc.IvEntriesRow) Entry {
	return Entry{ID: r.ID, BranchID: r.BranchID, EntryNo: r.EntryNo, Type: r.Type, StoreID: r.StoreID, StoreName: r.StoreName,
		ToStoreID: r.ToStoreID, ToStoreName: r.ToStoreName, EntryDate: Date{r.EntryDate.Time},
		IssuedToEmployeeID: r.IssuedToEmployeeID, IssuedTo: r.IssuedTo, Reference: r.Reference, Notes: r.Notes,
		CreatedByName: r.CreatedByName, CreatedAt: r.CreatedAt, LineCount: r.Lines, ValueMinor: r.ValueMinor}
}

func (s *Service) entry(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Entry, error) {
	rows, err := q.IvEntries(ctx, sqlc.IvEntriesParams{TenantID: p.TenantID, ID: &id, BranchIds: p.BranchIDs})
	if err != nil {
		return Entry{}, err
	}
	if len(rows) == 0 {
		return Entry{}, errEntry
	}
	e := entryOf(rows[0])
	lines, err := q.IvEntryLines(ctx, sqlc.IvEntryLinesParams{TenantID: p.TenantID, EntryID: id, StoreID: e.StoreID})
	e.Lines = make([]Line, len(lines))
	for i, l := range lines {
		e.Lines[i] = Line{ItemID: l.ItemID, ItemName: l.ItemName, UnitSymbol: l.UnitSymbol, Qty: l.Qty,
			UnitCostMinor: l.UnitCostMinor, ValueMinor: l.ValueMinor}
	}
	return e, err
}

// Entry returns a stock entry with its lines.
func (s *Service) Entry(ctx context.Context, p *auth.Principal, id uuid.UUID) (Entry, error) {
	var out Entry
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = s.entry(ctx, q, p, id)
		return err
	})
	return out, err
}

// Entries lists stock entries, newest first.
func (s *Service) Entries(ctx context.Context, p *auth.Principal, f EntryFilter) ([]Entry, error) {
	out := []Entry{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.IvEntries(ctx, sqlc.IvEntriesParams{TenantID: p.TenantID, StoreID: f.StoreID, Type: f.Type,
			FromDate: pgOpt(f.From), ToDate: pgOpt(f.To), Q: f.Q, BranchIds: p.BranchIDs})
		for _, r := range rows {
			out = append(out, entryOf(r))
		}
		return err
	})
	return out, err
}

// Stock lists balances per store and item (zero balances only when asked).
func (s *Service) Stock(ctx context.Context, p *auth.Principal, storeID, itemID *uuid.UUID, empty bool) ([]Balance, error) {
	out := []Balance{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.IvStock(ctx, sqlc.IvStockParams{TenantID: p.TenantID, StoreID: storeID, ItemID: itemID,
			BranchIds: p.BranchIDs, IncludeEmpty: empty})
		for _, r := range rows {
			var lvl *float64
			if r.HasReorder {
				lvl = &r.ReorderLevel
			}
			out = append(out, Balance{StoreID: r.StoreID, StoreName: r.StoreName, ItemID: r.ItemID, ItemName: r.ItemName,
				SKU: r.Sku, CategoryName: r.CategoryName, UnitSymbol: r.UnitSymbol, Qty: r.Qty, ValueMinor: r.ValueMinor,
				AvgCostMinor: stockState{Milli: milli(r.Qty), Value: r.ValueMinor}.avgCost(), Low: low(r.Qty, lvl)})
		}
		return err
	})
	return out, err
}

// Ledger is an item's stock card, newest first.
func (s *Service) Ledger(ctx context.Context, p *auth.Principal, itemID uuid.UUID, storeID *uuid.UUID) ([]Movement, error) {
	out := []Movement{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if _, err := s.item(ctx, q, p, itemID); err != nil {
			return err
		}
		rows, err := q.IvLedger(ctx, sqlc.IvLedgerParams{TenantID: p.TenantID, ItemID: itemID, StoreID: storeID,
			BranchIds: p.BranchIDs})
		for _, r := range rows {
			out = append(out, Movement{ID: r.ID, EntryID: r.EntryID, EntryNo: r.EntryNo, Type: r.Type, StoreID: r.StoreID,
				StoreName: r.StoreName, Date: Date{r.MovedOn.Time}, Qty: r.Qty, UnitCostMinor: r.UnitCostMinor,
				ValueMinor: r.ValueMinor, BalanceQty: r.BalanceQty, IssuedTo: r.IssuedTo, Reference: r.Reference,
				CreatedAt: r.CreatedAt})
		}
		return err
	})
	return out, err
}
