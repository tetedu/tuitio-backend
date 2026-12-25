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
	StartLedger              uint32
	PollSeconds              int
	ReconcileIntervalSeconds int // 0 = automatic periodic pass disabled
	Port                     string
	Host                     string
	AllowedOrigins           []string
	CacheMaxAge              int
	APICacheTTL              time.Duration
	APICacheRouteTTLs        map[string]time.Duration
	ReadinessMaxStaleSeconds int // how stale the indexer may be and still report ready
	DBConnectMaxWaitSeconds  int // how long to retry the initial DB connection on boot
	DBMaxConns               int32
	DBMinIdleConns           int32
	DBMaxConnLifetimeSeconds int
	DBMaxConnIdleTimeSeconds int
	DBReadyMinAvailableConns int32
}

// Load reads configuration and fails fast on anything missing or malformed.
func Load() (Config, error) {
	c := Config{
		DatabaseURL:      os.Getenv("DATABASE_URL"),
		ReadDatabaseURL:  os.Getenv("READ_DATABASE_URL"),
		RpcURL:           os.Getenv("SOROBAN_RPC_URL"),
		RegistryContract: os.Getenv("REGISTRY_CONTRACT"),
		EscrowContract:   os.Getenv("ESCROW_CONTRACT"),
		Port:             getenv("PORT", "8080"),
		Host:             getenv("HOST", "0.0.0.0"),
	}
	if c.DatabaseURL == "" {
		return c, fmt.Errorf("DATABASE_URL is required")
	}
	if c.RpcURL == "" {
		return c, fmt.Errorf("SOROBAN_RPC_URL is required")
	}
	if c.RegistryContract == "" || c.EscrowContract == "" {
		return c, fmt.Errorf("REGISTRY_CONTRACT and ESCROW_CONTRACT are required")
	}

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

	// How long to keep retrying the initial database connection on boot before
	// giving up. A host that provisions the database alongside the service can
	// start the service first, so a brief retry rides out the gap instead of
	// crash-looping. 0 fails fast on the first attempt.
	dbWait, err := strconv.Atoi(getenv("DB_CONNECT_MAX_WAIT_SECONDS", "60"))
	if err != nil || dbWait < 0 {
		return c, fmt.Errorf("DB_CONNECT_MAX_WAIT_SECONDS must be a non-negative integer (seconds)")
	}
	c.DBConnectMaxWaitSeconds = dbWait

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

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
