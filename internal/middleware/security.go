package middleware

import (
	"fmt"
	"net/http"
	"sync/atomic"

	"github.com/smotra-monitoring/server/internal/handlers/metrics"
)

// bodyLimitMetrics counts requests rejected for exceeding the body size limit.
type bodyLimitMetrics struct {
	rejected atomic.Uint64
}

// SecurityHeaders sets defensive response headers suitable for a JSON API.
// Responses may carry session tokens or API keys, so caching is disabled.
func SecurityHeaders() func(next http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("X-Frame-Options", "DENY")
			h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
			h.Set("Referrer-Policy", "no-referrer")
			h.Set("Cache-Control", "no-store")
			next.ServeHTTP(w, r)
		})
	}
}

// LimitRequestBody rejects requests whose Content-Length exceeds maxBytes with 413
// and caps the readable body of all other requests (e.g. chunked) at maxBytes.
func LimitRequestBody(maxBytes int64, registry *metrics.Handler) func(next http.Handler) http.Handler {
	m := &bodyLimitMetrics{}
	registry.RegisterMetricsProvider(m)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.ContentLength > maxBytes {
				m.rejected.Add(1)
				http.Error(w, "Request body too large", http.StatusRequestEntityTooLarge)
				return
			}
			if r.Body != nil {
				r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
			}
			next.ServeHTTP(w, r)
		})
	}
}

func (m *bodyLimitMetrics) GetMetrics() string {
	out := "# HELP smotra_http_request_body_too_large_total Requests rejected because the declared body exceeded the limit\n"
	out += "# TYPE smotra_http_request_body_too_large_total counter\n"
	out += fmt.Sprintf("smotra_http_request_body_too_large_total %d\n\n", m.rejected.Load())
	return out
}
