package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type integrationClientFixture struct {
	client Client
}

func TestClientsListSortingFilteringIntegration(t *testing.T) {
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

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	app := &App{clients: newClientRepository(pool), logger: logger}
	server := httptest.NewServer(app.routes())
	t.Cleanup(server.Close)

	httpClient := &http.Client{Timeout: 10 * time.Second}
	now := time.Now().UnixNano()
	sortToken := fmt.Sprintf("listsort%d", now)
	wildcardToken := fmt.Sprintf("listwild%d", now+1)

	fixtureEmails := []string{
		sortToken + "-alpha@example.invalid",
		"emailMarker-" + strings.ToLower(sortToken) + "-bravo@example.invalid",
		sortToken + "-charlie@example.invalid",
	}
	wildcardEmails := []string{
		wildcardToken + "-special@example.invalid",
		wildcardToken + "-decoy-underscore@example.invalid",
		wildcardToken + "-decoy-percent@example.invalid",
	}

	t.Cleanup(func() {
		cleanupTestClientsByEmails(t, pool, fixtureEmails...)
	})
	t.Cleanup(func() {
		cleanupTestClientsByEmails(t, pool, wildcardEmails...)
	})

	inputs := []clientInput{
		{
			Name:       "NameMarker " + sortToken + " Alpha",
			Email:      fixtureEmails[0],
			Role:       "Viewer",
			Status:     "Active",
			Registered: 300,
		},
		{
			Name:       "Bravo " + sortToken,
			Email:      fixtureEmails[1],
			Role:       "Admin",
			Status:     "Inactive",
			Registered: 100,
		},
		{
			Name:       "Charlie " + sortToken,
			Email:      fixtureEmails[2],
			Role:       "Editor",
			Status:     "Active",
			Registered: 200,
		},
	}

	fixtures := make([]integrationClientFixture, 0, len(inputs))
	for _, input := range inputs {
		fixtures = append(fixtures, integrationClientFixture{
			client: createClientThroughAPI(t, httpClient, server.URL, input),
		})
	}

	baseFilter := strings.ToLower(sortToken)
	filteredParams := func() url.Values {
		return url.Values{
			"filter":    {baseFilter},
			"page":      {"1"},
			"page_size": {"100"},
		}
	}

	t.Run("sorts every allowed field ascending and descending", func(t *testing.T) {
		fields := []string{"id", "name", "email", "role", "status", "registered"}
		for _, field := range fields {
			for _, order := range []string{"asc", "desc"} {
				t.Run(field+"_"+order, func(t *testing.T) {
					params := filteredParams()
					params.Set("sort", field)
					params.Set("order", order)

					list := getClientList(t, httpClient, server.URL, params)
					if list.Pagination.Total != int64(len(fixtures)) {
						t.Fatalf("total = %d, want %d", list.Pagination.Total, len(fixtures))
					}
					if list.Sort.Field != field || list.Sort.Order != order {
						t.Errorf("sort = %+v, want field %s order %s", list.Sort, field, order)
					}

					gotIDs := clientIDs(list.Clients)
					wantIDs := sortedFixtureIDs(fixtures, field, order)
					if !slices.Equal(gotIDs, wantIDs) {
						t.Errorf("ids = %v, want %v", gotIDs, wantIDs)
					}
				})
			}
		}
	})

	t.Run("case insensitive name and email substring filters", func(t *testing.T) {
		nameParams := url.Values{
			"filter":    {strings.ToLower("NameMarker " + sortToken)},
			"page":      {"1"},
			"page_size": {"100"},
		}
		nameResult := getClientList(t, httpClient, server.URL, nameParams)
		if nameResult.Pagination.Total != 1 || len(nameResult.Clients) != 1 {
			t.Fatalf("name filter returned total=%d clients=%d, want 1", nameResult.Pagination.Total, len(nameResult.Clients))
		}
		if nameResult.Clients[0].ID != fixtures[0].client.ID {
			t.Errorf("name filter returned id %d, want %d", nameResult.Clients[0].ID, fixtures[0].client.ID)
		}

		emailParams := url.Values{
			"filter":    {strings.ToLower("EmailMarker-" + sortToken)},
			"page":      {"1"},
			"page_size": {"100"},
		}
		emailResult := getClientList(t, httpClient, server.URL, emailParams)
		if emailResult.Pagination.Total != 1 || len(emailResult.Clients) != 1 {
			t.Fatalf("email filter returned total=%d clients=%d, want 1", emailResult.Pagination.Total, len(emailResult.Clients))
		}
		if emailResult.Clients[0].ID != fixtures[1].client.ID {
			t.Errorf("email filter returned id %d, want %d", emailResult.Clients[0].ID, fixtures[1].client.ID)
		}
	})

	t.Run("numeric filter matches id", func(t *testing.T) {
		targetID := fixtures[0].client.ID
		params := url.Values{
			"filter":    {fmt.Sprintf("%d", targetID)},
			"page":      {"1"},
			"page_size": {"100"},
		}

		found := false
		for page := int64(1); ; page++ {
			params.Set("page", fmt.Sprintf("%d", page))
			list := getClientList(t, httpClient, server.URL, params)
			for _, client := range list.Clients {
				if client.ID == targetID {
					found = true
					break
				}
			}
			if found || page >= list.Pagination.TotalPages {
				break
			}
		}
		if !found {
			t.Errorf("numeric filter did not return client id %d", targetID)
		}
	})

	t.Run("status filter", func(t *testing.T) {
		activeParams := filteredParams()
		activeParams.Set("status", "ACTIVE")
		active := getClientList(t, httpClient, server.URL, activeParams)

		if active.Pagination.Total != 2 {
			t.Errorf("active total = %d, want 2", active.Pagination.Total)
		}
		if active.Filters.Status != "active" {
			t.Errorf("active filter metadata = %q, want active", active.Filters.Status)
		}
		for _, client := range active.Clients {
			if client.Status != "Active" {
				t.Errorf("active filter returned status %q", client.Status)
			}
		}

		inactiveParams := filteredParams()
		inactiveParams.Set("status", "inactive")
		inactive := getClientList(t, httpClient, server.URL, inactiveParams)
		if inactive.Pagination.Total != 1 || len(inactive.Clients) != 1 {
			t.Fatalf("inactive filter returned total=%d clients=%d, want 1", inactive.Pagination.Total, len(inactive.Clients))
		}
		if inactive.Clients[0].Status != "Inactive" {
			t.Errorf("inactive filter returned status %q", inactive.Clients[0].Status)
		}
	})

	t.Run("combined filter status and sort", func(t *testing.T) {
		params := filteredParams()
		params.Set("status", "active")
		params.Set("sort", "name")
		params.Set("order", "desc")

		list := getClientList(t, httpClient, server.URL, params)
		if list.Pagination.Total != 2 {
			t.Fatalf("total = %d, want 2", list.Pagination.Total)
		}

		activeFixtures := make([]integrationClientFixture, 0, 2)
		for _, fixture := range fixtures {
			if fixture.client.Status == "Active" {
				activeFixtures = append(activeFixtures, fixture)
			}
		}
		wantIDs := sortedFixtureIDs(activeFixtures, "name", "desc")
		if gotIDs := clientIDs(list.Clients); !slices.Equal(gotIDs, wantIDs) {
			t.Errorf("ids = %v, want %v", gotIDs, wantIDs)
		}
		if list.Filters.Filter != baseFilter || list.Filters.Status != "active" {
			t.Errorf("filters = %+v, want filter=%q status=active", list.Filters, baseFilter)
		}
	})

	t.Run("total and total pages reflect filters", func(t *testing.T) {
		params := filteredParams()
		params.Set("page_size", "2")

		first := getClientList(t, httpClient, server.URL, params)
		if first.Pagination.Total != 3 {
			t.Errorf("total = %d, want 3", first.Pagination.Total)
		}
		if first.Pagination.TotalPages != 2 {
			t.Errorf("total_pages = %d, want 2", first.Pagination.TotalPages)
		}
		if len(first.Clients) != 2 {
			t.Errorf("page 1 returned %d clients, want 2", len(first.Clients))
		}

		params.Set("page", "2")
		second := getClientList(t, httpClient, server.URL, params)
		if len(second.Clients) != 1 {
			t.Errorf("page 2 returned %d clients, want 1", len(second.Clients))
		}
		if second.Pagination.Total != 3 || second.Pagination.TotalPages != 2 {
			t.Errorf("page 2 pagination = %+v, want total=3 total_pages=2", second.Pagination)
		}
	})

	t.Run("out of range page returns empty clients with metadata", func(t *testing.T) {
		params := filteredParams()
		params.Set("page", "99")
		params.Set("page_size", "2")

		list := getClientList(t, httpClient, server.URL, params)
		if len(list.Clients) != 0 {
			t.Errorf("returned %d clients, want 0", len(list.Clients))
		}
		if list.Pagination.Page != 99 {
			t.Errorf("page = %d, want 99", list.Pagination.Page)
		}
		if list.Pagination.Total != 3 {
			t.Errorf("total = %d, want 3", list.Pagination.Total)
		}
		if list.Pagination.TotalPages != 2 {
			t.Errorf("total_pages = %d, want 2", list.Pagination.TotalPages)
		}
	})

	t.Run("page size bounds are clamped", func(t *testing.T) {
		params := filteredParams()
		params.Set("page_size", "0")
		small := getClientList(t, httpClient, server.URL, params)
		if small.Pagination.PageSize != 1 {
			t.Errorf("page_size = %d, want 1", small.Pagination.PageSize)
		}
		if len(small.Clients) != 1 {
			t.Errorf("returned %d clients, want 1", len(small.Clients))
		}

		params.Set("page_size", "101")
		large := getClientList(t, httpClient, server.URL, params)
		if large.Pagination.PageSize != maxPageSize {
			t.Errorf("page_size = %d, want %d", large.Pagination.PageSize, maxPageSize)
		}
		if len(large.Clients) != 3 {
			t.Errorf("returned %d clients, want 3", len(large.Clients))
		}
	})

	t.Run("percent and underscore in filter are literal", func(t *testing.T) {
		special := createClientThroughAPI(t, httpClient, server.URL, clientInput{
			Name:       "Wildcard " + wildcardToken + "_literal%value",
			Email:      wildcardEmails[0],
			Role:       "Viewer",
			Status:     "Active",
			Registered: 100,
		})
		_ = createClientThroughAPI(t, httpClient, server.URL, clientInput{
			Name:       "Wildcard " + wildcardToken + "Xliteral%value",
			Email:      wildcardEmails[1],
			Role:       "Viewer",
			Status:     "Active",
			Registered: 100,
		})
		_ = createClientThroughAPI(t, httpClient, server.URL, clientInput{
			Name:       "Wildcard " + wildcardToken + "_literalXvalue",
			Email:      wildcardEmails[2],
			Role:       "Viewer",
			Status:     "Active",
			Registered: 100,
		})

		params := url.Values{
			"filter":    {"Wildcard " + wildcardToken + "_literal%value"},
			"page":      {"1"},
			"page_size": {"100"},
		}
		list := getClientList(t, httpClient, server.URL, params)
		if list.Pagination.Total != 1 || len(list.Clients) != 1 {
			t.Fatalf("wildcard filter returned total=%d clients=%d, want 1", list.Pagination.Total, len(list.Clients))
		}
		if list.Clients[0].ID != special.ID {
			t.Errorf("wildcard filter returned id %d, want %d", list.Clients[0].ID, special.ID)
		}
	})

	t.Run("invalid options and injection attempts fall back safely", func(t *testing.T) {
		params := filteredParams()
		params.Set("sort", "name; DROP TABLE clients; --")
		params.Set("order", "desc; DROP TABLE clients; --")
		params.Set("status", "active' OR '1'='1")

		list := getClientList(t, httpClient, server.URL, params)
		if list.Sort.Field != "id" || list.Sort.Order != "asc" {
			t.Errorf("sort fallback = %+v, want id asc", list.Sort)
		}
		if list.Filters.Status != "" {
			t.Errorf("invalid status was applied: %q", list.Filters.Status)
		}
		if list.Pagination.Total != 3 {
			t.Errorf("total = %d, want 3 with invalid status ignored", list.Pagination.Total)
		}

		injectionParams := url.Values{
			"filter":    {baseFilter + "' OR 1=1 --"},
			"page":      {"1"},
			"page_size": {"100"},
		}
		injection := getClientList(t, httpClient, server.URL, injectionParams)
		if injection.Pagination.Total != 0 {
			t.Errorf("injection-like filter total = %d, want 0", injection.Pagination.Total)
		}
	})
	t.Run("NUL filter returns 400", func(t *testing.T) {
		params := url.Values{
			"filter":    {"bad\x00filter"},
			"page":      {"1"},
			"page_size": {"100"},
		}

		resp, body := doJSONRequest(
			t,
			httpClient,
			http.MethodGet,
			server.URL+"/clients?"+params.Encode(),
			nil,
		)
		requireStatus(t, resp, http.StatusBadRequest, body)

		var apiErr errorResponse
		if err := json.Unmarshal(body, &apiErr); err != nil {
			t.Fatalf("decode error response: %v", err)
		}
		if apiErr.Error != "client data is invalid" {
			t.Errorf("error = %q, want %q", apiErr.Error, "client data is invalid")
		}
	})

	t.Run("status filter matches stored value case-insensitively", func(t *testing.T) {
		unique := fmt.Sprintf("statuscase%d", time.Now().UnixNano())
		email := unique + "@example.invalid"
		t.Cleanup(func() {
			cleanupTestClientsByEmails(t, pool, email)
		})

		created := createClientThroughAPI(t, httpClient, server.URL, clientInput{
			Name:       "Status Case " + unique,
			Email:      email,
			Role:       "Viewer",
			Status:     "active",
			Registered: 100,
		})

		params := url.Values{
			"filter":    {unique},
			"status":    {"ACTIVE"},
			"page":      {"1"},
			"page_size": {"100"},
		}
		list := getClientList(t, httpClient, server.URL, params)
		if list.Pagination.Total != 1 || len(list.Clients) != 1 {
			t.Fatalf("total=%d clients=%d, want 1", list.Pagination.Total, len(list.Clients))
		}
		if list.Clients[0].ID != created.ID {
			t.Errorf("filtered client ID = %d, want %d", list.Clients[0].ID, created.ID)
		}
		if list.Filters.Status != "active" {
			t.Errorf("status filter metadata = %q, want %q", list.Filters.Status, "active")
		}
	})
}

func createClientThroughAPI(t *testing.T, client *http.Client, serverURL string, input clientInput) Client {
	t.Helper()

	resp, body := doJSONRequest(t, client, http.MethodPost, serverURL+"/clients", input)
	requireStatus(t, resp, http.StatusCreated, body)

	var created Client
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	return created
}

func getClientList(t *testing.T, client *http.Client, serverURL string, params url.Values) clientListResponse {
	t.Helper()

	requestURL := serverURL + "/clients?" + params.Encode()
	resp, body := doJSONRequest(t, client, http.MethodGet, requestURL, nil)
	requireStatus(t, resp, http.StatusOK, body)

	var list clientListResponse
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("decode list response: %v", err)
	}
	return list
}

func cleanupTestClientsByEmails(t *testing.T, pool *pgxpool.Pool, emails ...string) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if _, err := pool.Exec(ctx, `DELETE FROM clients WHERE email = ANY($1::text[])`, emails); err != nil {
		t.Errorf("clean up test clients: %v", err)
		return
	}

	var remaining int
	err := pool.QueryRow(ctx, `SELECT count(*) FROM clients WHERE email = ANY($1::text[])`, emails).Scan(&remaining)
	if err != nil {
		t.Errorf("verify test client cleanup: %v", err)
		return
	}
	if remaining != 0 {
		t.Errorf("%d test clients were not cleaned up", remaining)
	}
}

func clientIDs(clients []Client) []int32 {
	ids := make([]int32, len(clients))
	for i, client := range clients {
		ids[i] = client.ID
	}
	return ids
}

func sortedFixtureIDs(fixtures []integrationClientFixture, field, order string) []int32 {
	sorted := append([]integrationClientFixture(nil), fixtures...)
	sort.Slice(sorted, func(i, j int) bool {
		cmp := compareClientField(sorted[i].client, sorted[j].client, field)
		if cmp == 0 {
			return sorted[i].client.ID < sorted[j].client.ID
		}
		if order == "asc" {
			return cmp < 0
		}
		return cmp > 0
	})

	ids := make([]int32, len(sorted))
	for i, fixture := range sorted {
		ids[i] = fixture.client.ID
	}
	return ids
}

func compareClientField(a, b Client, field string) int {
	switch field {
	case "id":
		return compareInt64(int64(a.ID), int64(b.ID))
	case "name":
		return strings.Compare(a.Name, b.Name)
	case "email":
		return strings.Compare(a.Email, b.Email)
	case "role":
		return strings.Compare(a.Role, b.Role)
	case "status":
		return strings.Compare(a.Status, b.Status)
	case "registered":
		return compareInt64(a.Registered, b.Registered)
	default:
		return 0
	}
}

func compareInt64(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}
