package store

import (
	"context"
	"strings"
	"testing"
)

// TestGrantFilterIndexesAreUsed verifies, via EXPLAIN, that the sponsor,
// institution and status filters on GET /api/grants hit the indexes added in
// migrations/0002_grant_filter_indexes.sql rather than scanning the whole
// grants table. The planner only reaches for an index scan once a table holds
// enough rows to make one cheaper than a sequential scan, so this seeds a
// few hundred rows first.
func TestGrantFilterIndexesAreUsed(t *testing.T) {
	st := newTestStore(t)
	seedGrantsForPlanner(t, st)

	cases := []struct {
		name  string
		query string
		args  []any
		index string
	}{
		{"sponsor", `EXPLAIN SELECT * FROM grants WHERE sponsor = $1`, []any{"GSPONSOR-100"}, "grants_sponsor_idx"},
		{"institution", `EXPLAIN SELECT * FROM grants WHERE institution = $1`, []any{"GSCHOOL-100"}, "grants_institution_idx"},
		{"status", `EXPLAIN SELECT * FROM grants WHERE status = $1`, []any{"cancelled"}, "grants_status_idx"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan := explainPlan(t, st, tc.query, tc.args...)
			if !strings.Contains(plan, tc.index) {
				t.Fatalf("EXPLAIN %s did not use %s:\n%s", tc.name, tc.index, plan)
			}
		})
	}
}

func explainPlan(t *testing.T, st *Store, query string, args ...any) string {
	t.Helper()
	rows, err := st.pool.Query(context.Background(), query, args...)
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	defer rows.Close()
	var b strings.Builder
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatalf("scan explain line: %v", err)
		}
		b.WriteString(line)
		b.WriteString("\n")
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("explain rows: %v", err)
	}
	return b.String()
}

// seedGrantsForPlanner inserts enough grants, with most sponsors/institutions/
// statuses distinct from the probed values, that the query planner prefers an
// index scan over a sequential one. It also runs ANALYZE so the planner has
// fresh statistics to decide on.
func seedGrantsForPlanner(t *testing.T, st *Store) {
	t.Helper()
	ctx := context.Background()
	// grants.institution is a foreign key onto institutions(address), so the
	// two schools these rows name have to exist before them.
	for _, address := range []string{"GSCHOOL-0", "GSCHOOL-100"} {
		if _, err := st.pool.Exec(ctx, `
			INSERT INTO institutions (address, payout, name, country, status, registered_at)
			VALUES ($1, $2, $3, 'RW', 'verified', 0)
			ON CONFLICT (address) DO NOTHING`,
			address, address+"-PAYOUT", address,
		); err != nil {
			t.Fatalf("seed institution %s: %v", address, err)
		}
	}
	const n = 500
	for i := 0; i < n; i++ {
		sponsor := "GSPONSOR-0"
		institution := "GSCHOOL-0"
		status := "active"
		if i == 100 {
			sponsor = "GSPONSOR-100"
			institution = "GSCHOOL-100"
			status = "cancelled"
		}
		_, err := st.pool.Exec(ctx, `
			INSERT INTO grants (grant_id, sponsor, beneficiary, institution, token, term_amount, terms_total, next_term, status, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
			ON CONFLICT (grant_id) DO NOTHING`,
			int64(1000+i), sponsor, "GSTUDENT", institution, "CTOKEN", int64(1), 1, 0, status, int64(i),
		)
		if err != nil {
			t.Fatalf("seed grant %d: %v", i, err)
		}
	}
	if _, err := st.pool.Exec(ctx, `ANALYZE grants`); err != nil {
		t.Fatalf("analyze grants: %v", err)
	}
}
