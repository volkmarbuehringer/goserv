---
name: pgx-http-integration-tests
description: "Use when adding or fixing integration tests for a Go HTTP API backed by PostgreSQL and pgx, especially when tests need DATABASE_URL, httptest, isolated test rows, or deterministic cleanup — real-database testing patterns with safe per-test data cleanup."
metadata:
  origin: auto-extracted
---

# PGX HTTP API Integration Tests

**Extracted:** 2026-12-12
**Context:** A Go webservice using `net/http` and `pgxpool`, with CRUD handlers over PostgreSQL.

## Problem

Mocking a pgx repository can miss SQL errors, scan problems, constraints, and real
database behavior. Integration tests need PostgreSQL, but they must be optional,
isolated, and safe to run repeatedly without deleting unrelated data.

## Solution

Use `httptest.NewServer` with the real router and a real `pgxpool`. Skip the test
when `DATABASE_URL` is absent and clean up exactly the rows created by the test.

```go
func TestClientsAPIIntegration(t *testing.T) {
databaseURL := os.Getenv("DATABASE_URL")
if databaseURL == "" {
t.Skip("DATABASE_URL is not set; skipping PostgreSQL integration test")
}

ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
defer cancel()

pool, err := pgxpool.New(ctx, databaseURL)
if err != nil {
t.Fatalf("create database pool: %v", err)
}
// Register pool close first. Cleanup runs LIFO, so row cleanup runs first.
t.Cleanup(pool.Close)

logger := slog.New(slog.NewTextHandler(io.Discard, nil))
app := newApp(newClientRepository(pool), logger) // Adapt to the project.
server := httptest.NewServer(app.routes())
t.Cleanup(server.Close)

// Use a unique value for every run. Do not clean up by a broad prefix.
email := fmt.Sprintf("api-test-%d@example.invalid", time.Now().UnixNano())
t.Cleanup(func() {
cleanupCtx, cleanupCancel := context.WithTimeout(
context.Background(), 5*time.Second,
)
defer cleanupCancel()

if _, err := pool.Exec(cleanupCtx,
`DELETE FROM clients WHERE email = $1`, email,
); err != nil {
t.Errorf("clean up test client: %v", err)
}
})

client := &http.Client{Timeout: 10 * time.Second}
// Exercise POST, GET, PUT, and DELETE through server.URL.
}
```

### Cleanup rules

- Register `t.Cleanup(pool.Close)` before registering row cleanup.
  Cleanups execute LIFO, so the row is deleted before the pool closes.
- Generate a unique email or run token per test.
- Scope cleanup to that unique value or the created primary key.
- Never use broad cleanup such as `DELETE ... WHERE email LIKE 'api-test-%'`;
  another concurrent or previous run could share that prefix.

### Assertions

- Assert the expected HTTP status and include the response body in failures:
  `status = %d, want %d; body = %s`.
- Verify deletion both through the API (`GET` returns `404`) and directly in
  PostgreSQL:

```go
var exists bool
err := pool.QueryRow(ctx,
`SELECT EXISTS (SELECT 1 FROM clients WHERE id = $1)`,
id,
).Scan(&exists)
```

- Test repeated deletes and invalid IDs.
- Add database-free tests for request parsing and validation by exercising the
  router with a nil or stub repository.

Run the database-backed suite explicitly:

```bash
DATABASE_URL='postgresql://DB_USER:DB_PASSWORD@localhost:5432/DB_NAME' \
  go test -v ./...
```

## When to Use

- Adding integration tests for a Go HTTP API backed by pgx.
- Testing SQL, scanning, repository behavior, or database constraints.
- Reproducing bugs that mocks do not capture.
- Validating create/read/update/delete workflows end to end.
