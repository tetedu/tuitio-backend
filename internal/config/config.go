// Package config loads service configuration from the environment.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	DatabaseURL              string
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
	ReadinessMaxStaleSeconds int // how stale the indexer may be and still report ready
	DBConnectMaxWaitSeconds  int // how long to retry the initial DB connection on boot
	DBMaxConns               int32
	DBMaxConnLifetimeSeconds int
	WebhookMaxAttempts       int
	WebhookBaseBackoffSecs   int
	WebhookPollSeconds       int
	AuthEnabled              bool   // require credentials on /api/*
	AuthJWKSURL              string // RS256 JWKS endpoint; empty disables JWT
	AuthIssuer               string // optional expected iss claim
	AuthAudience             string // optional expected aud claim
}

// Load reads configuration and fails fast on anything missing or malformed.
func Load() (Config, error) {
	c := Config{
		DatabaseURL:      os.Getenv("DATABASE_URL"),
		RpcURL:           os.Getenv("SOROBAN_RPC_URL"),
		RegistryContract: os.Getenv("REGISTRY_CONTRACT"),
		EscrowContract:   os.Getenv("ESCROW_CONTRACT"),
		IndexerEnabled:   true,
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

	dbMaxLife, err := strconv.Atoi(getenv("DB_MAX_CONN_LIFETIME_SECONDS", "3600"))
	if err != nil || dbMaxLife < 0 {
		return c, fmt.Errorf("DB_MAX_CONN_LIFETIME_SECONDS must be a non-negative integer")
	}
	c.DBMaxConnLifetimeSeconds = dbMaxLife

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
	c.AuthJWKSURL = strings.TrimSpace(os.Getenv("AUTH_JWKS_URL"))
	c.AuthIssuer = strings.TrimSpace(os.Getenv("AUTH_ISSUER"))
	c.AuthAudience = strings.TrimSpace(os.Getenv("AUTH_AUDIENCE"))
	if c.AuthJWKSURL != "" && !strings.HasPrefix(c.AuthJWKSURL, "https://") && !strings.HasPrefix(c.AuthJWKSURL, "http://") {
		return c, fmt.Errorf("AUTH_JWKS_URL must be an http(s) URL")
	}
	return c, nil
}

// AuthMode describes how /api/* is protected, for the boot log.
func (c Config) AuthMode() string {
	if !c.AuthEnabled {
		return "disabled"
	}
	if c.AuthJWKSURL == "" {
		return "api-key only"
	}
	return "jwt+api-key"
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
