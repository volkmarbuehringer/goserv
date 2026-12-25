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
	"strings"
	"testing"
)

func TestWithRequestID(t *testing.T) {
	tests := []struct {
		name          string
		incoming      string
		wantGenerated bool
	}{
		{name: "generates when missing", wantGenerated: true},
		{name: "reuses valid ID", incoming: "req-123_ABC.456"},
		{name: "rejects too long", incoming: strings.Repeat("a", 129), wantGenerated: true},
		{name: "rejects invalid characters", incoming: "req 123", wantGenerated: true},
		{name: "rejects newline", incoming: "req\n123", wantGenerated: true},
		{name: "rejects header injection", incoming: "req\r\nX-Evil: 1", wantGenerated: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var contextID string
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				contextID = requestIDFromContext(r.Context())
			})

			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if tt.incoming != "" {
				req.Header.Set(requestIDHeader, tt.incoming)
			}
			rec := httptest.NewRecorder()

			withRequestID(next).ServeHTTP(rec, req)

			headerID := rec.Header().Get(requestIDHeader)
			if headerID == "" {
				t.Fatal("response request ID is empty")
			}
			if !validRequestID(headerID) {
				t.Errorf("response request ID %q is not valid", headerID)
			}
			if tt.wantGenerated {
				if headerID == tt.incoming {
					t.Errorf("request ID = %q, want a generated value", headerID)
				}
			} else if headerID != tt.incoming {
				t.Errorf("request ID = %q, want %q", headerID, tt.incoming)
			}
			if contextID != headerID {
				t.Errorf("context request ID = %q, want %q", contextID, headerID)
			}
		})
	}
}

func TestNewRequestIDIsUnique(t *testing.T) {
	first := newRequestID()
	second := newRequestID()

	if !validRequestID(first) {
		t.Errorf("first request ID %q is not valid", first)
	}
	if first == second {
		t.Errorf("generated duplicate request ID %q", first)
	}
}

func TestRequestLoggingUsesRequestID(t *testing.T) {
	var logs bytes.Buffer
	app := &App{logger: slog.New(slog.NewJSONHandler(&logs, nil))}
	req := httptest.NewRequest(http.MethodDelete, "/clients/not-a-number", nil)
	req.Header.Set(requestIDHeader, "test-request-id")
	rec := httptest.NewRecorder()

	app.routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	if got := rec.Header().Get(requestIDHeader); got != "test-request-id" {
		t.Errorf("response request ID = %q, want %q", got, "test-request-id")
	}

	entries := decodeLogEntries(t, logs.Bytes())
	if len(entries) != 1 {
		t.Fatalf("got %d log entries, want 1: %s", len(entries), logs.String())
	}
	entry := entries[0]
	if entry["msg"] != "HTTP request" {
		t.Errorf("log message = %v, want %q", entry["msg"], "HTTP request")
	}
	if entry["request_id"] != "test-request-id" {
		t.Errorf("log request_id = %v, want %q", entry["request_id"], "test-request-id")
	}
	if entry["status"] != float64(http.StatusBadRequest) {
		t.Errorf("log status = %v, want %d", entry["status"], http.StatusBadRequest)
	}
}

func TestPanicRecovery(t *testing.T) {
	t.Run("returns 500 before the response starts", func(t *testing.T) {
		var logs bytes.Buffer
		app := &App{logger: slog.New(slog.NewJSONHandler(&logs, nil))}
		panicking := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			panic("boom")
		})
		handler := withRequestID(app.withRequestLogging(app.withPanicRecovery(panicking)))

		req := httptest.NewRequest(http.MethodGet, "/panic", nil)
		req.Header.Set(requestIDHeader, "panic-request")
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusInternalServerError, rec.Body.String())
		}
		if got := rec.Header().Get(requestIDHeader); got != "panic-request" {
			t.Errorf("response request ID = %q, want %q", got, "panic-request")
		}
		var apiErr errorResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &apiErr); err != nil {
			t.Fatalf("decode error response: %v", err)
		}
		if apiErr.Error != "internal server error" {
			t.Errorf("error = %q, want %q", apiErr.Error, "internal server error")
		}

		panicEntry, requestEntry := findLogEntries(t, logs.Bytes())
		if panicEntry == nil {
			t.Fatal("panic recovery log entry is missing")
		}
		if panicEntry["request_id"] != "panic-request" {
			t.Errorf("panic log request_id = %v, want %q", panicEntry["request_id"], "panic-request")
		}
		if panicEntry["panic"] != "boom" {
			t.Errorf("panic log panic = %v, want %q", panicEntry["panic"], "boom")
		}
		if stack, _ := panicEntry["stack"].(string); stack == "" {
			t.Error("panic log stack is empty")
		}

		if requestEntry == nil {
			t.Fatal("request log entry is missing")
		}
		if requestEntry["request_id"] != "panic-request" {
			t.Errorf("request log request_id = %v, want %q", requestEntry["request_id"], "panic-request")
		}
		if requestEntry["status"] != float64(http.StatusInternalServerError) {
			t.Errorf("request log status = %v, want %d", requestEntry["status"], http.StatusInternalServerError)
		}
	})

	t.Run("aborts a response that has already started", func(t *testing.T) {
		var logs bytes.Buffer
		app := &App{logger: slog.New(slog.NewJSONHandler(&logs, nil))}
		panicking := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusAccepted)
			if _, err := w.Write([]byte("partial")); err != nil {
				t.Errorf("write partial response: %v", err)
			}
			panic("after response started")
		})
		handler := app.withRequestLogging(app.withPanicRecovery(panicking))

		req := httptest.NewRequest(http.MethodGet, "/panic", nil)
		rec := httptest.NewRecorder()

		func() {
			defer func() {
				if recovered := recover(); recovered != http.ErrAbortHandler {
					t.Errorf("recovered = %v, want %v", recovered, http.ErrAbortHandler)
				}
			}()
			handler.ServeHTTP(rec, req)
		}()

		if rec.Code != http.StatusAccepted {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusAccepted)
		}
		if rec.Body.String() != "partial" {
			t.Errorf("body = %q, want %q", rec.Body.String(), "partial")
		}

		panicEntry, requestEntry := findLogEntries(t, logs.Bytes())
		if panicEntry == nil {
			t.Fatal("panic recovery log entry is missing")
		}
		if requestEntry == nil {
			t.Fatal("request log entry is missing")
		}
		if requestEntry["status"] != float64(http.StatusAccepted) {
			t.Errorf("request log status = %v, want %d", requestEntry["status"], http.StatusAccepted)
		}
	})

	t.Run("re-panics ErrAbortHandler", func(t *testing.T) {
		app := &App{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
		handler := app.withPanicRecovery(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			panic(http.ErrAbortHandler)
		}))
		rec := httptest.NewRecorder()

		func() {
			defer func() {
				if recovered := recover(); recovered != http.ErrAbortHandler {
					t.Errorf("recovered = %v, want %v", recovered, http.ErrAbortHandler)
				}
			}()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		}()

		if rec.Body.Len() != 0 {
			t.Errorf("body = %q, want empty", rec.Body.String())
		}
	})
}

func TestPanicRecoveryAbortsStartedNetworkResponse(t *testing.T) {
	app := &App{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	panicking := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		if _, err := w.Write([]byte(`{"partial":`)); err != nil {
			t.Errorf("write partial response: %v", err)
		}
		panic("after response started")
	})
	handler := withRequestID(app.withRequestLogging(app.withPanicRecovery(panicking)))
	server := httptest.NewServer(handler)
	defer server.Close()

	resp, err := http.Get(server.URL)
	if err != nil {
		return
	}
	defer resp.Body.Close()

	body, readErr := io.ReadAll(resp.Body)
	if readErr == nil {
		t.Fatalf("expected an interrupted response, got status %d and clean body %q", resp.StatusCode, body)
	}
}

func TestRequestLoggingMarksCanceledRequests(t *testing.T) {
	var logs bytes.Buffer
	app := &App{logger: slog.New(slog.NewJSONHandler(&logs, nil))}
	handler := app.withRequestLogging(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodGet, "/clients", nil).WithContext(ctx)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	entries := decodeLogEntries(t, logs.Bytes())
	if len(entries) != 1 {
		t.Fatalf("got %d log entries, want 1: %s", len(entries), logs.String())
	}
	if entries[0]["status"] != float64(statusClientClosedRequest) {
		t.Errorf("log status = %v, want %d", entries[0]["status"], statusClientClosedRequest)
	}
}

func TestMapClientError(t *testing.T) {
	tests := []struct {
		name        string
		err         error
		wantStatus  int
		wantMessage string
		wantOK      bool
	}{
		{name: "not found", err: ErrClientNotFound, wantStatus: http.StatusNotFound, wantMessage: "client not found", wantOK: true},
		{name: "wrapped duplicate", err: fmt.Errorf("create client: %w", ErrDuplicateClient), wantStatus: http.StatusConflict, wantMessage: "client already exists", wantOK: true},
		{name: "foreign key", err: ErrClientForeignKey, wantStatus: http.StatusConflict, wantMessage: "client references invalid related data", wantOK: true},
		{name: "invalid data", err: ErrClientInvalidData, wantStatus: http.StatusBadRequest, wantMessage: "client data is invalid", wantOK: true},
		{name: "deadline exceeded", err: context.DeadlineExceeded, wantStatus: http.StatusGatewayTimeout, wantMessage: "request timed out", wantOK: true},
		{name: "unknown error", err: errors.New("boom"), wantOK: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status, message, ok := mapClientError(tt.err)
			if ok != tt.wantOK {
				t.Fatalf("mapClientError() ok = %v, want %v", ok, tt.wantOK)
			}
			if status != tt.wantStatus {
				t.Errorf("mapClientError() status = %d, want %d", status, tt.wantStatus)
			}
			if message != tt.wantMessage {
				t.Errorf("mapClientError() message = %q, want %q", message, tt.wantMessage)
			}
		})
	}
}

func TestWriteServiceError(t *testing.T) {
	tests := []struct {
		name        string
		err         error
		wantStatus  int
		wantMessage string
	}{
		{name: "not found", err: ErrClientNotFound, wantStatus: http.StatusNotFound, wantMessage: "client not found"},
		{name: "wrapped duplicate", err: fmt.Errorf("create client: %w", ErrDuplicateClient), wantStatus: http.StatusConflict, wantMessage: "client already exists"},
		{name: "foreign key", err: ErrClientForeignKey, wantStatus: http.StatusConflict, wantMessage: "client references invalid related data"},
		{name: "invalid data", err: ErrClientInvalidData, wantStatus: http.StatusBadRequest, wantMessage: "client data is invalid"},
		{name: "deadline exceeded", err: context.DeadlineExceeded, wantStatus: http.StatusGatewayTimeout, wantMessage: "request timed out"},
		{name: "unknown error", err: errors.New("boom"), wantStatus: http.StatusInternalServerError, wantMessage: "internal server error"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			app := &App{logger: slog.New(slog.NewJSONHandler(&logs, nil))}
			req := httptest.NewRequest(http.MethodGet, "/clients/1", nil)
			rec := httptest.NewRecorder()

			app.writeServiceError(rec, req, tt.err)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			var apiErr errorResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &apiErr); err != nil {
				t.Fatalf("decode error response: %v", err)
			}
			if apiErr.Error != tt.wantMessage {
				t.Errorf("error = %q, want %q", apiErr.Error, tt.wantMessage)
			}
		})
	}
}

func TestWriteServiceErrorClientCanceled(t *testing.T) {
	var logs bytes.Buffer
	app := &App{logger: slog.New(slog.NewJSONHandler(&logs, nil))}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodGet, "/clients/1", nil).WithContext(ctx)
	writer := &recordingResponseWriter{header: make(http.Header)}

	app.writeServiceError(writer, req, fmt.Errorf("get client: %w", context.Canceled))

	if writer.status != 0 {
		t.Errorf("status = %d, want no response", writer.status)
	}
	if writer.body.Len() != 0 {
		t.Errorf("body = %q, want empty", writer.body.String())
	}

	entries := decodeLogEntries(t, logs.Bytes())
	if len(entries) != 1 {
		t.Fatalf("got %d log entries, want 1: %s", len(entries), logs.String())
	}
	if entries[0]["msg"] != "request canceled by client" {
		t.Errorf("log message = %v, want %q", entries[0]["msg"], "request canceled by client")
	}
}

func decodeLogEntries(t *testing.T, data []byte) []map[string]any {
	t.Helper()

	var entries []map[string]any
	decoder := json.NewDecoder(bytes.NewReader(data))
	for {
		var entry map[string]any
		err := decoder.Decode(&entry)
		if errors.Is(err, io.EOF) {
			return entries
		}
		if err != nil {
			t.Fatalf("decode log entry: %v; logs = %s", err, data)
		}
		entries = append(entries, entry)
	}
}

func findLogEntries(t *testing.T, data []byte) (panicEntry, requestEntry map[string]any) {
	t.Helper()

	for _, entry := range decodeLogEntries(t, data) {
		switch entry["msg"] {
		case "panic recovered":
			panicEntry = entry
		case "HTTP request":
			requestEntry = entry
		}
	}
	return panicEntry, requestEntry
}

type recordingResponseWriter struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (w *recordingResponseWriter) Header() http.Header {
	return w.header
}

func (w *recordingResponseWriter) WriteHeader(status int) {
	w.status = status
}

func (w *recordingResponseWriter) Write(p []byte) (int, error) {
	return w.body.Write(p)
}
