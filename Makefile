ENV_FILE ?= .env
GO       ?= go
# Uppercase names are canonical; lowercase command-line aliases are also accepted.
COUNT     ?= $(if $(count),$(count),10)
BATCHSIZE ?= $(if $(batchsize),$(batchsize),10)
PARALLEL  ?= $(if $(parallel),$(parallel),4)
ARGS     ?=

.DEFAULT_GOAL := help

.PHONY: help run add-clients bulk-import migrate build test test-integration fmt vet tidy clean

# Load KEY=value pairs from .env into the recipe shell and export them.
LOAD_ENV = set -a; if [ -f $(ENV_FILE) ]; then . ./$(ENV_FILE); fi; set +a;

help:
	@echo 'Usage: make <command>'
	@echo
	@echo 'Commands:'
	@echo '  make help              Show this help text'
	@echo '  make run               Load .env and start the webservice'
	@echo '  make add-clients       POST clients; use COUNT=100 PARALLEL=8'
	@echo '  make bulk-import       Bulk upsert; COUNT=100 BATCHSIZE=100 PARALLEL=4'
	@echo '  make migrate           Apply SQL migrations'
	@echo '  make build             Build the server binary to bin/goserv'
	@echo '  make test              Run all tests'
	@echo '  make test-integration  Run verbose tests; requires DATABASE_URL'
	@echo '  make fmt               Format Go source'
	@echo '  make vet               Run go vet'
	@echo '  make tidy              Tidy go.mod and go.sum'
	@echo '  make clean             Remove build output'

run:
	@$(LOAD_ENV) $(GO) run .

migrate:
	@$(LOAD_ENV) if [ -z "$$DATABASE_URL" ]; then \
		echo "DATABASE_URL is not set. Add it to $(ENV_FILE)." >&2; \
		exit 1; \
	fi; \
	for file in migrations/*.sql; do \
		echo "Applying $$file"; \
		psql "$$DATABASE_URL" -v ON_ERROR_STOP=1 -f "$$file" || exit 1; \
	done

bulk-import:
	@$(LOAD_ENV) $(GO) run ./cmd/bulkimport \
		-url "$${SERVICE_URL:-http://127.0.0.1:8080}" \
		-count "$(COUNT)" \
		-batchsize "$(BATCHSIZE)" \
		-parallel "$(PARALLEL)" \
		$(ARGS)

add-clients:
	@$(LOAD_ENV) $(GO) run ./cmd/addclients \
		-url "$${SERVICE_URL:-http://127.0.0.1:8080}" \
		-count "$(COUNT)" \
		-parallel "$(PARALLEL)" \
		$(ARGS)

build:
	@mkdir -p bin
	@$(LOAD_ENV) $(GO) build -o bin/goserv .

test:
	@$(LOAD_ENV) $(GO) test ./...

test-integration:
	@$(LOAD_ENV) if [ -z "$$DATABASE_URL" ]; then \
		echo "DATABASE_URL is not set. Add it to $(ENV_FILE)." >&2; \
		exit 1; \
	fi; \
	$(GO) test -v ./...

fmt:
	@$(GO) fmt ./...

vet:
	@$(GO) vet ./...

tidy:
	@$(GO) mod tidy

clean:
	@rm -rf bin
