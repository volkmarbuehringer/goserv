package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParsePagination(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		wantPage int
		wantSize int
	}{
		{name: "defaults", wantPage: 1, wantSize: defaultPageSize},
		{name: "explicit values", query: "?page=3&page_size=50", wantPage: 3, wantSize: 50},
		{name: "maximum page size", query: "?page=1&page_size=100", wantPage: 1, wantSize: 100},
		{name: "zero page defaults", query: "?page=0", wantPage: 1, wantSize: defaultPageSize},
		{name: "negative page defaults", query: "?page=-1", wantPage: 1, wantSize: defaultPageSize},
		{name: "non numeric page defaults", query: "?page=abc", wantPage: 1, wantSize: defaultPageSize},
		{name: "zero page size clamps to one", query: "?page_size=0", wantPage: 1, wantSize: 1},
		{name: "negative page size clamps to one", query: "?page_size=-5", wantPage: 1, wantSize: 1},
		{name: "non numeric page size defaults", query: "?page_size=abc", wantPage: 1, wantSize: defaultPageSize},
		{name: "page size above maximum clamps", query: "?page_size=101", wantPage: 1, wantSize: maxPageSize},
		{
			name:     "overflowing positive page size clamps to maximum",
			query:    "?page_size=999999999999999999999999999",
			wantPage: 1,
			wantSize: maxPageSize,
		},
		{
			name:     "overflowing negative page size clamps to one",
			query:    "?page_size=-999999999999999999999999999",
			wantPage: 1,
			wantSize: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/clients"+tt.query, nil)

			page, pageSize := parsePagination(req)
			if page != tt.wantPage {
				t.Errorf("page = %d, want %d", page, tt.wantPage)
			}
			if pageSize != tt.wantSize {
				t.Errorf("page_size = %d, want %d", pageSize, tt.wantSize)
			}
		})
	}
}

func TestNewPaginationMeta(t *testing.T) {
	tests := []struct {
		name      string
		page      int
		pageSize  int
		total     int64
		wantPages int64
	}{
		{name: "empty", page: 1, pageSize: 20, total: 0, wantPages: 0},
		{name: "less than one page", page: 1, pageSize: 20, total: 5, wantPages: 1},
		{name: "exact page boundary", page: 1, pageSize: 20, total: 40, wantPages: 2},
		{name: "partial final page", page: 2, pageSize: 20, total: 41, wantPages: 3},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := newPaginationMeta(tt.page, tt.pageSize, tt.total)
			if got.Page != tt.page {
				t.Errorf("page = %d, want %d", got.Page, tt.page)
			}
			if got.PageSize != tt.pageSize {
				t.Errorf("page_size = %d, want %d", got.PageSize, tt.pageSize)
			}
			if got.Total != tt.total {
				t.Errorf("total = %d, want %d", got.Total, tt.total)
			}
			if got.TotalPages != tt.wantPages {
				t.Errorf("total_pages = %d, want %d", got.TotalPages, tt.wantPages)
			}
		})
	}
}
