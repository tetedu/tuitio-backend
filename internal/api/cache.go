package api

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultCacheMaxAge = 5
	defaultResponseTTL = 2 * time.Second
	maxResponseEntries = 1024
)

type cachedResponse struct {
	body        []byte
	contentType string
	etag        string
	expiresAt   time.Time
	resources   []string
}

type responseCache struct {
	mu      sync.Mutex
	entries map[string]cachedResponse
}

func newResponseCache() *responseCache {
	return &responseCache{entries: make(map[string]cachedResponse)}
}

func (c *responseCache) get(key string, now time.Time) (cachedResponse, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if ok && !now.Before(entry.expiresAt) {
		delete(c.entries, key)
		return cachedResponse{}, false
	}
	return entry, ok
}

func (c *responseCache) put(key string, entry cachedResponse, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, cached := range c.entries {
		if !now.Before(cached.expiresAt) {
			delete(c.entries, k)
		}
	}
	if len(c.entries) >= maxResponseEntries {
		var oldestKey string
		var oldest time.Time
		for k, cached := range c.entries {
			if oldestKey == "" || cached.expiresAt.Before(oldest) {
				oldestKey, oldest = k, cached.expiresAt
			}
		}
		delete(c.entries, oldestKey)
	}
	c.entries[key] = entry
}

func (c *responseCache) invalidate(resources ...string) {
	if len(resources) == 0 {
		return
	}
	changed := make(map[string]struct{}, len(resources))
	for _, resource := range resources {
		changed[resource] = struct{}{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, entry := range c.entries {
		for _, resource := range entry.resources {
			if _, ok := changed[resource]; ok {
				delete(c.entries, key)
				break
			}
		}
	}
}

// cacheMiddleware adds short-lived caching headers with ETag validation to
// GET responses under /api/. The frontend polls these endpoints after every
// transaction; without validators every poll recomputes and re-sends the
// full payload even when nothing changed.
//
// /healthz and /api/indexer are deliberately excluded and pinned to
// no-store: a stale "ok" hides an outage, and a stale lag number hides a
// stalled indexer. /api/admin/ is excluded too, because its responses are
// authenticated and must never land in a shared cache.
type cacheMiddleware struct {
	maxAge     int
	defaultTTL time.Duration
	routeTTLs  map[string]time.Duration
	cache      *responseCache
	next       http.Handler
}

func newCacheMiddleware(maxAge int, next http.Handler) *cacheMiddleware {
	return newCacheMiddlewareWithCache(maxAge, defaultResponseTTL, nil, newResponseCache(), next)
}

func newCacheMiddlewareWithCache(maxAge int, defaultTTL time.Duration, routeTTLs map[string]time.Duration, cache *responseCache, next http.Handler) *cacheMiddleware {
	if cache == nil {
		cache = newResponseCache()
	}
	return &cacheMiddleware{
		maxAge: maxAge, defaultTTL: defaultTTL, routeTTLs: routeTTLs,
		cache: cache, next: next,
	}
}

// bodyRecorder captures the status and body so the body can be hashed for the
// ETag before anything is committed to the client. Headers set by the
// wrapped handler land on the real response through the embedded writer.
//
// It is deliberately NOT built on httpx.ResponseWriter and does not forward
// Flush, Hijack or ReadFrom: buffering the whole body for hashing is the whole
// point, and forwarding those would either flush partial data to the client
// (defeating the ETag) or bypass the recorder. Streaming routes are passed
// through untouched by cacheMiddleware above instead of reaching here.
type bodyRecorder struct {
	http.ResponseWriter
	body   []byte
	status int
}

func (r *bodyRecorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
}

func (r *bodyRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	r.body = append(r.body, b...)
	return len(b), nil
}

func (m *cacheMiddleware) ttl(path string) time.Duration {
	var bestPattern string
	var ttl time.Duration
	for pattern, configured := range m.routeTTLs {
		prefix := strings.TrimSuffix(pattern, "*")
		matches := path == pattern || (strings.HasSuffix(pattern, "*") && strings.HasPrefix(path, prefix))
		if matches && len(pattern) > len(bestPattern) {
			bestPattern, ttl = pattern, configured
		}
	}
	if bestPattern != "" {
		return ttl
	}
	return m.defaultTTL
}

func (m *cacheMiddleware) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Match path rules against the unversioned form so /api/v1/indexer and
	// /api/v1/activity/stream get the same no-store and stream handling as
	// the legacy /api/* alias.
	endpoint := unversionedAPIPath(r.URL.Path)
	switch {
	case endpoint == "/healthz" || endpoint == "/api/indexer" || strings.HasPrefix(r.URL.Path, "/api/admin/"):
		w.Header().Set("Cache-Control", "no-store")
		m.next.ServeHTTP(w, r)
		return
	case endpoint == "/api/activity/stream" || endpoint == "/api/subscriptions/stream":
		// A Server-Sent Events response is open-ended and must reach the client
		// incrementally. bodyRecorder buffers the whole body and never returns
		// for a stream, and it does not forward Flush, so wrapping it here would
		// hang the connection and send nothing. Pass the writer straight through
		// and let the handler own its headers and flushing.
		m.next.ServeHTTP(w, r)
		return
	case r.Method != http.MethodGet || !strings.HasPrefix(r.URL.Path, "/api/"):
		m.next.ServeHTTP(w, r)
		return
	}

	ttl := m.ttl(r.URL.Path)
	if ttl <= 0 {
		w.Header().Set("X-Cache", "BYPASS")
		m.next.ServeHTTP(w, r)
		return
	}

	key := r.URL.RequestURI()
	if entry, ok := m.cache.get(key, time.Now()); ok {
		w.Header().Set("X-Cache", "HIT")
		w.Header().Set("Content-Type", entry.contentType)
		w.Header().Set("ETag", entry.etag)
		w.Header().Set("Cache-Control", "public, max-age="+strconv.Itoa(m.maxAge))
		if etagMatches(r.Header.Get("If-None-Match"), entry.etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(entry.body)
		return
	}

	w.Header().Set("X-Cache", "MISS")
	rec := &bodyRecorder{ResponseWriter: w}
	m.next.ServeHTTP(rec, r)
	status := rec.status
	if status == 0 {
		status = http.StatusOK
	}
	if status != http.StatusOK {
		w.WriteHeader(status)
		_, _ = w.Write(rec.body)
		return
	}

	sum := sha256.Sum256(rec.body)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	contentType := w.Header().Get("Content-Type")
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "public, max-age="+strconv.Itoa(m.maxAge))
	m.cache.put(key, cachedResponse{
		body: append([]byte(nil), rec.body...), contentType: contentType, etag: etag,
		expiresAt: time.Now().Add(ttl), resources: cacheResources(r.URL.Path),
	}, time.Now())
	w.WriteHeader(status)
	_, _ = w.Write(rec.body)
}

func cacheResources(path string) []string {
	switch {
	case path == "/api/stats":
		return []string{"stats"}
	case path == "/api/institutions" || strings.HasPrefix(path, "/api/institutions/"):
		if strings.HasSuffix(path, "/stats") {
			return []string{"institutions", "institution-stats"}
		}
		return []string{"institutions"}
	case path == "/api/grants" || strings.HasPrefix(path, "/api/grants/"):
		return []string{"grants"}
	case path == "/api/activity" || strings.HasPrefix(path, "/api/activity/"):
		return []string{"activity"}
	default:
		return []string{"api"}
	}
}

// etagMatches reports whether an If-None-Match header covers etag. The
// header may be "*", a single validator, or a comma-separated list; weak
// validators (W/"...") compare by their opaque tag per RFC 7232.
func etagMatches(header, etag string) bool {
	header = strings.TrimSpace(header)
	if header == "*" {
		return true
	}
	for _, part := range strings.Split(header, ",") {
		if strings.TrimPrefix(strings.TrimSpace(part), "W/") == etag {
			return true
		}
	}
	return false
}
