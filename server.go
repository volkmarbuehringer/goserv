package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"time"
)

const (
	requestTimeout      = 5 * time.Second
	maxRequestBodyBytes = 1 << 20
	// 499 is the widely used nginx convention for a request canceled by the
	// client. It is only used for logs and is never written to the client.
	statusClientClosedRequest = 499
)

var (
	errRequestBodyTooLarge  = errors.New("request body too large")
	errUnsupportedMediaType = errors.New("content type must be application/json")
)

// clientStore is the persistence boundary used by the HTTP handlers.
type clientStore interface {
	Ping(ctx context.Context) error
	List(ctx context.Context, params clientListParams) ([]Client, int64, error)
	Get(ctx context.Context, id int32) (Client, error)
	Create(ctx context.Context, input clientInput) (Client, error)
	UpsertMany(ctx context.Context, inputs []clientInput) ([]Client, error)
	Update(ctx context.Context, id int32, input clientInput) (Client, error)
	Delete(ctx context.Context, id int32) error
}

type App struct {
	clients clientStore
	logger  *slog.Logger
}

func (a *App) routes() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", a.handleHealth)
	mux.HandleFunc("GET /clients", a.handleListClients)
	mux.HandleFunc("POST /clients", a.handleCreateClient)
	mux.HandleFunc("POST "+bulkClientsPath, a.handleBulkUpsertClients)
	mux.HandleFunc("GET /clients/{id}", a.handleGetClient)
	mux.HandleFunc("PUT /clients/{id}", a.handleUpdateClient)
	mux.HandleFunc("DELETE /clients/{id}", a.handleDeleteClient)

	// Order matters: the request ID must be in the context before logging runs,
	// and recovery must sit inside logging so the request log records the 500.
	handler := withJSONFallback(mux)
	handler = withBulkRouteGuard(handler)
	handler = a.withPanicRecovery(handler)
	handler = a.withRequestLogging(handler)
	return withRequestID(handler)
}

// withBulkRouteGuard reserves the exact bulk path before the mux can route
// non-POST methods to the /clients/{id} wildcard handlers.
func withBulkRouteGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == bulkClientsPath && r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}

		next.ServeHTTP(w, r)
	})
}

func (a *App) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()

	if err := a.clients.Ping(ctx); err != nil {
		a.writeServiceError(w, r, fmt.Errorf("ping database: %w", err))
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (w *statusRecorder) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusRecorder) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(data)
}

func (w *statusRecorder) wroteHeader() bool {
	return w.status != 0
}

func (a *App) withRequestLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		recorder := &statusRecorder{ResponseWriter: w}

		// Defer the access log so aborted responses (for example, a panic
		// recovered by re-panicking ErrAbortHandler) are still logged.
		defer func() {
			status := recorder.status
			if status == 0 {
				status = http.StatusOK
				if errors.Is(r.Context().Err(), context.Canceled) {
					status = statusClientClosedRequest
				}
			}

			a.logger.Info("HTTP request",
				"request_id", requestIDFromContext(r.Context()),
				"method", r.Method,
				"path", r.URL.Path,
				"status", status,
				"duration", time.Since(start),
			)
		}()

		next.ServeHTTP(recorder, r)
	})
}

type errorResponse struct {
	Error string `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		slog.Error("encode JSON response", "error", err)
	}
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, errorResponse{Error: message})
}

func (a *App) internalError(w http.ResponseWriter, r *http.Request, err error) {
	a.logger.Error("request failed",
		"request_id", requestIDFromContext(r.Context()),
		"method", r.Method,
		"path", r.URL.Path,
		"error", err,
	)
	writeError(w, http.StatusInternalServerError, "internal server error")
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return errUnsupportedMediaType
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)

	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(dst); err != nil {
		return decodeJSONError(err)
	}

	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("request body must contain exactly one JSON object")
		}
		return decodeJSONError(err)
	}

	return nil
}

func decodeJSONError(err error) error {
	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) {
		return errRequestBodyTooLarge
	}
	return fmt.Errorf("invalid JSON request body: %w", err)
}

func writeDecodeError(w http.ResponseWriter, err error) {
	if errors.Is(err, errRequestBodyTooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf(
			"request body must be at most %d bytes",
			maxRequestBodyBytes,
		))
		return
	}
	if errors.Is(err, errUnsupportedMediaType) {
		writeError(w, http.StatusUnsupportedMediaType, err.Error())
		return
	}
	writeError(w, http.StatusBadRequest, err.Error())
}

func parseClientID(r *http.Request) (int32, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 32)
	if err != nil || id <= 0 {
		return 0, errors.New("client id must be a positive integer")
	}
	return int32(id), nil
}
