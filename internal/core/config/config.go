// Package config loads typed configuration from environment variables.
package config

import (
	"fmt"
	"time"

	"github.com/caarlos0/env/v11"
)

// Config is the full application configuration. Every field comes from an env var.
type Config struct {
	Env      string `env:"APP_ENV" envDefault:"development"` // development|staging|production
	HTTPAddr string `env:"HTTP_ADDR" envDefault:":8080"`
	LogLevel string `env:"LOG_LEVEL" envDefault:"info"`

	DatabaseURL     string        `env:"DATABASE_URL,required"`
	DBMaxConns      int32         `env:"DB_MAX_CONNS" envDefault:"16"`
	DBMinConns      int32         `env:"DB_MIN_CONNS" envDefault:"2"`
	DBConnLifetime  time.Duration `env:"DB_CONN_LIFETIME" envDefault:"30m"`
	MigrateOnStart  bool          `env:"MIGRATE_ON_START" envDefault:"false"`
	MigrationDBURL  string        `env:"MIGRATION_DATABASE_URL"` // owner role; falls back to DatabaseURL
	RequestTimeout  time.Duration `env:"REQUEST_TIMEOUT" envDefault:"30s"`
	ShutdownTimeout time.Duration `env:"SHUTDOWN_TIMEOUT" envDefault:"15s"`
	MaxBodyBytes    int64         `env:"MAX_BODY_BYTES" envDefault:"1048576"`

	CORSAllowedOrigins []string `env:"CORS_ALLOWED_ORIGINS" envSeparator:"," envDefault:"http://localhost:4200"`
	// CORSNativeOrigins are the parents' mobile app's WebView origins (Capacitor: iOS
	// capacitor://localhost, Android https://localhost). Set it empty to refuse the app.
	CORSNativeOrigins []string `env:"CORS_NATIVE_ORIGINS" envSeparator:"," envDefault:"capacitor://localhost,https://localhost"`

	JWTIssuer        string        `env:"JWT_ISSUER" envDefault:"sms-api"`
	JWTPrivateKeyB64 string        `env:"JWT_PRIVATE_KEY_B64"` // Ed25519 seed (32 bytes) base64; dev key generated if empty
	AccessTokenTTL   time.Duration `env:"ACCESS_TOKEN_TTL" envDefault:"15m"`
	RefreshTokenTTL  time.Duration `env:"REFRESH_TOKEN_TTL" envDefault:"720h"`

	// CookieSecure sets the Secure flag on auth cookies. Defaults to true in production.
	CookieSecure bool `env:"COOKIE_SECURE" envDefault:"false"`
	// AppBaseURL is the frontend origin used in emailed links (password reset, invites).
	AppBaseURL string `env:"APP_BASE_URL" envDefault:"http://localhost:4200"`
	// TrustedProxyHops is the number of reverse proxies WE run in front of the API (0 = none).
	// The client IP is then read from X-Forwarded-For counting from the right, so spoofed
	// left-most entries are ignored. Wrong values let clients bypass per-IP rate limits.
	TrustedProxyHops int `env:"TRUSTED_PROXY_HOPS" envDefault:"0"`

	// Object storage (S3-compatible). Uploads are disabled (503) while S3_BUCKET is empty.
	S3Endpoint  string `env:"S3_ENDPOINT"` // host[:port], e.g. s3.amazonaws.com or localhost:9000
	S3Region    string `env:"S3_REGION" envDefault:"us-east-1"`
	S3Bucket    string `env:"S3_BUCKET"`
	S3AccessKey string `env:"S3_ACCESS_KEY"`
	S3SecretKey string `env:"S3_SECRET_KEY"`
	S3UseSSL    bool   `env:"S3_USE_SSL" envDefault:"true"`

	// GotenbergURL renders PDFs (report cards); empty disables PDF downloads.
	GotenbergURL string `env:"GOTENBERG_URL"`
	// SMSProvider sends SMS notifications: "" (off) or "log" (development). Real providers plug into internal/core/sms.
	SMSProvider string `env:"SMS_PROVIDER"`

	// Email. MAIL_PROVIDER: log (default; emails only go to the log), smtp or brevo.
	MailProvider string `env:"MAIL_PROVIDER" envDefault:"log"`
	MailFrom     string `env:"MAIL_FROM"` // "EDVORA <no-reply@example.com>"
	SMTPHost     string `env:"SMTP_HOST"`
	SMTPPort     int    `env:"SMTP_PORT" envDefault:"587"`
	SMTPUsername string `env:"SMTP_USERNAME"`
	SMTPPassword string `env:"SMTP_PASSWORD"`
	BrevoAPIKey  string `env:"BREVO_API_KEY"`
}

// IsProduction reports whether the app runs in production.
func (c Config) IsProduction() bool { return c.Env == "production" }

// Load parses env vars into Config and validates cross-field rules.
func Load() (Config, error) {
	cfg, err := env.ParseAs[Config]()
	if err != nil {
		return Config{}, fmt.Errorf("parse env: %w", err)
	}
	if cfg.MigrationDBURL == "" {
		cfg.MigrationDBURL = cfg.DatabaseURL
	}
	if cfg.IsProduction() {
		cfg.CookieSecure = true
	}
	if cfg.IsProduction() && cfg.JWTPrivateKeyB64 == "" {
		return Config{}, fmt.Errorf("JWT_PRIVATE_KEY_B64 is required in production")
	}
	return cfg, nil
}
