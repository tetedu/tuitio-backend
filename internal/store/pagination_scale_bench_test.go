package store

import (
	"context"
	"fmt"
	"io"
	"testing"

	embeddedpostgres "github.com/fergusstrange/embedded-postgres"
)

func BenchmarkCursorPaginationScale(b *testing.B) {
	dir := b.TempDir()
	cfg := embeddedpostgres.DefaultConfig().Version(embeddedpostgres.V17).
		RuntimePath(dir).DataPath(dir + "/data").
		Username("tuitio").Password("tuitio").Database("tuitio").
		Port(9893).Logger(io.Discard)
	pg := embeddedpostgres.NewDatabase(cfg)
	if err := pg.Start(); err != nil {
		b.Fatalf("start embedded postgres: %v", err)
	}
	b.Cleanup(func() { _ = pg.Stop() })

	ctx := context.Background()
	st, err := Connect(ctx, "postgres://tuitio:tuitio@localhost:9893/tuitio?sslmode=disable")
	if err != nil {
		b.Fatalf("connect: %v", err)
	}
	b.Cleanup(st.Close)

	for _, rows := range []int{1_000, 10_000, 100_000, 1_000_000} {
		b.Run(fmt.Sprintf("rows=%d", rows), func(b *testing.B) {
			_, err := st.pool.Exec(ctx, `TRUNCATE grants, institutions, activity`)
			if err != nil {
				b.Fatalf("truncate: %v", err)
			}
			_, err = st.pool.Exec(ctx, `
				INSERT INTO institutions (address, payout, name, country, status, registered_at)
				SELECT 'INST' || lpad(i::text, 7, '0'),
				       'INST' || lpad(i::text, 7, '0'),
				       'Institution ' || i, 'RW', 'verified', i
				FROM generate_series(1, $1) AS i`, rows)
			if err != nil {
				b.Fatalf("seed institutions: %v", err)
			}
			_, err = st.pool.Exec(ctx, `
				INSERT INTO grants (grant_id, sponsor, beneficiary, institution, token,
				                    term_amount, terms_total, next_term, status, created_at)
				SELECT i, 'SPONSOR' || lpad((i % 50)::text, 4, '0'), 'STUDENT',
				       'INST0000001', 'TOKEN', 1000, 4, 1,
				       CASE WHEN i % 5 = 0 THEN 'completed' ELSE 'active' END, i
				FROM generate_series(1, $1) AS i`, rows)
			if err != nil {
				b.Fatalf("seed grants: %v", err)
			}
			_, err = st.pool.Exec(ctx, `
				INSERT INTO activity (event_key, ledger, tx_hash, contract, event, payload, seen_at)
				SELECT md5(i::text), i, i::text, 'CONTRACT', 'test', '{}'::jsonb, to_timestamp(i)
				FROM generate_series(1, $1) AS i`, rows)
			if err != nil {
				b.Fatalf("seed activity: %v", err)
			}
			if _, err := st.pool.Exec(ctx, `ANALYZE`); err != nil {
				b.Fatalf("analyze seeded tables: %v", err)
			}

			b.Run("grants-by-sponsor", func(b *testing.B) {
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					if _, _, err := st.GrantsPage(ctx, "SPONSOR0007", "", "", "", 50); err != nil {
						b.Fatalf("grants page: %v", err)
					}
				}
			})
			b.Run("institutions", func(b *testing.B) {
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					if _, _, err := st.InstitutionsPage(ctx, "", 50); err != nil {
						b.Fatalf("institutions page: %v", err)
					}
				}
			})
			b.Run("activity", func(b *testing.B) {
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					if _, _, err := st.ActivityPage(ctx, "", 50); err != nil {
						b.Fatalf("activity page: %v", err)
					}
				}
			})
		})
	}
}
