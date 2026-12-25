package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type fakeClientStore struct {
	ping       func(context.Context) error
	list       func(context.Context, clientListParams) ([]Client, int64, error)
	get        func(context.Context, int32) (Client, error)
	create     func(context.Context, clientInput) (Client, error)
	upsertMany func(context.Context, []clientInput) ([]Client, error)
	update     func(context.Context, int32, clientInput) (Client, error)
	delete     func(context.Context, int32) error
}

func (f *fakeClientStore) Ping(ctx context.Context) error {
	if f.ping == nil {
		panic("unexpected Ping call")
	}
	return f.ping(ctx)
}

func (f *fakeClientStore) List(ctx context.Context, params clientListParams) ([]Client, int64, error) {
	if f.list == nil {
		panic("unexpected List call")
	}
	return f.list(ctx, params)
}

func (f *fakeClientStore) Get(ctx context.Context, id int32) (Client, error) {
	if f.get == nil {
		panic("unexpected Get call")
	}
	return f.get(ctx, id)
}

func (f *fakeClientStore) Create(ctx context.Context, input clientInput) (Client, error) {
	if f.create == nil {
		panic("unexpected Create call")
	}
	return f.create(ctx, input)
}

func (f *fakeClientStore) UpsertMany(ctx context.Context, inputs []clientInput) ([]Client, error) {
	if f.upsertMany == nil {
		panic("unexpected UpsertMany call")
	}
	return f.upsertMany(ctx, inputs)
}

func (f *fakeClientStore) Update(ctx context.Context, id int32, input clientInput) (Client, error) {
	if f.update == nil {
		panic("unexpected Update call")
	}
	return f.update(ctx, id, input)
}

func (f *fakeClientStore) Delete(ctx context.Context, id int32) error {
	if f.delete == nil {
		panic("unexpected Delete call")
	}
	return f.delete(ctx, id)
}

func TestClientHandlersWithFakeStore(t *testing.T) {
	t.Run("list returns store data and metadata", func(t *testing.T) {
		store := &fakeClientStore{
			list: func(_ context.Context, params clientListParams) ([]Client, int64, error) {
				if params.Page != 2 || params.PageSize != 5 {
					t.Errorf("pagination = page %d size %d, want page 2 size 5", params.Page, params.PageSize)
				}
				if params.SortField != "name" || params.SortOrder != "desc" {
					t.Errorf("sort = %q %q, want name desc", params.SortField, params.SortOrder)
				}
				if params.Status != "Active" {
					t.Errorf("status filter = %q, want %q", params.Status, "Active")
				}
				return []Client{{
					ID:         7,
					Name:       "Jane Doe",
					Email:      "jane@example.com",
					Role:       "Viewer",
					Status:     "Active",
					Registered: 1700000000000,
				}}, 1, nil
			},
		}

		rec := serveHandlerRequest(
			t,
			newHandlerTestApp(store),
			http.MethodGet,
			"/clients?page=2&page_size=5&sort=name&order=desc&status=active",
			"",
			"",
		)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
		}
		var got clientListResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("decode list response: %v", err)
		}
		if len(got.Clients) != 1 || got.Clients[0].ID != 7 {
			t.Errorf("clients = %+v, want one client with ID 7", got.Clients)
		}
		if got.Pagination.Total != 1 || got.Pagination.TotalPages != 1 {
			t.Errorf("pagination = %+v, want total 1 and total_pages 1", got.Pagination)
		}
		if got.Sort.Field != "name" || got.Sort.Order != "desc" {
			t.Errorf("sort = %+v, want name desc", got.Sort)
		}
	})

	t.Run("get returns client", func(t *testing.T) {
		store := &fakeClientStore{
			get: func(_ context.Context, id int32) (Client, error) {
				if id != 42 {
					t.Errorf("id = %d, want 42", id)
				}
				return Client{
					ID:         42,
					Name:       "Jane Doe",
					Email:      "jane@example.com",
					Role:       "Viewer",
					Status:     "Active",
					Registered: 1700000000000,
				}, nil
			},
		}

		rec := serveHandlerRequest(t, newHandlerTestApp(store), http.MethodGet, "/clients/42", "", "")

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
		}
		var got Client
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("decode client response: %v", err)
		}
		if got.ID != 42 {
			t.Errorf("client ID = %d, want 42", got.ID)
		}
	})

	t.Run("get returns not found JSON", func(t *testing.T) {
		store := &fakeClientStore{
			get: func(context.Context, int32) (Client, error) {
				return Client{}, ErrClientNotFound
			},
		}

		rec := serveHandlerRequest(t, newHandlerTestApp(store), http.MethodGet, "/clients/42", "", "")

		requireRecorderError(t, rec, http.StatusNotFound, "client not found")
	})

	t.Run("create success returns location and client", func(t *testing.T) {
		store := &fakeClientStore{
			create: func(_ context.Context, input clientInput) (Client, error) {
				if input.Role != "Viewer" || input.Status != "Active" {
					t.Errorf("defaults = role %q status %q, want Viewer Active", input.Role, input.Status)
				}
				if input.Registered <= 0 {
					t.Errorf("registered = %d, want positive default", input.Registered)
				}
				return Client{
					ID:         9,
					Name:       input.Name,
					Email:      input.Email,
					Role:       input.Role,
					Status:     input.Status,
					Registered: input.Registered,
				}, nil
			},
		}

		rec := serveHandlerRequest(
			t,
			newHandlerTestApp(store),
			http.MethodPost,
			"/clients",
			"application/json",
			`{"name":" Jane ","email":" jane@example.com "}`,
		)

		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusCreated, rec.Body.String())
		}
		if got := rec.Header().Get("Location"); got != "/clients/9" {
			t.Errorf("Location = %q, want %q", got, "/clients/9")
		}
	})

	t.Run("create conflict returns 409 JSON", func(t *testing.T) {
		store := &fakeClientStore{
			create: func(_ context.Context, input clientInput) (Client, error) {
				if input.Name != "Jane" || input.Email != "jane@example.com" {
					t.Errorf("input = %+v, want trimmed name and email", input)
				}
				return Client{}, ErrDuplicateClient
			},
		}

		rec := serveHandlerRequest(
			t,
			newHandlerTestApp(store),
			http.MethodPost,
			"/clients",
			"application/json",
			`{"name":" Jane ","email":" jane@example.com "}`,
		)

		requireRecorderError(t, rec, http.StatusConflict, "client already exists")
	})

	t.Run("bulk duplicate returns endpoint-specific message", func(t *testing.T) {
		store := &fakeClientStore{
			upsertMany: func(_ context.Context, inputs []clientInput) ([]Client, error) {
				if len(inputs) != 1 {
					t.Errorf("got %d inputs, want 1", len(inputs))
				}
				return nil, ErrDuplicateClient
			},
		}

		rec := serveHandlerRequest(
			t,
			newHandlerTestApp(store),
			http.MethodPost,
			"/clients/bulk",
			"application/json",
			`{"clients":[{"name":"Jane","email":"jane@example.com"}]}`,
		)

		requireRecorderError(t, rec, http.StatusConflict, "client email already exists")
	})

	t.Run("list maps deadline exceeded to 504", func(t *testing.T) {
		store := &fakeClientStore{
			list: func(context.Context, clientListParams) ([]Client, int64, error) {
				return nil, 0, context.DeadlineExceeded
			},
		}

		rec := serveHandlerRequest(t, newHandlerTestApp(store), http.MethodGet, "/clients", "", "")

		requireRecorderError(t, rec, http.StatusGatewayTimeout, "request timed out")
	})

	t.Run("create rejects explicit zero registered", func(t *testing.T) {
		store := &fakeClientStore{
			create: func(context.Context, clientInput) (Client, error) {
				t.Error("Create should not be called for an explicit zero registered value")
				return Client{}, nil
			},
		}

		rec := serveHandlerRequest(
			t,
			newHandlerTestApp(store),
			http.MethodPost,
			"/clients",
			"application/json",
			`{"name":"Jane","email":"jane@example.com","registered":0}`,
		)

		requireRecorderError(
			t,
			rec,
			http.StatusBadRequest,
			"registered must be a positive Unix timestamp in milliseconds",
		)
	})

	t.Run("bulk rejects explicit zero registered", func(t *testing.T) {
		store := &fakeClientStore{
			upsertMany: func(context.Context, []clientInput) ([]Client, error) {
				t.Error("UpsertMany should not be called for an explicit zero registered value")
				return nil, nil
			},
		}

		rec := serveHandlerRequest(
			t,
			newHandlerTestApp(store),
			http.MethodPost,
			"/clients/bulk",
			"application/json",
			`{"clients":[{"name":"Jane","email":"jane@example.com","registered":0}]}`,
		)

		requireRecorderError(
			t,
			rec,
			http.StatusBadRequest,
			"clients[0]: registered must be a positive Unix timestamp in milliseconds",
		)
	})

	t.Run("non-JSON content type returns 415 JSON", func(t *testing.T) {
		rec := serveHandlerRequest(
			t,
			newHandlerTestApp(&fakeClientStore{}),
			http.MethodPost,
			"/clients",
			"text/plain",
			`{"name":"Jane","email":"jane@example.com"}`,
		)

		requireRecorderError(t, rec, http.StatusUnsupportedMediaType, "content type must be application/json")
	})
}

func newHandlerTestApp(store clientStore) *App {
	return &App{
		clients: store,
		logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

func serveHandlerRequest(
	t *testing.T,
	app *App,
	method, target, contentType, body string,
) *httptest.ResponseRecorder {
	t.Helper()

	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	app.routes().ServeHTTP(rec, req)
	return rec
}

func requireRecorderError(t *testing.T, rec *httptest.ResponseRecorder, wantStatus int, wantMessage string) {
	t.Helper()

	if rec.Code != wantStatus {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, wantStatus, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q, want application/json; charset=utf-8", got)
	}
	var apiErr errorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &apiErr); err != nil {
		t.Fatalf("decode error response: %v", err)
	}
	if apiErr.Error != wantMessage {
		t.Errorf("error = %q, want %q", apiErr.Error, wantMessage)
	}
}
