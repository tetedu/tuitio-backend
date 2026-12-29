package store

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strconv"

	"github.com/jackc/pgx/v5/pgxpool"
)

// migrationsFS holds the versioned schema migrations, applied in order and
// tracked in schema_migrations. Replacing the previous single ad-hoc
// CREATE-IF-NOT-EXISTS block with numbered, ordered files makes future schema
// changes reviewable and repeatable instead of one growing blob, while
// 0001_initial.sql reproduces that original block verbatim (idempotent
// CREATE/ALTER ... IF NOT EXISTS) so an existing deployment converges to the
// same schema without a manual backfill step.
//
//go:embed migrations/*.sql
var migrationsFS embed.FS

// migrationFilename matches "0001_name.sql", capturing the version number.
var migrationFilename = regexp.MustCompile(`^(\d+)_.*\.sql$`)

type migration struct {
	version  int
	name     string
	contents string
}

// loadMigrations reads migrationsFS and returns its migrations sorted by
// version. It panics on a malformed embedded file: that is a build-time
// defect, never a runtime condition a caller can recover from.
func loadMigrations() []migration {
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		panic(fmt.Sprintf("read embedded migrations: %v", err))
	}
	out := make([]migration, 0, len(entries))
	seen := map[int]string{}
	for _, e := range entries {
		m := migrationFilename.FindStringSubmatch(e.Name())
		if m == nil {
			panic(fmt.Sprintf("migration file %q does not match NNNN_name.sql", e.Name()))
		}
		version, err := strconv.Atoi(m[1])
		if err != nil {
			panic(fmt.Sprintf("migration file %q: %v", e.Name(), err))
		}
		if prev, ok := seen[version]; ok {
			panic(fmt.Sprintf("duplicate migration version %d: %q and %q", version, prev, e.Name()))
		}
		seen[version] = e.Name()
		contents, err := migrationsFS.ReadFile("migrations/" + e.Name())
		if err != nil {
			panic(fmt.Sprintf("read migration %q: %v", e.Name(), err))
		}
		out = append(out, migration{version: version, name: e.Name(), contents: string(contents)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].version < out[j].version })
	return out
}

const schemaMigrationsTable = `
CREATE TABLE IF NOT EXISTS schema_migrations (
    version     INT PRIMARY KEY,
    name        TEXT NOT NULL,
    applied_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);`

// runMigrations applies every embedded migration not yet recorded in
// schema_migrations, in version order, each in its own transaction so a
// failure partway through stops cleanly without marking that migration
// applied.
func runMigrations(ctx context.Context, pool *pgxpool.Pool) error {
	if _, err := pool.Exec(ctx, schemaMigrationsTable); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	applied := map[int]bool{}
	rows, err := pool.Query(ctx, `SELECT version FROM schema_migrations`)
	if err != nil {
		return fmt.Errorf("read schema_migrations: %w", err)
	}
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			rows.Close()
			return fmt.Errorf("scan schema_migrations: %w", err)
		}
		applied[v] = true
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read schema_migrations: %w", err)
	}
	rows.Close()

	for _, m := range loadMigrations() {
		if applied[m.version] {
			continue
		}
		tx, err := pool.Begin(ctx)
		if err != nil {
			return fmt.Errorf("begin migration %s: %w", m.name, err)
		}
		if _, err := tx.Exec(ctx, m.contents); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("apply migration %s: %w", m.name, err)
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO schema_migrations (version, name) VALUES ($1, $2)`, m.version, m.name,
		); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("record migration %s: %w", m.name, err)
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit migration %s: %w", m.name, err)
		}
	}
	return nil
}

func migratePool(ctx context.Context, pool *pgxpool.Pool) error {
	if err := runMigrations(ctx, pool); err != nil {
		return err
	}
	if _, err := pool.Exec(ctx, schema+auditSchema); err != nil {
		return fmt.Errorf("apply current schema: %w", err)
	}
	return nil
}
