package store

import (
	"context"
	"io"
	"testing"
	"time"

	embeddedpostgres "github.com/fergusstrange/embedded-postgres"
)

// newTestStore boots a throwaway Postgres, giving the store layer a real
// database to run against in tests.
//
// The Postgres version is pinned rather than left to DefaultConfig, which
// tracks the newest release embedded-postgres knows about. Tracking the newest
// release means a library upgrade silently moves every database-backed test
// onto a just-published binary, and if that artifact cannot be resolved the
// whole suite fails at once with "no version found matching <version>" —
// which is how main went red. CI also caches the downloaded archive, keyed on
// this version, so a pin here and the key in .github/workflows/ci.yml move
// together.
func newTestStore(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	cfg := embeddedpostgres.DefaultConfig().Version(embeddedpostgres.V17).
		RuntimePath(dir).
		DataPath(dir + "/data").
		Username("tuitio").Password("tuitio").Database("tuitio").
		Port(9876).
		Logger(io.Discard)
	pg := embeddedpostgres.NewDatabase(cfg)
	if err := pg.Start(); err != nil {
		t.Fatalf("start embedded postgres: %v", err)
	}
	t.Cleanup(func() { _ = pg.Stop() })

	st, err := Connect(context.Background(), "postgres://tuitio:tuitio@localhost:9876/tuitio?sslmode=disable")
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	return st
}

func applyFixture(t *testing.T, st *Store) {
	t.Helper()
	events := []Applied{
		{Event: "institution_registered", Ledger: 100, TxHash: "tx1", Contract: "registry", Decoded: UpsertInstitution{
			Address: "GSCHOOL", Payout: "GSCHOOL", Name: "Kigali Technical College", Country: "RW", Status: "pending", RegisteredAt: 1000,
		}},
		{Event: "institution_verified", Ledger: 101, TxHash: "tx2", Contract: "registry", Decoded: SetInstitutionStatus{Address: "GSCHOOL", Status: "verified"}},
		{Event: "grant_created", Ledger: 102, TxHash: "tx3", Contract: "escrow", Decoded: UpsertGrant{
			GrantID: 0, Sponsor: "GSPONSOR", Beneficiary: "GSTUDENT", Institution: "GSCHOOL",
			Token: "CTOKEN", TermAmount: 500000000, TermsTotal: 3, CreatedAt: 2000,
		}},
		{Event: "grant_created", Ledger: 103, TxHash: "tx4", Contract: "escrow", Decoded: UpsertGrant{
			GrantID: 1, Sponsor: "GSPONSOR", Beneficiary: "GSTUDENT", Institution: "GSCHOOL",
			Token: "CTOKEN", TermAmount: 500000000, TermsTotal: 2, CreatedAt: 2100,
		}},
		{Event: "term_attested", Ledger: 104, TxHash: "tx5", Contract: "escrow", Decoded: UpsertTerm{
			GrantID: 0, TermIndex: 0, Status: "attested", AttestedAt: 3000, ReleaseAfter: 3600,
		}},
		{Event: "term_attested", Ledger: 105, TxHash: "tx6", Contract: "escrow", Decoded: UpsertTerm{
			GrantID: 1, TermIndex: 0, Status: "attested", AttestedAt: 3100, ReleaseAfter: 3700,
		}},
		{Event: "term_disputed", Ledger: 106, TxHash: "tx7", Contract: "escrow", Decoded: UpsertTerm{
			GrantID: 1, TermIndex: 0, Status: "disputed",
		}},
		{Event: "dispute_resolved", Ledger: 107, TxHash: "tx8", Contract: "escrow", Decoded: Composite{Writes: []any{
			UpsertTerm{GrantID: 1, TermIndex: 0, Status: "released"},
			AdvanceTerm{GrantID: 1, NextTerm: 1, StatusIfDone: "completed"},
		}}},
	}
	if err := st.Apply(context.Background(), events, 107); err != nil {
		t.Fatalf("apply: %v", err)
	}
}

func findGrant(t *testing.T, st *Store, id int64) Grant {
	t.Helper()
	g, err := st.Grant(context.Background(), id)
	if err != nil {
		t.Fatalf("grant %d: %v", id, err)
	}
	return g
}

func TestImportGrantsRollsBackAsOneTransaction(t *testing.T) {
	st := newTestStore(t)
	err := st.ImportGrants(context.Background(), []Grant{
		{
			GrantID: 10, Sponsor: "GSPONSOR", Beneficiary: "GSTUDENT",
			Institution: "GSCHOOL", Token: "CTOKEN", TermAmount: 100,
			TermsTotal: 1, Status: "active", CreatedAt: 1000,
		},
		{
			GrantID: 11, Sponsor: "GSPONSOR", Beneficiary: "GSTUDENT",
			Institution: "GSCHOOL", Token: "CTOKEN", TermAmount: 100,
			TermsTotal: 1 << 31, Status: "active", CreatedAt: 1000,
		},
	})
	if err == nil {
		t.Fatal("ImportGrants succeeded with an out-of-range row")
	}
	if _, err := st.Grant(context.Background(), 10); err == nil {
		t.Fatal("first grant persisted after the second grant failed")
	}
}

func TestConnectWithPoolConfig(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	cfg := embeddedpostgres.DefaultConfig().Version(embeddedpostgres.V17).
		RuntimePath(dir).
		DataPath(dir + "/data").
		Username("tuitio").Password("tuitio").Database("tuitio").
		Port(9883).
		Logger(io.Discard)
	pg := embeddedpostgres.NewDatabase(cfg)
	if err := pg.Start(); err != nil {
		t.Fatalf("start embedded postgres: %v", err)
	}
	t.Cleanup(func() { _ = pg.Stop() })

	st, err := Connect(context.Background(), "postgres://tuitio:tuitio@localhost:9883/tuitio?sslmode=disable", PoolConfig{
		MaxConns:            2,
		MinIdleConns:        1,
		MaxConnLifetimeSecs: 60,
		MaxConnIdleTimeSecs: 120,
	})
	if err != nil {
		t.Fatalf("connect with pool config: %v", err)
	}
	defer st.Close()

	// Verify the store works.
	_, err = st.Cursor(context.Background())
	if err != nil {
		t.Fatalf("cursor after pool-config connect: %v", err)
	}
	if got := st.PoolStats().Primary.MaxConns; got != 2 {
		t.Errorf("pool max connections = %d, want 2", got)
	}
}

func TestReadReplicaRoutingAndPrimaryFallback(t *testing.T) {
	st := newTestStore(t)
	defer st.Close()

	const dbURL = "postgres://tuitio:tuitio@localhost:9876/tuitio?sslmode=disable"
	st.Close()
	var err error
	st, err = ConnectWithReadReplica(context.Background(), dbURL, dbURL)
	if err != nil {
		t.Fatalf("connect with read replica: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	institution := Institution{
		Address: "GREADREPLICA", Payout: "GREADREPLICA", Name: "Replica test",
		Country: "RW", Status: "verified", RegisteredAt: 1,
	}
	if err := st.ReconcileInstitution(ctx, institution); err != nil {
		t.Fatalf("write institution: %v", err)
	}
	if _, err := st.Institution(ctx, institution.Address); err != nil {
		t.Fatalf("read from replica: %v", err)
	}
	if got := st.readPool.Stat().AcquireCount(); got == 0 {
		t.Fatal("read query did not acquire a connection from the replica pool")
	}

	st.readPool.Close()
	st.readPool, err = newPool(ctx, "postgres://tuitio:tuitio@localhost:1/tuitio?sslmode=disable&connect_timeout=1")
	if err != nil {
		t.Fatalf("create unavailable replica pool: %v", err)
	}
	fallbackCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	got, err := st.Institution(fallbackCtx, institution.Address)
	if err != nil {
		t.Fatalf("fall back to primary: %v", err)
	}
	if got.Name != institution.Name {
		t.Errorf("fallback read name = %q, want %q", got.Name, institution.Name)
	}
}

func TestApplyBuildsReadModel(t *testing.T) {
	st := newTestStore(t)
	applyFixture(t, st)
	ctx := context.Background()

	insts, err := st.Institutions(ctx)
	if err != nil || len(insts) != 1 {
		t.Fatalf("institutions: %v %v", insts, err)
	}
	if insts[0].Status != "verified" {
		t.Errorf("institution status = %q", insts[0].Status)
	}

	grants, err := st.Grants(ctx, "", "", "")
	if err != nil || len(grants) != 2 {
		t.Fatalf("grants: %v %v", grants, err)
	}
	g1 := findGrant(t, st, 1)
	if g1.NextTerm != 1 {
		t.Errorf("grant 1 next_term = %d, want 1", g1.NextTerm)
	}
	if g1.LockedAmount != 500000000 {
		t.Errorf("grant 1 locked = %d, want 500000000", g1.LockedAmount)
	}

	terms, err := st.Terms(ctx, 1)
	if err != nil {
		t.Fatalf("terms: %v", err)
	}
	if len(terms) != 2 {
		t.Fatalf("grant 1 terms = %d, want 2", len(terms))
	}
	if terms[0].Status != "released" || terms[1].Status != "pending" {
		t.Errorf("term statuses = %q, %q", terms[0].Status, terms[1].Status)
	}

	stats, err := st.Stats(ctx)
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if stats.TermsReleased != 1 || stats.InstitutionsLive != 1 {
		t.Errorf("stats = %+v", stats)
	}

	cursor, err := st.Cursor(ctx)
	if err != nil || cursor != 107 {
		t.Errorf("cursor = %d err=%v, want 107", cursor, err)
	}
}

func TestApplyIsIdempotentOnReplay(t *testing.T) {
	st := newTestStore(t)
	applyFixture(t, st)
	// Replay the whole batch, as would happen after a crash mid-apply.
	applyFixture(t, st)
	ctx := context.Background()

	grants, err := st.Grants(ctx, "", "", "")
	if err != nil {
		t.Fatalf("grants: %v", err)
	}
	if len(grants) != 2 {
		t.Fatalf("replay duplicated grants: %d", len(grants))
	}
	if g := findGrant(t, st, 1); g.NextTerm != 1 {
		t.Errorf("replay advanced next_term twice: %d", g.NextTerm)
	}
	terms, err := st.Terms(ctx, 1)
	if err != nil || len(terms) != 2 {
		t.Fatalf("replay duplicated terms: %v", err)
	}
}

func TestApplyBatchesWritesWithoutChangingEventOrder(t *testing.T) {
	st := newTestStore(t)
	st.writeBatchSize = 10
	ctx := context.Background()
	events := []Applied{
		// grants.institution is a foreign key, so the school these grants name
		// has to be registered before them. That ordering is the chain's as
		// well: a grant cannot be created for an unverified institution.
		{Event: "institution_registered", Ledger: 1, Decoded: UpsertInstitution{
			Address: "I", Payout: "I-PAYOUT", Name: "Batched College", Country: "RW",
			Status: "verified", RegisteredAt: 1,
		}},
		{Event: "grant_created", Ledger: 1, Decoded: UpsertGrant{
			GrantID: 1, Sponsor: "S", Beneficiary: "B", Institution: "I", Token: "T",
			TermAmount: 10, TermsTotal: 2,
		}},
		{Event: "grant_created", Ledger: 2, Decoded: UpsertGrant{
			GrantID: 2, Sponsor: "S", Beneficiary: "B", Institution: "I", Token: "T",
			TermAmount: 10, TermsTotal: 2,
		}},
		{Event: "term_attested", Ledger: 3, Decoded: UpsertTerm{
			GrantID: 1, TermIndex: 0, Status: "attested", AttestedAt: 20, ReleaseAfter: 30,
		}},
		{Event: "term_disputed", Ledger: 4, Decoded: UpsertTerm{
			GrantID: 1, TermIndex: 0, Status: "disputed",
		}},
		{Event: "term_attested", Ledger: 5, Decoded: UpsertTerm{
			GrantID: 2, TermIndex: 0, Status: "attested", AttestedAt: 40, ReleaseAfter: 50,
		}},
	}
	if err := st.Apply(ctx, events, 5); err != nil {
		t.Fatalf("apply batched events: %v", err)
	}
	terms, err := st.Terms(ctx, 1)
	if err != nil {
		t.Fatalf("terms: %v", err)
	}
	if len(terms) != 2 || terms[0].Status != "disputed" || terms[0].AttestedAt != 20 || terms[0].ReleaseAfter != 30 {
		t.Fatalf("term after ordered batched writes = %+v", terms)
	}
}

func TestRecordActivitiesUsesIdempotentBatchWrites(t *testing.T) {
	st := newTestStore(t)
	st.writeBatchSize = 2
	ctx := context.Background()
	event := ActivityInput{
		Ledger: 1, TxHash: "tx1", Contract: "contract", Event: "event",
		Payload: map[string]string{"value": "same"}, EventXDR: "xdr",
	}
	if err := st.RecordActivities(ctx, []ActivityInput{event, event, {
		Ledger: 2, TxHash: "tx2", Contract: "contract", Event: "event",
		Payload: map[string]string{"value": "other"},
	}}); err != nil {
		t.Fatalf("record activities: %v", err)
	}
	var count int
	if err := st.pool.QueryRow(ctx, `SELECT count(*) FROM activity`).Scan(&count); err != nil {
		t.Fatalf("count activity: %v", err)
	}
	if count != 2 {
		t.Fatalf("activity rows = %d, want 2", count)
	}
}

func TestIndexUsageProtectsConstraintIndexes(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	if _, err := st.pool.Exec(ctx, `
		CREATE TABLE index_usage_test (id INT PRIMARY KEY, value INT);
		CREATE INDEX index_usage_test_value_idx ON index_usage_test (value);
	`); err != nil {
		t.Fatalf("create test indexes: %v", err)
	}
	usage, err := st.IndexUsage(ctx)
	if err != nil {
		t.Fatalf("index usage: %v", err)
	}
	foundCandidate, foundPrimary := false, false
	for _, index := range usage {
		switch index.Index {
		case "index_usage_test_value_idx":
			foundCandidate = index.DropCandidate && index.Scans == 0
		case "index_usage_test_pkey":
			foundPrimary = !index.DropCandidate
		}
	}
	if !foundCandidate || !foundPrimary {
		t.Fatalf("candidate=%t primary-protected=%t; indexes=%+v", foundCandidate, foundPrimary, usage)
	}
}

func TestGrantFilters(t *testing.T) {
	st := newTestStore(t)
	applyFixture(t, st)
	ctx := context.Background()

	bySponsor, err := st.Grants(ctx, "GSPONSOR", "", "")
	if err != nil || len(bySponsor) != 2 {
		t.Fatalf("sponsor filter: %v %v", bySponsor, err)
	}
	byWrong, err := st.Grants(ctx, "GNOBODY", "", "")
	if err != nil || len(byWrong) != 0 {
		t.Fatalf("unknown sponsor should be empty: %v %v", byWrong, err)
	}
	_, err = st.Grant(ctx, 99)
	if err == nil {
		t.Fatal("missing grant should error")
	}
}

func TestDueTerms(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	events := []Applied{
		// One verified school and one suspended school.
		{Event: "institution_registered", Ledger: 1, TxHash: "i1", Contract: "registry", Decoded: UpsertInstitution{
			Address: "GOOD", Payout: "GOOD", Name: "Good College", Country: "RW", Status: "verified", RegisteredAt: 10,
		}},
		{Event: "institution_registered", Ledger: 2, TxHash: "i2", Contract: "registry", Decoded: UpsertInstitution{
			Address: "BAD", Payout: "BAD", Name: "Bad College", Country: "NG", Status: "suspended", RegisteredAt: 20,
		}},
		// grant 0: current term attested, window closes at 1000 -> due once now>=1000.
		{Event: "grant_created", Ledger: 3, TxHash: "g0", Contract: "escrow", Decoded: UpsertGrant{
			GrantID: 0, Sponsor: "GSP", Beneficiary: "GST", Institution: "GOOD", Token: "CTOKEN", TermAmount: 500000000, TermsTotal: 3, CreatedAt: 100,
		}},
		{Event: "term_attested", Ledger: 4, TxHash: "t0", Contract: "escrow", Decoded: UpsertTerm{
			GrantID: 0, TermIndex: 0, Status: "attested", AttestedAt: 200, ReleaseAfter: 1000,
		}},
		// grant 1: attested but still inside its window (closes at 5000).
		{Event: "grant_created", Ledger: 5, TxHash: "g1", Contract: "escrow", Decoded: UpsertGrant{
			GrantID: 1, Sponsor: "GSP", Beneficiary: "GST", Institution: "GOOD", Token: "CTOKEN", TermAmount: 500000000, TermsTotal: 2, CreatedAt: 110,
		}},
		{Event: "term_attested", Ledger: 6, TxHash: "t1", Contract: "escrow", Decoded: UpsertTerm{
			GrantID: 1, TermIndex: 0, Status: "attested", AttestedAt: 210, ReleaseAfter: 5000,
		}},
		// grant 2: past its window but the institution is suspended -> not settleable.
		{Event: "grant_created", Ledger: 7, TxHash: "g2", Contract: "escrow", Decoded: UpsertGrant{
			GrantID: 2, Sponsor: "GSP", Beneficiary: "GST", Institution: "BAD", Token: "CTOKEN", TermAmount: 500000000, TermsTotal: 2, CreatedAt: 120,
		}},
		{Event: "term_attested", Ledger: 8, TxHash: "t2", Contract: "escrow", Decoded: UpsertTerm{
			GrantID: 2, TermIndex: 0, Status: "attested", AttestedAt: 220, ReleaseAfter: 1000,
		}},
		// grant 3: current term never attested (still pending) -> not in the queue.
		{Event: "grant_created", Ledger: 9, TxHash: "g3", Contract: "escrow", Decoded: UpsertGrant{
			GrantID: 3, Sponsor: "GSP", Beneficiary: "GST", Institution: "GOOD", Token: "CTOKEN", TermAmount: 500000000, TermsTotal: 2, CreatedAt: 130,
		}},
	}
	if err := st.Apply(ctx, events, 9); err != nil {
		t.Fatalf("apply: %v", err)
	}

	// Before any window closes, the queue is empty.
	if due, err := st.DueTerms(ctx, 999, 50); err != nil || len(due) != 0 {
		t.Fatalf("as_of=999: len=%d err=%v, want 0", len(due), err)
	}

	// At 2000 only grant 0 is due: grant 1 is still inside its window, grant 2's
	// school is suspended, grant 3's current term is unattested.
	due, err := st.DueTerms(ctx, 2000, 50)
	if err != nil {
		t.Fatalf("as_of=2000: %v", err)
	}
	if len(due) != 1 {
		t.Fatalf("as_of=2000: len=%d, want 1 (%+v)", len(due), due)
	}
	if due[0].GrantID != 0 || due[0].TermIndex != 0 || due[0].ReleaseAfter != 1000 {
		t.Errorf("as_of=2000: got %+v", due[0])
	}
	if due[0].Institution != "GOOD" || due[0].TermAmount != 500000000 || due[0].Token != "CTOKEN" {
		t.Errorf("as_of=2000: payout fields wrong: %+v", due[0])
	}

	// At 6000 both verified grants are due, soonest-due first.
	due, err = st.DueTerms(ctx, 6000, 50)
	if err != nil {
		t.Fatalf("as_of=6000: %v", err)
	}
	if len(due) != 2 {
		t.Fatalf("as_of=6000: len=%d, want 2 (%+v)", len(due), due)
	}
	if due[0].GrantID != 0 || due[1].GrantID != 1 {
		t.Errorf("as_of=6000: order = [%d, %d], want [0, 1]", due[0].GrantID, due[1].GrantID)
	}
}

func TestIndexerStatusReportsProgressAndGaps(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	if err := st.RecordProgress(ctx, 4700000, 4700120); err != nil {
		t.Fatalf("record progress: %v", err)
	}

	status, err := st.IndexerStatus(ctx)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if status.CursorLedger != 4700000 || status.ChainTip != 4700120 {
		t.Errorf("cursor/tip = %d/%d", status.CursorLedger, status.ChainTip)
	}
	if status.LagLedgers != 120 {
		t.Errorf("lag = %d, want 120", status.LagLedgers)
	}
	if status.UpdatedAt == nil || status.StaleSeconds == nil {
		t.Error("freshness not recorded")
	}
	if status.LastGapAt != nil {
		t.Error("gap reported when none happened")
	}

	if _, err := st.RecordGap(ctx, 4000000, 4674323); err != nil {
		t.Fatalf("record gap: %v", err)
	}
	status, err = st.IndexerStatus(ctx)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if status.LastGapFrom == nil || *status.LastGapFrom != 4000000 {
		t.Errorf("gap from = %v", status.LastGapFrom)
	}
	if status.LastGapTo == nil || *status.LastGapTo != 4674323 {
		t.Errorf("gap to = %v", status.LastGapTo)
	}
	if status.LastGapAt == nil {
		t.Error("gap timestamp missing")
	}
}

// The chain tip must never move backwards, so a stale reading cannot make a
// healthy indexer look like it is lagging.
func TestRecordDeadLetterPersistsAndCounts(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	n, err := st.DeadLetterCount(ctx)
	if err != nil {
		t.Fatalf("dead letter count: %v", err)
	}
	if n != 0 {
		t.Fatalf("initial dead letter count = %d, want 0", n)
	}

	raw := map[string]any{"ledger": 200, "topic": []string{"AAAA"}}
	if err := st.RecordDeadLetter(ctx, 200, "tx-bad", "escrow", raw, "unmarshal: unexpected type"); err != nil {
		t.Fatalf("record dead letter: %v", err)
	}
	if err := st.RecordDeadLetter(ctx, 201, "tx-bad-2", "registry", raw, "unmarshal: unexpected type"); err != nil {
		t.Fatalf("record dead letter: %v", err)
	}

	n, err = st.DeadLetterCount(ctx)
	if err != nil {
		t.Fatalf("dead letter count: %v", err)
	}
	if n != 2 {
		t.Fatalf("dead letter count = %d, want 2", n)
	}
}

func TestRecordActivityPersistsEventXDR(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	closedAt := time.Date(2026, 12, 24, 3, 0, 0, 0, time.UTC)
	_, _, err := st.RecordActivity(ctx, 500, "evt-500", "txABC", "escrow", "term_attested", map[string]string{"k": "v"}, "AAAAAQ==", closedAt)
	if err != nil {
		t.Fatalf("record activity with xdr: %v", err)
	}
	acts, err := st.Activity(ctx, 10)
	if err != nil {
		t.Fatalf("activity: %v", err)
	}
	if len(acts) != 1 {
		t.Fatalf("expected 1 activity, got %d", len(acts))
	}
	if acts[0].EventXDR == nil || *acts[0].EventXDR != "AAAAAQ==" {
		t.Errorf("event_xdr = %v, want AAAAAQ==", acts[0].EventXDR)
	}
	if acts[0].EventID != "evt-500" || acts[0].LedgerClosedAt == nil || !acts[0].LedgerClosedAt.Equal(closedAt) {
		t.Errorf("activity event metadata = id:%q closed_at:%v", acts[0].EventID, acts[0].LedgerClosedAt)
	}

	// Without XDR the column is null.
	_, _, err = st.RecordActivity(ctx, 501, "evt-501", "txDEF", "escrow", "grant_created", map[string]string{"x": "y"}, "", time.Time{})
	if err != nil {
		t.Fatalf("record activity without xdr: %v", err)
	}
	acts, err = st.Activity(ctx, 10)
	if err != nil {
		t.Fatalf("activity: %v", err)
	}
	for _, a := range acts {
		if a.Ledger == 501 && a.EventXDR != nil {
			t.Errorf("expected nil event_xdr for ledger 501, got %q", *a.EventXDR)
		}
	}
}

// RecordActivityEvent returns a monotonic id for each new row, reports
// duplicates as inserted=false with the original id, and ActivityAfter replays
// newer rows in id order with optional contract/event filters.
func TestRecordActivityEventIDsAndReplay(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	id1, inserted, err := st.RecordActivityEvent(ctx, 100, "tx1", "registry", "institution_registered", map[string]string{"a": "1"}, "")
	if err != nil || !inserted {
		t.Fatalf("first insert: id=%d inserted=%v err=%v", id1, inserted, err)
	}
	id2, inserted, err := st.RecordActivityEvent(ctx, 101, "tx2", "escrow", "term_attested", map[string]string{"b": "2"}, "")
	if err != nil || !inserted {
		t.Fatalf("second insert: id=%d inserted=%v err=%v", id2, inserted, err)
	}
	if id2 <= id1 {
		t.Fatalf("ids not monotonic: first=%d second=%d", id1, id2)
	}

	dupID, inserted, err := st.RecordActivityEvent(ctx, 100, "tx1", "registry", "institution_registered", map[string]string{"a": "1"}, "")
	if err != nil {
		t.Fatalf("duplicate insert: %v", err)
	}
	if inserted || dupID != id1 {
		t.Fatalf("duplicate: id=%d inserted=%v, want id=%d inserted=false", dupID, inserted, id1)
	}

	all, err := st.ActivityAfter(ctx, id1, "", "", 500)
	if err != nil {
		t.Fatalf("ActivityAfter all: %v", err)
	}
	if len(all) != 1 || all[0].ID != id2 {
		t.Fatalf("ActivityAfter all = %+v, want only id %d", all, id2)
	}

	filtered, err := st.ActivityAfter(ctx, 0, "registry", "institution_registered", 500)
	if err != nil {
		t.Fatalf("ActivityAfter filtered: %v", err)
	}
	if len(filtered) != 1 || filtered[0].ID != id1 {
		t.Fatalf("ActivityAfter filtered = %+v, want only id %d", filtered, id1)
	}
}

func TestChainTipNeverRegresses(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	if err := st.RecordProgress(ctx, 100, 4700120); err != nil {
		t.Fatal(err)
	}

	if err := st.RecordProgress(ctx, 200, 4600000); err != nil {
		t.Fatal(err)
	}
	status, _ := st.IndexerStatus(ctx)
	if status.ChainTip != 4700120 {
		t.Errorf("chain tip regressed to %d", status.ChainTip)
	}
}

func TestInvalidateStatsCacheAfterWrite(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	first, err := st.CachedStats(ctx, time.Hour)
	if err != nil {
		t.Fatalf("initial stats: %v", err)
	}
	if err := st.ReconcileInstitution(ctx, Institution{
		Address: "GCACHEINVALIDATE", Payout: "GCACHEINVALIDATE",
		Name: "Cache invalidation", Country: "RW", Status: "verified",
	}); err != nil {
		t.Fatalf("write institution: %v", err)
	}
	stale, err := st.CachedStats(ctx, time.Hour)
	if err != nil {
		t.Fatalf("cached stats: %v", err)
	}
	if stale != first {
		t.Fatalf("stats changed before invalidation: before=%+v after=%+v", first, stale)
	}

	st.InvalidateStatsCache()
	fresh, err := st.CachedStats(ctx, time.Hour)
	if err != nil {
		t.Fatalf("refreshed stats: %v", err)
	}
	if fresh.InstitutionsTotal != first.InstitutionsTotal+1 {
		t.Errorf("institutions total = %d, want %d", fresh.InstitutionsTotal, first.InstitutionsTotal+1)
	}
}
