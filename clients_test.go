package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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

func TestClientInputSetDefaults(t *testing.T) {
	before := time.Now().UnixMilli()

	input := clientInput{Name: "  Jane Doe  ", Email: "  Jane@Example.COM  "}
	input.setDefaults()

	after := time.Now().UnixMilli()

	if input.Name != "Jane Doe" {
		t.Errorf("Name = %q, want %q", input.Name, "Jane Doe")
	}
	if input.Email != "jane@example.com" {
		t.Errorf("Email = %q, want %q", input.Email, "jane@example.com")
	}
	if input.Role != "Viewer" {
		t.Errorf("Role = %q, want %q", input.Role, "Viewer")
	}
	if input.Status != "Active" {
		t.Errorf("Status = %q, want %q", input.Status, "Active")
	}
	if input.Registered < before || input.Registered > after {
		t.Errorf("Registered = %d, want a timestamp between %d and %d", input.Registered, before, after)
	}
}

func TestClientInputSetDefaultsPreservesValues(t *testing.T) {
	input := clientInput{
		Name:       "Jane Doe",
		Email:      "jane@example.com",
		Role:       "Admin",
		Status:     "Inactive",
		Registered: 1700000000000,
	}
	input.setDefaults()

	if input.Role != "Admin" {
		t.Errorf("Role = %q, want %q", input.Role, "Admin")
	}
	if input.Status != "Inactive" {
		t.Errorf("Status = %q, want %q", input.Status, "Inactive")
	}
	if input.Registered != 1700000000000 {
		t.Errorf("Registered = %d, want %d", input.Registered, int64(1700000000000))
	}
}

func TestClientInputValidate(t *testing.T) {
	valid := clientInput{
		Name:       "Jane Doe",
		Email:      "jane@example.com",
		Role:       "Viewer",
		Status:     "Active",
		Registered: 1700000000000,
	}

	tests := []struct {
		name    string
		input   clientInput
		wantErr bool
	}{
		{name: "valid", input: valid},
		{name: "missing name", input: func() clientInput { v := valid; v.Name = ""; return v }(), wantErr: true},
		{name: "name too long", input: func() clientInput { v := valid; v.Name = strings.Repeat("a", 201); return v }(), wantErr: true},
		{name: "name contains NUL", input: func() clientInput { v := valid; v.Name = "Jane\x00Doe"; return v }(), wantErr: true},
		{name: "missing email", input: func() clientInput { v := valid; v.Email = ""; return v }(), wantErr: true},
		{name: "invalid email", input: func() clientInput { v := valid; v.Email = "invalid"; return v }(), wantErr: true},
		{name: "email contains NUL", input: func() clientInput { v := valid; v.Email = "jane\x00@example.com"; return v }(), wantErr: true},
		{name: "role too long", input: func() clientInput { v := valid; v.Role = strings.Repeat("a", 51); return v }(), wantErr: true},
		{name: "role contains NUL", input: func() clientInput { v := valid; v.Role = "View\x00er"; return v }(), wantErr: true},
		{name: "status too long", input: func() clientInput { v := valid; v.Status = strings.Repeat("a", 51); return v }(), wantErr: true},
		{name: "status contains NUL", input: func() clientInput { v := valid; v.Status = "Act\x00ive"; return v }(), wantErr: true},
		{name: "multibyte name at character limit", input: func() clientInput { v := valid; v.Name = strings.Repeat("界", 200); return v }(), wantErr: false},
		{name: "multibyte name over character limit", input: func() clientInput { v := valid; v.Name = strings.Repeat("界", 201); return v }(), wantErr: true},
		{name: "multibyte status at character limit", input: func() clientInput { v := valid; v.Status = strings.Repeat("界", 50); return v }(), wantErr: false},
		{name: "multibyte status over character limit", input: func() clientInput { v := valid; v.Status = strings.Repeat("界", 51); return v }(), wantErr: true},
		{name: "zero registered", input: func() clientInput { v := valid; v.Registered = 0; return v }(), wantErr: true},
		{name: "negative registered", input: func() clientInput { v := valid; v.Registered = -1; return v }(), wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.input.validate()
			if (err != nil) != tt.wantErr {
				t.Fatalf("validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestParseClientID(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		want    int32
		wantErr bool
	}{
		{name: "valid", value: "42", want: 42},
		{name: "zero", value: "0", wantErr: true},
		{name: "negative", value: "-1", wantErr: true},
		{name: "not a number", value: "abc", wantErr: true},
		{name: "overflow", value: "2147483648", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/clients/"+tt.value, nil)
			req.SetPathValue("id", tt.value)

			got, err := parseClientID(req)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseClientID() error = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("parseClientID() = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestDecodeJSON(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		wantErr bool
	}{
		{name: "valid", body: `{"name":"Jane","email":"jane@example.com"}`},
		{name: "unknown field", body: `{"name":"Jane","unknown":true}`, wantErr: true},
		{name: "malformed", body: `{`, wantErr: true},
		{name: "multiple objects", body: `{"name":"Jane"}{"name":"John"}`, wantErr: true},
		{name: "trailing garbage", body: `{"name":"Jane"} garbage`, wantErr: true},
		{name: "empty body", body: ``, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/clients", strings.NewReader(tt.body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()

			var input clientInput
			err := decodeJSON(rec, req, &input)
			if (err != nil) != tt.wantErr {
				t.Fatalf("decodeJSON() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestDecodeJSONRequiresJSONContentType(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		wantErr     error
	}{
		{name: "missing", wantErr: errUnsupportedMediaType},
		{name: "text plain", contentType: "text/plain", wantErr: errUnsupportedMediaType},
		{name: "malformed", contentType: "application/json; charset", wantErr: errUnsupportedMediaType},
		{name: "json", contentType: "application/json"},
		{name: "json with charset", contentType: "application/json; charset=utf-8"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/clients", strings.NewReader(`{"name":"Jane"}`))
			if tt.contentType != "" {
				req.Header.Set("Content-Type", tt.contentType)
			}
			rec := httptest.NewRecorder()

			var input clientInput
			err := decodeJSON(rec, req, &input)
			if tt.wantErr == nil {
				if err != nil {
					t.Fatalf("decodeJSON() error = %v, want nil", err)
				}
				return
			}
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("decodeJSON() error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestDecodeJSONRejectsOversizedBody(t *testing.T) {
	body := `{"name":"` + strings.Repeat("a", maxRequestBodyBytes) + `"}`
	req := httptest.NewRequest(http.MethodPost, "/clients", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	var input clientInput
	err := decodeJSON(rec, req, &input)
	if !errors.Is(err, errRequestBodyTooLarge) {
		t.Fatalf("decodeJSON() error = %v, want %v", err, errRequestBodyTooLarge)
	}
}

func TestCreateClientRejectsOversizedBody(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	app := &App{logger: logger}

	body := `{"name":"` + strings.Repeat("a", maxRequestBodyBytes) + `"}`
	req := httptest.NewRequest(http.MethodPost, "/clients", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	app.routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusRequestEntityTooLarge, rec.Body.String())
	}

	var apiErr errorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &apiErr); err != nil {
		t.Fatalf("decode error response: %v", err)
	}
	if apiErr.Error == "" {
		t.Error("error message is empty")
	}
}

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
	t.Cleanup(pool.Close)

	if err := pool.Ping(ctx); err != nil {
		t.Fatalf("ping database: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	app := &App{clients: newClientRepository(pool), logger: logger}
	server := httptest.NewServer(app.routes())
	t.Cleanup(server.Close)

	email := fmt.Sprintf("goserv-api-test-%d@example.invalid", time.Now().UnixNano())
	t.Cleanup(func() {
		cleanupTestClientsByEmails(t, pool, email)
	})

	client := &http.Client{Timeout: 10 * time.Second}

	t.Run("health", func(t *testing.T) {
		resp, body := doJSONRequest(t, client, http.MethodGet, server.URL+"/healthz", nil)
		requireStatus(t, resp, http.StatusOK, body)

		var health map[string]string
		if err := json.Unmarshal(body, &health); err != nil {
			t.Fatalf("decode health response: %v", err)
		}
		if health["status"] != "ok" {
			t.Errorf("health status = %q, want %q", health["status"], "ok")
		}
	})

	t.Run("reject invalid create", func(t *testing.T) {
		resp, body := doJSONRequest(t, client, http.MethodPost, server.URL+"/clients", map[string]string{
			"name": "",
		})
		requireStatus(t, resp, http.StatusBadRequest, body)
	})

	var created Client
	t.Run("create", func(t *testing.T) {
		resp, body := doJSONRequest(t, client, http.MethodPost, server.URL+"/clients", clientInput{
			Name:       "API Test Client",
			Email:      email,
			Role:       "Viewer",
			Status:     "Active",
			Registered: time.Now().UnixMilli(),
		})
		requireStatus(t, resp, http.StatusCreated, body)

		if err := json.Unmarshal(body, &created); err != nil {
			t.Fatalf("decode create response: %v", err)
		}
		if created.ID <= 0 {
			t.Fatalf("created ID = %d, want positive", created.ID)
		}
		if created.Name != "API Test Client" {
			t.Errorf("created Name = %q, want %q", created.Name, "API Test Client")
		}

		wantLocation := fmt.Sprintf("/clients/%d", created.ID)
		if got := resp.Header.Get("Location"); got != wantLocation {
			t.Errorf("Location = %q, want %q", got, wantLocation)
		}
	})

	t.Run("email is normalized and duplicates are case-insensitive", func(t *testing.T) {
		mixedEmail := fmt.Sprintf("GoservCase-%d@Example.Invalid", time.Now().UnixNano())
		canonicalEmail := strings.ToLower(mixedEmail)
		t.Cleanup(func() {
			cleanupTestClientsByEmails(t, pool, canonicalEmail, mixedEmail)
		})

		resp, body := doJSONRequest(t, client, http.MethodPost, server.URL+"/clients", clientInput{
			Name:       "Case Test Client",
			Email:      mixedEmail,
			Role:       "Viewer",
			Status:     "Active",
			Registered: time.Now().UnixMilli(),
		})
		requireStatus(t, resp, http.StatusCreated, body)

		var normalized Client
		if err := json.Unmarshal(body, &normalized); err != nil {
			t.Fatalf("decode create response: %v", err)
		}
		if normalized.Email != canonicalEmail {
			t.Errorf("created email = %q, want %q", normalized.Email, canonicalEmail)
		}

		resp, body = doJSONRequest(t, client, http.MethodPost, server.URL+"/clients", clientInput{
			Name:       "Case Duplicate",
			Email:      strings.ToUpper(canonicalEmail),
			Role:       "Viewer",
			Status:     "Active",
			Registered: time.Now().UnixMilli(),
		})
		requireStatus(t, resp, http.StatusConflict, body)

		if count := countClientsByEmails(t, pool, canonicalEmail); count != 1 {
			t.Errorf("database contains %d normalized clients, want 1", count)
		}
	})

	if created.ID == 0 {
		t.Fatal("create test did not produce a client")
	}

	clientURL := fmt.Sprintf("%s/clients/%d", server.URL, created.ID)

	t.Run("get created", func(t *testing.T) {
		resp, body := doJSONRequest(t, client, http.MethodGet, clientURL, nil)
		requireStatus(t, resp, http.StatusOK, body)

		var got Client
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatalf("decode get response: %v", err)
		}
		if got.ID != created.ID {
			t.Errorf("got ID = %d, want %d", got.ID, created.ID)
		}
	})

	t.Run("list returns pagination metadata", func(t *testing.T) {
		resp, body := doJSONRequest(t, client, http.MethodGet, server.URL+"/clients", nil)
		requireStatus(t, resp, http.StatusOK, body)

		var list clientListResponse
		if err := json.Unmarshal(body, &list); err != nil {
			t.Fatalf("decode list response: %v", err)
		}

		if list.Pagination.Page != 1 {
			t.Errorf("page = %d, want 1", list.Pagination.Page)
		}
		if list.Pagination.PageSize != defaultPageSize {
			t.Errorf("page_size = %d, want %d", list.Pagination.PageSize, defaultPageSize)
		}
		if list.Pagination.Total < 1 {
			t.Errorf("total = %d, want at least 1", list.Pagination.Total)
		}
		if len(list.Clients) > defaultPageSize {
			t.Errorf("returned %d clients, want at most %d", len(list.Clients), defaultPageSize)
		}

		wantPages := (list.Pagination.Total + int64(defaultPageSize) - 1) / int64(defaultPageSize)
		if list.Pagination.TotalPages != wantPages {
			t.Errorf("total_pages = %d, want %d", list.Pagination.TotalPages, wantPages)
		}
		if list.Sort.Field != "id" || list.Sort.Order != "asc" {
			t.Errorf("sort = %+v, want field id and order asc", list.Sort)
		}
		if list.Filters.Filter != "" || list.Filters.Status != "" {
			t.Errorf("filters = %+v, want empty filters", list.Filters)
		}
		for i := 1; i < len(list.Clients); i++ {
			if list.Clients[i-1].ID >= list.Clients[i].ID {
				t.Errorf("clients are not ordered by id ASC: %d before %d", list.Clients[i-1].ID, list.Clients[i].ID)
			}
		}
	})

	t.Run("list supports page and page_size", func(t *testing.T) {
		resp, body := doJSONRequest(t, client, http.MethodGet, server.URL+"/clients?page=1&page_size=1", nil)
		requireStatus(t, resp, http.StatusOK, body)

		var list clientListResponse
		if err := json.Unmarshal(body, &list); err != nil {
			t.Fatalf("decode list response: %v", err)
		}

		if list.Pagination.Page != 1 {
			t.Errorf("page = %d, want 1", list.Pagination.Page)
		}
		if list.Pagination.PageSize != 1 {
			t.Errorf("page_size = %d, want 1", list.Pagination.PageSize)
		}
		if len(list.Clients) != 1 {
			t.Errorf("returned %d clients, want 1", len(list.Clients))
		}
		if list.Pagination.TotalPages != list.Pagination.Total {
			t.Errorf("total_pages = %d, want total %d when page_size is 1", list.Pagination.TotalPages, list.Pagination.Total)
		}
	})

	t.Run("list second page respects limit and offset", func(t *testing.T) {
		resp, body := doJSONRequest(t, client, http.MethodGet, server.URL+"/clients?page=2&page_size=1", nil)
		requireStatus(t, resp, http.StatusOK, body)

		var list clientListResponse
		if err := json.Unmarshal(body, &list); err != nil {
			t.Fatalf("decode list response: %v", err)
		}
		if list.Pagination.Page != 2 {
			t.Errorf("page = %d, want 2", list.Pagination.Page)
		}
		if list.Pagination.PageSize != 1 {
			t.Errorf("page_size = %d, want 1", list.Pagination.PageSize)
		}
		if list.Pagination.Total < 1 {
			t.Errorf("total = %d, want at least 1", list.Pagination.Total)
		}
		if len(list.Clients) > 1 {
			t.Errorf("returned %d clients, want at most 1", len(list.Clients))
		}
	})

	t.Run("update", func(t *testing.T) {
		resp, body := doJSONRequest(t, client, http.MethodPut, clientURL, clientInput{
			Name:       "API Test Client Updated",
			Email:      email,
			Role:       "Admin",
			Status:     "Inactive",
			Registered: created.Registered + 1,
		})
		requireStatus(t, resp, http.StatusOK, body)

		var updated Client
		if err := json.Unmarshal(body, &updated); err != nil {
			t.Fatalf("decode update response: %v", err)
		}
		if updated.Name != "API Test Client Updated" {
			t.Errorf("updated Name = %q, want %q", updated.Name, "API Test Client Updated")
		}
		if updated.Role != "Admin" {
			t.Errorf("updated Role = %q, want %q", updated.Role, "Admin")
		}
		if updated.Status != "Inactive" {
			t.Errorf("updated Status = %q, want %q", updated.Status, "Inactive")
		}
	})

	t.Run("delete", func(t *testing.T) {
		resp, body := doJSONRequest(t, client, http.MethodDelete, clientURL, nil)
		requireStatus(t, resp, http.StatusNoContent, body)
		if len(body) != 0 {
			t.Errorf("delete response body = %q, want empty", body)
		}
	})

	t.Run("delete removes row from database", func(t *testing.T) {
		queryCtx, queryCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer queryCancel()

		var exists bool
		err := pool.QueryRow(queryCtx, `
            SELECT EXISTS (SELECT 1 FROM clients WHERE id = $1)
        `, created.ID).Scan(&exists)
		if err != nil {
			t.Fatalf("check deleted client: %v", err)
		}
		if exists {
			t.Errorf("client %d still exists in the database", created.ID)
		}
	})

	t.Run("get deleted returns 404", func(t *testing.T) {
		resp, body := doJSONRequest(t, client, http.MethodGet, clientURL, nil)
		requireStatus(t, resp, http.StatusNotFound, body)
	})

	t.Run("delete already deleted returns 404", func(t *testing.T) {
		resp, body := doJSONRequest(t, client, http.MethodDelete, clientURL, nil)
		requireStatus(t, resp, http.StatusNotFound, body)

		var apiErr errorResponse
		if err := json.Unmarshal(body, &apiErr); err != nil {
			t.Fatalf("decode delete error response: %v", err)
		}
		if apiErr.Error != "client not found" {
			t.Errorf("error = %q, want %q", apiErr.Error, "client not found")
		}
	})
}

func TestDeleteRejectsInvalidIDWithoutDatabase(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	app := &App{logger: logger}
	handler := app.routes()

	tests := []struct {
		name string
		id   string
	}{
		{name: "not a number", id: "not-a-number"},
		{name: "zero", id: "0"},
		{name: "negative", id: "-1"},
		{name: "overflow", id: "2147483648"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodDelete, "/clients/"+tt.id, nil)
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
			}

			var apiErr errorResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &apiErr); err != nil {
				t.Fatalf("decode error response: %v", err)
			}
			if apiErr.Error != "client id must be a positive integer" {
				t.Errorf("error = %q, want %q", apiErr.Error, "client id must be a positive integer")
			}
		})
	}
}

func doJSONRequest(t *testing.T, client *http.Client, method, url string, payload any) (*http.Response, []byte) {
	t.Helper()

	var body io.Reader
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("encode request body: %v", err)
		}
		body = bytes.NewReader(data)
	}

	req, err := http.NewRequest(method, url, body)
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("perform request: %v", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response body: %v", err)
	}

	return resp, respBody
}

func requireStatus(t *testing.T, resp *http.Response, want int, body []byte) {
	t.Helper()
	if resp.StatusCode != want {
		t.Fatalf("status = %d, want %d; response body = %s", resp.StatusCode, want, body)
	}
}
