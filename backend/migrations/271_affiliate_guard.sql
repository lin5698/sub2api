-- The existing ledger remains the sole source of commission events. Pending
-- and retry candidates have action='guard_candidate' and no frozen_until, so
-- neither old thaw code nor a rollback can automatically pay an unreviewed row.
ALTER TABLE user_affiliate_ledger
    ADD COLUMN IF NOT EXISTS guard_status VARCHAR(12),
    ADD COLUMN IF NOT EXISTS guard_source_kind VARCHAR(24),
    ADD COLUMN IF NOT EXISTS guard_source_key VARCHAR(128),
    ADD COLUMN IF NOT EXISTS guard_reason TEXT,
    ADD COLUMN IF NOT EXISTS guard_original_amount NUMERIC(20,8),
    ADD COLUMN IF NOT EXISTS guard_reversed NUMERIC(20,8) NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS guard_withheld NUMERIC(20,8) NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS guard_frozen_until TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS guard_released_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS guard_reviewed_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS guard_reviewed_by BIGINT,
    ADD COLUMN IF NOT EXISTS guard_approved BOOLEAN,
    ADD COLUMN IF NOT EXISTS guard_review_note VARCHAR(500),
    ADD COLUMN IF NOT EXISTS guard_policy_mode VARCHAR(12),
    ADD COLUMN IF NOT EXISTS guard_invitee_cap NUMERIC(20,8);

CREATE UNIQUE INDEX IF NOT EXISTS idx_ual_guard_source
    ON user_affiliate_ledger (guard_source_kind, guard_source_key)
    WHERE guard_source_key IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_ual_guard_queue
    ON user_affiliate_ledger (guard_status, id DESC)
    WHERE guard_status IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_ual_guard_inviter_waiting
    ON user_affiliate_ledger (user_id, guard_status, id)
    WHERE guard_status IN ('pending', 'frozen', 'retry');
CREATE INDEX IF NOT EXISTS idx_ual_guard_auto_inviter
    ON user_affiliate_ledger (user_id, guard_released_at) INCLUDE (amount)
    WHERE guard_released_at IS NOT NULL AND guard_reviewed_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_ual_guard_auto_site
    ON user_affiliate_ledger (guard_released_at) INCLUDE (amount)
    WHERE guard_released_at IS NOT NULL AND guard_reviewed_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_ual_guard_order_recheck
    ON user_affiliate_ledger (user_id, source_order_id)
    WHERE guard_status = 'released' AND source_order_id IS NOT NULL;

COMMENT ON COLUMN user_affiliate_ledger.guard_status IS 'NULL=legacy; pending/retry are never time-released; frozen/released/rejected are explicit transitions';
COMMENT ON COLUMN user_affiliate_ledger.guard_released_at IS 'Timestamp of actual release, independent of original commission or freeze time';
COMMENT ON COLUMN user_affiliate_ledger.guard_source_key IS 'Stable source event reference. No user credentials or raw redemption codes.';
