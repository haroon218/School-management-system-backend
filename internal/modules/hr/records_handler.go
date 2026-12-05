package hr

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

func subID(r *http.Request, key string, notFound error) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, key))
	if err != nil {
		return uuid.Nil, notFound
	}
	return id, nil
}

func (h *handler) contracts(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	var out []Contract
	if err == nil {
		out, err = h.svc.ListContracts(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) saveContract(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in contractRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	p := auth.MustPrincipal(r.Context())
	if chi.URLParam(r, "contractId") == "" {
		out, err := h.svc.AddContract(r.Context(), p, id, in, audit.MetaFrom(r))
		reply(w, r, http.StatusCreated, out, err)
		return
	}
	cid, err := subID(r, "contractId", errContract)
	var out Contract
	if err == nil {
		out, err = h.svc.UpdateContract(r.Context(), p, id, cid, in, audit.MetaFrom(r))
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) deleteContract(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err == nil {
		var cid uuid.UUID
		if cid, err = subID(r, "contractId", errContract); err == nil {
			err = h.svc.DeleteContract(r.Context(), auth.MustPrincipal(r.Context()), id, cid, audit.MetaFrom(r))
		}
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) documents(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	var out []EmployeeDocument
	if err == nil {
		out, err = h.svc.ListDocuments(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) addDocument(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in employeeDocumentRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.AddDocument(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) verifyDocument(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	var out EmployeeDocument
	if err == nil {
		var did uuid.UUID
		if did, err = subID(r, "docId", errEmpDocument); err == nil {
			out, err = h.svc.VerifyDocument(r.Context(), auth.MustPrincipal(r.Context()), id, did, audit.MetaFrom(r))
		}
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) removeDocument(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err == nil {
		var did uuid.UUID
		if did, err = subID(r, "docId", errEmpDocument); err == nil {
			err = h.svc.RemoveDocument(r.Context(), auth.MustPrincipal(r.Context()), id, did, audit.MetaFrom(r))
		}
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) getExit(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	var out Exit
	if err == nil {
		out, err = h.svc.GetExit(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) recordExit(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in exitRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.RecordExit(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) settleExit(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in settlementRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.SetSettlement(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) undoExit(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	var out EmployeeResponse
	if err == nil {
		out, err = h.svc.UndoExit(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	reply(w, r, http.StatusOK, out, err)
}
