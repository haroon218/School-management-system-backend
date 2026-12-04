// Command migrate applies goose migrations and River's schema (MIGRATION_DATABASE_URL, owner role).
package main

import (
	"context"
	"log/slog"
	"os"

	"github.com/haroon218/school-management-system-backend/migrations"
)

func main() {
	url := os.Getenv("MIGRATION_DATABASE_URL")
	if url == "" {
		slog.Error("MIGRATION_DATABASE_URL is not set")
		os.Exit(1)
	}
	if err := migrations.Up(context.Background(), url); err != nil {
		slog.Error("migrate", "err", err)
		os.Exit(1)
	}
	slog.Info("migrations applied")
}
