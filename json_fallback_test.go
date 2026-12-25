package main

import (
	"net/http"
	"strings"
	"testing"
)

func TestJSONFallback(t *testing.T) {
	app := newHandlerTestApp(&fakeClientStore{})

	t.Run("unknown route returns JSON 404", func(t *testing.T) {
		rec := serveHandlerRequest(t, app, http.MethodGet, "/does-not-exist", "", "")

		requireRecorderError(t, rec, http.StatusNotFound, "not found")
	})

	t.Run("method not allowed returns JSON 405 with Allow", func(t *testing.T) {
		rec := serveHandlerRequest(t, app, http.MethodPatch, "/clients", "", "")

		requireRecorderError(t, rec, http.StatusMethodNotAllowed, "method not allowed")
		allow := rec.Header().Get("Allow")
		if !strings.Contains(allow, http.MethodGet) || !strings.Contains(allow, http.MethodPost) {
			t.Errorf("Allow = %q, want GET and POST", allow)
		}
		if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
			t.Errorf("Content-Type = %q, want application/json; charset=utf-8", got)
		}
	})

	t.Run("preserves mux redirects", func(t *testing.T) {
		rec := serveHandlerRequest(t, app, http.MethodGet, "/missing//path", "", "")

		if rec.Code != http.StatusTemporaryRedirect {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusTemporaryRedirect)
		}
		if got := rec.Header().Get("Location"); got != "/missing/path" {
			t.Errorf("Location = %q, want %q", got, "/missing/path")
		}
	})
}

func TestBulkPathOnlyAllowsPost(t *testing.T) {
	app := newHandlerTestApp(&fakeClientStore{})

	for _, method := range []string{
		http.MethodGet,
		http.MethodHead,
		http.MethodPut,
		http.MethodDelete,
		http.MethodPatch,
		http.MethodOptions,
	} {
		t.Run(method, func(t *testing.T) {
			rec := serveHandlerRequest(t, app, method, "/clients/bulk", "", "")

			requireRecorderError(t, rec, http.StatusMethodNotAllowed, "method not allowed")
			if got := rec.Header().Get("Allow"); got != http.MethodPost {
				t.Errorf("Allow = %q, want %q", got, http.MethodPost)
			}
		})
	}
}
