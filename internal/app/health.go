package app

import (
	"context"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

var (
	notFoundRoute    = &apperr.Error{Kind: apperr.KindNotFound, Code: "route_not_found", Message: "Route not found."}
	methodNotAllowed = &apperr.Error{Kind: apperr.KindBadRequest, Code: "method_not_allowed", Message: "Method not allowed."}
)

type healthHandler struct{ db *pgxpool.Pool }

// live reports that the process is up (no dependencies checked).
func (healthHandler) live(w http.ResponseWriter, _ *http.Request) {
	httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// ready reports whether dependencies (Postgres) are reachable.
func (h healthHandler) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := h.db.Ping(ctx); err != nil {
		httpx.JSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable", "database": "down"})
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok", "database": "up"})
}
