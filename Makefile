.DEFAULT_GOAL := help

WITH_ENV := ./scripts/with-env.sh

.PHONY: help run devstack migrate reconcile build test vet fmt fmt-check lint check hooks up down

help: ## List the available targets
	@awk -F ':.*## ' '/^[a-z-]+:.*## / { printf "  %-12s %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

run: ## Run the indexer and API against DATABASE_URL (reads .env)
	$(WITH_ENV) go run ./cmd/api

devstack: ## Run the whole stack with an embedded Postgres
	go run ./cmd/devstack

migrate: ## Apply the database schema to DATABASE_URL and exit (reads .env)
	$(WITH_ENV) go run ./cmd/migrate

reconcile: ## Repair read-model drift from contract state (reads .env)
	$(WITH_ENV) go run ./cmd/reconcile

build: ## Compile every package
	go build ./...

test: ## Run the unit and integration tests
	go test ./...

vet: ## Run go vet
	go vet ./...

fmt: ## Format the code
	gofmt -w .

fmt-check: ## Fail if any file needs formatting
	@files=$$(gofmt -l .); if [ -n "$$files" ]; then echo "$$files"; exit 1; fi

lint: ## Run golangci-lint
	golangci-lint run

check: fmt-check vet lint test ## Run every check CI gates on

hooks: ## Install the pre-commit hook for this clone
	git config core.hooksPath .githooks

up: ## Start Postgres and the backend with Docker Compose
	docker compose up --build

down: ## Stop the Compose stack, keeping its data
	docker compose --profile devstack down
