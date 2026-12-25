package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestBulkUpsertIntegration(t *testing.T) {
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
	t.Cleanup(pool.Close)

	var hasUniqueConstraint, hasLowercaseCheck bool
	err = pool.QueryRow(ctx, `
SELECT
    EXISTS (
        SELECT 1
        FROM pg_constraint
        WHERE conrelid = 'public.clients'::regclass
          AND conname = 'clients_email_key'
    ),
    EXISTS (
        SELECT 1
        FROM pg_constraint
        WHERE conrelid = 'public.clients'::regclass
          AND conname = 'clients_email_lowercase_check'
    )
`).Scan(&hasUniqueConstraint, &hasLowercaseCheck)
	if err != nil {
		t.Fatalf("check email constraints: %v", err)
	}
	if !hasUniqueConstraint {
		t.Fatal("clients_email_key is missing; run `make migrate` first")
	}
	if !hasLowercaseCheck {
		t.Fatal("clients_email_lowercase_check is missing; run `make migrate` first")
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	app := &App{clients: newClientRepository(pool), logger: logger}
	server := httptest.NewServer(app.routes())
	t.Cleanup(server.Close)

	client := &http.Client{Timeout: 10 * time.Second}
	token := fmt.Sprintf("bulkupsert%d", time.Now().UnixNano())
	emailAlpha := token + "-alpha@example.invalid"
	emailBravo := token + "-bravo@example.invalid"
	emailDuplicate := token + "-duplicate@example.invalid"

	t.Cleanup(func() {
		cleanupTestClientsByEmails(t, pool, emailAlpha, emailBravo, emailDuplicate)
	})

	initialRequest := bulkUpsertRequest{
		Clients: []clientInput{
			{
				Name:       "Bulk Alpha",
				Email:      emailAlpha,
				Role:       "Viewer",
				Status:     "Active",
				Registered: 100,
			},
			{
				Name:       "Bulk Bravo",
				Email:      emailBravo,
				Role:       "Editor",
				Status:     "Inactive",
				Registered: 200,
			},
		},
	}

	var created bulkUpsertResponse
	t.Run("bulk inserts clients", func(t *testing.T) {
		resp, body := doJSONRequest(t, client, http.MethodPost, server.URL+"/clients/bulk", initialRequest)
		requireStatus(t, resp, http.StatusOK, body)

		if err := json.Unmarshal(body, &created); err != nil {
			t.Fatalf("decode bulk upsert response: %v", err)
		}
		if created.Upserted != 2 || len(created.Clients) != 2 {
			t.Fatalf("upserted = %d, clients = %d, want 2 and 2", created.Upserted, len(created.Clients))
		}
		for i, got := range created.Clients {
			if got.ID <= 0 {
				t.Errorf("client %d has invalid id %d", i, got.ID)
			}
		}

		count := countClientsByEmails(t, pool, emailAlpha, emailBravo)
		if count != 2 {
			t.Errorf("database contains %d matching clients, want 2", count)
		}
	})

	if len(created.Clients) != 2 {
		t.Fatal("initial bulk insert did not return two clients")
	}

	t.Run("bulk upsert updates existing rows by email", func(t *testing.T) {
		updatedRequest := bulkUpsertRequest{
			Clients: []clientInput{
				{
					Name:       "Bulk Alpha Updated",
					Email:      emailAlpha,
					Role:       "Admin",
					Status:     "Inactive",
					Registered: 101,
				},
				{
					Name:       "Bulk Bravo Updated",
					Email:      emailBravo,
					Role:       "Viewer",
					Status:     "Active",
					Registered: 201,
				},
			},
		}

		resp, body := doJSONRequest(t, client, http.MethodPost, server.URL+"/clients/bulk", updatedRequest)
		requireStatus(t, resp, http.StatusOK, body)

		var updated bulkUpsertResponse
		if err := json.Unmarshal(body, &updated); err != nil {
			t.Fatalf("decode bulk upsert response: %v", err)
		}
		if updated.Upserted != 2 {
			t.Fatalf("upserted = %d, want 2", updated.Upserted)
		}
		for i := range updated.Clients {
			if updated.Clients[i].ID != created.Clients[i].ID {
				t.Errorf(
					"client %d id changed from %d to %d; upsert should update the existing row",
					i,
					created.Clients[i].ID,
					updated.Clients[i].ID,
				)
			}
		}

		count := countClientsByEmails(t, pool, emailAlpha, emailBravo)
		if count != 2 {
			t.Errorf("database contains %d matching clients, want 2 after upsert", count)
		}

		var name, role, status string
		var registered int64
		err := pool.QueryRow(ctx, `
SELECT name, role, status, registered
FROM clients
WHERE email = $1
`, emailAlpha).Scan(&name, &role, &status, &registered)
		if err != nil {
			t.Fatalf("query updated client: %v", err)
		}
		if name != "Bulk Alpha Updated" || role != "Admin" || status != "Inactive" || registered != 101 {
			t.Errorf(
				"updated row = name %q role %q status %q registered %d",
				name,
				role,
				status,
				registered,
			)
		}
	})

	t.Run("bulk upsert matches emails case-insensitively", func(t *testing.T) {
		request := bulkUpsertRequest{
			Clients: []clientInput{
				{
					Name:       "Bulk Alpha Case Variant",
					Email:      strings.ToUpper(emailAlpha),
					Role:       "Editor",
					Status:     "Active",
					Registered: 102,
				},
			},
		}

		resp, body := doJSONRequest(t, client, http.MethodPost, server.URL+"/clients/bulk", request)
		requireStatus(t, resp, http.StatusOK, body)

		var updated bulkUpsertResponse
		if err := json.Unmarshal(body, &updated); err != nil {
			t.Fatalf("decode bulk upsert response: %v", err)
		}
		if updated.Upserted != 1 || len(updated.Clients) != 1 {
			t.Fatalf("upserted = %d, clients = %d, want 1 and 1", updated.Upserted, len(updated.Clients))
		}
		if updated.Clients[0].ID != created.Clients[0].ID {
			t.Errorf(
				"case-variant upsert changed id from %d to %d",
				created.Clients[0].ID,
				updated.Clients[0].ID,
			)
		}
		if updated.Clients[0].Email != emailAlpha {
			t.Errorf("upserted email = %q, want %q", updated.Clients[0].Email, emailAlpha)
		}

		if count := countClientsByEmails(t, pool, emailAlpha); count != 1 {
			t.Errorf("database contains %d case-normalized clients, want 1", count)
		}
	})

	t.Run("single create still rejects duplicate email", func(t *testing.T) {
		resp, body := doJSONRequest(t, client, http.MethodPost, server.URL+"/clients", clientInput{
			Name:       "Duplicate",
			Email:      emailAlpha,
			Role:       "Viewer",
			Status:     "Active",
			Registered: 300,
		})
		requireStatus(t, resp, http.StatusConflict, body)
	})

	t.Run("duplicate emails within one bulk request are rejected", func(t *testing.T) {
		duplicateEmail := emailDuplicate
		request := bulkUpsertRequest{
			Clients: []clientInput{
				{Name: "First", Email: duplicateEmail, Registered: 102},
				{Name: "Second", Email: duplicateEmail, Registered: 102},
			},
		}

		resp, body := doJSONRequest(t, client, http.MethodPost, server.URL+"/clients/bulk", request)
		requireStatus(t, resp, http.StatusBadRequest, body)

		var apiErr errorResponse
		if err := json.Unmarshal(body, &apiErr); err != nil {
			t.Fatalf("decode duplicate bulk response: %v", err)
		}
		if apiErr.Error != "clients[1] duplicates email from clients[0]" {
			t.Errorf("error = %q, want duplicate-email validation error", apiErr.Error)
		}

		count := countClientsByEmails(t, pool, duplicateEmail)
		if count != 0 {
			t.Errorf("duplicate bulk request created %d rows, want 0", count)
		}
	})

	t.Run("empty bulk request is rejected", func(t *testing.T) {
		resp, body := doJSONRequest(
			t,
			client,
			http.MethodPost,
			server.URL+"/clients/bulk",
			bulkUpsertRequest{Clients: []clientInput{}},
		)
		requireStatus(t, resp, http.StatusBadRequest, body)
	})
}

func countClientsByEmails(t *testing.T, pool *pgxpool.Pool, emails ...string) int {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var count int
	err := pool.QueryRow(ctx, `
SELECT count(*)
FROM clients
WHERE email = ANY($1::text[])
`, emails).Scan(&count)
	if err != nil {
		t.Fatalf("count clients by email: %v", err)
	}
	return count
}
