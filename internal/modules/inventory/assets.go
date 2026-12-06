package inventory

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

func optDate(d pgtype.Date) *Date {
	if !d.Valid {
		return nil
	}
	return &Date{d.Time}
}

func assetOf(r sqlc.AsListRow) Asset {
	a := Asset{ID: r.ID, BranchID: r.BranchID, BranchName: r.BranchName, AssetTag: r.AssetTag, Name: r.Name,
		Category: r.Category, SerialNo: r.SerialNo, VendorID: r.VendorID, VendorName: r.VendorName,
		PurchaseDate: Date{r.PurchaseDate.Time}, CostMinor: r.CostMinor, SalvageMinor: r.SalvageMinor,
		DepreciationMethod: r.DepreciationMethod, UsefulLifeMonths: r.UsefulLifeMonths, DepreciatedMinor: r.DepreciatedMinor,
		DepreciatedThrough: optDate(r.LastMonth), RoomID: r.RoomID, RoomName: r.RoomName, EmployeeID: r.EmployeeID,
		EmployeeName: r.EmployeeName, Status: r.Status, DisposedOn: optDate(r.DisposedOn),
		DisposalValueMinor: r.DisposalValueMinor, DisposalNote: r.DisposalNote, Notes: r.Notes, CreatedAt: r.CreatedAt}
	a.BookValueMinor = a.CostMinor - a.DepreciatedMinor
	if a.DepreciationMethod == StraightLine && a.UsefulLifeMonths != nil {
		a.MonthlyMinor = monthlyCharge(a.CostMinor-a.SalvageMinor, int(*a.UsefulLifeMonths), 0)
	}
	return a
}

// Assets lists the register.
func (s *Service) Assets(ctx context.Context, p *auth.Principal, f AssetFilter) ([]Asset, error) {
	out := []Asset{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.AsList(ctx, sqlc.AsListParams{TenantID: p.TenantID, BranchID: f.BranchID, RoomID: f.RoomID,
			EmployeeID: f.EmployeeID, Category: f.Category, Status: f.Status, Q: f.Q, BranchIds: p.BranchIDs})
		for _, r := range rows {
			out = append(out, assetOf(r))
		}
		return err
	})
	return out, err
}

// AssetCategories lists the categories in use, for suggestions.
func (s *Service) AssetCategories(ctx context.Context, p *auth.Principal) ([]string, error) {
	out := []string{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.AsCategories(ctx, p.TenantID)
		out = append(out, rows...)
		return err
	})
	return out, err
}

func (s *Service) asset(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Asset, error) {
	rows, err := q.AsList(ctx, sqlc.AsListParams{TenantID: p.TenantID, ID: &id, BranchIds: p.BranchIDs})
	if err != nil {
		return Asset{}, err
	}
	if len(rows) == 0 {
		return Asset{}, errAsset
	}
	return assetOf(rows[0]), nil
}

// Asset returns an asset with its moves and its depreciation schedule (posted months, then those to come).
func (s *Service) Asset(ctx context.Context, p *auth.Principal, id uuid.UUID) (Asset, error) {
	var out Asset
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		if out, err = s.asset(ctx, q, p, id); err != nil {
			return err
		}
		moves, err := q.AsMoves(ctx, sqlc.AsMovesParams{TenantID: p.TenantID, AssetID: id})
		if err != nil {
			return err
		}
		out.Moves = make([]AssetMove, len(moves))
		for i, m := range moves {
			out.Moves[i] = AssetMove{ID: m.ID, MovedOn: Date{m.MovedOn.Time}, Status: m.Status, RoomName: m.RoomName,
				EmployeeName: m.EmployeeName, Note: m.Note, CreatedByName: m.CreatedByName, CreatedAt: m.CreatedAt}
		}
		posted, err := q.AsDepreciationRows(ctx, sqlc.AsDepreciationRowsParams{TenantID: p.TenantID, AssetID: id})
		if err != nil {
			return err
		}
		out.Schedule = schedule(out, posted)
		return nil
	})
	return out, err
}

// schedule lists the posted months, then the rest of the life (stopping at disposal).
func schedule(a Asset, posted []sqlc.AsDepreciationRowsRow) []DeprMonth {
	out := []DeprMonth{}
	book := a.CostMinor
	for _, r := range posted {
		book -= r.AmountMinor
		out = append(out, DeprMonth{Month: Date{r.Month.Time}, AmountMinor: r.AmountMinor, Posted: true, BookMinor: book})
	}
	if a.DepreciationMethod != StraightLine || a.UsefulLifeMonths == nil {
		return out
	}
	life := int(*a.UsefulLifeMonths)
	var disposed *time.Time
	if a.DisposedOn != nil {
		disposed = &a.DisposedOn.Time
	}
	end := deprStart(a.PurchaseDate.Time).AddDate(0, life, 0)
	for i, m := range dueMonths(a.PurchaseDate.Time, life, len(posted), end, disposed) {
		amt := monthlyCharge(a.CostMinor-a.SalvageMinor, life, len(posted)+i)
		book -= amt
		out = append(out, DeprMonth{Month: Date{m}, AmountMinor: amt, BookMinor: book})
	}
	return out
}

// place checks a room and holder against the asset's branch.
func (s *Service) place(ctx context.Context, q *sqlc.Queries, p *auth.Principal, branchID uuid.UUID, room, emp *uuid.UUID) error {
	if room != nil {
		b, err := q.AsRoom(ctx, sqlc.AsRoomParams{TenantID: p.TenantID, ID: *room})
		if database.IsNoRows(err) || err == nil && b != branchID {
			return errRoom
		} else if err != nil {
			return err
		}
	}
	if emp != nil {
		e, err := q.AsEmployee(ctx, sqlc.AsEmployeeParams{TenantID: p.TenantID, ID: *emp})
		if database.IsNoRows(err) || err == nil && (e.BranchID != branchID || e.Status == "resigned" || e.Status == "terminated") {
			return errHolder
		} else if err != nil {
			return err
		}
	}
	return nil
}

// assetIn is a checked asset request.
type assetIn struct {
	purchase time.Time
	vendor   *uuid.UUID
	life     *int32
}

func (s *Service) checkAsset(ctx context.Context, q *sqlc.Queries, p *auth.Principal, in assetRequest) (assetIn, error) {
	var out assetIn
	out.purchase, _ = time.Parse(time.DateOnly, in.PurchaseDate)
	if out.purchase.After(s.today(ctx, q, p.TenantID)) {
		return out, fieldErr("purchase_date", "future", "The purchase date can't be in the future.")
	}
	if in.SalvageMinor > in.CostMinor {
		return out, errSalvage
	}
	switch in.DepreciationMethod {
	case StraightLine:
		if in.UsefulLifeMonths == nil {
			return out, errLife
		}
		out.life = in.UsefulLifeMonths
	default:
		out.life = nil
	}
	if out.vendor = uuidPtr(in.VendorID); out.vendor != nil {
		if _, err := q.PoVendor(ctx, sqlc.PoVendorParams{TenantID: p.TenantID, ID: *out.vendor}); database.IsNoRows(err) {
			return out, errVendor
		} else if err != nil {
			return out, err
		}
	}
	return out, nil
}

// CreateAsset registers an asset and records where it starts.
func (s *Service) CreateAsset(ctx context.Context, p *auth.Principal, in assetRequest, m audit.Meta) (Asset, error) {
	branchID := uuid.MustParse(in.BranchID)
	if !p.CanAccessBranch(branchID) {
		return Asset{}, fieldErr("branch_id", "forbidden", "Choose one of your branches.")
	}
	var out Asset
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		c, err := s.checkAsset(ctx, q, p, in)
		if err != nil {
			return err
		}
		room, emp := uuidPtr(in.RoomID), uuidPtr(in.EmployeeID)
		if err := s.place(ctx, q, p, branchID, room, emp); err != nil {
			return err
		}
		status := in.Status
		if status == "" {
			status = AssetInUse
		}
		tag, err := s.numbers.NextNumber(ctx, tx, p.TenantID, "asset", &branchID)
		if err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.AsInsert(ctx, sqlc.AsInsertParams{ID: id, TenantID: p.TenantID, BranchID: branchID, AssetTag: tag,
			Name: squeeze(in.Name), Category: squeeze(in.Category), SerialNo: trimPtr(in.SerialNo), VendorID: c.vendor,
			PurchaseDate: pgDay(c.purchase), CostMinor: in.CostMinor, SalvageMinor: in.SalvageMinor,
			DepreciationMethod: in.DepreciationMethod, UsefulLifeMonths: c.life, RoomID: room, EmployeeID: emp,
			Status: status, Notes: trimPtr(in.Notes), CreatedBy: &p.UserID}); err != nil {
			return err
		}
		note := "Registered"
		if err := q.AsInsertMove(ctx, sqlc.AsInsertMoveParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID, AssetID: id,
			MovedOn: pgDay(c.purchase), Status: status, RoomID: room, EmployeeID: emp, Note: &note,
			CreatedBy: &p.UserID}); err != nil {
			return err
		}
		if out, err = s.asset(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "asset", "inventory.asset.create", id, &branchID, nil, out, m)
	})
	return out, err
}

// UpdateAsset edits an asset's details. The branch, place and status change through moves; cost, salvage, life,
// method and purchase date are fixed once depreciation has been posted.
func (s *Service) UpdateAsset(ctx context.Context, p *auth.Principal, id uuid.UUID, in assetRequest, m audit.Meta) (Asset, error) {
	var out Asset
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.lockAsset(ctx, q, p, id)
		if err != nil {
			return err
		}
		if before.Status == AssetDisposed {
			return errAssetDisposed
		}
		c, err := s.checkAsset(ctx, q, p, in)
		if err != nil {
			return err
		}
		lifeOf := func(l *int32) int32 {
			if l == nil {
				return 0
			}
			return *l
		}
		if before.CostMinor != in.CostMinor || before.SalvageMinor != in.SalvageMinor ||
			before.DepreciationMethod != in.DepreciationMethod || lifeOf(before.UsefulLifeMonths) != lifeOf(c.life) ||
			!before.PurchaseDate.Equal(c.purchase) {
			has, err := q.AsHasDepreciation(ctx, sqlc.AsHasDepreciationParams{TenantID: p.TenantID, AssetID: id})
			if err != nil {
				return err
			}
			if has {
				return errDepreciated
			}
		}
		if err := q.AsUpdate(ctx, sqlc.AsUpdateParams{Name: squeeze(in.Name), Category: squeeze(in.Category),
			SerialNo: trimPtr(in.SerialNo), VendorID: c.vendor, PurchaseDate: pgDay(c.purchase), CostMinor: in.CostMinor,
			SalvageMinor: in.SalvageMinor, DepreciationMethod: in.DepreciationMethod, UsefulLifeMonths: c.life,
			Notes: trimPtr(in.Notes), TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		if out, err = s.asset(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "asset", "inventory.asset.update", id, &out.BranchID, before, out, m)
	})
	return out, err
}

// lockAsset locks the row and returns the asset as the caller may see it.
func (s *Service) lockAsset(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Asset, error) {
	if _, err := q.AsLock(ctx, sqlc.AsLockParams{TenantID: p.TenantID, ID: id}); database.IsNoRows(err) {
		return Asset{}, errAsset
	} else if err != nil {
		return Asset{}, err
	}
	return s.asset(ctx, q, p, id)
}

// MoveAsset changes an asset's status, room and holder, keeping the move.
func (s *Service) MoveAsset(ctx context.Context, p *auth.Principal, id uuid.UUID, in moveRequest, m audit.Meta) (Asset, error) {
	on, _ := time.Parse(time.DateOnly, in.MovedOn)
	var out Asset
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.lockAsset(ctx, q, p, id)
		if err != nil {
			return err
		}
		if before.Status == AssetDisposed {
			return errAssetDisposed
		}
		if on.Before(before.PurchaseDate.Time) || on.After(s.today(ctx, q, p.TenantID)) {
			return fieldErr("moved_on", "invalid", "The date must be after the purchase and not in the future.")
		}
		room, emp := uuidPtr(in.RoomID), uuidPtr(in.EmployeeID)
		if err := s.place(ctx, q, p, before.BranchID, room, emp); err != nil {
			return err
		}
		if err := q.AsSetPlace(ctx, sqlc.AsSetPlaceParams{Status: in.Status, RoomID: room, EmployeeID: emp,
			TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		if err := q.AsInsertMove(ctx, sqlc.AsInsertMoveParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID, AssetID: id,
			MovedOn: pgDay(on), Status: in.Status, RoomID: room, EmployeeID: emp, Note: trimPtr(in.Note),
			CreatedBy: &p.UserID}); err != nil {
			return err
		}
		if out, err = s.asset(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "asset", "inventory.asset.move", id, &out.BranchID, before, out, m)
	})
	return out, err
}

// DisposeAsset writes an asset off: no more depreciation from the disposal month (D075).
func (s *Service) DisposeAsset(ctx context.Context, p *auth.Principal, id uuid.UUID, in disposeRequest, m audit.Meta) (Asset, error) {
	on, _ := time.Parse(time.DateOnly, in.DisposedOn)
	var out Asset
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.lockAsset(ctx, q, p, id)
		if err != nil {
			return err
		}
		if before.Status == AssetDisposed {
			return errAssetDisposed
		}
		if on.Before(before.PurchaseDate.Time) || on.After(s.today(ctx, q, p.TenantID)) {
			return errDisposeDate
		}
		if before.DepreciatedThrough != nil && !firstOf(on).After(before.DepreciatedThrough.Time) {
			return fieldErr("disposed_on", "depreciated",
				"Depreciation is posted through "+before.DepreciatedThrough.Format("January 2006")+"; dispose of it after that month.")
		}
		note := trimPtr(in.Note)
		if err := q.AsDispose(ctx, sqlc.AsDisposeParams{DisposedOn: pgDay(on), DisposalValueMinor: in.DisposalValueMinor,
			DisposalNote: note, TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		if err := q.AsInsertMove(ctx, sqlc.AsInsertMoveParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID, AssetID: id,
			MovedOn: pgDay(on), Status: AssetDisposed, Note: note, CreatedBy: &p.UserID}); err != nil {
			return err
		}
		if out, err = s.asset(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "asset", "inventory.asset.dispose", id, &out.BranchID, before, out, m)
	})
	return out, err
}

// RunDepreciation charges every straight-line asset at the caller's branches for each month still due up to and
// including month, then posts one entry per branch and month dated the month's last day. Running it again posts
// nothing new.
func (s *Service) RunDepreciation(ctx context.Context, p *auth.Principal, in runRequest, m audit.Meta) (DepreciationRun, error) {
	month, _ := time.Parse("2006-01", in.Month)
	out := DepreciationRun{Month: Date{month}}
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		if month.After(firstOf(s.today(ctx, q, p.TenantID))) {
			return errRunMonth
		}
		rows, err := q.AsDepreciable(ctx, sqlc.AsDepreciableParams{TenantID: p.TenantID, BranchIds: p.BranchIDs})
		if err != nil {
			return err
		}
		type key struct {
			branch uuid.UUID
			month  time.Time
		}
		totals := map[key]int64{}
		var order []key
		for _, r := range rows {
			var disposed *time.Time
			if r.DisposedOn.Valid {
				disposed = &r.DisposedOn.Time
			}
			due := dueMonths(r.PurchaseDate.Time, int(r.Life), int(r.MonthsDone), month, disposed)
			for i, mo := range due {
				amt := monthlyCharge(r.CostMinor-r.SalvageMinor, int(r.Life), int(r.MonthsDone)+i)
				if err := q.AsInsertDepreciation(ctx, sqlc.AsInsertDepreciationParams{ID: uuid.Must(uuid.NewV7()),
					TenantID: p.TenantID, AssetID: r.ID, Month: pgDay(mo), AmountMinor: amt, CreatedBy: &p.UserID}); err != nil {
					return err
				}
				k := key{r.BranchID, mo}
				if _, ok := totals[k]; !ok {
					order = append(order, k)
				}
				totals[k] += amt
				out.AmountMinor += amt
				out.Months++
			}
			if len(due) > 0 {
				out.Assets++
			}
		}
		for _, k := range order {
			if totals[k] == 0 {
				continue
			}
			if err := s.ledger.PostDepreciation(ctx, tx, p.TenantID, &p.UserID,
				Depreciation{BranchID: k.branch, Month: k.month, AmountMinor: totals[k]}); err != nil {
				return err
			}
		}
		if out.Months == 0 {
			return nil
		}
		id := uuid.Must(uuid.NewV7())
		return s.audit(ctx, tx, p, "asset_depreciation", "inventory.asset.depreciate", id, nil, nil, out, m)
	})
	return out, err
}
