package inventory

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haroon218/school-management-system-backend/internal/core/approval"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/clock"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Service is the inventory module.
type Service struct {
	db      *pgxpool.Pool
	clock   clock.Clock
	numbers Numbers
	bills   Bills
	fees    Fees
	ledger  Ledger
	// approvals runs purchase order workflows (H1); nil = orders are placed at once.
	approvals approval.Gate
}

func (s *Service) tx(ctx context.Context, p *auth.Principal, fn func(context.Context, pgx.Tx, *sqlc.Queries) error) error {
	return database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		return fn(ctx, tx, sqlc.New(tx))
	})
}

func (s *Service) audit(ctx context.Context, tx pgx.Tx, p *auth.Principal, entity, action string, id uuid.UUID,
	branchID *uuid.UUID, before, after any, m audit.Meta) error {
	return audit.Write(ctx, tx, audit.Entry{TenantID: p.TenantID, ActorID: &p.UserID, Action: action, EntityType: entity,
		EntityID: &id, BranchID: branchID, Before: before, After: after}, m)
}

// today is the school's calendar date (at UTC midnight).
func (s *Service) today(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) time.Time {
	loc := time.UTC
	if tz, err := q.IvTenantZone(ctx, tenantID); err == nil {
		if l, err := time.LoadLocation(tz); err == nil {
			loc = l
		}
	}
	n := s.clock.Now().In(loc)
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
}

func pgDay(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }

func pgOpt(t *time.Time) pgtype.Date {
	if t == nil {
		return pgtype.Date{}
	}
	return pgDay(*t)
}

func uuidPtr(s *string) *uuid.UUID {
	if v := trimPtr(s); v != nil {
		id := uuid.MustParse(*v)
		return &id
	}
	return nil
}

// unique maps a unique violation to err (any other error passes through).
func unique(err, taken error) error {
	if _, ok := database.IsUniqueViolation(err); ok {
		return taken
	}
	return err
}

// ── Categories ──

// Categories lists item categories.
func (s *Service) Categories(ctx context.Context, p *auth.Principal, archived bool) ([]Category, error) {
	out := []Category{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.IvCategories(ctx, sqlc.IvCategoriesParams{TenantID: p.TenantID, IncludeArchived: archived})
		for _, r := range rows {
			out = append(out, Category{ID: r.ID, Name: r.Name, Active: r.Active, Items: r.Items})
		}
		return err
	})
	return out, err
}

func (s *Service) category(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Category, error) {
	rows, err := q.IvCategories(ctx, sqlc.IvCategoriesParams{TenantID: p.TenantID, IncludeArchived: true})
	for _, r := range rows {
		if r.ID == id {
			return Category{ID: r.ID, Name: r.Name, Active: r.Active, Items: r.Items}, nil
		}
	}
	if err != nil {
		return Category{}, err
	}
	return Category{}, errCategory
}

// CreateCategory adds a category.
func (s *Service) CreateCategory(ctx context.Context, p *auth.Principal, in categoryRequest, m audit.Meta) (Category, error) {
	var out Category
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		id := uuid.Must(uuid.NewV7())
		if err := q.IvInsertCategory(ctx, sqlc.IvInsertCategoryParams{ID: id, TenantID: p.TenantID, Name: squeeze(in.Name)}); err != nil {
			return unique(err, errCategoryTaken)
		}
		var err error
		if out, err = s.category(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "inventory_category", "inventory.category.create", id, nil, nil, out, m)
	})
	return out, err
}

// UpdateCategory renames or archives a category.
func (s *Service) UpdateCategory(ctx context.Context, p *auth.Principal, id uuid.UUID, in categoryRequest, m audit.Meta) (Category, error) {
	var out Category
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.category(ctx, q, p, id)
		if err != nil {
			return err
		}
		active := in.Active == nil || *in.Active
		if _, err := q.IvUpdateCategory(ctx, sqlc.IvUpdateCategoryParams{Name: squeeze(in.Name), Active: active,
			TenantID: p.TenantID, ID: id}); err != nil {
			return unique(err, errCategoryTaken)
		}
		if out, err = s.category(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "inventory_category", "inventory.category.update", id, nil, before, out, m)
	})
	return out, err
}

// DeleteCategory removes a category no item uses.
func (s *Service) DeleteCategory(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.category(ctx, q, p, id)
		if err != nil {
			return err
		}
		n, err := q.IvDeleteCategory(ctx, sqlc.IvDeleteCategoryParams{TenantID: p.TenantID, ID: id})
		if err != nil {
			return err
		}
		if n == 0 {
			return errCategoryUsed
		}
		return s.audit(ctx, tx, p, "inventory_category", "inventory.category.delete", id, nil, before, nil, m)
	})
}

// ── Units ──

func unitOf(r sqlc.IvUnitsRow) Unit {
	return Unit{ID: r.ID, Name: r.Name, Symbol: r.Symbol, Decimals: r.Decimals, Items: r.Items}
}

// Units lists units.
func (s *Service) Units(ctx context.Context, p *auth.Principal) ([]Unit, error) {
	out := []Unit{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.IvUnits(ctx, p.TenantID)
		for _, r := range rows {
			out = append(out, unitOf(r))
		}
		return err
	})
	return out, err
}

func (s *Service) unit(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Unit, error) {
	rows, err := q.IvUnits(ctx, p.TenantID)
	for _, r := range rows {
		if r.ID == id {
			return unitOf(r), nil
		}
	}
	if err != nil {
		return Unit{}, err
	}
	return Unit{}, errUnit
}

// CreateUnit adds a unit.
func (s *Service) CreateUnit(ctx context.Context, p *auth.Principal, in unitRequest, m audit.Meta) (Unit, error) {
	var out Unit
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		id := uuid.Must(uuid.NewV7())
		if err := q.IvInsertUnit(ctx, sqlc.IvInsertUnitParams{ID: id, TenantID: p.TenantID, Name: squeeze(in.Name),
			Symbol: squeeze(in.Symbol), Decimals: in.Decimals}); err != nil {
			return unique(err, errUnitTaken)
		}
		var err error
		if out, err = s.unit(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "inventory_unit", "inventory.unit.create", id, nil, nil, out, m)
	})
	return out, err
}

// DefaultUnitsFor adds the usual units when a school has none yet; otherwise it lists what's there.
func (s *Service) DefaultUnitsFor(ctx context.Context, p *auth.Principal, m audit.Meta) ([]Unit, error) {
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		have, err := q.IvUnits(ctx, p.TenantID)
		if err != nil || len(have) > 0 {
			return err
		}
		for _, u := range DefaultUnits {
			if err := q.IvInsertUnit(ctx, sqlc.IvInsertUnitParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID,
				Name: u.Name, Symbol: u.Symbol, Decimals: u.Decimals}); err != nil {
				return err
			}
		}
		return s.audit(ctx, tx, p, "inventory_unit", "inventory.unit.defaults", p.TenantID, nil, nil, DefaultUnits, m)
	})
	if err != nil {
		return nil, err
	}
	return s.Units(ctx, p)
}

// UpdateUnit renames a unit; decimals can't be turned off once fractional stock exists.
func (s *Service) UpdateUnit(ctx context.Context, p *auth.Principal, id uuid.UUID, in unitRequest, m audit.Meta) (Unit, error) {
	var out Unit
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.unit(ctx, q, p, id)
		if err != nil {
			return err
		}
		if before.Decimals && !in.Decimals {
			frac, err := q.IvUnitHasFractions(ctx, sqlc.IvUnitHasFractionsParams{TenantID: p.TenantID, UnitID: id})
			if err != nil {
				return err
			}
			if frac {
				return errFractions
			}
		}
		if _, err := q.IvUpdateUnit(ctx, sqlc.IvUpdateUnitParams{Name: squeeze(in.Name), Symbol: squeeze(in.Symbol),
			Decimals: in.Decimals, TenantID: p.TenantID, ID: id}); err != nil {
			return unique(err, errUnitTaken)
		}
		if out, err = s.unit(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "inventory_unit", "inventory.unit.update", id, nil, before, out, m)
	})
	return out, err
}

// DeleteUnit removes a unit no item uses.
func (s *Service) DeleteUnit(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.unit(ctx, q, p, id)
		if err != nil {
			return err
		}
		n, err := q.IvDeleteUnit(ctx, sqlc.IvDeleteUnitParams{TenantID: p.TenantID, ID: id})
		if err != nil {
			return err
		}
		if n == 0 {
			return errUnitUsed
		}
		return s.audit(ctx, tx, p, "inventory_unit", "inventory.unit.delete", id, nil, before, nil, m)
	})
}

// ── Items ──

func itemOf(r sqlc.IvItemsRow) Item {
	it := Item{ID: r.ID, CategoryID: r.CategoryID, CategoryName: r.CategoryName, UnitID: r.UnitID, UnitName: r.UnitName,
		UnitSymbol: r.UnitSymbol, Decimals: r.Decimals, Name: r.Name, SKU: r.Sku, Description: r.Description,
		IsSaleable: r.IsSaleable, SalePriceMinor: r.SalePriceMinor, Active: r.Active, Qty: r.Qty, ValueMinor: r.ValueMinor,
		CreatedAt: r.CreatedAt}
	if r.HasReorder {
		l := r.ReorderLevel
		it.ReorderLevel = &l
	}
	it.Low = low(r.Qty, it.ReorderLevel)
	return it
}

// Items lists items with their stock in the stores the caller can see (or one store).
func (s *Service) Items(ctx context.Context, p *auth.Principal, f ItemFilter) ([]Item, error) {
	out := []Item{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.IvItems(ctx, sqlc.IvItemsParams{TenantID: p.TenantID, StoreID: f.StoreID, BranchIds: p.BranchIDs,
			CategoryID: f.CategoryID, IncludeArchived: f.Archived, Saleable: f.Saleable, Q: f.Q, Low: f.Low})
		for _, r := range rows {
			out = append(out, itemOf(r))
		}
		return err
	})
	return out, err
}

func (s *Service) item(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Item, error) {
	rows, err := q.IvItems(ctx, sqlc.IvItemsParams{TenantID: p.TenantID, ID: &id, BranchIds: p.BranchIDs, IncludeArchived: true})
	if err != nil {
		return Item{}, err
	}
	if len(rows) == 0 {
		return Item{}, errItem
	}
	return itemOf(rows[0]), nil
}

// Item returns one item.
func (s *Service) Item(ctx context.Context, p *auth.Principal, id uuid.UUID) (Item, error) {
	var out Item
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = s.item(ctx, q, p, id)
		return err
	})
	return out, err
}

// checkItem validates an item's category, unit and price.
func (s *Service) checkItem(ctx context.Context, q *sqlc.Queries, p *auth.Principal, in itemRequest) error {
	if c := uuidPtr(in.CategoryID); c != nil {
		ok, err := q.IvCategoryExists(ctx, sqlc.IvCategoryExistsParams{TenantID: p.TenantID, ID: *c})
		if err != nil {
			return err
		}
		if !ok {
			return fieldErr("category_id", "not_found", "Choose a category.")
		}
	}
	u, err := q.IvUnit(ctx, sqlc.IvUnitParams{TenantID: p.TenantID, ID: uuid.MustParse(in.UnitID)})
	if database.IsNoRows(err) {
		return fieldErr("unit_id", "not_found", "Choose a unit.")
	}
	if err != nil {
		return err
	}
	if in.ReorderLevel != nil && !u.Decimals && !whole(*in.ReorderLevel) {
		return fieldErr("reorder_level", "whole", "This unit is counted in whole numbers.")
	}
	if in.IsSaleable && in.SalePriceMinor == nil {
		return fieldErr("sale_price_minor", "required", "Give a sale price for an item the store sells.")
	}
	return nil
}

func roundLevel(v *float64) *float64 {
	if v == nil {
		return nil
	}
	r := fromMilli(milli(*v))
	return &r
}

// CreateItem adds an item.
func (s *Service) CreateItem(ctx context.Context, p *auth.Principal, in itemRequest, m audit.Meta) (Item, error) {
	var out Item
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		if err := s.checkItem(ctx, q, p, in); err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.IvInsertItem(ctx, sqlc.IvInsertItemParams{ID: id, TenantID: p.TenantID, CategoryID: uuidPtr(in.CategoryID),
			UnitID: uuid.MustParse(in.UnitID), Name: squeeze(in.Name), Sku: trimPtr(in.SKU), Description: trimPtr(in.Description),
			ReorderLevel: roundLevel(in.ReorderLevel), IsSaleable: in.IsSaleable, SalePriceMinor: in.SalePriceMinor,
			CreatedBy: &p.UserID}); err != nil {
			return itemTaken(err)
		}
		var err error
		if out, err = s.item(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "inventory_item", "inventory.item.create", id, nil, nil, out, m)
	})
	return out, err
}

func itemTaken(err error) error {
	if c, ok := database.IsUniqueViolation(err); ok {
		if c == "ux_inventory_items__sku" {
			return errSkuTaken
		}
		return errItemTaken
	}
	return err
}

// UpdateItem edits an item; one with stock can't be archived or change to a unit counted differently.
func (s *Service) UpdateItem(ctx context.Context, p *auth.Principal, id uuid.UUID, in itemRequest, m audit.Meta) (Item, error) {
	var out Item
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.item(ctx, q, p, id)
		if err != nil {
			return err
		}
		if err := s.checkItem(ctx, q, p, in); err != nil {
			return err
		}
		active := in.Active == nil || *in.Active
		unitID := uuid.MustParse(in.UnitID)
		if (before.Active && !active) || unitID != before.UnitID {
			stocked, err := q.IvItemInStock(ctx, sqlc.IvItemInStockParams{TenantID: p.TenantID, ItemID: id})
			if err != nil {
				return err
			}
			if stocked {
				return errInStock
			}
		}
		if _, err := q.IvUpdateItem(ctx, sqlc.IvUpdateItemParams{CategoryID: uuidPtr(in.CategoryID), UnitID: unitID,
			Name: squeeze(in.Name), Sku: trimPtr(in.SKU), Description: trimPtr(in.Description),
			ReorderLevel: roundLevel(in.ReorderLevel), IsSaleable: in.IsSaleable, SalePriceMinor: in.SalePriceMinor,
			Active: active, TenantID: p.TenantID, ID: id}); err != nil {
			return itemTaken(err)
		}
		if out, err = s.item(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "inventory_item", "inventory.item.update", id, nil, before, out, m)
	})
	return out, err
}

// DeleteItem removes an item that never moved.
func (s *Service) DeleteItem(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.item(ctx, q, p, id)
		if err != nil {
			return err
		}
		moved, err := q.IvItemMoved(ctx, sqlc.IvItemMovedParams{TenantID: p.TenantID, ItemID: id})
		if err != nil {
			return err
		}
		if moved {
			return errItemUsed
		}
		if err := q.IvDeleteItem(ctx, sqlc.IvDeleteItemParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "inventory_item", "inventory.item.delete", id, nil, before, nil, m)
	})
}

// ── Stores ──

func storeOf(r sqlc.IvStoresRow) Store {
	return Store{ID: r.ID, BranchID: r.BranchID, BranchName: r.BranchName, Name: r.Name, Location: r.Location,
		KeeperID: r.KeeperEmployeeID, KeeperName: r.KeeperName, Active: r.Active, Items: r.Items, ValueMinor: r.ValueMinor}
}

// Stores lists the stores at the caller's branches.
func (s *Service) Stores(ctx context.Context, p *auth.Principal, archived bool) ([]Store, error) {
	out := []Store{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.IvStores(ctx, sqlc.IvStoresParams{TenantID: p.TenantID, IncludeArchived: archived, BranchIds: p.BranchIDs})
		for _, r := range rows {
			out = append(out, storeOf(r))
		}
		return err
	})
	return out, err
}

func (s *Service) store(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Store, error) {
	rows, err := q.IvStores(ctx, sqlc.IvStoresParams{TenantID: p.TenantID, ID: &id, IncludeArchived: true, BranchIds: p.BranchIDs})
	if err != nil {
		return Store{}, err
	}
	if len(rows) == 0 {
		return Store{}, errStore
	}
	return storeOf(rows[0]), nil
}

func (s *Service) checkKeeper(ctx context.Context, q *sqlc.Queries, p *auth.Principal, branchID uuid.UUID, keeper *uuid.UUID) error {
	if keeper == nil {
		return nil
	}
	e, err := q.IvKeeper(ctx, sqlc.IvKeeperParams{TenantID: p.TenantID, ID: *keeper})
	if database.IsNoRows(err) || err == nil && (e.BranchID != branchID || e.Status == "resigned" || e.Status == "terminated") {
		return errKeeper
	}
	return err
}

// CreateStore adds a store at a branch.
func (s *Service) CreateStore(ctx context.Context, p *auth.Principal, in storeRequest, m audit.Meta) (Store, error) {
	branchID := uuid.MustParse(in.BranchID)
	if !p.CanAccessBranch(branchID) {
		return Store{}, fieldErr("branch_id", "forbidden", "Choose one of your branches.")
	}
	var out Store
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		keeper := uuidPtr(in.KeeperID)
		if err := s.checkKeeper(ctx, q, p, branchID, keeper); err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.IvInsertStore(ctx, sqlc.IvInsertStoreParams{ID: id, TenantID: p.TenantID, BranchID: branchID,
			Name: squeeze(in.Name), Location: trimPtr(in.Location), KeeperEmployeeID: keeper}); err != nil {
			if database.IsForeignKeyViolation(err) {
				return fieldErr("branch_id", "not_found", "Choose a branch.")
			}
			return unique(err, errStoreTaken)
		}
		var err error
		if out, err = s.store(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "inventory_store", "inventory.store.create", id, &branchID, nil, out, m)
	})
	return out, err
}

// UpdateStore edits a store (its branch is fixed); one holding stock can't be archived.
func (s *Service) UpdateStore(ctx context.Context, p *auth.Principal, id uuid.UUID, in storeRequest, m audit.Meta) (Store, error) {
	var out Store
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.store(ctx, q, p, id)
		if err != nil {
			return err
		}
		keeper := uuidPtr(in.KeeperID)
		if err := s.checkKeeper(ctx, q, p, before.BranchID, keeper); err != nil {
			return err
		}
		active := in.Active == nil || *in.Active
		if before.Active && !active {
			stocked, err := q.IvStoreHasStock(ctx, sqlc.IvStoreHasStockParams{TenantID: p.TenantID, StoreID: id})
			if err != nil {
				return err
			}
			if stocked {
				return errInStock
			}
		}
		if _, err := q.IvUpdateStore(ctx, sqlc.IvUpdateStoreParams{Name: squeeze(in.Name), Location: trimPtr(in.Location),
			KeeperEmployeeID: keeper, Active: active, TenantID: p.TenantID, ID: id}); err != nil {
			return unique(err, errStoreTaken)
		}
		if out, err = s.store(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "inventory_store", "inventory.store.update", id, &before.BranchID, before, out, m)
	})
	return out, err
}

// DeleteStore removes a store that never held stock.
func (s *Service) DeleteStore(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.store(ctx, q, p, id)
		if err != nil {
			return err
		}
		moved, err := q.IvStoreMoved(ctx, sqlc.IvStoreMovedParams{TenantID: p.TenantID, StoreID: id})
		if err != nil {
			return err
		}
		if moved {
			return errStoreUsed
		}
		if err := q.IvDeleteStore(ctx, sqlc.IvDeleteStoreParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "inventory_store", "inventory.store.delete", id, &before.BranchID, before, nil, m)
	})
}
