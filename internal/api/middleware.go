package api

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/tetedu/tuitio-backend/internal/log"
	"github.com/tetedu/tuitio-backend/internal/otel"
	"go.opentelemetry.io/otel/attribute"
)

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
// through the logging middleware. Wrapping a ResponseWriter hides the optional
// interfaces it implements, so without this a handler that type-asserts
// w.(http.Flusher) would reach this recorder, which embeds the interface but
// does not satisfy Flusher, and its stream would silently never flush.
// statusRecorder does not buffer, so there is nothing to reconcile first.
func (s *statusRecorder) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// RequestIDMiddleware assigns (or forwards) a request id, stores it in the
// request context, and echoes it back as the X-Request-Id header so clients can
// correlate their request with server-side logs.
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

// TracingMiddleware starts a span for each request, named by method and path,
// so an API request can be traced end to end alongside the indexer spans it
// may share a request-scoped context with (e.g. none today, but this keeps
// the API on the same tracer as the RPC -> indexer -> store pipeline).
func (s *Server) TracingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, span := otel.Tracer.Start(r.Context(), "http."+r.Method+" "+r.URL.Path)
		defer span.End()
		span.SetAttributes(attribute.String("http.method", r.Method), attribute.String("http.path", r.URL.Path))
		next.ServeHTTP(w, r.WithContext(ctx))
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
// id, method, path, status, and duration.
func (s *Server) LoggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		slog.Default().InfoContext(r.Context(), "http request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"duration_ms", time.Since(start).Milliseconds(),
		)
	})
}
