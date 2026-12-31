package store

import (
	"context"
	"testing"
	"time"
)

// indexedFixture is applyFixture plus the activity rows the indexer records
// beside each applied event, which is what identifies the contracts a legacy
// read model came from.
func indexedFixture(t *testing.T, st *Store) {
	t.Helper()
	applyFixture(t, st)
	for i, c := range []string{"registry", "escrow", "escrow"} {
		if _, _, err := st.RecordActivity(context.Background(), int64(100+i), "", "tx", c, "probe", map[string]int{"i": i}, "", time.Unix(0, 0)); err != nil {
			t.Fatalf("record activity: %v", err)
		}
	}
}

func TestContractSetIsCanonical(t *testing.T) {
	for _, tc := range []struct {
		in   []string
		want string
	}{
		{nil, ""},
		{[]string{"escrow", "registry"}, "escrow,registry"},
		{[]string{"registry", "escrow"}, "escrow,registry"},
		{[]string{" registry ", "", "escrow", "registry"}, "escrow,registry"},
	} {
		if got := ContractSet(tc.in); got != tc.want {
			t.Errorf("ContractSet(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func countRows(t *testing.T, st *Store, table string) int {
	t.Helper()
	var n int
	if err := st.pool.QueryRow(context.Background(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

// The fixture's activity comes from the contracts "registry" and "escrow", and
// a database written before this change has no recorded contract set.
func TestResetIfContractsChanged(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	indexedFixture(t, st)
	if err := st.AddAPIKey(ctx, "ops", "kept-across-resets-0123456789abcdef"); err != nil {
		t.Fatalf("add api key: %v", err)
	}
	if countRows(t, st, "activity") == 0 || countRows(t, st, "grants") == 0 {
		t.Fatal("fixture wrote no activity or grants; the test would prove nothing")
	}

	// A legacy database whose activity matches the configuration is adopted
	// as-is, whatever order the contracts are configured in.
	res, err := st.ResetIfContractsChanged(ctx, []string{"registry", "escrow"})
	if err != nil {
		t.Fatalf("first check: %v", err)
	}
	if res.Reset {
		t.Fatal("reset a legacy database whose activity matches the configured contracts")
	}
	if res.Previous != "escrow,registry" {
		t.Errorf("previous = %q, want the contracts seen in activity", res.Previous)
	}
	res, err = st.ResetIfContractsChanged(ctx, []string{"escrow", "registry"})
	if err != nil || res.Reset {
		t.Fatalf("same set in another order: reset=%v err=%v", res.Reset, err)
	}
	if cursor, _ := st.Cursor(ctx); cursor != 107 {
		t.Errorf("cursor = %d after a no-op check, want 107", cursor)
	}

	// A redeploy: the escrow moves to a new contract.
	res, err = st.ResetIfContractsChanged(ctx, []string{"registry", "escrow-v2"})
	if err != nil {
		t.Fatalf("changed set: %v", err)
	}
	if !res.Reset || res.Previous != "escrow,registry" {
		t.Fatalf("changed set: reset=%v previous=%q, want reset of escrow,registry", res.Reset, res.Previous)
	}
	for _, table := range []string{"institutions", "grants", "terms", "activity", "dead_letters", "indexer_gaps"} {
		if n := countRows(t, st, table); n != 0 {
			t.Errorf("%s has %d rows after a reset, want 0", table, n)
		}
	}
	if n := countRows(t, st, "api_keys"); n != 1 {
		t.Errorf("api_keys has %d rows after a reset, want 1: credentials are not derived from the chain", n)
	}
	if cursor, _ := st.Cursor(ctx); cursor != 0 {
		t.Errorf("cursor = %d after a reset, want 0 so START_LEDGER applies", cursor)
	}

	// The new set is recorded, so the next boot does not reset again.
	res, err = st.ResetIfContractsChanged(ctx, []string{"escrow-v2", "registry"})
	if err != nil || res.Reset || res.Previous != "escrow-v2,registry" {
		t.Fatalf("after recording: reset=%v previous=%q err=%v", res.Reset, res.Previous, err)
	}
}

func TestResetIfContractsChangedClearsALegacyForeignIndex(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	indexedFixture(t, st)

	// No recorded set, and the stored activity is from other contracts: the
	// state a deployment is in when its contract IDs were changed before this
	// check existed.
	res, err := st.ResetIfContractsChanged(ctx, []string{"registry-v2", "escrow-v2"})
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if !res.Reset {
		t.Fatal("kept a legacy index built from contracts that are no longer configured")
	}
	if n := countRows(t, st, "grants"); n != 0 {
		t.Errorf("grants has %d rows, want 0", n)
	}
}
