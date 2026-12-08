package customfields

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Load returns every definition of an entity (active or not) inside the caller's tenant transaction.
func Load(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, entity string) ([]Def, error) {
	rows, err := q.CfDefs(ctx, sqlc.CfDefsParams{TenantID: tenantID, Entity: entity})
	if err != nil {
		return nil, err
	}
	out := make([]Def, 0, len(rows))
	for _, r := range rows {
		d := Def{Key: r.Key, Label: r.Label, Type: r.Type, Required: r.Required, Active: r.IsActive, InList: r.InList}
		_ = json.Unmarshal(r.Options, &d.Options)
		out = append(out, d)
	}
	return out, nil
}
