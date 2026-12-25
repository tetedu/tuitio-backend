package store

import (
	"context"
	"fmt"
)

type IndexUsageStats struct {
	Schema        string
	Table         string
	Index         string
	Scans         int64
	TuplesRead    int64
	TuplesFetched int64
	SizeBytes     int64
	DropCandidate bool
}

// IndexUsage reports per-index scan and size statistics. DropCandidate only
// excludes indexes PostgreSQL identifies as primary, unique, or constraint
// backing; operators must still review workload history before removing one.
func (s *Store) IndexUsage(ctx context.Context) ([]IndexUsageStats, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT stats.schemaname, stats.relname, stats.indexrelname,
		       stats.idx_scan, stats.idx_tup_read, stats.idx_tup_fetch,
		       pg_relation_size(stats.indexrelid),
		       NOT indexes.indisprimary
		         AND NOT indexes.indisunique
		         AND NOT EXISTS (
		           SELECT 1 FROM pg_constraint constraints
		           WHERE constraints.conindid = stats.indexrelid
		         )
		FROM pg_stat_user_indexes stats
		JOIN pg_index indexes ON indexes.indexrelid = stats.indexrelid
		ORDER BY stats.schemaname, stats.relname, stats.indexrelname`)
	if err != nil {
		return nil, fmt.Errorf("query index usage: %w", err)
	}
	defer rows.Close()

	var result []IndexUsageStats
	for rows.Next() {
		var usage IndexUsageStats
		if err := rows.Scan(
			&usage.Schema, &usage.Table, &usage.Index, &usage.Scans,
			&usage.TuplesRead, &usage.TuplesFetched, &usage.SizeBytes, &usage.DropCandidate,
		); err != nil {
			return nil, fmt.Errorf("scan index usage: %w", err)
		}
		result = append(result, usage)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate index usage: %w", err)
	}
	return result, nil
}
