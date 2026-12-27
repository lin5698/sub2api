-- Balance checks are independent of account scheduling, billing and account.extra.
-- source_key and binding are opaque fingerprints. Only the encrypted New API
-- access token is stored here, never the account's API key.
CREATE TABLE IF NOT EXISTS account_upstream_balances (
    account_id BIGINT PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
    version BIGINT NOT NULL DEFAULT 1 CHECK (version > 0),
    template TEXT NOT NULL,
    source_key TEXT NOT NULL,
    binding TEXT NOT NULL,
    threshold DOUBLE PRECISION NOT NULL CHECK (threshold >= 0 AND threshold < 'Infinity'::double precision),
    interval_minutes INTEGER NOT NULL CHECK (interval_minutes >= 0),
    user_id BIGINT NOT NULL DEFAULT 0,
    encrypted_token TEXT NOT NULL DEFAULT '',
    next_check_at TIMESTAMPTZ,
    claimed_until TIMESTAMPTZ,
    CHECK ((interval_minutes = 0) = (next_check_at IS NULL)),
    CHECK ((template <> '' AND source_key <> '' AND binding <> '') OR
           (template = '' AND source_key = '' AND binding = '' AND interval_minutes = 0)),
    CHECK ((template = 'newapi' AND user_id > 0 AND encrypted_token <> '') OR
           (template <> 'newapi' AND user_id = 0 AND encrypted_token = ''))
);

CREATE INDEX IF NOT EXISTS account_upstream_balances_due_idx
    ON account_upstream_balances (next_check_at, account_id) WHERE next_check_at IS NOT NULL;
CREATE INDEX IF NOT EXISTS account_upstream_balances_source_idx
    ON account_upstream_balances (source_key, claimed_until);

-- A missing reading is a failed first probe. Later failures keep the last
-- successful reading and its own timestamp, separate from the latest attempt.
CREATE TABLE IF NOT EXISTS upstream_balance_snapshots (
    source_key TEXT PRIMARY KEY CHECK (source_key <> ''),
    reading JSONB CHECK (jsonb_typeof(reading) = 'object'),
    checked_at TIMESTAMPTZ NOT NULL,
    success_at TIMESTAMPTZ,
    retry_at TIMESTAMPTZ,
    error_code TEXT NOT NULL DEFAULT '',
    CHECK ((reading IS NULL) = (success_at IS NULL)),
    CHECK (reading IS NOT NULL OR error_code <> '')
);
