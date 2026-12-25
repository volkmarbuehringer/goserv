package main

import (
	"net/http"
	"strconv"
)

const (
	defaultPage     = 1
	defaultPageSize = 20
	maxPageSize     = 100
)

type paginationMeta struct {
	Page       int   `json:"page"`
	PageSize   int   `json:"page_size"`
	Total      int64 `json:"total"`
	TotalPages int64 `json:"total_pages"`
}

func parsePagination(r *http.Request) (page, pageSize int) {
	query := r.URL.Query()

	page = defaultPage
	if raw := query.Get("page"); raw != "" {
		if value, err := strconv.Atoi(raw); err == nil && value >= 1 {
			page = value
		}
	}

	pageSize = defaultPageSize
	if raw := query.Get("page_size"); raw != "" {
		if value, err := strconv.Atoi(raw); err == nil {
			switch {
			case value < 1:
				pageSize = 1
			case value > maxPageSize:
				pageSize = maxPageSize
			default:
				pageSize = value
			}
		}
	}

	return page, pageSize
}

func newPaginationMeta(page, pageSize int, total int64) paginationMeta {
	totalPages := int64(0)
	if total > 0 {
		pageSize64 := int64(pageSize)
		totalPages = (total + pageSize64 - 1) / pageSize64
	}

	return paginationMeta{
		Page:       page,
		PageSize:   pageSize,
		Total:      total,
		TotalPages: totalPages,
	}
}
