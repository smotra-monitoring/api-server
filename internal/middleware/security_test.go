package middleware

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/smotra-monitoring/server/internal/handlers/metrics"
	"github.com/smotra-monitoring/server/internal/testutil"
)

const maxReqSize = 16

// OWASP A05 (Security Misconfiguration): defensive headers on every response.
func TestSecurityHeaders_SetOnSuccessAndErrorResponses(t *testing.T) {
	want := map[string]string{
		"X-Content-Type-Options":  "nosniff",
		"X-Frame-Options":         "DENY",
		"Content-Security-Policy": "default-src 'none'; frame-ancestors 'none'",
		"Referrer-Policy":         "no-referrer",
		"Cache-Control":           "no-store",
	}
	for _, status := range []int{http.StatusOK, http.StatusUnauthorized, http.StatusInternalServerError} {
		h := SecurityHeaders()(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
		}))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

		for k, v := range want {
			if got := rec.Header().Get(k); got != v {
				t.Errorf("status %d: header %s = %q, want %q", status, k, got, v)
			}
		}
	}
}

// OWASP A04 (Insecure Design / unrestricted resource consumption).
func TestLimitRequestBody_DeclaredLengthOverLimit_Returns413(t *testing.T) {
	registry := metrics.NewHandler(testutil.NewSilentLogger(), "test")
	called := false
	h := LimitRequestBody(int64(maxReqSize), registry)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(strings.Repeat("a", maxReqSize+1))))

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("code = %d, want 413", rec.Code)
	}
	if called {
		t.Error("next handler must not run for an oversized body")
	}
	if out := scrapeMetrics(t, registry); !strings.Contains(out, "smotra_http_request_body_too_large_total 1\n") {
		t.Errorf("rejection not counted:\n%s", out)
	}
}

func TestLimitRequestBody_WithinLimit_PassesBody(t *testing.T) {
	registry := metrics.NewHandler(testutil.NewSilentLogger(), "test")
	var got string
	h := LimitRequestBody(int64(maxReqSize), registry)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
	}))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(strings.Repeat("a", maxReqSize))))

	if rec.Code != http.StatusOK || got != strings.Repeat("a", maxReqSize) {
		t.Errorf("code = %d body = %q, want 200 and full body", rec.Code, got)
	}
}

func TestLimitRequestBody_WrongRequestLength_PassesBody(t *testing.T) {
	registry := metrics.NewHandler(testutil.NewSilentLogger(), "test")
	var got string
	h := LimitRequestBody(int64(maxReqSize), registry)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
	}))

	rec := httptest.NewRecorder()

	// The request body is larger than the declared ContentLength.
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(strings.Repeat("a", maxReqSize+1)))
	req.ContentLength = maxReqSize

	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK || got != strings.Repeat("a", maxReqSize) {
		t.Errorf("code = %d body = %q, want 200 and full body", rec.Code, got)
	}
}

func TestLimitRequestBody_UnknownLengthOverLimit_ReadFails(t *testing.T) {
	registry := metrics.NewHandler(testutil.NewSilentLogger(), "test")
	var readErr error
	h := LimitRequestBody(int64(maxReqSize), registry)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, readErr = io.ReadAll(r.Body)
	}))

	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(strings.Repeat("a", maxReqSize+1)))
	req.ContentLength = -1 // chunked transfer: size unknown up front
	h.ServeHTTP(httptest.NewRecorder(), req)

	var maxErr *http.MaxBytesError
	if !errors.As(readErr, &maxErr) {
		t.Errorf("read error = %v, want *http.MaxBytesError", readErr)
	}
}

// OWASP A01/A07: the agent ID used to look up the API key comes from the path, so odd paths
// must never yield an ID other than the segment right after "agent".
func TestExtractAgentIDFromPath_HostilePaths(t *testing.T) {
	for path, want := range map[string]string{
		"/v1/agent/abc/configuration":         "abc",
		"/v1/agents/abc":                      "",
		"/v1/agent":                           "",
		"/v1/agent/":                          "",
		"/v1/agent//":                         "",
		"/v1/agent/.":                         ".",
		"/v1/agent/./":                        ".",
		"/v1/agent/..":                        "..",
		"/v1/agent/../..":                     "..",
		"/v1/agent/abc/../def/heartbeat":      "abc",
		"/v1/agent/' OR '1'='1/configuration": "' OR '1'='1",
	} {
		if got := extractAgentIDFromPath(path); got != want {
			t.Errorf("extractAgentIDFromPath(%q) = %q, want %q", path, got, want)
		}
	}
}
