package store

import (
	"context"
	"testing"
)

func TestCursorPaginationIndexesExist(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	indexes := []struct {
		table string
		name  string
	}{
		{table: "institutions", name: "institutions_registered_idx"},
		{table: "grants", name: "grants_sponsor_idx"},
		{table: "grants", name: "grants_institution_idx"},
		{table: "grants", name: "grants_status_idx"},
		{table: "activity", name: "activity_ledger_seen_at_idx"},
	}
	for _, index := range indexes {
		var exists bool
		err := st.pool.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM pg_indexes
				WHERE schemaname = current_schema()
				  AND tablename = $1 AND indexname = $2
			)`, index.table, index.name).Scan(&exists)
		if err != nil {
			t.Fatalf("check index %s: %v", index.name, err)
		}
		if !exists {
			t.Errorf("missing pagination index %s on %s", index.name, index.table)
		}
	}
}
