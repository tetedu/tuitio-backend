CREATE TABLE IF NOT EXISTS indexer_state (
    id            INT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    cursor_ledger BIGINT NOT NULL DEFAULT 0
);

-- Added after the initial release; ALTER keeps existing deployments working.
ALTER TABLE indexer_state ADD COLUMN IF NOT EXISTS chain_tip BIGINT NOT NULL DEFAULT 0;
ALTER TABLE indexer_state ADD COLUMN IF NOT EXISTS updated_at TIMESTAMPTZ;
ALTER TABLE indexer_state ADD COLUMN IF NOT EXISTS last_gap_from BIGINT;
ALTER TABLE indexer_state ADD COLUMN IF NOT EXISTS last_gap_to BIGINT;
ALTER TABLE indexer_state ADD COLUMN IF NOT EXISTS last_gap_at TIMESTAMPTZ;
ALTER TABLE indexer_state ADD COLUMN IF NOT EXISTS last_reconcile_at TIMESTAMPTZ;
ALTER TABLE indexer_state ADD COLUMN IF NOT EXISTS last_reconcile_repairs INT;

CREATE TABLE IF NOT EXISTS institutions (
    address       TEXT PRIMARY KEY,
    payout        TEXT NOT NULL,
    name          TEXT NOT NULL,
    country       TEXT NOT NULL,
    status        TEXT NOT NULL DEFAULT 'pending',
    registered_at BIGINT NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS grants (
    grant_id     BIGINT PRIMARY KEY,
    sponsor      TEXT NOT NULL,
    beneficiary  TEXT NOT NULL,
    institution  TEXT NOT NULL,
    token        TEXT NOT NULL,
    term_amount  BIGINT NOT NULL,
    terms_total  INT NOT NULL,
    next_term    INT NOT NULL DEFAULT 0,
    status       TEXT NOT NULL DEFAULT 'active',
    created_at   BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS terms (
    grant_id      BIGINT NOT NULL,
    term_index    INT NOT NULL,
    status        TEXT NOT NULL,
    attested_at   BIGINT NOT NULL DEFAULT 0,
    release_after BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY (grant_id, term_index)
);

CREATE TABLE IF NOT EXISTS activity (
    event_key TEXT PRIMARY KEY,
    ledger    BIGINT NOT NULL,
    tx_hash   TEXT NOT NULL,
    contract  TEXT NOT NULL,
    event     TEXT NOT NULL,
    payload   JSONB NOT NULL,
    seen_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS activity_ledger_idx ON activity (ledger DESC);

INSERT INTO indexer_state (id, cursor_ledger) VALUES (1, 0)
ON CONFLICT (id) DO NOTHING;
