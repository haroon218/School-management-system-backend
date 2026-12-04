package iam

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// AuditFilter filters the audit log.
type AuditFilter struct {
	EntityType string
	EntityID   *uuid.UUID
	ActorID    *uuid.UUID
	Action     string // prefix, e.g. "iam.user"
	From, To   *time.Time
}

// ListAuditLogs returns the school's audit trail, newest first.
func (s *Service) ListAuditLogs(ctx context.Context, p *auth.Principal, f AuditFilter, page httpx.PageParams) ([]AuditLogResponse, httpx.ListMeta, error) {
	arg := sqlc.ListAuditLogsParams{TenantID: p.TenantID, EntityID: f.EntityID, ActorID: f.ActorID, FromTs: f.From, ToTs: f.To,
		Lim: int32(page.Limit + 1)} //nolint:gosec // limit ≤ 100
	if f.EntityType != "" {
		arg.EntityType = &f.EntityType
	}
	if f.Action != "" {
		a := escapeLike(f.Action)
		arg.Action = &a
	}
	if page.Cursor != nil {
		arg.CursorTs, arg.CursorID = &page.Cursor.T, &page.Cursor.ID
	}
	var rows []sqlc.ListAuditLogsRow
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		rows, err = sqlc.New(tx).ListAuditLogs(ctx, arg)
		return err
	})
	if err != nil {
		return nil, httpx.ListMeta{}, err
	}
	meta := httpx.ListMeta{Limit: page.Limit}
	if len(rows) > page.Limit {
		rows = rows[:page.Limit]
		last := rows[len(rows)-1]
		meta.HasMore, meta.NextCursor = true, httpx.Cursor{T: last.CreatedAt, ID: last.ID}.Encode()
	}
	out := make([]AuditLogResponse, len(rows))
	for i, r := range rows {
		out[i] = AuditLogResponse{ID: r.ID, CreatedAt: r.CreatedAt, ActorID: r.ActorUserID, Action: r.Action,
			EntityType: r.EntityType, EntityID: r.EntityID, BranchID: r.BranchID, Before: r.Before, After: r.After, RequestID: r.RequestID}
		if r.ActorName != "" {
			name := r.ActorName
			out[i].ActorName = &name
		}
		if r.Ip != nil {
			ip := r.Ip.String()
			out[i].IP = &ip
		}
	}
	return out, meta, nil
}
