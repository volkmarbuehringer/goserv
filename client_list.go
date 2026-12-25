package main

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

var allowedSortFields = map[string]struct{}{
	"id":         {},
	"name":       {},
	"email":      {},
	"role":       {},
	"status":     {},
	"registered": {},
}

type clientListParams struct {
	Page          int
	PageSize      int
	SortField     string
	SortOrder     string
	Filter        string
	Status        string // Canonical filter value: Active or Inactive.
	StatusDisplay string // Lowercase value used in optional response metadata.
}

type sortMetadata struct {
	Field string `json:"field"`
	Order string `json:"order"`
}

type filtersMetadata struct {
	Filter string `json:"filter,omitempty"`
	Status string `json:"status,omitempty"`
}

type clientListResponse struct {
	Clients    []Client        `json:"clients"`
	Pagination paginationMeta  `json:"pagination"`
	Sort       sortMetadata    `json:"sort"`
	Filters    filtersMetadata `json:"filters"`
}

func parseClientListParams(r *http.Request) clientListParams {
	page, pageSize := parsePagination(r)
	query := r.URL.Query()

	sortField, sortOrder := normalizeSort(query.Get("sort"), query.Get("order"))
	status, statusDisplay := normalizeStatusFilter(query.Get("status"))

	return clientListParams{
		Page:          page,
		PageSize:      pageSize,
		SortField:     sortField,
		SortOrder:     sortOrder,
		Filter:        strings.TrimSpace(query.Get("filter")),
		Status:        status,
		StatusDisplay: statusDisplay,
	}
}

func normalizeSort(rawSort, rawOrder string) (field, order string) {
	field = strings.ToLower(strings.TrimSpace(rawSort))
	if _, ok := allowedSortFields[field]; !ok {
		field = "id"
	}

	order = strings.ToLower(strings.TrimSpace(rawOrder))
	if order != "asc" && order != "desc" {
		order = "asc"
	}

	return field, order
}

func normalizeStatusFilter(raw string) (stored, display string) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "active":
		return "Active", "active"
	case "inactive":
		return "Inactive", "inactive"
	default:
		return "", ""
	}
}

func escapeLikePattern(value string) string {
	var escaped strings.Builder
	escaped.Grow(len(value))

	for _, r := range value {
		switch r {
		case '\\', '%', '_':
			escaped.WriteByte('\\')
		}
		escaped.WriteRune(r)
	}

	return escaped.String()
}

func parseFilterID(filter string) (int32, bool) {
	id, err := strconv.ParseInt(strings.TrimSpace(filter), 10, 32)
	if err != nil || id < 1 {
		return 0, false
	}
	return int32(id), true
}

func buildClientListQueries(params clientListParams) (countSQL, listSQL string, countArgs, listArgs []any) {
	whereClauses := make([]string, 0, 2)
	countArgs = make([]any, 0, 3)

	if filter := strings.TrimSpace(params.Filter); filter != "" {
		countArgs = append(countArgs, "%"+escapeLikePattern(filter)+"%")
		likeArg := len(countArgs)
		filterClause := fmt.Sprintf(
			"(name ILIKE $%d ESCAPE E'\\\\' OR email ILIKE $%d ESCAPE E'\\\\')",
			likeArg,
			likeArg,
		)

		if id, ok := parseFilterID(filter); ok {
			countArgs = append(countArgs, id)
			filterClause = fmt.Sprintf("(%s OR id = $%d)", filterClause, len(countArgs))
		}

		whereClauses = append(whereClauses, filterClause)
	}

	if params.Status != "" {
		countArgs = append(countArgs, params.Status)
		whereClauses = append(whereClauses, fmt.Sprintf("LOWER(status) = LOWER($%d)", len(countArgs)))
	}

	whereSQL := ""
	if len(whereClauses) > 0 {
		whereSQL = " WHERE " + strings.Join(whereClauses, " AND ")
	}

	sortField, sortOrder := normalizeSort(params.SortField, params.SortOrder)
	orderSQL := fmt.Sprintf(" ORDER BY %s %s", sortField, strings.ToUpper(sortOrder))
	if sortField != "id" {
		orderSQL += ", id ASC"
	}

	listArgs = make([]any, 0, len(countArgs)+2)
	listArgs = append(listArgs, countArgs...)

	limitArg := len(listArgs) + 1
	offsetArg := limitArg + 1
	listArgs = append(
		listArgs,
		params.PageSize,
		paginationOffset(params.Page, params.PageSize),
	)

	countSQL = "SELECT COUNT(*) FROM clients" + whereSQL
	listSQL = "SELECT id, name, email, role, status, registered FROM clients" +
		whereSQL + orderSQL +
		fmt.Sprintf(" LIMIT $%d OFFSET $%d", limitArg, offsetArg)

	return countSQL, listSQL, countArgs, listArgs
}

func paginationOffset(page, pageSize int) int64 {
	const maxInt64 = int64(1<<63 - 1)

	pageIndex := int64(page) - 1
	pageSize64 := int64(pageSize)
	if pageIndex > maxInt64/pageSize64 {
		return maxInt64
	}
	return pageIndex * pageSize64
}
