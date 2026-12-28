-- Subscriptions and notifications (added after the versioned-migration switch).
-- Any address can subscribe to updates on a grant or institution; a matching
-- indexed event queues a notification in the same transaction that applies the
-- event, so a replay cannot enqueue duplicates. Also adds the institution
-- registration index that the keyset pagination on (registered_at, address)
-- relies on.

CREATE INDEX IF NOT EXISTS institutions_registered_idx ON institutions (registered_at DESC, address DESC);

CREATE TABLE IF NOT EXISTS subscriptions (
    id          BIGSERIAL PRIMARY KEY,
    address     TEXT NOT NULL,
    target_type TEXT NOT NULL CHECK (target_type IN ('grant', 'institution')),
    target_id   TEXT NOT NULL,
    channel     TEXT NOT NULL CHECK (channel IN ('webhook', 'sse')),
    webhook_url TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (address, target_type, target_id, channel, webhook_url)
);
CREATE INDEX IF NOT EXISTS subscriptions_address_idx ON subscriptions (address);

CREATE TABLE IF NOT EXISTS notifications (
    id              BIGSERIAL PRIMARY KEY,
    subscription_id BIGINT NOT NULL REFERENCES subscriptions(id) ON DELETE CASCADE,
    event_key       TEXT NOT NULL,
    ledger          BIGINT NOT NULL,
    tx_hash         TEXT NOT NULL,
    contract        TEXT NOT NULL,
    event           TEXT NOT NULL,
    payload         JSONB NOT NULL,
    channel         TEXT NOT NULL,
    webhook_url     TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'pending',
    attempts        INT NOT NULL DEFAULT 0,
    last_error      TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    delivered_at    TIMESTAMPTZ,
    UNIQUE (subscription_id, event_key)
);
CREATE INDEX IF NOT EXISTS notifications_pending_idx ON notifications (status, id) WHERE status = 'pending';
