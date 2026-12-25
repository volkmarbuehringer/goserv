package main

import (
	"bytes"
	"log/slog"
	"net/http"
)

// withJSONFallback replaces the ServeMux's plain-text 404 and 405 responses
// with the API's JSON error shape while preserving its redirects.
func withJSONFallback(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler, pattern := mux.Handler(r)
		if pattern != "" {
			mux.ServeHTTP(w, r)
			return
		}

		// No user handler matched. Run the mux's internally generated handler
		// into a buffer so not-found and method-not-allowed responses can be
		// rewritten without buffering normal API responses.
		captured := &capturedResponse{header: make(http.Header)}
		handler.ServeHTTP(captured, r)

		switch captured.status {
		case http.StatusNotFound:
			writeError(w, http.StatusNotFound, "not found")
		case http.StatusMethodNotAllowed:
			if allow := captured.header.Get("Allow"); allow != "" {
				w.Header().Set("Allow", allow)
			}
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		default:
			copyHeader(w.Header(), captured.header)
			status := captured.status
			if status == 0 {
				status = http.StatusOK
			}
			w.WriteHeader(status)
			if _, err := w.Write(captured.body.Bytes()); err != nil {
				slog.Error("write fallback response", "error", err)
			}
		}
	})
}

type capturedResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (w *capturedResponse) Header() http.Header {
	return w.header
}

func (w *capturedResponse) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}

func (w *capturedResponse) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.body.Write(p)
}

func copyHeader(dst, src http.Header) {
	for name, values := range src {
		for _, value := range values {
			dst.Add(name, value)
		}
	}
}
