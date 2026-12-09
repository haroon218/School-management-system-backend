// Package app is the composition root: it builds dependencies, mounts modules and runs the server.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"

	"github.com/haroon218/school-management-system-backend/internal/core/approval"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/clock"
	"github.com/haroon218/school-management-system-backend/internal/core/config"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/core/jobs"
	"github.com/haroon218/school-management-system-backend/internal/core/mailer"
	"github.com/haroon218/school-management-system-backend/internal/core/pdf"
	"github.com/haroon218/school-management-system-backend/internal/core/sms"
	"github.com/haroon218/school-management-system-backend/internal/core/storage"
	"github.com/haroon218/school-management-system-backend/internal/modules/academics"
	"github.com/haroon218/school-management-system-backend/internal/modules/accounts"
	"github.com/haroon218/school-management-system-backend/internal/modules/activities"
	"github.com/haroon218/school-management-system-backend/internal/modules/admissions"
	"github.com/haroon218/school-management-system-backend/internal/modules/approvals"
	"github.com/haroon218/school-management-system-backend/internal/modules/attendance"
	"github.com/haroon218/school-management-system-backend/internal/modules/comms"
	"github.com/haroon218/school-management-system-backend/internal/modules/documents"
	"github.com/haroon218/school-management-system-backend/internal/modules/exams"
	"github.com/haroon218/school-management-system-backend/internal/modules/fees"
	"github.com/haroon218/school-management-system-backend/internal/modules/files"
	"github.com/haroon218/school-management-system-backend/internal/modules/frontoffice"
	"github.com/haroon218/school-management-system-backend/internal/modules/hostel"
	"github.com/haroon218/school-management-system-backend/internal/modules/hr"
	"github.com/haroon218/school-management-system-backend/internal/modules/iam"
	"github.com/haroon218/school-management-system-backend/internal/modules/inventory"
	"github.com/haroon218/school-management-system-backend/internal/modules/learning"
	"github.com/haroon218/school-management-system-backend/internal/modules/library"
	"github.com/haroon218/school-management-system-backend/internal/modules/payroll"
	"github.com/haroon218/school-management-system-backend/internal/modules/platform"
	"github.com/haroon218/school-management-system-backend/internal/modules/reports"
	"github.com/haroon218/school-management-system-backend/internal/modules/school"
	"github.com/haroon218/school-management-system-backend/internal/modules/students"
	"github.com/haroon218/school-management-system-backend/internal/modules/timetable"
	"github.com/haroon218/school-management-system-backend/internal/modules/transport"
	"github.com/haroon218/school-management-system-backend/internal/modules/welfare"
	"github.com/haroon218/school-management-system-backend/migrations"
)

// Module is implemented by every business module (internal/modules/*).
type Module interface {
	// Routes mounts the module's routes on the authenticated /api/v1 router.
	Routes(r chi.Router)
}

// PublicModule is optionally implemented by modules that expose unauthenticated routes (login, signup).
type PublicModule interface {
	PublicRoutes(r chi.Router)
}

// Run boots the application and blocks until ctx is cancelled.
func Run(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	if cfg.MigrateOnStart {
		if err := migrations.Up(ctx, cfg.MigrationDBURL); err != nil {
			return err
		}
		log.Info("migrations applied")
	}

	pool, err := database.NewPool(ctx, database.PoolConfig{
		URL: cfg.DatabaseURL, MaxConns: cfg.DBMaxConns, MinConns: cfg.DBMinConns, ConnLifetime: cfg.DBConnLifetime,
	})
	if err != nil {
		return err
	}
	defer pool.Close()

	tokens, err := auth.NewTokenManager(cfg.JWTIssuer, cfg.AccessTokenTTL, cfg.JWTPrivateKeyB64)
	if err != nil {
		return err
	}
	if cfg.JWTPrivateKeyB64 == "" {
		log.Warn("JWT_PRIVATE_KEY_B64 not set: using an ephemeral signing key (tokens die on restart)")
	}

	store, err := storage.New(storage.Config{
		Endpoint: cfg.S3Endpoint, Region: cfg.S3Region, Bucket: cfg.S3Bucket, AccessKey: cfg.S3AccessKey,
		SecretKey: cfg.S3SecretKey, UseSSL: cfg.S3UseSSL,
	})
	if err != nil {
		return err
	}
	if _, off := store.(storage.Disabled); off {
		log.Warn("S3_BUCKET not set: file uploads are disabled")
	}

	d := deps.Deps{
		Cfg: cfg, Log: log, DB: pool, Tokens: tokens, Clock: clock.System{}, Mailer: newMailer(cfg, log),
		Jobs: jobs.New(pool, log), Storage: store, PDF: pdf.New(cfg.GotenbergURL), SMS: sms.New(cfg.SMSProvider, log),
	}
	if _, off := d.PDF.(pdf.Disabled); off {
		log.Warn("GOTENBERG_URL not set: PDF downloads are disabled")
	}
	mods, err := modules(ctx, d)
	if err != nil {
		return err
	}
	if err := d.Jobs.Start(ctx); err != nil {
		return fmt.Errorf("start jobs: %w", err)
	}
	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           NewRouter(d, mods),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       cfg.RequestTimeout,
		WriteTimeout:      cfg.RequestTimeout + 5*time.Second,
		IdleTimeout:       120 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info("http server listening", "addr", cfg.HTTPAddr, "env", cfg.Env)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		return fmt.Errorf("http server: %w", err)
	case <-ctx.Done():
	}
	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	err = srv.Shutdown(shutdownCtx)
	return errors.Join(err, d.Jobs.Stop(shutdownCtx))
}

// modules builds every business module and runs their startup tasks. Add new modules here.
// Cross-module dependencies are passed as consumer-declared interfaces (see wiring.go).
func modules(ctx context.Context, d deps.Deps) ([]Module, error) {
	iamMod := iam.New(d)
	if err := iamMod.Service.SyncPermissions(ctx); err != nil {
		return nil, fmt.Errorf("sync permissions: %w", err)
	}
	schoolMod := school.New(d)
	commsMod := comms.New(d)
	filesMod := files.New(d)
	attendanceMod := attendance.New(d, calendarAdapter{schoolMod.Service}, notifyAdapter{commsMod.Service})
	accountsMod := accounts.New(d, numbersAdapter{schoolMod.Service})
	studentsMod := students.New(d, numbersAdapter{schoolMod.Service}, portalAdapter{iamMod.Service})
	feesMod := fees.New(d, numbersAdapter{schoolMod.Service}, notifyAdapter{commsMod.Service}, feesLedger{accountsMod.Service})
	approvalsMod := approvals.New(d, notifyAdapter{commsMod.Service})
	hrMod := hr.New(d, numbersAdapter{schoolMod.Service}, calendarAdapter{schoolMod.Service}, attendanceMod.Service,
		staffLoginAdapter{iamMod.Service})
	payrollMod := payroll.New(d, calendarAdapter{schoolMod.Service}, notifyAdapter{commsMod.Service}, payrollLedger{accountsMod.Service})
	inventoryMod := inventory.New(d, numbersAdapter{schoolMod.Service}, purchaseBills{accountsMod.Service}, storeFees{feesMod.Service},
		storeLedger{accountsMod.Service})
	// Approval workflows (H1, D104): each module opens and decides through the gate; the inbox finishes through
	// the owning module.
	gate := approvalsMod.Gate()
	hrMod.Service.SetApprovals(gate)
	feesMod.Service.SetApprovals(gate)
	payrollMod.Service.SetApprovals(gate)
	payrollMod.Service.SetFiles(payrollFiles{filesMod.Service})
	inventoryMod.Service.SetApprovals(gate)
	accountsMod.Service.SetApprovals(gate)
	approvalsMod.Service.Register(approval.TypeLeave, hrMod.Service)
	approvalsMod.Service.Register(approval.TypeDiscount, feesMod.Service)
	approvalsMod.Service.Register(approval.TypePayrollRun, payrollMod.Service)
	approvalsMod.Service.Register(approval.TypePurchaseOrder, inventoryMod.Service)
	approvalsMod.Service.Register(approval.TypeBill, accountsMod.Service)
	approvalsMod.Service.Register(approval.TypeJournal, accountsMod.Service)
	approvalsMod.Service.Register(approval.TypeClaim, payrollMod.Service)
	mods := []Module{
		iamMod,
		schoolMod,
		academics.New(d),
		hrMod,
		payrollMod,
		studentsMod,
		admissions.New(d, numbersAdapter{schoolMod.Service}, studentsMod.Service, notifyAdapter{commsMod.Service}, filesAdapter{filesMod.Service}),
		feesMod,
		attendanceMod,
		timetable.New(d, calendarAdapter{schoolMod.Service}),
		exams.New(d, notifyAdapter{commsMod.Service}, examFees{feesMod.Service}),
		learning.New(d, learningFiles{filesMod.Service}),
		documents.New(d, numbersAdapter{schoolMod.Service}),
		library.New(d, numbersAdapter{schoolMod.Service}, libraryFees{feesMod.Service}),
		transport.New(d),
		hostel.New(d, notifyAdapter{commsMod.Service}),
		inventoryMod,
		frontoffice.New(d, numbersAdapter{schoolMod.Service}),
		welfare.New(d, notifyAdapter{commsMod.Service}),
		activities.New(d, activityFees{feesMod.Service}, notifyAdapter{commsMod.Service}, eventFiles{filesMod.Service}),
		commsMod,
		reports.New(d),
		approvalsMod,
		accountsMod,
		filesMod,
		platform.New(d, identityAdapter{iamMod.Service}, setupAdapter{schoolMod.Service}),
	}
	// Workers are registered by the constructors above; the River client is built once they all are.
	if err := d.Jobs.Build(); err != nil {
		return nil, fmt.Errorf("build jobs: %w", err)
	}
	return mods, nil
}

// corsOrigins is the web app's origins plus the mobile app's WebView origins, without blanks or repeats.
func corsOrigins(c config.Config) []string {
	seen := map[string]bool{}
	var out []string
	for _, o := range append(slices.Clone(c.CORSAllowedOrigins), c.CORSNativeOrigins...) {
		o = strings.TrimSpace(o)
		if o == "" || seen[o] {
			continue
		}
		seen[o] = true
		out = append(out, o)
	}
	return out
}

// NewRouter builds the HTTP router with the global middleware stack.
func NewRouter(d deps.Deps, mods []Module) http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	if d.Cfg.TrustedProxyHops > 0 {
		r.Use(httpx.TrustedProxyIP(d.Cfg.TrustedProxyHops))
	}
	r.Use(httpx.AccessLog(d.Log), middleware.Recoverer)
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   corsOrigins(d.Cfg),
		AllowedMethods:   []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Authorization", "Content-Type", "Idempotency-Key", "X-Request-Id", auth.ClientTypeHeader},
		ExposedHeaders:   []string{"X-Request-Id"},
		AllowCredentials: true,
		MaxAge:           600,
	}))
	r.Use(httpx.SecureHeaders, middleware.Timeout(d.Cfg.RequestTimeout), httpx.BodyLimit(d.Cfg.MaxBodyBytes))
	r.Use(middleware.Compress(5, "application/json", "application/problem+json"))

	r.NotFound(func(w http.ResponseWriter, r *http.Request) { httpx.Error(w, r, notFoundRoute) })
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) { httpx.Error(w, r, methodNotAllowed) })

	health := healthHandler{db: d.DB}
	r.Get("/healthz", health.live)
	r.Get("/readyz", health.ready)

	r.Route("/api/v1", func(api chi.Router) {
		// Public routes (no token).
		api.Group(func(pub chi.Router) {
			for _, m := range mods {
				if pm, ok := m.(PublicModule); ok {
					pm.PublicRoutes(pub)
				}
			}
		})
		// Authenticated routes.
		api.Group(func(priv chi.Router) {
			priv.Use(d.Tokens.Authenticate(httpx.Error))
			// Suspended schools are read-only (D082): sign out, switch school, mark notifications read and dismiss
			// platform announcements still work.
			priv.Use(auth.ReadOnlyGuard(httpx.Error, "/api/v1/auth/", "/api/v1/notifications", "/api/v1/platform-announcements"))
			for _, m := range mods {
				m.Routes(priv)
			}
		})
	})
	return r
}

// newMailer picks the email sender from MAIL_PROVIDER: smtp, brevo, or log (the default: emails only go to the log).
func newMailer(cfg config.Config, log *slog.Logger) mailer.Mailer {
	switch cfg.MailProvider {
	case "smtp":
		if cfg.SMTPHost != "" && cfg.MailFrom != "" {
			log.Info("email: sending through SMTP", "host", cfg.SMTPHost, "port", cfg.SMTPPort)
			return mailer.SMTP{Host: cfg.SMTPHost, Port: cfg.SMTPPort, Username: cfg.SMTPUsername, Password: cfg.SMTPPassword, From: cfg.MailFrom}
		}
		log.Warn("MAIL_PROVIDER=smtp needs SMTP_HOST and MAIL_FROM: emails go to the log only")
	case "brevo":
		if cfg.BrevoAPIKey != "" && cfg.MailFrom != "" {
			log.Info("email: sending through the Brevo API")
			return mailer.Brevo{APIKey: cfg.BrevoAPIKey, From: cfg.MailFrom}
		}
		log.Warn("MAIL_PROVIDER=brevo needs BREVO_API_KEY and MAIL_FROM: emails go to the log only")
	default:
		log.Warn("MAIL_PROVIDER not set: emails (invites, password resets) only go to the log")
	}
	return mailer.Log{L: log}
}
