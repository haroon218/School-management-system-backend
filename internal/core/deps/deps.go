// Package deps holds the shared dependencies passed to every module constructor.
// It lives in core (not app) so modules can import it without an import cycle.
package deps

import (
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/clock"
	"github.com/haroon218/school-management-system-backend/internal/core/config"
	"github.com/haroon218/school-management-system-backend/internal/core/jobs"
	"github.com/haroon218/school-management-system-backend/internal/core/mailer"
	"github.com/haroon218/school-management-system-backend/internal/core/pdf"
	"github.com/haroon218/school-management-system-backend/internal/core/sms"
	"github.com/haroon218/school-management-system-backend/internal/core/storage"
)

// Deps are shared, long-lived dependencies.
type Deps struct {
	Cfg     config.Config
	Log     *slog.Logger
	DB      *pgxpool.Pool
	Tokens  *auth.TokenManager
	Clock   clock.Clock
	Mailer  mailer.Mailer
	Jobs    *jobs.Queue // register workers in New; enqueue with InsertTx
	Storage storage.Storage
	PDF     pdf.Renderer // HTML → PDF (Gotenberg); pdf.Disabled when not configured
	SMS     sms.Sender   // sms.Disabled when no provider is configured
}
