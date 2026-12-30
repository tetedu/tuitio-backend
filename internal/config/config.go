// Package config loads service configuration from the environment.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	DatabaseURL              string
	ReadDatabaseURL          string
	RpcURL                   string
	RegistryContract         string
	EscrowContract           string
	IndexerEnabled           bool
	StartLedger              uint32
	PollSeconds              int
	ReconcileIntervalSeconds int // 0 = automatic periodic pass disabled
	Port                     string
	Host                     string
	AllowedOrigins           []string
	CacheMaxAge              int
	APICacheTTL              time.Duration
	APICacheRouteTTLs        map[string]time.Duration
	ReadinessMaxStaleSeconds int     // how stale the indexer may be and still report ready
	DBConnectMaxWaitSeconds  int     // how long to retry the initial DB connection on boot
	ReadinessMaxLagLedgers   int     // how far the indexer may trail the tip and still report ready; 0 = unchecked
	AccessLogSampleRate      float64 // fraction of successful requests the access log records; errors always log
	DBMaxConns               int32
	DBMinIdleConns           int32
	DBMaxConnLifetimeSeconds int
	DBMaxConnIdleTimeSeconds int
	DBReadyMinAvailableConns int32
	RPCTLSPins               string
	RPCCredentials           []string
	APISigningKeys           []string
	AdminTokens              map[string]string // identity name -> bearer token; empty = admin API disabled
	WebhookMaxAttempts       int
	WebhookBaseBackoffSecs   int
	WebhookPollSeconds       int
	AuthEnabled              bool   // require credentials on /api/* writes and admin routes
	AuthRequireReads         bool   // also require credentials on GET/HEAD of the read API
	AuthJWKSURL              string // RS256 JWKS endpoint; empty disables JWT
	AuthIssuer               string // optional expected iss claim
	AuthAudience             string // optional expected aud claim
	DBWriteBatchSize         int
	BatchSize                int // ledgers requested per getEvents page

	// Per-endpoint-category request timeouts. A handler that has not finished
	// when its category's budget elapses gets a 504 instead of holding the
	// connection open indefinitely.
	RequestTimeoutShort  time.Duration // simple lookups (health, single row)
	RequestTimeoutMedium time.Duration // list queries
	RequestTimeoutLong   time.Duration // exports and analytics aggregates

	// SoftDeleteRetentionSeconds is how long a soft-deleted grant or institution
	// is kept before the automatic purge removes it for good. 0 disables purge.
	SoftDeleteRetentionSeconds int

	// WebhookURL, when set, receives every indexed activity as a JSON POST.
	// WebhookQueueSize bounds the in-memory delivery queue.
	WebhookURL       string
	WebhookQueueSize int

	// AdminToken, when set, is required as a bearer token on /api/admin routes.
	// Empty leaves them open (development only).
	AdminToken string
}

// Load reads configuration and fails fast on anything missing or malformed.
func Load() (Config, error) {
	c := Config{
		DatabaseURL:      os.Getenv("DATABASE_URL"),
		ReadDatabaseURL:  os.Getenv("READ_DATABASE_URL"),
		RpcURL:           os.Getenv("SOROBAN_RPC_URL"),
		RegistryContract: os.Getenv("REGISTRY_CONTRACT"),
		EscrowContract:   os.Getenv("ESCROW_CONTRACT"),
		IndexerEnabled:   true,
		Port:             getenv("PORT", "8080"),
		Host:             getenv("HOST", "0.0.0.0"),
		RPCTLSPins:       os.Getenv("STELLAR_RPC_TLS_PINS"),
	}
	c.RPCCredentials = credentialList(os.Getenv("RPC_CREDENTIALS"))
	c.APISigningKeys = credentialList(os.Getenv("API_SIGNING_KEYS"))
	if c.DatabaseURL == "" {
		return c, fmt.Errorf("DATABASE_URL is required")
	}
	if c.RpcURL == "" {
		return c, fmt.Errorf("SOROBAN_RPC_URL is required")
	}
	if c.RegistryContract == "" || c.EscrowContract == "" {
		return c, fmt.Errorf("REGISTRY_CONTRACT and ESCROW_CONTRACT are required")
	}
	indexerEnabled, err := strconv.ParseBool(getenv("INDEXER_ENABLED", "true"))
	if err != nil {
		return c, fmt.Errorf("INDEXER_ENABLED must be a boolean")
	}
	c.IndexerEnabled = indexerEnabled

	var allowedOrigins []string
	if raw := os.Getenv("ALLOWED_ORIGINS"); raw != "" {
		for _, o := range strings.Split(raw, ",") {
			if o = strings.TrimSpace(o); o != "" {
				allowedOrigins = append(allowedOrigins, o)
			}
		}
	}

	poll, err := strconv.Atoi(getenv("POLL_SECONDS", "10"))
	if err != nil || poll < 1 {
		return c, fmt.Errorf("POLL_SECONDS must be a positive integer")
	}
	c.PollSeconds = poll

	start, err := strconv.ParseUint(getenv("START_LEDGER", "0"), 10, 32)
	if err != nil {
		return c, fmt.Errorf("START_LEDGER must be an unsigned 32-bit integer")
	}
	c.StartLedger = uint32(start)

	cacheAge, err := strconv.Atoi(getenv("CACHE_MAX_AGE", "5"))
	if err != nil || cacheAge < 0 {
		return c, fmt.Errorf("CACHE_MAX_AGE must be a non-negative integer (seconds)")
	}
	c.CacheMaxAge = cacheAge

	apiCacheTTL, err := time.ParseDuration(getenv("API_CACHE_TTL", "2s"))
	if err != nil || apiCacheTTL < 0 {
		return c, fmt.Errorf("API_CACHE_TTL must be a non-negative duration")
	}
	c.APICacheTTL = apiCacheTTL

	c.APICacheRouteTTLs, err = parseCacheRouteTTLs(os.Getenv("API_CACHE_ROUTE_TTLS"))
	if err != nil {
		return c, err
	}

	c.AllowedOrigins = allowedOrigins

	recInt, err := strconv.Atoi(getenv("RECONCILE_INTERVAL", "0"))
	if err != nil || recInt < 0 {
		return c, fmt.Errorf("RECONCILE_INTERVAL must be a non-negative integer (seconds)")
	}
	c.ReconcileIntervalSeconds = recInt

	// The readiness probe reports not-ready once the indexer has not advanced
	// for this long. The default leaves generous headroom over the 10s poll so
	// a single slow RPC round-trip does not flap readiness, while still catching
	// a genuinely wedged or dead indexer loop.
	readyStale, err := strconv.Atoi(getenv("READINESS_MAX_STALE_SECONDS", "120"))
	if err != nil || readyStale < 1 {
		return c, fmt.Errorf("READINESS_MAX_STALE_SECONDS must be a positive integer (seconds)")
	}
	c.ReadinessMaxStaleSeconds = readyStale

	// Staleness only proves the indexer is polling; this bounds how far behind
	// the chain tip it may be, so a backfill in progress is not reported ready.
	readyLag, err := strconv.Atoi(getenv("READINESS_MAX_LAG_LEDGERS", "120"))
	if err != nil || readyLag < 0 {
		return c, fmt.Errorf("READINESS_MAX_LAG_LEDGERS must be a non-negative integer (ledgers)")
	}
	c.ReadinessMaxLagLedgers = readyLag

	// How long to keep retrying the initial database connection on boot before
	// giving up. A host that provisions the database alongside the service can
	// start the service first, so a brief retry rides out the gap instead of
	// crash-looping. 0 fails fast on the first attempt.
	dbWait, err := strconv.Atoi(getenv("DB_CONNECT_MAX_WAIT_SECONDS", "60"))
	if err != nil || dbWait < 0 {
		return c, fmt.Errorf("DB_CONNECT_MAX_WAIT_SECONDS must be a non-negative integer (seconds)")
	}
	c.DBConnectMaxWaitSeconds = dbWait

	// Sampling successful-request access log lines caps log volume under
	// polling load on the free tier; errors always log in full regardless of
	// this setting. The default of 1 logs every request, so a deployment that
	// never sets this env var sees no behaviour change.
	sampleRate, err := strconv.ParseFloat(getenv("ACCESS_LOG_SAMPLE_RATE", "1"), 64)
	if err != nil || sampleRate <= 0 || sampleRate > 1 {
		return c, fmt.Errorf("ACCESS_LOG_SAMPLE_RATE must be a number in (0, 1]")
	}
	c.AccessLogSampleRate = sampleRate

	dbMaxConns, err := strconv.Atoi(getenv("DB_MAX_CONNS", "4"))
	if err != nil || dbMaxConns < 1 {
		return c, fmt.Errorf("DB_MAX_CONNS must be a positive integer")
	}
	c.DBMaxConns = int32(dbMaxConns)

	dbMinIdleConns, err := strconv.Atoi(getenv("DB_MIN_IDLE_CONNS", "0"))
	if err != nil || dbMinIdleConns < 0 || dbMinIdleConns > dbMaxConns {
		return c, fmt.Errorf("DB_MIN_IDLE_CONNS must be between 0 and DB_MAX_CONNS")
	}
	c.DBMinIdleConns = int32(dbMinIdleConns)

	dbMaxLife, err := strconv.Atoi(getenv("DB_MAX_CONN_LIFETIME_SECONDS", "3600"))
	if err != nil || dbMaxLife < 0 {
		return c, fmt.Errorf("DB_MAX_CONN_LIFETIME_SECONDS must be a non-negative integer")
	}
	c.DBMaxConnLifetimeSeconds = dbMaxLife

	dbIdleTime, err := strconv.Atoi(getenv("DB_MAX_CONN_IDLE_TIME_SECONDS", "300"))
	if err != nil || dbIdleTime < 0 {
		return c, fmt.Errorf("DB_MAX_CONN_IDLE_TIME_SECONDS must be a non-negative integer")
	}
	c.DBMaxConnIdleTimeSeconds = dbIdleTime

	minAvailable, err := strconv.Atoi(getenv("DB_READY_MIN_AVAILABLE_CONNS", "1"))
	if err != nil || minAvailable < 0 {
		return c, fmt.Errorf("DB_READY_MIN_AVAILABLE_CONNS must be a non-negative integer")
	}
	c.DBReadyMinAvailableConns = int32(minAvailable)
	short, err := parseMillisEnv("REQUEST_TIMEOUT_SHORT_MS", 2000)
	if err != nil {
		return c, err
	}
	c.RequestTimeoutShort = time.Duration(short) * time.Millisecond

	medium, err := parseMillisEnv("REQUEST_TIMEOUT_MEDIUM_MS", 5000)
	if err != nil {
		return c, err
	}
	c.RequestTimeoutMedium = time.Duration(medium) * time.Millisecond

	long, err := parseMillisEnv("REQUEST_TIMEOUT_LONG_MS", 30000)
	if err != nil {
		return c, err
	}
	c.RequestTimeoutLong = time.Duration(long) * time.Millisecond

	// Default retention is 30 days: long enough to notice and restore an
	// accidental deletion, short enough that purged rows do not accumulate.
	retention, err := strconv.Atoi(getenv("SOFT_DELETE_RETENTION_SECONDS", "2592000"))
	if err != nil || retention < 0 {
		return c, fmt.Errorf("SOFT_DELETE_RETENTION_SECONDS must be a non-negative integer (seconds)")
	}
	c.SoftDeleteRetentionSeconds = retention

	c.AdminToken = os.Getenv("ADMIN_TOKEN")

	c.WebhookURL = os.Getenv("WEBHOOK_URL")
	webhookSize, err := strconv.Atoi(getenv("WEBHOOK_QUEUE_SIZE", "1000"))
	if err != nil || webhookSize < 1 {
		return c, fmt.Errorf("WEBHOOK_QUEUE_SIZE must be a positive integer")
	}
	c.WebhookQueueSize = webhookSize

	c.AdminTokens, err = parseAdminTokens(os.Getenv("ADMIN_TOKENS"))
	if err != nil {
		return c, err
	}

	whAttempts, err := strconv.Atoi(getenv("WEBHOOK_MAX_ATTEMPTS", "5"))
	if err != nil || whAttempts < 1 {
		return c, fmt.Errorf("WEBHOOK_MAX_ATTEMPTS must be a positive integer")
	}
	c.WebhookMaxAttempts = whAttempts

	whBackoff, err := strconv.Atoi(getenv("WEBHOOK_BASE_BACKOFF_SECONDS", "5"))
	if err != nil || whBackoff < 1 {
		return c, fmt.Errorf("WEBHOOK_BASE_BACKOFF_SECONDS must be a positive integer (seconds)")
	}
	c.WebhookBaseBackoffSecs = whBackoff

	whPoll, err := strconv.Atoi(getenv("WEBHOOK_POLL_SECONDS", "2"))
	if err != nil || whPoll < 1 {
		return c, fmt.Errorf("WEBHOOK_POLL_SECONDS must be a positive integer (seconds)")
	}
	c.WebhookPollSeconds = whPoll

	// Authentication is on by default: /api/* requires an API key or JWT out of
	// the box. AUTH_ENABLED=false is the explicit opt-out for local development
	// or a deliberately public instance.
	authEnabled, err := strconv.ParseBool(getenv("AUTH_ENABLED", "true"))
	if err != nil {
		return c, fmt.Errorf("AUTH_ENABLED must be a boolean")
	}
	c.AuthEnabled = authEnabled
	// Reads of the public index are open unless AUTH_REQUIRE_READS=true;
	// writes and /api/admin/ always need credentials while auth is enabled.
	requireReads, err := strconv.ParseBool(getenv("AUTH_REQUIRE_READS", "false"))
	if err != nil {
		return c, fmt.Errorf("AUTH_REQUIRE_READS must be a boolean")
	}
	c.AuthRequireReads = requireReads
	c.AuthJWKSURL = strings.TrimSpace(os.Getenv("AUTH_JWKS_URL"))
	c.AuthIssuer = strings.TrimSpace(os.Getenv("AUTH_ISSUER"))
	c.AuthAudience = strings.TrimSpace(os.Getenv("AUTH_AUDIENCE"))
	if c.AuthJWKSURL != "" && !strings.HasPrefix(c.AuthJWKSURL, "https://") && !strings.HasPrefix(c.AuthJWKSURL, "http://") {
		return c, fmt.Errorf("AUTH_JWKS_URL must be an http(s) URL")
	}
	eventBatch, err := strconv.Atoi(getenv("BATCH_SIZE", "100"))
	if err != nil || eventBatch < 1 {
		return c, fmt.Errorf("BATCH_SIZE must be a positive integer")
	}
	c.BatchSize = eventBatch

	dbBatchSize, err := strconv.Atoi(getenv("DB_WRITE_BATCH_SIZE", "100"))
	if err != nil || dbBatchSize < 1 || dbBatchSize > 5000 {
		return c, fmt.Errorf("DB_WRITE_BATCH_SIZE must be an integer between 1 and 5000")
	}
	c.DBWriteBatchSize = dbBatchSize

	return c, nil
}

func parseCacheRouteTTLs(raw string) (map[string]time.Duration, error) {
	ttls := make(map[string]time.Duration)
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		parts := strings.SplitN(entry, "=", 2)
		if len(parts) != 2 {
			return nil, fmt.Errorf("API_CACHE_ROUTE_TTLS entries must be /api/path=duration")
		}
		pattern := strings.TrimSpace(parts[0])
		if !strings.HasPrefix(pattern, "/api/") || strings.ContainsAny(pattern, " ?") ||
			(strings.Contains(pattern, "*") && !strings.HasSuffix(pattern, "*")) {
			return nil, fmt.Errorf("invalid API_CACHE_ROUTE_TTLS path %q", pattern)
		}
		ttl, err := time.ParseDuration(strings.TrimSpace(parts[1]))
		if err != nil || ttl < 0 {
			return nil, fmt.Errorf("invalid API_CACHE_ROUTE_TTLS duration for %q", pattern)
		}
		ttls[pattern] = ttl
	}
	return ttls, nil
}

// parseMillisEnv reads a positive timeout in milliseconds.
func parseMillisEnv(key string, fallback int) (int, error) {
	n, err := strconv.Atoi(getenv(key, strconv.Itoa(fallback)))
	if err != nil || n < 1 {
		return 0, fmt.Errorf("%s must be a positive integer (milliseconds)", key)
	}
	return n, nil
}

// AuthMode describes how /api/* is protected, for the boot log.
func (c Config) AuthMode() string {
	if !c.AuthEnabled {
		return "disabled"
	}
	mode := "jwt+api-key"
	if c.AuthJWKSURL == "" {
		mode = "api-key only"
	}
	if !c.AuthRequireReads {
		mode += ", public reads"
	}
	return mode
}

// minAdminTokenLen rejects tokens short enough to guess.
const minAdminTokenLen = 32

// parseAdminTokens reads comma-separated name:token pairs. Each admin gets their
// own token so the audit trail can say who acted; a token shared by two names
// would make that ambiguous, so it is refused. Errors never include a token.
func parseAdminTokens(raw string) (map[string]string, error) {
	tokens := map[string]string{}
	owners := map[string]string{}
	for i, pair := range strings.Split(raw, ",") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		name, token, ok := strings.Cut(pair, ":")
		if !ok || name == "" {
			return nil, fmt.Errorf("ADMIN_TOKENS entry %d must be name:token", i+1)
		}
		if len(token) < minAdminTokenLen {
			return nil, fmt.Errorf("ADMIN_TOKENS: token for %q must be at least %d characters", name, minAdminTokenLen)
		}
		if _, dup := tokens[name]; dup {
			return nil, fmt.Errorf("ADMIN_TOKENS: duplicate identity %q", name)
		}
		if other, dup := owners[token]; dup {
			return nil, fmt.Errorf("ADMIN_TOKENS: %q and %q share a token", other, name)
		}
		tokens[name] = token
		owners[token] = name
	}
	return tokens, nil
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func credentialList(raw string) []string {
	var values []string
	for _, value := range strings.Split(raw, ",") {
		if value = strings.TrimSpace(value); value != "" {
			values = append(values, value)
		}
	}
	return values
}
