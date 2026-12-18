// Command migrate applies the database schema and exits. The API applies the
// same idempotent schema on boot, so this is only needed to prepare or upgrade
// a database without starting the service:
//
//	DATABASE_URL=... go run ./cmd/migrate
package main

import (
	"context"
	"log/slog"
	"os"
	"time"

	"github.com/tetedu/tuitio-backend/internal/log"
	"github.com/tetedu/tuitio-backend/internal/store"
)

func main() {
	log.SetDefault(log.New(os.Getenv("LOG_FORMAT")))

	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		slog.Default().Error("DATABASE_URL is required")
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	// Connect runs the migrations before it returns.
	st, err := store.Connect(ctx, databaseURL)
	if err != nil {
		slog.Default().Error("migrate failed", "error", err)
		os.Exit(1)
	}
	st.Close()
	slog.Default().Info("schema up to date")
}
