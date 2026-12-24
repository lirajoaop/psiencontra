package router

import (
	"net/http"
	"testing"
)

func TestSecurityHeaders(t *testing.T) {
	newTestRouter(t)
	r := New()
	want := map[string]string{
		"Cache-Control":           "no-store",
		"Content-Security-Policy": "default-src 'none'; frame-ancestors 'none'",
		"Referrer-Policy":         "no-referrer",
		"X-Content-Type-Options":  "nosniff",
		"X-Frame-Options":         "DENY",
	}
	origin := func(origin string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set("Origin", origin) }
	}
	tests := []struct {
		name   string
		path   string
		mutate func(*http.Request)
		status int
	}{
		{"success", "/api/v1/health", nil, http.StatusOK},
		{"allowed origin", "/api/v1/health", origin("http://localhost:3000"), http.StatusOK},
		{"rejected origin", "/api/v1/health", origin("https://evil.example"), http.StatusForbidden},
		{"handler error", "/api/v1/sessions/not-a-uuid/result", nil, http.StatusBadRequest},
		{"unknown route", "/nope", nil, http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := serve(r, http.MethodGet, tt.path, "", tt.mutate)
			if w.Code != tt.status {
				t.Fatalf("status = %d, want %d", w.Code, tt.status)
			}
			for name, value := range want {
				if got := w.Header().Get(name); got != value {
					t.Errorf("%s = %q, want %q", name, got, value)
				}
			}
		})
	}
}
