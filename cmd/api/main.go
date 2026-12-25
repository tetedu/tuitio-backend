// Command api runs the Tuitio indexer and REST API in one process.
package main

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/tetedu/tuitio-backend/internal/activity"
	"github.com/tetedu/tuitio-backend/internal/api"
	"github.com/tetedu/tuitio-backend/internal/chain"
	"github.com/tetedu/tuitio-backend/internal/config"
	"github.com/tetedu/tuitio-backend/internal/indexer"
	"github.com/tetedu/tuitio-backend/internal/log"
	"github.com/tetedu/tuitio-backend/internal/metrics"
	"github.com/tetedu/tuitio-backend/internal/notify"
	"github.com/tetedu/tuitio-backend/internal/reconcile"
	"github.com/tetedu/tuitio-backend/internal/rpc"
	"github.com/tetedu/tuitio-backend/internal/store"
	"github.com/tetedu/tuitio-backend/internal/webhook"
)

func main() {
	log.SetDefault(log.New(os.Getenv("LOG_FORMAT")))

	cfg, err := config.Load()
	if err != nil {
		slog.Default().Error("config load failed", "error", err)
		os.Exit(1)
	}
	log.LogConfig(context.Background(), cfg)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	st, err := store.ConnectWithRetry(ctx, cfg.DatabaseURL,
		time.Duration(cfg.DBConnectMaxWaitSeconds)*time.Second,
		store.PoolConfig{
			MaxConns:            cfg.DBMaxConns,
			MaxConnLifetimeSecs: cfg.DBMaxConnLifetimeSeconds,
		})
	if err != nil {
		slog.Default().Error("store connect failed", "error", err)
		os.Exit(1)
	}
	defer st.Close()
	go monitorDatabasePool(ctx, st)

	client := rpc.New(cfg.RpcURL)
	ix := indexer.New(client, st,
		[]string{cfg.RegistryContract, cfg.EscrowContract},
		time.Duration(cfg.PollSeconds)*time.Second,
		cfg.StartLedger,
	)

	// Live-activity broker: the indexer publishes each recorded activity and the
	// SSE endpoint streams it. Buffer 256 events per subscriber so a brief
	// client stall never backs up the indexer.
	broker := activity.NewBroker(256)
	ix.SetBroker(broker)
	// Webhook dispatcher: queues signed deliveries for grant state changes and
	// retries failures with exponential backoff.
	webhooks := webhook.New(st, webhook.Options{
		MaxAttempts: cfg.WebhookMaxAttempts,
		BaseBackoff: time.Duration(cfg.WebhookBaseBackoffSecs) * time.Second,
		Poll:        time.Duration(cfg.WebhookPollSeconds) * time.Second,
	})
	ix.SetWebhookService(webhooks)
	// Simulation needs an existing account to name as the transaction source;
	// it neither signs nor submits, so any funded address works.
	reconcileSource := os.Getenv("RECONCILE_SOURCE")
	if reconcileSource == "" {
		reconcileSource = "GCPYAUYJNA3FQDJBEKCVHAD5TQYLNIZVNQHVVB4ZLK76B4K3EQPLBLEH"
	}
	reader := chain.NewReader(cfg.RpcURL, reconcileSource)
	esc := chain.NewEscrow(reader, cfg.EscrowContract)
	reg := chain.NewRegistry(reader, cfg.RegistryContract)

	// Run a reconciliation pass automatically when the indexer detects a skipped
	// history gap, and (optionally) on a periodic safety-net cadence. Passes
	// never overlap: concurrent triggers are coalesced.
	var repo reconcile.Repo = st
	super := reconcile.NewSupervisor(
		func(ctx context.Context) (reconcile.Report, error) {
			return reconcile.Run(ctx, esc, reg, repo)
		},
		func(ctx context.Context, repaired int) error {
			return st.RecordReconcile(ctx, repaired)
		},
	)
	ix.SetGapHandler(func(ctx context.Context) { super.Trigger(ctx) })
	if cfg.IndexerEnabled {
		super.StartPeriodic(ctx, time.Duration(cfg.ReconcileIntervalSeconds)*time.Second)
	} else {
		slog.Default().Info("indexer disabled")
	}

	// Reload log level on SIGHUP so production can be made verbose without a
	// redeploy: `kill -HUP <pid>` or update LOG_LEVEL and signal.
	go func() {
		sighup := make(chan os.Signal, 1)
		signal.Notify(sighup, syscall.SIGHUP)
		for range sighup {
			lvl := log.ParseLevel(os.Getenv("LOG_LEVEL"))
			log.SetLevel(lvl)
			slog.Default().Info("log level reloaded", "level", lvl.String())
		}
	}()

	if cfg.IndexerEnabled {
		go ix.Run(ctx)
	}
	go webhooks.Run(ctx)

	// Deliver queued subscription notifications to webhook subscribers. SSE
	// notifications are delivered by GET /api/subscriptions/stream.
	go notify.NewDispatcher(st).Run(ctx)

	apiServer := api.New(st).
		SetActivityBroker(broker).
		WithReadinessMaxStale(time.Duration(cfg.ReadinessMaxStaleSeconds) * time.Second)
	if cfg.AuthEnabled {
		apiServer = apiServer.WithAuth(api.AuthConfig{
			JWKSURL:  cfg.AuthJWKSURL,
			Issuer:   cfg.AuthIssuer,
			Audience: cfg.AuthAudience,
			APIKeys:  st,
		})
	} else {
		apiServer = apiServer.WithoutAuth()
	}
	slog.Default().Info("api authentication", "mode", cfg.AuthMode())

	srv := &http.Server{
		Addr:              net.JoinHostPort(cfg.Host, cfg.Port),
		Handler:           api.NewHandler(apiServer.SetGrantStateReader(esc), cfg.AllowedOrigins, cfg.CacheMaxAge),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	// Dropping SSE clients here (rather than waiting for the shutdown timeout
	// to kill their connections) lets them see a clean stream end.
	srv.RegisterOnShutdown(broker.Close)

	go func() {
		slog.Default().Info("api listening", "port", cfg.Port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Default().Error("api listen failed", "error", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Default().Error("api shutdown", "error", err)
	}
	os.Exit(0)
}

func monitorDatabasePool(ctx context.Context, st *store.Store) {
	record := func() {
		acquired, maximum := st.ConnectionPoolStats()
		metrics.RecordDatabasePoolStats(acquired, maximum)
	}
	record()

	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			record()
		}
	}
}
