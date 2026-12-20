# Blue-green deployments

The Render blueprint configures `/readyz` as the deployment health check. A
new instance reports ready only after its database is reachable and the
indexer has progressed recently; until then Render should keep traffic on the
previous instance. `/healthz` is a liveness probe and does not guarantee that
the instance has fresh indexed data.

Overlapping deployments run both application versions against the same
database. Current startup migrations are additive (`CREATE ... IF NOT EXISTS`
and `ALTER TABLE ... ADD COLUMN IF NOT EXISTS`).

For future schema changes, use an expand/migrate/contract sequence: add
backward-compatible columns or tables first, deploy code that can run against
both schemas, backfill separately if needed, and remove old schema only in a
later deploy after no old instance or code path depends on it. Avoid renames,
drops, and incompatible type changes during a rolling switch. Readiness gates
traffic, but it does not make an incompatible migration safe.

Render's overlapping deployment behavior depends on the service plan. Use a
plan that supports overlapping instances when a zero-downtime switch is
required.
