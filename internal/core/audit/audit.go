// Package audit writes audit-log entries inside the caller's transaction.
package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"

	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Entry is one audit record. Before/After are marshalled to JSON (pass nil to omit).
type Entry struct {
	TenantID   uuid.UUID
	ActorID    *uuid.UUID
	Action     string // e.g. "platform.tenant.signup", "fees.invoice.void"
	EntityType string
	EntityID   *uuid.UUID
	BranchID   *uuid.UUID
	Before     any
	After      any
}

// Meta is request context captured for the audit trail.
type Meta struct {
	IP        *netip.Addr
	UserAgent *string
	RequestID *string
}

// MetaFrom extracts audit metadata from an HTTP request.
func MetaFrom(r *http.Request) Meta {
	m := Meta{IP: httpx.ClientIP(r)}
	if ua := r.UserAgent(); ua != "" {
		m.UserAgent = &ua
	}
	if id := middleware.GetReqID(r.Context()); id != "" {
		m.RequestID = &id
	}
	return m
}

// Write inserts an entry using tx (must already have app.tenant_id set to e.TenantID).
func Write(ctx context.Context, tx pgx.Tx, e Entry, m Meta) error {
	before, err := marshal(e.Before)
	if err != nil {
		return err
	}
	after, err := marshal(e.After)
	if err != nil {
		return err
	}
	return sqlc.New(tx).InsertAuditLog(ctx, sqlc.InsertAuditLogParams{
		ID:          uuid.Must(uuid.NewV7()),
		TenantID:    e.TenantID,
		ActorUserID: e.ActorID,
		Action:      e.Action,
		EntityType:  e.EntityType,
		EntityID:    e.EntityID,
		BranchID:    e.BranchID,
		Ip:          m.IP,
		UserAgent:   m.UserAgent,
		Before:      before,
		After:       after,
		RequestID:   m.RequestID,
	})
}

func marshal(v any) ([]byte, error) {
	if v == nil {
		return nil, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("audit marshal: %w", err)
	}
	return b, nil
}
