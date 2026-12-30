package config

import (
	"strings"
	"testing"
	"time"
)

func TestLoadAPICacheSettings(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://localhost/tuitio")
	t.Setenv("SOROBAN_RPC_URL", "https://rpc.example")
	t.Setenv("REGISTRY_CONTRACT", "registry")
	t.Setenv("ESCROW_CONTRACT", "escrow")
	t.Setenv("API_CACHE_TTL", "3s")
	t.Setenv("API_CACHE_ROUTE_TTLS", "/api/grants*=5s,/api/stats=0s")
	t.Setenv("DB_MAX_CONNS", "4")
	t.Setenv("DB_MIN_IDLE_CONNS", "1")
	t.Setenv("DB_MAX_CONN_IDLE_TIME_SECONDS", "90")
	t.Setenv("DB_READY_MIN_AVAILABLE_CONNS", "2")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.APICacheTTL != 3*time.Second {
		t.Errorf("API cache TTL = %s, want 3s", cfg.APICacheTTL)
	}
	if cfg.APICacheRouteTTLs["/api/grants*"] != 5*time.Second {
		t.Errorf("grant route TTL = %s, want 5s", cfg.APICacheRouteTTLs["/api/grants*"])
	}
	if cfg.APICacheRouteTTLs["/api/stats"] != 0 {
		t.Errorf("stats route TTL = %s, want 0", cfg.APICacheRouteTTLs["/api/stats"])
	}
	if cfg.DBMinIdleConns != 1 || cfg.DBMaxConnIdleTimeSeconds != 90 || cfg.DBReadyMinAvailableConns != 2 {
		t.Errorf("DB pool settings = min-idle %d, idle-time %d, ready-min %d",
			cfg.DBMinIdleConns, cfg.DBMaxConnIdleTimeSeconds, cfg.DBReadyMinAvailableConns)
	}
}

func TestParseCacheRouteTTLsRejectsInvalidEntries(t *testing.T) {
	for _, raw := range []string{
		"/healthz=5s",
		"/api/grants?status=active=5s",
		"/api/gr*ants=5s",
		"/api/stats=forever",
		"/api/stats=-1s",
		"/api/stats",
	} {
		if _, err := parseCacheRouteTTLs(raw); err == nil {
			t.Errorf("parseCacheRouteTTLs(%q) succeeded, want error", raw)
		}
	}
}

func TestParseAdminTokens(t *testing.T) {
	a, b := strings.Repeat("a", minAdminTokenLen), strings.Repeat("b", minAdminTokenLen)

	got, err := parseAdminTokens("alice:" + a + ", bob:" + b + ",")
	if err != nil {
		t.Fatalf("valid tokens: %v", err)
	}
	if len(got) != 2 || got["alice"] != a || got["bob"] != b {
		t.Errorf("parsed %v", got)
	}
	if got, err := parseAdminTokens(""); err != nil || len(got) != 0 {
		t.Errorf("empty = %v, %v; want no identities and no error", got, err)
	}

	for name, raw := range map[string]string{
		"no name":            a,
		"empty name":         ":" + a,
		"short token":        "alice:hunter2",
		"duplicate identity": "alice:" + a + ",alice:" + b,
		"shared token":       "alice:" + a + ",bob:" + a,
	} {
		_, err := parseAdminTokens(raw)
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		if strings.Contains(err.Error(), a) || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: error leaks the token: %v", name, err)
		}
	}
}

func setRequiredEnv(t *testing.T) {
	t.Helper()
	t.Setenv("DATABASE_URL", "postgres://user:pass@localhost:5432/tuitio?sslmode=disable")
	t.Setenv("SOROBAN_RPC_URL", "https://soroban-testnet.stellar.org")
	t.Setenv("REGISTRY_CONTRACT", "C1")
	t.Setenv("ESCROW_CONTRACT", "C2")
}

func TestAuthIsEnabledByDefault(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("AUTH_ENABLED", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.AuthEnabled {
		t.Error("AuthEnabled = false, want true when AUTH_ENABLED is unset")
	}
	if cfg.AuthRequireReads {
		t.Error("AuthRequireReads = true, want false when AUTH_REQUIRE_READS is unset")
	}
	if cfg.AuthMode() != "api-key only, public reads" {
		t.Errorf("AuthMode = %q, want %q", cfg.AuthMode(), "api-key only, public reads")
	}

	t.Setenv("AUTH_REQUIRE_READS", "true")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.AuthMode() != "api-key only" {
		t.Errorf("AuthMode = %q, want %q with AUTH_REQUIRE_READS=true", cfg.AuthMode(), "api-key only")
	}
}

func TestAuthCanBeDisabledExplicitly(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("AUTH_ENABLED", "false")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.AuthEnabled {
		t.Error("AuthEnabled = true, want false when AUTH_ENABLED=false")
	}
	if cfg.AuthMode() != "disabled" {
		t.Errorf("AuthMode = %q, want %q", cfg.AuthMode(), "disabled")
	}
}

func TestLoadIndexerEnabled(t *testing.T) {
	for key, value := range map[string]string{
		"DATABASE_URL":      "postgres://user:pass@localhost:5432/tuitio",
		"SOROBAN_RPC_URL":   "https://rpc.example",
		"REGISTRY_CONTRACT": "registry",
		"ESCROW_CONTRACT":   "escrow",
	} {
		t.Setenv(key, value)
	}

	tests := []struct {
		name    string
		value   string
		want    bool
		wantErr bool
	}{
		{name: "default enabled", want: true},
		{name: "disabled", value: "false", want: false},
		{name: "invalid value", value: "sometimes", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("INDEXER_ENABLED", tt.value)
			cfg, err := Load()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Load() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil && cfg.IndexerEnabled != tt.want {
				t.Errorf("IndexerEnabled = %v, want %v", cfg.IndexerEnabled, tt.want)
			}
		})
	}
}
