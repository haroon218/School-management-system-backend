package school

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// ListSettings returns the effective value of every registered setting for the school, or for a branch
// (branch override > school value > default).
func (s *Service) ListSettings(ctx context.Context, p *auth.Principal, branchID *uuid.UUID) ([]SettingResponse, error) {
	if branchID != nil && !p.CanAccessBranch(*branchID) {
		return nil, apperr.NotFound("Branch")
	}
	var rows []sqlc.ListSettingsRow
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		rows, err = sqlc.New(tx).ListSettings(ctx, sqlc.ListSettingsParams{TenantID: p.TenantID, BranchID: branchID})
		return err
	})
	if err != nil {
		return nil, err
	}
	return effectiveSettings(rows, branchID), nil
}

func effectiveSettings(rows []sqlc.ListSettingsRow, branchID *uuid.UUID) []SettingResponse {
	school, branch := map[string]json.RawMessage{}, map[string]json.RawMessage{}
	for _, r := range rows {
		if r.BranchID == nil {
			school[r.Key] = r.Value
		} else if branchID != nil && *r.BranchID == *branchID {
			branch[r.Key] = r.Value
		}
	}
	out := make([]SettingResponse, 0, len(settingsRegistry))
	for _, d := range settingsRegistry {
		sr := SettingResponse{Key: d.Key, Description: d.Description, BranchLevel: d.BranchLevel, Source: "default", Value: marshalJSON(d.Default)}
		if v, ok := school[d.Key]; ok {
			sr.Value, sr.Source = v, "school"
		}
		if v, ok := branch[d.Key]; ok && d.BranchLevel {
			sr.Value, sr.Source = v, "branch"
		}
		out = append(out, sr)
	}
	return out
}

func settingTarget(p *auth.Principal, key string, branchID *uuid.UUID) (settingDef, error) {
	def, ok := lookupSetting(key)
	if !ok {
		return def, apperr.NotFound("Setting")
	}
	if branchID != nil && !def.BranchLevel {
		return def, apperr.Rule("not_branch_level", "This setting applies to the whole school and can't be set per branch.")
	}
	if !canAccess(p, branchID) {
		return def, errBranchScope
	}
	return def, nil
}

// PutSetting stores a school-wide or branch value for a registered key.
func (s *Service) PutSetting(ctx context.Context, p *auth.Principal, key string, branchID *uuid.UUID, value json.RawMessage, m audit.Meta) error {
	def, err := settingTarget(p, key, branchID)
	if err != nil {
		return err
	}
	if !def.validate(value) {
		return apperr.Validation([]apperr.FieldError{{Field: "value", Code: "invalid", Message: "This value isn't valid for " + key + "."}})
	}
	return database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		if branchID != nil {
			if _, err := loadBranch(ctx, q, p, *branchID); err != nil {
				return err
			}
		}
		if err := q.UpsertSetting(ctx, sqlc.UpsertSettingParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID, BranchID: branchID, Key: key, Value: value, UpdatedBy: &p.UserID,
		}); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{
			TenantID: p.TenantID, ActorID: &p.UserID, Action: "school.settings.update", EntityType: "setting",
			BranchID: branchID, After: map[string]any{"key": key, "value": value},
		}, m)
	})
}

// ResetSetting removes a school or branch value so the next level (or the default) applies.
func (s *Service) ResetSetting(ctx context.Context, p *auth.Principal, key string, branchID *uuid.UUID, m audit.Meta) error {
	if _, err := settingTarget(p, key, branchID); err != nil {
		return err
	}
	return database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		n, err := sqlc.New(tx).DeleteSetting(ctx, sqlc.DeleteSettingParams{TenantID: p.TenantID, Key: key, BranchID: branchID})
		if err != nil || n == 0 {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{
			TenantID: p.TenantID, ActorID: &p.UserID, Action: "school.settings.reset", EntityType: "setting",
			BranchID: branchID, Before: map[string]any{"key": key},
		}, m)
	})
}
