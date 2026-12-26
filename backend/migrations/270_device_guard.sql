-- A browser is a first-party identifier, never an IP or a hardware fingerprint.
-- Retain distinct user IDs across normal account deletion until the window expires.
CREATE TABLE IF NOT EXISTS guard_device_accounts (
    device_hash text NOT NULL CHECK (device_hash <> ''),
    user_id bigint NOT NULL,
    registered_at timestamptz,
    last_login_at timestamptz NOT NULL,
    PRIMARY KEY (device_hash, user_id)
);
CREATE INDEX IF NOT EXISTS guard_device_accounts_user_idx
    ON guard_device_accounts (user_id, last_login_at DESC, device_hash);
CREATE INDEX IF NOT EXISTS guard_device_accounts_recent_idx
    ON guard_device_accounts (device_hash, last_login_at DESC);
CREATE INDEX IF NOT EXISTS guard_device_accounts_cleanup_idx
    ON guard_device_accounts (last_login_at);

CREATE TABLE IF NOT EXISTS guard_device_reviews (
    id bigserial PRIMARY KEY,
    device_hash text NOT NULL CHECK (device_hash <> ''),
    flow_hash text NOT NULL CHECK (flow_hash <> ''),
    target_hash text NOT NULL CHECK (target_hash <> ''),
    action text NOT NULL CHECK (action IN ('register','login')),
    reason text NOT NULL CHECK (reason IN ('missing_device','register_limit','login_limit')),
    status text NOT NULL CHECK (status IN ('pending','approved','rejected','used','observed')),
    user_id bigint,
    masked_email text NOT NULL,
    registered_count integer NOT NULL,
    login_count integer NOT NULL,
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    expires_at timestamptz NOT NULL DEFAULT statement_timestamp() + interval '24 hours',
    reviewed_at timestamptz,
    reviewed_by bigint,
    review_note text NOT NULL DEFAULT '',
    used_by_user_id bigint,
    CHECK ((action='register') = (user_id IS NULL)),
    CHECK ((status='used') = (used_by_user_id IS NOT NULL))
);
-- Expiry is derived when reading: no scheduled transition is needed to revoke a grant.
CREATE INDEX IF NOT EXISTS guard_device_reviews_current_idx
    ON guard_device_reviews (device_hash, flow_hash, id DESC);
CREATE INDEX IF NOT EXISTS guard_device_reviews_status_idx
    ON guard_device_reviews (status, id DESC);
CREATE INDEX IF NOT EXISTS guard_device_reviews_used_idx
    ON guard_device_reviews (used_by_user_id) WHERE used_by_user_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS guard_device_reviews_cleanup_idx ON guard_device_reviews (expires_at);
