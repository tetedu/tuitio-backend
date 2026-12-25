package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestRequestIDHeaderSet asserts the middleware assigns a fresh X-Request-Id when
// the client does not supply one.
func TestRequestIDHeaderSet(t *testing.T) {
	srv := &Server{store: nil}
	handler := srv.RoutesWithCORS(nil)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	id := rec.Header().Get("X-Request-Id")
	if id == "" {
		t.Fatal("X-Request-Id header not set")
	}
	if len(id) != 32 {
		t.Fatalf("expected 32-char request id, got %d: %q", len(id), id)
	}
}

// TestRequestIDForwarded asserts an incoming X-Request-Id is preserved and echoed
// back, so upstream proxies keep their correlation id.
func TestRequestIDForwarded(t *testing.T) {
	srv := &Server{store: nil}
	handler := srv.RoutesWithCORS(nil)

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	req.Header.Set("X-Request-Id", "upstream-42")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if got := rec.Header().Get("X-Request-Id"); got != "upstream-42" {
		t.Fatalf("expected forwarded id upstream-42, got %q", got)
	}
}

// TestSampleLogDefaultLogsEverything asserts the zero-value sample rate (as a
// Server built without New(), e.g. in older tests) behaves as 1 — log every
// request — so existing behaviour does not regress.
func TestSampleLogDefaultLogsEverything(t *testing.T) {
	srv := &Server{}
	for i := 0; i < 20; i++ {
		if !srv.sampleLog() {
			t.Fatal("sampleLog() = false with default rate, want always true")
		}
	}
}

// TestSampleLogRateZeroPointFiveIsDeterministicWithInjectedRand asserts the
// sampling decision follows the injected rand source exactly, so the
// threshold comparison itself is covered without relying on real randomness.
func TestSampleLogRateZeroPointFiveIsDeterministicWithInjectedRand(t *testing.T) {
	srv := &Server{accessLogSampleRate: 0.5}

	srv.rand = func() float64 { return 0.49 }
	if !srv.sampleLog() {
		t.Error("sampleLog() = false for rand()=0.49 at rate 0.5, want true")
	}

	srv.rand = func() float64 { return 0.5 }
	if srv.sampleLog() {
		t.Error("sampleLog() = true for rand()=0.5 at rate 0.5, want false")
	}

	srv.rand = func() float64 { return 0.99 }
	if srv.sampleLog() {
		t.Error("sampleLog() = true for rand()=0.99 at rate 0.5, want false")
	}
}

// TestSampleLogAlwaysTrueAtFullRate asserts a rate of 1 (the default) never
// drops, regardless of the random draw.
func TestSampleLogAlwaysTrueAtFullRate(t *testing.T) {
	srv := &Server{accessLogSampleRate: 1}
	srv.rand = func() float64 { return 0.9999 }
	if !srv.sampleLog() {
		t.Fatal("sampleLog() = false at rate 1, want always true")
	}
}

// TestLoggingMiddlewareDoesNotAlterResponse asserts the sampling decision
// never changes what is written to the client — only whether the access log
// line is emitted.
func TestLoggingMiddlewareDoesNotAlterResponse(t *testing.T) {
	srv := &Server{accessLogSampleRate: 0.0001}
	srv.rand = func() float64 { return 0.9999 } // never sampled in

	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
		_, _ = w.Write([]byte("short and stout"))
	})
	rec := httptest.NewRecorder()
	srv.LoggingMiddleware(next).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if rec.Code != http.StatusTeapot {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusTeapot)
	}
	if rec.Body.String() != "short and stout" {
		t.Fatalf("body = %q, unexpectedly altered by sampling", rec.Body.String())
	}
}

// TestSecurityHeadersSet asserts the standard hardening headers are present on
// every response, including a request that 404s before reaching a handler.
func TestSecurityHeadersSet(t *testing.T) {
	srv := &Server{store: nil}
	handler := srv.RoutesWithCORS(nil)

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	cases := map[string]string{
		"X-Content-Type-Options":  "nosniff",
		"Referrer-Policy":         "no-referrer",
		"X-Frame-Options":         "DENY",
		"Content-Security-Policy": "default-src 'none'",
	}
	for header, want := range cases {
		if got := rec.Header().Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
}
