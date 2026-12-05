package inventory

import (
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

type handler struct{ svc *Service }

func reply[T any](w http.ResponseWriter, r *http.Request, code int, out T, err error) {
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, code, out)
}

func idParam(r *http.Request, notFound error) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return id, notFound
	}
	return id, nil
}

// create decodes a body and calls fn (201).
func create[In, Out any](w http.ResponseWriter, r *http.Request, fn func(*auth.Principal, In, audit.Meta) (Out, error)) {
	var in In
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := fn(auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

// update parses {id}, decodes a body and calls fn (200).
func update[In, Out any](w http.ResponseWriter, r *http.Request, notFound error,
	fn func(*auth.Principal, uuid.UUID, In, audit.Meta) (Out, error)) {
	id, err := idParam(r, notFound)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in In
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := fn(auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func remove(w http.ResponseWriter, r *http.Request, notFound error, fn func(*auth.Principal, uuid.UUID, audit.Meta) error) {
	id, err := idParam(r, notFound)
	if err == nil {
		err = fn(auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func queryUUID(r *http.Request, name string) (*uuid.UUID, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return nil, nil
	}
	id, err := uuid.Parse(v)
	if err != nil {
		return nil, apperr.BadRequest("invalid_"+name, name+" must be a UUID.")
	}
	return &id, nil
}

func queryDate(r *http.Request, name string) (*time.Time, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return nil, nil
	}
	t, err := time.Parse(time.DateOnly, v)
	if err != nil {
		return nil, apperr.BadRequest("invalid_"+name, name+" must be a date (YYYY-MM-DD).")
	}
	return &t, nil
}

func flag(r *http.Request, name string) bool { return r.URL.Query().Get(name) == "true" }

// ── Categories ──

func (h *handler) categories(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Categories(r.Context(), auth.MustPrincipal(r.Context()), flag(r, "archived"))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) createCategory(w http.ResponseWriter, r *http.Request) {
	create(w, r, func(p *auth.Principal, in categoryRequest, m audit.Meta) (Category, error) {
		return h.svc.CreateCategory(r.Context(), p, in, m)
	})
}

func (h *handler) updateCategory(w http.ResponseWriter, r *http.Request) {
	update(w, r, errCategory, func(p *auth.Principal, id uuid.UUID, in categoryRequest, m audit.Meta) (Category, error) {
		return h.svc.UpdateCategory(r.Context(), p, id, in, m)
	})
}

func (h *handler) deleteCategory(w http.ResponseWriter, r *http.Request) {
	remove(w, r, errCategory, func(p *auth.Principal, id uuid.UUID, m audit.Meta) error {
		return h.svc.DeleteCategory(r.Context(), p, id, m)
	})
}

// ── Units ──

func (h *handler) units(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Units(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) defaultUnits(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.DefaultUnitsFor(r.Context(), auth.MustPrincipal(r.Context()), audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) createUnit(w http.ResponseWriter, r *http.Request) {
	create(w, r, func(p *auth.Principal, in unitRequest, m audit.Meta) (Unit, error) {
		return h.svc.CreateUnit(r.Context(), p, in, m)
	})
}

func (h *handler) updateUnit(w http.ResponseWriter, r *http.Request) {
	update(w, r, errUnit, func(p *auth.Principal, id uuid.UUID, in unitRequest, m audit.Meta) (Unit, error) {
		return h.svc.UpdateUnit(r.Context(), p, id, in, m)
	})
}

func (h *handler) deleteUnit(w http.ResponseWriter, r *http.Request) {
	remove(w, r, errUnit, func(p *auth.Principal, id uuid.UUID, m audit.Meta) error {
		return h.svc.DeleteUnit(r.Context(), p, id, m)
	})
}

// ── Items ──

func (h *handler) items(w http.ResponseWriter, r *http.Request) {
	f := ItemFilter{Q: strings.TrimSpace(r.URL.Query().Get("q")), Archived: flag(r, "archived"), Saleable: flag(r, "saleable"),
		Low: flag(r, "low")}
	var err error
	if f.CategoryID, err = queryUUID(r, "category_id"); err == nil {
		f.StoreID, err = queryUUID(r, "store_id")
	}
	var out []Item
	if err == nil {
		out, err = h.svc.Items(r.Context(), auth.MustPrincipal(r.Context()), f)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) item(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, errItem)
	var out Item
	if err == nil {
		out, err = h.svc.Item(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) createItem(w http.ResponseWriter, r *http.Request) {
	create(w, r, func(p *auth.Principal, in itemRequest, m audit.Meta) (Item, error) {
		return h.svc.CreateItem(r.Context(), p, in, m)
	})
}

func (h *handler) updateItem(w http.ResponseWriter, r *http.Request) {
	update(w, r, errItem, func(p *auth.Principal, id uuid.UUID, in itemRequest, m audit.Meta) (Item, error) {
		return h.svc.UpdateItem(r.Context(), p, id, in, m)
	})
}

func (h *handler) deleteItem(w http.ResponseWriter, r *http.Request) {
	remove(w, r, errItem, func(p *auth.Principal, id uuid.UUID, m audit.Meta) error {
		return h.svc.DeleteItem(r.Context(), p, id, m)
	})
}

func (h *handler) ledger(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, errItem)
	var store *uuid.UUID
	if err == nil {
		store, err = queryUUID(r, "store_id")
	}
	var out []Movement
	if err == nil {
		out, err = h.svc.Ledger(r.Context(), auth.MustPrincipal(r.Context()), id, store)
	}
	reply(w, r, http.StatusOK, out, err)
}

// ── Stores ──

func (h *handler) stores(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Stores(r.Context(), auth.MustPrincipal(r.Context()), flag(r, "archived"))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) createStore(w http.ResponseWriter, r *http.Request) {
	create(w, r, func(p *auth.Principal, in storeRequest, m audit.Meta) (Store, error) {
		return h.svc.CreateStore(r.Context(), p, in, m)
	})
}

func (h *handler) updateStore(w http.ResponseWriter, r *http.Request) {
	update(w, r, errStore, func(p *auth.Principal, id uuid.UUID, in storeRequest, m audit.Meta) (Store, error) {
		return h.svc.UpdateStore(r.Context(), p, id, in, m)
	})
}

func (h *handler) deleteStore(w http.ResponseWriter, r *http.Request) {
	remove(w, r, errStore, func(p *auth.Principal, id uuid.UUID, m audit.Meta) error {
		return h.svc.DeleteStore(r.Context(), p, id, m)
	})
}

// ── Stock ──

func (h *handler) stock(w http.ResponseWriter, r *http.Request) {
	store, err := queryUUID(r, "store_id")
	var item *uuid.UUID
	if err == nil {
		item, err = queryUUID(r, "item_id")
	}
	var out []Balance
	if err == nil {
		out, err = h.svc.Stock(r.Context(), auth.MustPrincipal(r.Context()), store, item, flag(r, "empty"))
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) entries(w http.ResponseWriter, r *http.Request) {
	f := EntryFilter{Type: r.URL.Query().Get("type"), Q: strings.TrimSpace(r.URL.Query().Get("q"))}
	var err error
	if f.StoreID, err = queryUUID(r, "store_id"); err == nil {
		if f.From, err = queryDate(r, "from"); err == nil {
			f.To, err = queryDate(r, "to")
		}
	}
	switch f.Type {
	case "", TypeReceive, TypeIssue, TypeTransfer, TypeAdjust, TypeReturn:
	default:
		err = apperr.BadRequest("invalid_type", "type is not a stock entry type.")
	}
	var out []Entry
	if err == nil {
		out, err = h.svc.Entries(r.Context(), auth.MustPrincipal(r.Context()), f)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) entry(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, errEntry)
	var out Entry
	if err == nil {
		out, err = h.svc.Entry(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) createEntry(w http.ResponseWriter, r *http.Request) {
	create(w, r, func(p *auth.Principal, in entryRequest, m audit.Meta) (Entry, error) {
		return h.svc.CreateEntry(r.Context(), p, in, m)
	})
}
