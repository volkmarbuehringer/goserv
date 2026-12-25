package main

import (
	"context"
	"errors"
	"net/http"
)

// mapClientError maps repository and context errors to the public HTTP
// contract. ok is false when err is not a known client error.
func mapClientError(err error) (status int, message string, ok bool) {
	switch {
	case errors.Is(err, ErrClientNotFound):
		return http.StatusNotFound, "client not found", true
	case errors.Is(err, ErrDuplicateClient):
		return http.StatusConflict, "client already exists", true
	case errors.Is(err, ErrClientForeignKey):
		return http.StatusConflict, "client references invalid related data", true
	case errors.Is(err, ErrClientInvalidData):
		return http.StatusBadRequest, "client data is invalid", true
	case errors.Is(err, context.DeadlineExceeded):
		return http.StatusGatewayTimeout, "request timed out", true
	}

	return 0, "", false
}

// writeServiceError writes the HTTP response for a handler error. Client
// cancellations produce no response because the connection is gone; unknown
// errors are logged and hidden behind a generic internal error.
func (a *App) writeServiceError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(r.Context().Err(), context.Canceled) {
		a.logger.Info("request canceled by client",
			"request_id", requestIDFromContext(r.Context()),
			"method", r.Method,
			"path", r.URL.Path,
			"error", err,
		)
		return
	}

	if status, message, ok := mapClientError(err); ok {
		writeError(w, status, message)
		return
	}

	a.internalError(w, r, err)
}
