# PostgreSQL index usage monitoring

The API reads `pg_stat_user_indexes` at startup and once per day. It logs scan
counts, tuples read and fetched, and index size. Non-unique, non-constraint
indexes with no recorded scans are logged as candidates for operator review;
the application never drops indexes automatically.

`GET /metrics` exposes the count as
`tuitio_postgres_unused_index_candidates`. PostgreSQL resets usage counters at
server restart or when statistics are reset. A zero scan count alone is not
proof that an index is unnecessary; consider the observation window and
workload before making changes.
