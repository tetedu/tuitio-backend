package api

import (
	"log/slog"
	"math/rand"
	"net/http"
	"time"

	"github.com/tetedu/tuitio-backend/internal/httpx"
	"github.com/tetedu/tuitio-backend/internal/log"
	"github.com/tetedu/tuitio-backend/internal/telemetry"
	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
)

// RequestIDMiddleware assigns (or forwards) a request id, stores it in the
// request context, and echoes it back as the X-Request-Id header so clients can
// correlate their request with server-side logs.
// statusRecorder captures the response status so the access log can report it.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

// Flush forwards to the underlying writer so streaming handlers keep working
// through the logging middleware.
func (s *statusRecorder) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap exposes the writer underneath, which is what
// http.NewResponseController follows to reach the connection. Embedding
// http.ResponseWriter is not enough: without this method the controller
// cannot find the connection, SetWriteDeadline on the activity stream
// returns http.ErrNotSupported, and the server's write timeout closes a
// stream that is meant to stay open.
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func (s *Server) RequestIDMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-Id")
		if id == "" {
			id = log.NewRequestID()
		}
		r = r.WithContext(log.WithRequestID(r.Context(), id))
		w.Header().Set("X-Request-Id", id)
		next.ServeHTTP(w, r)
	})
}

// TracingMiddleware starts an OTel server span for each request so the
// RPC→indexer→store call chain is visible in a connected collector.
func (s *Server) TracingMiddleware(next http.Handler) http.Handler {
	tracer := telemetry.Tracer("api")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, span := tracer.Start(r.Context(), r.Method+" "+r.URL.Path)
		defer span.End()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r.WithContext(ctx))
		span.SetAttributes(
			semconv.HTTPRequestMethodKey.String(r.Method),
			attribute.String("http.route", r.URL.Path),
			semconv.HTTPResponseStatusCodeKey.Int(rec.status),
		)
	})
}

// SecurityHeadersMiddleware sets a standard set of hardening headers on every
// response so a browser client gets safe defaults even if it never checks
// them. These are static across the whole API (there is no inline script or
// cross-origin embedding to special-case), so one shared set covers every
// route.
func (s *Server) SecurityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", "default-src 'none'")
		next.ServeHTTP(w, r)
	})
}

// LoggingMiddleware emits one structured line per request carrying the request
// id, method, path, status, and duration. Successful requests are sampled at
// s.accessLogSampleRate to cap log volume under polling load on the free
// tier; errors (status >= 400) are always logged in full, since those are
// exactly the lines an operator needs and are rare enough not to matter.
func (s *Server) LoggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := httpx.New(w)
		next.ServeHTTP(rec, r)

		if rec.Status() < http.StatusBadRequest && !s.sampleLog() {
			return
		}
		slog.Default().InfoContext(r.Context(), "http request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.Status(),
			"duration_ms", time.Since(start).Milliseconds(),
		)
	})
}

// sampleLog reports whether a successful request should be logged this time,
// per s.accessLogSampleRate (1.0 logs every request, the default, so there is
// no behaviour change unless an operator opts in). s.rand defaults to
// rand.Float64 and is overridable in tests for deterministic assertions.
func (s *Server) sampleLog() bool {
	rate := s.accessLogSampleRate
	if rate <= 0 {
		rate = 1
	}
	if rate >= 1 {
		return true
	}
	randFloat := s.rand
	if randFloat == nil {
		randFloat = rand.Float64
	}
	return randFloat() < rate
}
