package store

import (
	"context"
	"fmt"
	"io"
	"testing"

	embeddedpostgres "github.com/fergusstrange/embedded-postgres"
)

// newBenchStore boots a throwaway Postgres for the benchmarks below, seeded
// with enough rows that an unindexed filter or sort actually shows up in the
// numbers (the covering indexes added alongside this file are sized for
// exactly this: GrantsPage filtering by sponsor/institution/status, and
// InstitutionsPage's keyset order).
func newBenchStore(b *testing.B, port uint32, grants, institutions int) *Store {
	b.Helper()
	dir := b.TempDir()
	cfg := embeddedpostgres.DefaultConfig().Version(embeddedpostgres.V17).
		RuntimePath(dir).DataPath(dir + "/data").
		Username("tuitio").Password("tuitio").Database("tuitio").
		Port(port).Logger(io.Discard)
	pg := embeddedpostgres.NewDatabase(cfg)
	if err := pg.Start(); err != nil {
		b.Fatalf("start embedded postgres: %v", err)
	}
	b.Cleanup(func() { _ = pg.Stop() })

	st, err := Connect(context.Background(), fmt.Sprintf("postgres://tuitio:tuitio@localhost:%d/tuitio?sslmode=disable", port))
	if err != nil {
		b.Fatalf("connect: %v", err)
	}
	b.Cleanup(st.Close)

	ctx := context.Background()
	for i := 0; i < institutions; i++ {
		addr := fmt.Sprintf("INST%06d", i)
		if err := st.ReconcileInstitution(ctx, Institution{
			Address: addr, Payout: addr, Name: addr, Country: "RW",
			Status: "verified", RegisteredAt: int64(1000 + i),
		}); err != nil {
			b.Fatalf("seed institution %d: %v", i, err)
		}
	}
	for i := 0; i < grants; i++ {
		inst := fmt.Sprintf("INST%06d", i%max(institutions, 1))
		status := "active"
		if i%5 == 0 {
			status = "completed"
		}
		if err := st.ReconcileGrant(ctx, Grant{
			GrantID: int64(i), Sponsor: fmt.Sprintf("SPONSOR%04d", i%50),
			Beneficiary: "STUDENT", Institution: inst, Token: "CTOKEN",
			TermAmount: 1000, TermsTotal: 4, NextTerm: 1, Status: status,
			CreatedAt: int64(2000 + i),
		}); err != nil {
			b.Fatalf("seed grant %d: %v", i, err)
		}
	}
	return st
}

// BenchmarkGrantsPageFilteredBySponsor exercises the hot list query behind
// GET /api/grants?sponsor=..., the target of issue #78's covering index on
// (sponsor, grant_id DESC).
func BenchmarkGrantsPageFilteredBySponsor(b *testing.B) {
	st := newBenchStore(b, 9888, 5000, 100)
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := st.GrantsPage(ctx, "SPONSOR0007", "", "", "", 50); err != nil {
			b.Fatalf("grants page: %v", err)
		}
	}
}

// BenchmarkGrantsPageFilteredByStatus exercises the (status, grant_id DESC)
// covering index.
func BenchmarkGrantsPageFilteredByStatus(b *testing.B) {
	st := newBenchStore(b, 9889, 5000, 100)
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := st.GrantsPage(ctx, "", "", "active", "", 50); err != nil {
			b.Fatalf("grants page: %v", err)
		}
	}
}

// BenchmarkInstitutionsPage exercises the keyset pagination query the
// (registered_at DESC, address DESC) index serves.
func BenchmarkInstitutionsPage(b *testing.B) {
	st := newBenchStore(b, 9890, 0, 5000)
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := st.InstitutionsPage(ctx, "", 50); err != nil {
			b.Fatalf("institutions page: %v", err)
		}
	}
}

// BenchmarkStats exercises the full-table-scan aggregate behind GET
// /api/stats, the target of issue #76's cache.
func BenchmarkStats(b *testing.B) {
	st := newBenchStore(b, 9891, 5000, 100)
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := st.Stats(ctx); err != nil {
			b.Fatalf("stats: %v", err)
		}
	}
}
