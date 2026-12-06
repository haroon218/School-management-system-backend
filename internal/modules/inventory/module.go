package inventory

import (
	"github.com/go-chi/chi/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

// Module wires inventory (M19).
type Module struct {
	Service *Service
	h       *handler
}

// New builds the module; numbers gives entries, orders and sales their numbers, bills raises vendor bills
// for goods received, fees and ledger take store sales on account or in cash
// (ledger also posts asset depreciation).
func New(d deps.Deps, numbers Numbers, bills Bills, fees Fees, ledger Ledger) *Module {
	svc := &Service{db: d.DB, clock: d.Clock, numbers: numbers, bills: bills, fees: fees, ledger: ledger}
	return &Module{Service: svc, h: &handler{svc: svc}}
}

// PublicRoutes: none.
func (m *Module) PublicRoutes(chi.Router) {}

// Routes mounts /inventory.
func (m *Module) Routes(r chi.Router) {
	view := auth.Require(httpx.Error, permView, permManage, permStock, permPurchase, permSell)
	manage := auth.Require(httpx.Error, permManage)
	stock := auth.Require(httpx.Error, permStock)
	purchase := auth.Require(httpx.Error, permPurchase)
	sell := auth.Require(httpx.Error, permSell)
	assets := auth.Require(httpx.Error, permAssets)
	r.Route("/inventory", func(r chi.Router) {
		r.With(view).Get("/categories", m.h.categories)
		r.With(manage).Post("/categories", m.h.createCategory)
		r.With(manage).Put("/categories/{id}", m.h.updateCategory)
		r.With(manage).Delete("/categories/{id}", m.h.deleteCategory)
		r.With(view).Get("/units", m.h.units)
		r.With(manage).Post("/units", m.h.createUnit)
		r.With(manage).Post("/units/defaults", m.h.defaultUnits)
		r.With(manage).Put("/units/{id}", m.h.updateUnit)
		r.With(manage).Delete("/units/{id}", m.h.deleteUnit)
		r.With(view).Get("/items", m.h.items)
		r.With(manage).Post("/items", m.h.createItem)
		r.With(view).Get("/items/{id}", m.h.item)
		r.With(manage).Put("/items/{id}", m.h.updateItem)
		r.With(manage).Delete("/items/{id}", m.h.deleteItem)
		r.With(view).Get("/items/{id}/ledger", m.h.ledger)
		r.With(view).Get("/stores", m.h.stores)
		r.With(manage).Post("/stores", m.h.createStore)
		r.With(manage).Put("/stores/{id}", m.h.updateStore)
		r.With(manage).Delete("/stores/{id}", m.h.deleteStore)
		r.With(view).Get("/stock", m.h.stock)
		r.With(view).Get("/entries", m.h.entries)
		r.With(stock).Post("/entries", m.h.createEntry)
		r.With(view).Get("/entries/{id}", m.h.entry)
		r.With(purchase).Get("/vendors", m.h.vendors)
		r.With(view).Get("/purchase-orders", m.h.purchaseOrders)
		r.With(purchase).Post("/purchase-orders", m.h.createPO)
		r.With(view).Get("/purchase-orders/{id}", m.h.purchaseOrder)
		r.With(purchase).Put("/purchase-orders/{id}", m.h.updatePO)
		r.With(purchase).Delete("/purchase-orders/{id}", m.h.deletePO)
		r.With(purchase).Post("/purchase-orders/{id}/place", m.h.poAction("place"))
		r.With(purchase).Post("/purchase-orders/{id}/cancel", m.h.poAction("cancel"))
		r.With(purchase).Post("/purchase-orders/{id}/close", m.h.poAction("close"))
		r.With(stock).Post("/purchase-orders/{id}/receive", m.h.receivePO)
		r.With(view).Get("/sales", m.h.sales)
		r.With(sell).Post("/sales", m.h.createSale)
		r.With(view).Get("/sales/{id}", m.h.sale)
		r.With(assets).Get("/assets", m.h.assets)
		r.With(assets).Post("/assets", m.h.createAsset)
		r.With(assets).Get("/assets/categories", m.h.assetCategories)
		r.With(assets).Post("/assets/depreciation", m.h.runDepreciation)
		r.With(assets).Get("/assets/{id}", m.h.asset)
		r.With(assets).Put("/assets/{id}", m.h.updateAsset)
		r.With(assets).Post("/assets/{id}/move", m.h.moveAsset)
		r.With(assets).Post("/assets/{id}/dispose", m.h.disposeAsset)
	})
	// Families: their own children's purchases.
	r.Get("/my/store-purchases", m.h.myPurchases)
}
