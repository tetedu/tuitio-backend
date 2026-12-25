package store

import (
	"context"
	"fmt"
	"io"
	"testing"

	embeddedpostgres "github.com/fergusstrange/embedded-postgres"
)

func BenchmarkPoolUnderLoad(b *testing.B) {
	dir := b.TempDir()
	cfg := embeddedpostgres.DefaultConfig().Version(embeddedpostgres.V17).
		RuntimePath(dir).DataPath(dir + "/data").
		Username("tuitio").Password("tuitio").Database("tuitio").
		Port(9892).Logger(io.Discard)
	pg := embeddedpostgres.NewDatabase(cfg)
	if err := pg.Start(); err != nil {
		b.Fatalf("start embedded postgres: %v", err)
	}
	b.Cleanup(func() { _ = pg.Stop() })

	const dbURL = "postgres://tuitio:tuitio@localhost:9892/tuitio?sslmode=disable"
	for _, maxConns := range []int32{1, 2, 4, 8} {
		for _, minIdle := range []int32{0, 1} {
			if minIdle > maxConns {
				continue
			}
			name := fmt.Sprintf("max=%d,min_idle=%d", maxConns, minIdle)
			b.Run(name, func(b *testing.B) {
				st, err := Connect(context.Background(), dbURL, PoolConfig{
					MaxConns: maxConns, MinIdleConns: minIdle,
					MaxConnLifetimeSecs: 3600, MaxConnIdleTimeSecs: 60,
				})
				if err != nil {
					b.Fatalf("connect: %v", err)
				}
				b.Cleanup(st.Close)
				var warmup int
				if err := st.pool.QueryRow(context.Background(), `SELECT 1`).Scan(&warmup); err != nil {
					b.Fatalf("warm pool: %v", err)
				}

				b.SetParallelism(4)
				b.ResetTimer()
				b.RunParallel(func(pb *testing.PB) {
					for pb.Next() {
						var result int
						if err := st.pool.QueryRow(context.Background(), `SELECT 1 FROM pg_sleep(0.001)`).Scan(&result); err != nil {
							b.Errorf("query: %v", err)
							return
						}
					}
				})
				b.StopTimer()
				stats := st.PoolStats().Primary
				b.ReportMetric(float64(stats.AcquireDuration.Nanoseconds())/float64(b.N), "acquire-ns/op")
				b.ReportMetric(float64(stats.EmptyAcquireCount), "pool-empty-acquires")
			})
		}
	}
}
