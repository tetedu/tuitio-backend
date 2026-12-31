package store

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// ContractSet canonicalizes a list of contract IDs: trimmed, de-duplicated,
// empty entries dropped, sorted and comma-joined, so the same configuration
// always produces the same string whatever order it was given in.
func ContractSet(contracts []string) string {
	seen := make(map[string]bool, len(contracts))
	out := make([]string, 0, len(contracts))
	for _, c := range contracts {
		c = strings.TrimSpace(c)
		if c == "" || seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}

// resetReadModelSQL clears everything derived from chain events and rewinds
// the cursor. Children go first: terms and reviews reference grants, and grants
// reference institutions.
const resetReadModelSQL = `
DELETE FROM terms;
DELETE FROM reviews;
DELETE FROM grants;
DELETE FROM institutions;
DELETE FROM activity;
DELETE FROM dead_letters;
DELETE FROM indexer_gaps;
UPDATE indexer_state
   SET cursor_ledger = 0, chain_tip = 0,
       last_gap_from = NULL, last_gap_to = NULL, last_gap_at = NULL,
       last_reconcile_at = NULL, last_reconcile_repairs = NULL
 WHERE id = 1;
`

// ContractReset reports what ResetIfContractsChanged did.
type ContractReset struct {
	// Reset is true when the read model was cleared.
	Reset bool
	// Previous is the contract set the read model had been built from, or,
	// for a database that predates the recorded set, the contracts its
	// activity came from.
	Previous string
}

// ResetIfContractsChanged clears the indexed read model when it was built
// from different contracts than the indexer is now configured to follow, and
// records the configured set.
//
// The read model is keyed by IDs that each contract numbers from zero (grant
// 0, grant 1, ...), so after a redeploy the new contract's rows collide with
// the old contract's: a new grant's creation is ignored, its later events land
// on the old grant, and the old contract's rows stay listed. Everything cleared
// here is derived from chain events and is rebuilt by re-reading them, so the
// cursor is also cleared: the indexer then starts again from START_LEDGER, or
// from the chain tip when that is unset.
//
// Cleared: institutions, grants, terms, reviews (they reference grants),
// activity, dead letters and the gap log. Kept, because they are not derived
// from the chain: API keys, webhook and notification subscriptions and their
// delivery history, notification preferences and the admin audit log.
//
// A database written before the contract set was recorded has none stored. It
// is reset only if its activity includes a contract outside the configured set;
// otherwise the configured set is simply recorded.
func (s *Store) ResetIfContractsChanged(ctx context.Context, contracts []string) (ContractReset, error) {
	want := ContractSet(contracts)
	var res ContractReset

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return res, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var stored *string
	if err := tx.QueryRow(ctx,
		`SELECT contracts FROM indexer_state WHERE id = 1 FOR UPDATE`,
	).Scan(&stored); err != nil {
		return res, fmt.Errorf("read recorded contracts: %w", err)
	}

	var mismatch bool
	if stored != nil && *stored != "" {
		res.Previous = *stored
		mismatch = *stored != want
	} else {
		var seen []string
		if err := tx.QueryRow(ctx,
			`SELECT COALESCE(array_agg(DISTINCT contract), '{}') FROM activity`,
		).Scan(&seen); err != nil {
			return res, fmt.Errorf("read indexed contracts: %w", err)
		}
		res.Previous = ContractSet(seen)
		wanted := make(map[string]bool)
		for _, c := range strings.Split(want, ",") {
			wanted[c] = true
		}
		for _, c := range seen {
			if !wanted[c] {
				mismatch = true
				break
			}
		}
	}

	if mismatch {
		if _, err := tx.Exec(ctx, resetReadModelSQL); err != nil {
			return res, fmt.Errorf("reset read model: %w", err)
		}
		res.Reset = true
	}

	if _, err := tx.Exec(ctx,
		`UPDATE indexer_state SET contracts = $1 WHERE id = 1`, want,
	); err != nil {
		return res, fmt.Errorf("record contracts: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return res, fmt.Errorf("commit: %w", err)
	}
	return res, nil
}
