# goserv

A small JSON REST webservice for the PostgreSQL `public.clients` table, built
with Go's `net/http` package and `pgx/v5`.

## Requirements

- Go 1.27.5 or newer (see `go.mod`)
- PostgreSQL with a `clients` table
- `DATABASE_URL` set in the environment
- `psql` available when applying migrations with `make migrate`

## Run

```bash
export DATABASE_URL='postgresql://postgres:postgres@localhost:5432/newapp'
export HTTP_ADDR='127.0.0.1:8080'   # optional; default is loopback-only

make migrate   # required for bulk upsert and duplicate-email protection
make run
```

The service verifies the database connection at startup and shuts down
gracefully on SIGINT/SIGTERM.

By default the HTTP server binds to `127.0.0.1:8080`, so it is only reachable
from the local machine. Setting `HTTP_ADDR` to another interface exposes the
service to that network; do this only behind appropriate authentication, TLS,
and firewall rules.

## Endpoints

| Method   | Path             | Description          | Success |
|----------|------------------|----------------------|---------|
| `GET`    | `/healthz`       | Health check         | `200`   |
| `GET`    | `/clients`       | List clients (paginated, sortable, filterable) | `200` |
| `GET`    | `/clients/{id}`  | Get one client       | `200`   |
| `POST`   | `/clients`       | Create a client      | `201`   |
| `POST`   | `/clients/bulk`  | Bulk create/update by email | `200` |
| `PUT`    | `/clients/{id}`  | Replace a client     | `200`   |
| `DELETE` | `/clients/{id}`  | Delete a client      | `204`   |

Errors are returned as JSON:

```json
{"error":"client not found"}
```

Request bodies larger than 1 MB are rejected with `413 Request Entity Too Large`.
Text values that PostgreSQL rejects, such as strings containing NUL characters,
are rejected with `400 Bad Request`.
`POST` and `PUT` requests must use `Content-Type: application/json`; other media
types are rejected with `415 Unsupported Media Type`.

Unmatched routes return `404 Not Found`, and disallowed methods return
`405 Method Not Allowed`, using the same JSON error shape; `405` responses include
an `Allow` header.
The `/clients/bulk` path is reserved for `POST`; other methods return `405`
with `Allow: POST`.

## Request IDs, logging, and recovery

Each request passes through request-ID, access-logging, and panic-recovery
middleware. Every response includes an `X-Request-ID` header. A client-supplied
ID is reused when it is 1–128 characters long and contains only letters,
digits, `-`, `_`, and `.`; otherwise the server generates one. The same ID is
included in request logs, error logs, and panic reports.

- A handler panic is logged with its stack trace and returned as a `500`
  response. If the response has already started, the connection is aborted so a
  truncated body cannot be mistaken for a complete response.
- A client-disconnected request receives no response and is logged at info
  level; its access log records status `499` as a naming convention only.
- Errors wrapping `context.DeadlineExceeded` map to `504 Gateway Timeout` with
  `{"error":"request timed out"}`.
- Unknown errors are logged with the request ID and returned as a generic
  `500 Internal Server Error` response.

## Client JSON

```json
{
  "id": 1,
  "name": "Jane Doe",
  "email": "jane@example.com",
  "role": "Viewer",
  "status": "Active",
  "registered": 1700000000000
}
```

For create and update requests, omit `id`. `role`, `status`, and `registered`
are optional:

- `role` defaults to `Viewer`
- `status` defaults to `Active`
- `registered` defaults to the current Unix timestamp in milliseconds

Responses always include all six fields. During requests, `name` and `email`
are required. Email addresses are trimmed, stored in lowercase, and compared
case-insensitively for uniqueness.

## Examples

List clients:

```bash
curl -sS 'http://127.0.0.1:8080/clients?page=1&page_size=20'
```

Get one client:

```bash
curl -sS http://127.0.0.1:8080/clients/2
```

Create a client:

```bash
curl -sS -X POST http://127.0.0.1:8080/clients \
  -H 'Content-Type: application/json' \
  -d '{
    "name": "Jane Doe",
    "email": "jane@example.com",
    "role": "Viewer",
    "status": "Active",
    "registered": 1700000000000
  }'
```

Update a client:

```bash
curl -sS -X PUT http://127.0.0.1:8080/clients/2 \
  -H 'Content-Type: application/json' \
  -d '{
    "name": "Jane Doe",
    "email": "jane@example.com",
    "role": "Admin",
    "status": "Active",
    "registered": 1700000000000
  }'
```

Delete a client:

```bash
curl -sS -X DELETE -i http://127.0.0.1:8080/clients/2
```

## Database table

The code expects:

| Column       | PostgreSQL type |
|--------------|-----------------|
| `id`         | `integer`       |
| `name`       | `text`          |
| `email`      | `text`          |
| `role`       | `text`          |
| `status`     | `text`          |
| `registered` | `bigint`        |

## Tests

Run the fast unit tests:

```bash
go test ./...
```

The integration tests run automatically when `DATABASE_URL` is set:

```bash
DATABASE_URL='postgresql://postgres:postgres@localhost:5432/newapp' go test -v ./...
```

Without `DATABASE_URL`, the integration tests are skipped. They create temporary
clients and exercise the POST/GET/PUT/DELETE, bulk-upsert, and listing workflows,
verifying both API and database state and cleaning up their records.
Database-free tests cover delete-ID validation, input validation, error mapping,
middleware, and handler paths using an in-memory fake store.

## Configuration and scripts

The application reads configuration from environment variables. It does not
parse `.env` itself; the included `Makefile` loads `.env` before running Go.

Create your local environment file:

```bash
cp .env.example .env
```

The real `.env` is ignored by Git. `.env.example` is the safe template to
commit.

Available project scripts:

| Command              | Description                                    |
|----------------------|------------------------------------------------|
| `make` / `make help` | Show all available commands                    |
| `make run`           | Load `.env` and start the webservice           |
| `make add-clients`   | POST clients; set `COUNT` and `PARALLEL`       |
| `make bulk-import`   | Bulk upsert; set `COUNT`, `BATCHSIZE`, `PARALLEL` |
| `make migrate`       | Apply SQL migrations                           |
| `make test`          | Run all tests                                  |
| `make test-integration` | Require a database and run tests verbosely   |
| `make build`         | Build `bin/goserv`                             |
| `make fmt`           | Format Go source                               |
| `make vet`           | Run `go vet`                                   |
| `make tidy`          | Tidy `go.mod` and `go.sum`                     |
| `make clean`         | Remove build output                            |

To run without Make:

```bash
set -a
. ./.env
set +a
go run .
```

## Adding clients through the service

`cmd/addclients` is a small client program that creates clients through the
webservice's `POST /clients` endpoint. The webservice must already be running.

Start the service in one terminal:

```bash
make run
```

In another terminal, create clients:

```bash
make add-clients COUNT=100 PARALLEL=8
```

Or run the program directly:

```bash
go run ./cmd/addclients -count 100 -parallel 8
```

Available flags:

| Flag        | Default                       | Description                                      |
|-------------|-------------------------------|--------------------------------------------------|
| `-count`    | `10`                          | Number of clients to create                      |
| `-parallel` | `4`                           | Maximum number of concurrent POST requests       |
| `-url`      | `SERVICE_URL` or `http://127.0.0.1:8080` | Webservice base URL                  |
| `-timeout`  | `15s`                         | Timeout for each HTTP request                    |
| `-prefix`   | `Load Test Client`            | Prefix for generated client names                |

Example:

```bash
go run ./cmd/addclients \
  -url http://127.0.0.1:8080 \
  -count 50 \
  -parallel 10
```

The Make target reads `SERVICE_URL` from `.env` and passes `COUNT` and
`PARALLEL` to the program. Use `ARGS` for additional flags, for example:

```bash
make add-clients COUNT=100 PARALLEL=8 ARGS="-timeout 30s"
```

The program reports created and failed requests and exits with a non-zero
status if any POST fails.

## Bulk import client program

`cmd/bulkimport` sends arrays of clients to `POST /clients/bulk`. The service
must be running and the email migrations must already be applied.

For this program:

```text
total clients = count × batchsize
```

- `count` is the number of bulk HTTP requests.
- `batchsize` is the number of clients sent in each request.
- `parallel` is the maximum number of concurrent HTTP requests.

For example:

```bash
make bulk-import COUNT=100 BATCHSIZE=100 PARALLEL=4
```

This sends 100 bulk requests containing 100 clients each, for a total of
10,000 upserted clients, using at most four concurrent requests. Lowercase
Make variable aliases are also accepted:

```bash
make bulk-import count=100 batchsize=100 parallel=4
```

Or run it directly:

```bash
go run ./cmd/bulkimport \
  -url http://127.0.0.1:8080 \
  -count 100 \
  -batchsize 100 \
  -parallel 4
```

| Flag         | Default          | Description |
|--------------|------------------|-------------|
| `-count`     | `10`             | Number of bulk POST requests |
| `-batchsize` | `10`             | Clients per request; maximum `100` |
| `-parallel`  | `4`              | Maximum concurrent bulk requests |
| `-url`       | `$SERVICE_URL` or `http://127.0.0.1:8080` | Webservice URL |
| `-timeout`   | `30s`            | Timeout per bulk request |
| `-prefix`    | `Bulk Import Client` | Prefix for generated names |

The program prints a run ID, validates the server's `upserted` count for each
request, and exits non-zero if any request fails. Generated emails use the
unique pattern based on that run ID:

```text
bulkimport-<run-id>-<request-index>-<item-index>@example.invalid
```

The program does not delete imported clients. To remove a completed test run,
delete by its unique run ID or email prefix using a scoped SQL statement.

## Database layer

PostgreSQL access is isolated in `client_repository.go`. The server creates a
configured `pgxpool` with connection limits and lifetime settings, and handlers
only communicate with the repository.

The repository maps PostgreSQL errors to application errors:

- `23505` unique violation → `ErrDuplicateClient`
- `23503` foreign-key violation → `ErrClientForeignKey`
- `pgx.ErrNoRows` → `ErrClientNotFound`

Duplicate and related-data conflicts are returned by the HTTP API as
`409 Conflict`; missing clients are returned as `404 Not Found`. The shared
HTTP error mapping lives in `http_errors.go`.


## Bulk upsert

`POST /clients/bulk` creates or updates clients atomically by normalized email.
The endpoint requires the email uniqueness constraints added by the migrations.

Apply migrations before using it:

```bash
make migrate
```

The migrations:

- Remove duplicate email rows, including rows that differ only by case, keeping
  the lowest `id`.
- Add `clients_email_key UNIQUE (email)`.
- Normalize remaining addresses to lowercase and add
  `clients_email_lowercase_check CHECK (email = lower(email))`.
- Acquire an `ACCESS EXCLUSIVE` table lock while cleaning and adding constraints,
  so stop the service or pause writers while migrating.
- Are safe to rerun because they check whether the constraints already exist.

In this project's current database, the first migration removed six duplicate
`jane@example.com` rows and retained the lowest-ID row.

### Request

```bash
curl -sS -X POST http://127.0.0.1:8080/clients/bulk \
  -H 'Content-Type: application/json' \
  -d '{
    "clients": [
      {
        "name": "Jane Doe",
        "email": "jane@example.com",
        "role": "Viewer",
        "status": "Active",
        "registered": 1700000000000
      },
      {
        "name": "John Doe",
        "email": "john@example.com",
        "role": "Editor",
        "status": "Inactive",
        "registered": 1700000000001
      }
    ]
  }'
```

The `clients` array must contain between 1 and 100 items. The existing 1 MB
request-body limit also applies. Emails are trimmed and lowercased, must be
unique within a request, and match existing rows case-insensitively.

### Upsert semantics

- Insert a new row when the normalized email does not exist.
- On an email conflict, update `name`, `role`, `status`, and `registered`.
- Preserve the existing `id` and `email`.
- Use one transaction and `pgx.Batch`; any database failure rolls back the
  entire request.
- Retry the transaction up to three times with short exponential backoff when
  PostgreSQL reports a serialization failure (`40001`) or deadlock (`40P01`).
- Reject duplicate emails inside the same request as duplicate after
  normalization with `400 Bad Request`.
- Return `409 Conflict` if a foreign-key constraint is violated.

`POST /clients` remains insert-only. It returns `409 Conflict` when the
normalized email already exists.

### Response

```json
{
  "clients": [
    {
      "id": 206,
      "name": "Jane Doe",
      "email": "jane@example.com",
      "role": "Viewer",
      "status": "Active",
      "registered": 1700000000000
    },
    {
      "id": 213,
      "name": "John Doe",
      "email": "john@example.com",
      "role": "Editor",
      "status": "Inactive",
      "registered": 1700000000001
    }
  ],
  "upserted": 2
}
```

## Listing, sorting, and filtering

`GET /clients` accepts these query parameters:

| Parameter   | Default | Rules |
|-------------|---------|-------|
| `page`      | `1`     | Missing, non-numeric, or `< 1` values default to `1` |
| `page_size` | `20`    | Missing/non-numeric defaults to `20`; numeric `< 1` clamps to `1`; values above `100` clamp to `100` |
| `sort`      | `id`    | One of `id`, `name`, `email`, `role`, `status`, `registered`; invalid values fall back to `id` |
| `order`     | `asc`   | `asc` or `desc`, case-insensitive; invalid values fall back to `asc` |
| `filter`    | empty   | Trimmed free-text search across `name` and `email`; numeric values also match `id` exactly |
| `status`    | empty   | `active` or `inactive`, case-insensitive; invalid values are ignored |

Fallback behavior:

- If `sort` is invalid and `order=desc`, the effective ordering is
  `id DESC`; sort and order are validated independently.
- If `order` is absent or invalid, the effective direction is `asc`.
- If `status` is unsupported, no status filter is applied.
- Sorting by any field other than `id` always appends `id ASC` as a stable
  tie-breaker.
- `%`, `_`, and backslashes in `filter` are escaped and matched literally.
- The same WHERE conditions are used for both the filtered `COUNT(*)` and the
  page query, so `total` and `total_pages` reflect the filtered set. Both run in
  one read-only `REPEATABLE READ` transaction and therefore use the same
  snapshot.

### Request examples

```bash
curl -sS 'http://127.0.0.1:8080/clients?page=2&page_size=15&sort=name&order=asc&filter=jane&status=active'
curl -sS 'http://127.0.0.1:8080/clients?page=1&page_size=20&sort=registered&order=desc'
curl -sS 'http://127.0.0.1:8080/clients?page=1&page_size=20&filter=user%20005'
curl -sS 'http://127.0.0.1:8080/clients?page=1&page_size=20&status=inactive'
```

### Response

The required `clients` and `pagination` keys are unchanged. The API also
returns optional applied-state metadata:

```json
{
  "clients": [
    {
      "id": 21,
      "name": "Jane Doe",
      "email": "jane@example.com",
      "role": "Viewer",
      "status": "Active",
      "registered": 1700000000000
    }
  ],
  "pagination": {
    "page": 2,
    "page_size": 10,
    "total": 206,
    "total_pages": 21
  },
  "sort": {
    "field": "name",
    "order": "asc"
  },
  "filters": {
    "filter": "jane",
    "status": "active"
  }
}
```

### SQL behavior

Filtering, sorting, and pagination are performed in PostgreSQL. A representative
page query is:

```sql
SELECT id, name, email, role, status, registered
FROM clients
WHERE (name ILIKE $1 ESCAPE E'\\' OR email ILIKE $1 ESCAPE E'\\' OR id = $2)
  AND LOWER(status) = LOWER($3)
ORDER BY name ASC, id ASC
LIMIT $4 OFFSET $5;
```

The matching count query uses the same `WHERE` clause:

```sql
SELECT COUNT(*) FROM clients
WHERE (name ILIKE $1 ESCAPE E'\\' OR email ILIKE $1 ESCAPE E'\\' OR id = $2)
  AND LOWER(status) = LOWER($3);
```

Sort fields and directions are selected from server-side whitelists; user values
for filtering and status are always passed as query parameters.

### Indexes

The repository currently has no migration framework, so no ad-hoc indexes were
added. The existing `clients_pkey` index supports ordering by `id`. An `EXPLAIN
ANALYZE` of representative substring and status filters currently uses a
sequential scan. If the table grows and the plan shows this is a bottleneck,
add a proper migration with a `pg_trgm` GIN index for case-insensitive
`name`/`email` searches, plus any indexes justified by the measured sort/filter
patterns.
