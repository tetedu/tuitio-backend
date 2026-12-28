package store

import (
	"context"
	"testing"
)

func TestFreshDatabaseMigrationBootstrapIsIdempotent(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	assertMigrationsApplied := func() []migration {
		t.Helper()

		rows, err := st.currentPool().Query(ctx, `SELECT version, name FROM schema_migrations ORDER BY version`)
		if err != nil {
			t.Fatalf("read applied migrations: %v", err)
		}
		defer rows.Close()

		var applied []migration
		for rows.Next() {
			var m migration
			if err := rows.Scan(&m.version, &m.name); err != nil {
				t.Fatalf("scan applied migration: %v", err)
			}
			applied = append(applied, m)
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("iterate applied migrations: %v", err)
		}

		want := loadMigrations()
		if len(applied) != len(want) {
			t.Fatalf("applied %d migrations, want %d", len(applied), len(want))
		}
		for i := range want {
			if applied[i].version != want[i].version || applied[i].name != want[i].name {
				t.Fatalf("applied migration %d = %d/%q, want %d/%q",
					i, applied[i].version, applied[i].name, want[i].version, want[i].name)
			}
		}

		for _, table := range []string{
			"schema_migrations", "indexer_state", "institutions", "grants", "terms",
			"activity", "reviews", "admin_audit", "subscriptions", "notifications",
			"webhook_subscriptions", "webhook_deliveries",
		} {
			var exists bool
			if err := st.currentPool().QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, "public."+table).Scan(&exists); err != nil {
				t.Fatalf("check table %s: %v", table, err)
			}
			if !exists {
				t.Errorf("table %s was not created by migrations", table)
			}
		}
		return applied
	}

	first := assertMigrationsApplied()
	if err := st.migrate(ctx); err != nil {
		t.Fatalf("rerun migrations: %v", err)
	}
	second := assertMigrationsApplied()
	for i := range first {
		if first[i].version != second[i].version || first[i].name != second[i].name {
			t.Fatalf("migration history changed after rerun: before %+v, after %+v", first, second)
		}
	}
}
