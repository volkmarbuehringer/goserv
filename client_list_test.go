package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestParseClientListParams(t *testing.T) {
	tests := []struct {
		name  string
		query url.Values
		want  clientListParams
	}{
		{
			name: "defaults",
			want: clientListParams{
				Page:      1,
				PageSize:  defaultPageSize,
				SortField: "id",
				SortOrder: "asc",
			},
		},
		{
			name: "valid options are normalized",
			query: url.Values{
				"page":      {"2"},
				"page_size": {"15"},
				"sort":      {"NAME"},
				"order":     {"DESC"},
				"filter":    {"  Jane  "},
				"status":    {"ACTIVE"},
			},
			want: clientListParams{
				Page:          2,
				PageSize:      15,
				SortField:     "name",
				SortOrder:     "desc",
				Filter:        "Jane",
				Status:        "Active",
				StatusDisplay: "active",
			},
		},
		{
			name: "invalid values fall back safely",
			query: url.Values{
				"sort":   {"name; DROP TABLE clients; --"},
				"order":  {"sideways"},
				"filter": {"   "},
				"status": {"deleted"},
			},
			want: clientListParams{
				Page:      1,
				PageSize:  defaultPageSize,
				SortField: "id",
				SortOrder: "asc",
			},
		},
		{
			name: "pagination clamps",
			query: url.Values{
				"page":      {"0"},
				"page_size": {"101"},
			},
			want: clientListParams{
				Page:      1,
				PageSize:  maxPageSize,
				SortField: "id",
				SortOrder: "asc",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target := "/clients"
			if tt.query != nil {
				target += "?" + tt.query.Encode()
			}
			req := httptest.NewRequest(http.MethodGet, target, nil)

			got := parseClientListParams(req)
			if got != tt.want {
				t.Fatalf("parseClientListParams() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestBuildClientListQueriesDefault(t *testing.T) {
	params := clientListParams{
		Page:      1,
		PageSize:  20,
		SortField: "id",
		SortOrder: "asc",
	}

	countSQL, listSQL, countArgs, listArgs := buildClientListQueries(params)

	if countSQL != "SELECT COUNT(*) FROM clients" {
		t.Errorf("count SQL = %q", countSQL)
	}
	if !strings.Contains(listSQL, "ORDER BY id ASC") {
		t.Errorf("list SQL missing default ordering: %q", listSQL)
	}
	if strings.Contains(listSQL, "WHERE") {
		t.Errorf("list SQL unexpectedly has a WHERE clause: %q", listSQL)
	}
	if len(countArgs) != 0 {
		t.Errorf("count args = %v, want none", countArgs)
	}
	if len(listArgs) != 2 {
		t.Fatalf("list args = %v, want 2", listArgs)
	}
	if listArgs[0] != 20 {
		t.Errorf("limit = %v, want 20", listArgs[0])
	}
	if listArgs[1] != int64(0) {
		t.Errorf("offset = %v, want 0", listArgs[1])
	}
}

func TestBuildClientListQueriesSorting(t *testing.T) {
	tests := []struct {
		name      string
		field     string
		order     string
		wantOrder string
	}{
		{name: "name descending", field: "name", order: "desc", wantOrder: "ORDER BY name DESC, id ASC"},
		{name: "email ascending", field: "email", order: "asc", wantOrder: "ORDER BY email ASC, id ASC"},
		{name: "registered descending", field: "registered", order: "desc", wantOrder: "ORDER BY registered DESC, id ASC"},
		{name: "id descending", field: "id", order: "desc", wantOrder: "ORDER BY id DESC"},
		{name: "invalid sort and order fall back", field: "name; DROP TABLE clients", order: "desc; DROP TABLE clients", wantOrder: "ORDER BY id ASC"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := clientListParams{
				Page:      1,
				PageSize:  20,
				SortField: tt.field,
				SortOrder: tt.order,
			}

			_, listSQL, _, _ := buildClientListQueries(params)
			if !strings.Contains(listSQL, tt.wantOrder) {
				t.Fatalf("list SQL = %q, want ordering %q", listSQL, tt.wantOrder)
			}
			if strings.Contains(listSQL, "DROP") || strings.Contains(listSQL, "clients;") {
				t.Fatalf("unsafe sort input reached SQL: %q", listSQL)
			}
		})
	}
}

func TestBuildClientListQueriesFiltering(t *testing.T) {
	t.Run("text filter", func(t *testing.T) {
		params := clientListParams{
			Page:      1,
			PageSize:  20,
			SortField: "id",
			SortOrder: "asc",
			Filter:    "Jane",
		}

		countSQL, listSQL, countArgs, _ := buildClientListQueries(params)

		if len(countArgs) != 1 || countArgs[0] != "%Jane%" {
			t.Fatalf("count args = %v, want [%%Jane%%]", countArgs)
		}
		if !strings.Contains(countSQL, "name ILIKE $1 ESCAPE") ||
			!strings.Contains(countSQL, "email ILIKE $1 ESCAPE") {
			t.Errorf("count SQL does not contain escaped ILIKE filter: %q", countSQL)
		}
		if !strings.Contains(listSQL, "name ILIKE $1 ESCAPE") {
			t.Errorf("list SQL does not contain escaped ILIKE filter: %q", listSQL)
		}
	})

	t.Run("numeric filter also matches id", func(t *testing.T) {
		params := clientListParams{
			Page:      1,
			PageSize:  20,
			SortField: "id",
			SortOrder: "asc",
			Filter:    "123",
		}

		_, listSQL, countArgs, _ := buildClientListQueries(params)
		if len(countArgs) != 2 {
			t.Fatalf("count args = %v, want 2", countArgs)
		}
		if countArgs[1] != int32(123) {
			t.Errorf("numeric filter arg = %v, want int32(123)", countArgs[1])
		}
		if !strings.Contains(listSQL, "OR id = $2") {
			t.Errorf("list SQL does not include numeric id match: %q", listSQL)
		}
	})

	t.Run("like wildcards are escaped", func(t *testing.T) {
		params := clientListParams{
			Page:      1,
			PageSize:  20,
			SortField: "id",
			SortOrder: "asc",
			Filter:    `a%b_c\d`,
		}

		_, _, countArgs, _ := buildClientListQueries(params)
		if len(countArgs) != 1 {
			t.Fatalf("count args = %v, want 1", countArgs)
		}
		want := `%a\%b\_c\\d%`
		if countArgs[0] != want {
			t.Errorf("escaped filter = %q, want %q", countArgs[0], want)
		}
	})

	t.Run("status filter", func(t *testing.T) {
		params := clientListParams{
			Page:      1,
			PageSize:  20,
			SortField: "id",
			SortOrder: "asc",
			Status:    "Inactive",
		}

		countSQL, _, countArgs, _ := buildClientListQueries(params)
		if len(countArgs) != 1 || countArgs[0] != "Inactive" {
			t.Fatalf("count args = %v, want [Inactive]", countArgs)
		}
		if !strings.Contains(countSQL, "LOWER(status) = LOWER($1)") {
			t.Errorf("count SQL does not contain status placeholder: %q", countSQL)
		}
	})

	t.Run("combined conditions share where clause", func(t *testing.T) {
		params := clientListParams{
			Page:      2,
			PageSize:  15,
			SortField: "name",
			SortOrder: "desc",
			Filter:    "jane",
			Status:    "Active",
		}

		countSQL, listSQL, countArgs, listArgs := buildClientListQueries(params)

		if len(countArgs) != 2 || countArgs[0] != "%jane%" || countArgs[1] != "Active" {
			t.Fatalf("count args = %v, want [%%jane%% Active]", countArgs)
		}
		if len(listArgs) != 4 {
			t.Fatalf("list args = %v, want 4", listArgs)
		}
		if listArgs[2] != 15 || listArgs[3] != int64(15) {
			t.Errorf("limit/offset args = %v, want 15 and 15", listArgs[2:])
		}

		countWhere := strings.SplitN(countSQL, " WHERE ", 2)[1]
		listWhere := strings.SplitN(listSQL, " WHERE ", 2)[1]
		listWhere = strings.SplitN(listWhere, " ORDER BY ", 2)[0]
		if countWhere != listWhere {
			t.Errorf("count WHERE = %q, list WHERE = %q", countWhere, listWhere)
		}
		if !strings.Contains(listSQL, "ORDER BY name DESC, id ASC LIMIT $3 OFFSET $4") {
			t.Errorf("list SQL has unexpected ordering/limit/offset: %q", listSQL)
		}
	})
}

func TestBuildClientListQueriesInjectionInputStaysParameterized(t *testing.T) {
	params := clientListParams{
		Page:      1,
		PageSize:  20,
		SortField: "id; DROP TABLE clients; --",
		SortOrder: "desc; DROP TABLE clients; --",
		Filter:    `jane' INJECTION_MARKER OR 1=1 --`,
		Status:    `Active' INJECTION_MARKER OR '1'='1`,
	}

	countSQL, listSQL, countArgs, _ := buildClientListQueries(params)

	if strings.Contains(countSQL, "INJECTION_MARKER") || strings.Contains(listSQL, "INJECTION_MARKER") {
		t.Fatalf("user input was interpolated into SQL: count=%q list=%q", countSQL, listSQL)
	}
	if strings.Contains(listSQL, "DROP") {
		t.Fatalf("unsafe sort input reached SQL: %q", listSQL)
	}
	if !strings.Contains(listSQL, "ORDER BY id ASC") {
		t.Errorf("invalid sort did not fall back to id ASC: %q", listSQL)
	}
	if len(countArgs) != 2 {
		t.Fatalf("count args = %v, want 2", countArgs)
	}
	if countArgs[0] != `%jane' INJECTION\_MARKER OR 1=1 --%` {
		t.Errorf("filter arg = %q", countArgs[0])
	}
	if countArgs[1] != `Active' INJECTION_MARKER OR '1'='1` {
		t.Errorf("status arg = %q", countArgs[1])
	}
}
