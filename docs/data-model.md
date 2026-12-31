# Database data model

The read model is created and upgraded by the `schema` DDL in
[`internal/store/store.go`](../internal/store/store.go). The tables below show
the final schema after all `ALTER TABLE` statements in that DDL have run.
Postgres types are written as declared; nullable columns are marked `NULL`.

The Go test `TestDataModelDocsMatchSchema` compares this page's schema checksum
with the embedded DDL, so changes to the schema require an intentional update
to this reference. Run `go test ./internal/store` after editing either.

<!-- schema-sha256: 6dfb8053d9593cbabca7860368231010f363eaea152ea85402abb558f4dbea36 -->

## Entity relationship diagram

```mermaid
flowchart LR
    contracts["Soroban contracts"]
    indexer["Event indexer"]
    state["indexer_state"]
    institutions["institutions"]
    grants["grants"]
    terms["terms"]
    activity["activity (audit log)"]

    contracts -->|events| indexer
    indexer -->|cursor and progress| state
    indexer -->|decoded events| institutions
    indexer -->|decoded events| grants
    indexer -->|decoded events| terms
    indexer -->|event payload and XDR| activity
    grants -. "institution address; logical, not FK" .-> institutions
    terms -. "grant_id; logical, not FK" .-> grants
```

Events are read from Soroban contracts and applied to the three entity tables;
the separate `activity` table retains decoded events for the audit feed. The
dashed relationships are logical associations only. The schema deliberately
does not declare foreign keys between the indexed records.

## Tables

### `indexer_state`

Tracks the single indexer cursor, chain tip, data freshness, skipped history,
and last reconciliation. Startup inserts the singleton row with `id = 1`.

| Column | Type | Constraints |
|---|---|---|
| `id` | `INT` | Primary key; `NOT NULL`; default `1`; check `id = 1` |
| `cursor_ledger` | `BIGINT` | `NOT NULL`; default `0` |
| `chain_tip` | `BIGINT` | `NOT NULL`; default `0` |
| `updated_at` | `TIMESTAMPTZ` | Nullable |
| `last_gap_from` | `BIGINT` | Nullable |
| `last_gap_to` | `BIGINT` | Nullable |
| `last_gap_at` | `TIMESTAMPTZ` | Nullable |
| `last_reconcile_at` | `TIMESTAMPTZ` | Nullable |
| `last_reconcile_repairs` | `INT` | Nullable |
| `contracts` | `TEXT` | Nullable; the sorted, comma-joined contract IDs the read model was built from. A boot with different configured contracts clears the derived tables and re-indexes (see "Changing the contract IDs" in the README) |

### `institutions`

One row per institution registered by the protocol.

| Column | Type | Constraints |
|---|---|---|
| `address` | `TEXT` | Primary key; `NOT NULL` |
| `payout` | `TEXT` | `NOT NULL` |
| `name` | `TEXT` | `NOT NULL` |
| `country` | `TEXT` | `NOT NULL` |
| `status` | `TEXT` | `NOT NULL`; default `'pending'` |
| `registered_at` | `BIGINT` | `NOT NULL`; default `0` |
| `deleted_at` | `TIMESTAMPTZ` | Nullable; set by an admin soft delete |

### `grants`

One row per indexed grant. `institution` is the associated institution
address, but is not a database foreign key.

| Column | Type | Constraints |
|---|---|---|
| `grant_id` | `BIGINT` | Primary key; `NOT NULL` |
| `sponsor` | `TEXT` | `NOT NULL` |
| `beneficiary` | `TEXT` | `NOT NULL` |
| `institution` | `TEXT` | `NOT NULL`; logical association to `institutions.address` |
| `token` | `TEXT` | `NOT NULL` |
| `term_amount` | `BIGINT` | `NOT NULL` |
| `terms_total` | `INT` | `NOT NULL` |
| `next_term` | `INT` | `NOT NULL`; default `0` |
| `status` | `TEXT` | `NOT NULL`; default `'active'` |
| `created_at` | `BIGINT` | `NOT NULL` |
| `deleted_at` | `TIMESTAMPTZ` | Nullable; set by an admin soft delete |

### `terms`

One row per grant milestone. The composite primary key identifies a term within
its grant. `grant_id` is not declared as a database foreign key.

| Column | Type | Constraints |
|---|---|---|
| `grant_id` | `BIGINT` | `NOT NULL`; first column of composite primary key |
| `term_index` | `INT` | `NOT NULL`; second column of composite primary key |
| `status` | `TEXT` | `NOT NULL` |
| `attested_at` | `BIGINT` | `NOT NULL`; default `0` |
| `release_after` | `BIGINT` | `NOT NULL`; default `0` |

**Primary key:** (`grant_id`, `term_index`).

### `activity`

Append-only audit records for decoded contract events. The optional `event_xdr`
column preserves the event's raw XDR representation.

| Column | Type | Constraints |
|---|---|---|
| `event_key` | `TEXT` | Primary key; `NOT NULL` |
| `ledger` | `BIGINT` | `NOT NULL` |
| `tx_hash` | `TEXT` | `NOT NULL` |
| `contract` | `TEXT` | `NOT NULL` |
| `event` | `TEXT` | `NOT NULL` |
| `payload` | `JSONB` | `NOT NULL` |
| `seen_at` | `TIMESTAMPTZ` | `NOT NULL`; default `now()` |
| `event_xdr` | `TEXT` | Nullable |
| `event_id` | `TEXT` | `NOT NULL`; default `''` |
| `ledger_closed_at` | `TIMESTAMPTZ` | Nullable |
| `id` | `BIGSERIAL` | `NOT NULL`; unique |

### `reviews`

Sponsor reviews of an institution, one per sponsor and institution. Each review
is tied to a grant the sponsor actually funded.

| Column | Type | Constraints |
|---|---|---|
| `id` | `BIGSERIAL` | Primary key |
| `sponsor` | `TEXT` | `NOT NULL` |
| `institution` | `TEXT` | `NOT NULL`; references `institutions(address)` `ON DELETE CASCADE` |
| `grant_id` | `BIGINT` | `NOT NULL`; references `grants(grant_id)` `ON DELETE CASCADE` |
| `rating` | `SMALLINT` | `NOT NULL`; `CHECK (rating BETWEEN 1 AND 5)` |
| `review_text` | `TEXT` | `NOT NULL` |
| `created_at` | `TIMESTAMPTZ` | `NOT NULL`; default `now()` |

`UNIQUE (sponsor, institution)`. The aggregate columns `institutions.average_rating`
and `institutions.rating_count` are derived from this table.

### `api_keys`

Hashed API credentials accepted by the auth middleware. Only the hash is stored,
so a leaked row cannot be replayed as a credential.

| Column | Type | Constraints |
|---|---|---|
| `key_hash` | `TEXT` | Primary key |
| `name` | `TEXT` | `NOT NULL` |
| `created_at` | `TIMESTAMPTZ` | `NOT NULL`; default `now()` |
| `revoked_at` | `TIMESTAMPTZ` | Nullable; non-null means revoked |

### `subscriptions`

Per-address subscriptions to a grant or institution, delivered over webhook or
Server-Sent Events.

| Column | Type | Constraints |
|---|---|---|
| `id` | `BIGSERIAL` | Primary key |
| `address` | `TEXT` | `NOT NULL` |
| `target_type` | `TEXT` | `NOT NULL`; `CHECK (target_type IN ('grant', 'institution'))` |
| `target_id` | `TEXT` | `NOT NULL` |
| `channel` | `TEXT` | `NOT NULL`; `CHECK (channel IN ('webhook', 'sse'))` |
| `webhook_url` | `TEXT` | `NOT NULL`; default `''` |
| `created_at` | `TIMESTAMPTZ` | `NOT NULL`; default `now()` |

`UNIQUE (address, target_type, target_id, channel, webhook_url)`.

### `notifications`

Outbound notification queue for `subscriptions`, retried until delivered.

| Column | Type | Constraints |
|---|---|---|
| `id` | `BIGSERIAL` | Primary key |
| `subscription_id` | `BIGINT` | `NOT NULL`; references `subscriptions(id)` `ON DELETE CASCADE` |
| `event_key` | `TEXT` | `NOT NULL` |
| `ledger` | `BIGINT` | `NOT NULL` |
| `tx_hash` | `TEXT` | `NOT NULL` |
| `contract` | `TEXT` | `NOT NULL` |
| `event` | `TEXT` | `NOT NULL` |
| `payload` | `JSONB` | `NOT NULL` |
| `channel` | `TEXT` | `NOT NULL` |
| `webhook_url` | `TEXT` | `NOT NULL`; default `''` |
| `status` | `TEXT` | `NOT NULL`; default `'pending'` |
| `attempts` | `INT` | `NOT NULL`; default `0` |
| `last_error` | `TEXT` | `NOT NULL`; default `''` |
| `created_at` | `TIMESTAMPTZ` | `NOT NULL`; default `now()` |
| `delivered_at` | `TIMESTAMPTZ` | Nullable |

`UNIQUE (subscription_id, event_key)` makes delivery idempotent per event.

### `notification_preferences`

Per-sponsor opt-outs by notification kind. All kinds default to enabled.

| Column | Type | Constraints |
|---|---|---|
| `sponsor_address` | `TEXT` | Primary key |
| `attestation` | `BOOLEAN` | `NOT NULL`; default `TRUE` |
| `dispute` | `BOOLEAN` | `NOT NULL`; default `TRUE` |
| `release` | `BOOLEAN` | `NOT NULL`; default `TRUE` |
| `expiry` | `BOOLEAN` | `NOT NULL`; default `TRUE` |
| `updated_at` | `TIMESTAMPTZ` | `NOT NULL`; default `now()` |

### `webhook_subscriptions`

Registered webhook endpoints. `secret` signs each delivery so a receiver can
verify the request came from this service.

| Column | Type | Constraints |
|---|---|---|
| `id` | `BIGSERIAL` | Primary key |
| `url` | `TEXT` | `NOT NULL` |
| `secret` | `TEXT` | `NOT NULL` |
| `events` | `TEXT[]` | `NOT NULL` |
| `active` | `BOOLEAN` | `NOT NULL`; default `TRUE` |
| `created_at` | `TIMESTAMPTZ` | `NOT NULL`; default `now()` |

### `webhook_deliveries`

Delivery attempts per webhook subscription, with the backoff schedule.

| Column | Type | Constraints |
|---|---|---|
| `id` | `BIGSERIAL` | Primary key |
| `subscription_id` | `BIGINT` | `NOT NULL`; references `webhook_subscriptions(id)` `ON DELETE CASCADE` |
| `event_key` | `TEXT` | `NOT NULL` |
| `event` | `TEXT` | `NOT NULL` |
| `grant_id` | `BIGINT` | `NOT NULL`; default `0` |
| `payload` | `JSONB` | `NOT NULL` |
| `status` | `TEXT` | `NOT NULL`; default `'pending'` |
| `attempts` | `INT` | `NOT NULL`; default `0` |
| `last_status_code` | `INT` | Nullable |
| `last_error` | `TEXT` | Nullable |
| `next_attempt_at` | `TIMESTAMPTZ` | `NOT NULL`; default `now()` |
| `created_at` | `TIMESTAMPTZ` | `NOT NULL`; default `now()` |

### `dead_letters`

Events the indexer could not decode. A contract or schema change that breaks
decoding stays visible and inspectable here instead of being logged and skipped.

| Column | Type | Constraints |
|---|---|---|
| `id` | `BIGSERIAL` | Primary key |
| `ledger` | `BIGINT` | `NOT NULL` |
| `tx_hash` | `TEXT` | `NOT NULL` |
| `contract` | `TEXT` | `NOT NULL` |
| `raw_event` | `JSONB` | `NOT NULL` |
| `error` | `TEXT` | `NOT NULL` |
| `seen_at` | `TIMESTAMPTZ` | `NOT NULL`; default `now()` |

### `indexer_gaps`

One row per ledger range the indexer had to skip. The row is written before the
targeted backfill runs and updated with the outcome, so a crash mid-recovery
still leaves a record of the missing history.

| Column | Type | Constraints |
|---|---|---|
| `id` | `BIGSERIAL` | Primary key; `NOT NULL` |
| `gap_from` | `BIGINT` | `NOT NULL` |
| `gap_to` | `BIGINT` | `NOT NULL` |
| `status` | `TEXT` | `NOT NULL`; default `'detected'` |
| `detected_at` | `TIMESTAMPTZ` | `NOT NULL`; default `now()` |
| `completed_at` | `TIMESTAMPTZ` | Nullable |
| `note` | `TEXT` | Nullable |

## Indexes

Primary keys create their corresponding unique B-tree indexes. The schema also
creates these explicit indexes:

| Index | Table | Columns and order | Purpose |
|---|---|---|---|
| `activity_id_idx` | `activity` | (`id`) | Unique; the Server-Sent Events replay cursor |
| `activity_replay_idx` | `activity` | (`id`, `contract`, `event`) | Replaying a filtered stream from a `Last-Event-ID` |
| `grants_sponsor_idx` | `grants` | (`sponsor`, `grant_id` DESC) | Sponsor filter and grant ordering |
| `grants_institution_idx` | `grants` | (`institution`, `grant_id` DESC) | Institution filter and grant ordering |
| `grants_status_idx` | `grants` | (`status`, `grant_id` DESC) | Status filter and grant ordering |
| `institutions_registered_idx` | `institutions` | (`registered_at` DESC, `address` DESC) | Institution keyset pagination |
| `institutions_deleted_idx` | `institutions` | (`deleted_at`) WHERE `deleted_at IS NOT NULL` | Soft-delete review and purge |
| `grants_deleted_idx` | `grants` | (`deleted_at`) WHERE `deleted_at IS NOT NULL` | Soft-delete review and purge |
| `indexer_gaps_detected_idx` | `indexer_gaps` | (`detected_at` DESC) | Newest gaps first |
| `activity_ledger_seen_at_idx` | `activity` | (`ledger` DESC, `seen_at` DESC) | Activity feed ordering within a ledger; supersedes the narrower `activity_ledger_idx`, which the schema drops |
| `activity_grant_idx` | `activity` | ((`payload->>'GrantID'`)) | Activity for one grant |
| `activity_grant_id_idx` | `activity` | ((`payload->>'GrantID'`), `ledger`, `event_id`) | Activity for one grant, in order, keyset-paginated |
| `grants_beneficiary_idx` | `grants` | (`beneficiary`, `grant_id` DESC) | Beneficiary filter and grant ordering |
| `grants_token_idx` | `grants` | (`token`, `grant_id` DESC) | Token filter and grant ordering |
| `dead_letters_ledger_idx` | `dead_letters` | (`ledger` DESC) | Newest undecodable events first |
| `subscriptions_address_idx` | `subscriptions` | (`address`) | A subscriber's own subscriptions |
| `notifications_pending_idx` | `notifications` | (`status`, `id`) WHERE `status = 'pending'` | The delivery queue's claim scan |
| `webhook_deliveries_due_idx` | `webhook_deliveries` | (`next_attempt_at`) WHERE `status IN ('pending', 'retrying')` | Deliveries due for an attempt |
| `webhook_deliveries_sub_idx` | `webhook_deliveries` | (`subscription_id`, `id` DESC) | One subscription's delivery history |

## Constraints and relationships

- Primary keys: `indexer_state.id`, `institutions.address`, `grants.grant_id`,
  `activity.event_key`, and the composite `terms(grant_id, term_index)`.
- The singleton indexer row is constrained to `id = 1`.
- Required fields, defaults, and nullable columns are listed in each table.
- Foreign keys: `grants.institution` references `institutions(address)`;
  `terms.grant_id` references `grants(grant_id)` and cascades on delete, as do
  `institution_ratings.institution`, `institution_ratings.grant_id`,
  `webhook_deliveries.subscription_id` and `notifications.subscription_id`.
  A grant therefore cannot be written before the institution it names, which
  is why event application orders institution registration ahead of it.
- Check constraints: `institutions.status` is one of `pending`, `verified` or
  `suspended`; `grants.status` is one of `active`, `completed` or `cancelled`;
  `terms.status` is one of `pending`, `attested`, `released`, `disputed` or
  `refunded`. Ledger timestamps and counts (`registered_at`, `created_at`,
  `attested_at`, `release_after`, `term_amount`, `rating_count`,
  `terms.term_index`) are non-negative, `grants.terms_total` is positive,
  `grants.next_term` is between zero and `terms_total`, and
  `institution_ratings.rating` is between one and five.
- Unique constraints: one rating per `(sponsor, institution)`; one delivery per
  `(subscription_id, event_key)` in both `webhook_deliveries` and
  `notifications`; one subscription per
  `(address, target_type, target_id, channel, webhook_url)`.
- Beyond those, the relationships between grants, institutions, terms and
  activity are maintained by event application and reconciliation in the
  service.
