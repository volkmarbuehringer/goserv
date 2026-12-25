---
name: go-makefile-env-runner
description: "Use when a Go project needs npm-style project commands, a default make help screen, or automatic .env loading for go run and go test — Makefile runner patterns that avoid a dotenv dependency."
metadata:
  origin: auto-extracted
---

# Go Makefile Script and .env Runner

**Extracted:** 2026-12-12
**Context:** A Go webservice and client-generator program needing repeatable run,
test, build, and generation commands plus local environment configuration.

## Problem

Go has no direct equivalent of `package.json` scripts, and `os.Getenv` does not
read a `.env` file. Repeating `export` commands is error-prone, while adding a
dotenv dependency just to load local configuration may be unnecessary.

## Solution

Use a root `Makefile` as the single command entry point. Load `.env` in the
recipe shell with `set -a` and `source`, so the Go process receives exported
variables without any extra Go dependency.

```make
ENV_FILE ?= .env
GO       ?= go
ARGS     ?=

.DEFAULT_GOAL := help
.PHONY: help run test build fmt vet clean

# Export KEY=value pairs from .env for the command that follows.
LOAD_ENV = set -a; if [ -f $(ENV_FILE) ]; then . ./$(ENV_FILE); fi; set +a;

help:
@echo 'Usage: make <command>'
@echo '  make run    Run the application'
@echo '  make test   Run tests'
@echo '  make build  Build the binary'
@echo '  make fmt    Format Go source'
@echo '  make vet    Run go vet'
@echo '  make clean  Remove build output'

run:
@$(LOAD_ENV) $(GO) run .

test:
@$(LOAD_ENV) $(GO) test ./...

build:
@mkdir -p bin
@$(LOAD_ENV) $(GO) build -o bin/app .

fmt:
@$(GO) fmt ./...

vet:
@$(GO) vet ./...

clean:
@rm -rf bin
```

Recipe lines must begin with a real tab character. Spaces cause
`*** missing separator` errors. Setting `.DEFAULT_GOAL := help` means bare
`make` prints the available commands instead of starting the application.

### Local environment files

Use a real `.env` locally and commit only a safe template:

```bash
DATABASE_URL=postgresql://DB_USER:DB_PASSWORD@localhost:5432/DB_NAME
HTTP_ADDR=:8080
```

```gitignore
.env
.env.*
!.env.example
```

```bash
cp .env.example .env
chmod 600 .env
```

The application still reads normal process environment variables. The Makefile
is responsible for loading `.env`; direct `go run .` does not.

### Parameterized targets

Expose useful command arguments as Make variables and pass additional flags
through `ARGS`:

```make
COUNT    ?= 10
PARALLEL ?= 4

generate:
@$(LOAD_ENV) $(GO) run ./cmd/generate \
-count "$(COUNT)" \
-parallel "$(PARALLEL)" \
$(ARGS)
```

Usage:

```bash
make generate COUNT=100 PARALLEL=8 ARGS="-timeout 30s"
```

## When to Use

- A Go project needs a `package.json`-style command runner.
- Local `.env` values must be available to `go run`, `go test`, or other tools.
- A bare `make` invocation should show a help screen.
- Scripts need defaults plus optional command-line argument overrides.
- You want to avoid adding a dotenv library solely for local development.
