-include .env
export

.PHONY: dev run build test test-integration lint sqlc migrate-up migrate-down migrate-new compose-up compose-down tidy

dev:            ## run API with live reload (requires `go install github.com/air-verse/air@latest`)
	air -c .air.toml

run:            ## run API once
	go run ./cmd/api

build:          ## build static binary into ./bin
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/api ./cmd/api

test:           ## unit tests with race detector
	go test -race -count=1 ./...

test-integration: ## integration tests (needs TEST_DATABASE_ADMIN_URL=postgres superuser URL)
	go test -race -count=1 -tags=integration ./...

lint:
	golangci-lint run ./...

sqlc:           ## regenerate type-safe queries from internal/db/queries/*.sql
	sqlc generate

migrate-up:
	go run github.com/pressly/goose/v3/cmd/goose@latest -dir migrations postgres "$(MIGRATION_DATABASE_URL)" up

migrate-down:
	go run github.com/pressly/goose/v3/cmd/goose@latest -dir migrations postgres "$(MIGRATION_DATABASE_URL)" down

migrate-new:    ## make migrate-new name=fees_core
	go run github.com/pressly/goose/v3/cmd/goose@latest -dir migrations -s create $(name) sql

compose-up:
	docker compose -f deploy/docker-compose.yml up -d

compose-down:
	docker compose -f deploy/docker-compose.yml down

tidy:
	go mod tidy
