-- Only a confirmed reservation becomes a withdraw action. Unsettled holds
-- cannot appear as cash already paid in the existing transfer reports.
ALTER TABLE user_affiliate_ledger
    ADD COLUMN IF NOT EXISTS payout_reserved_at timestamptz,
    ADD COLUMN IF NOT EXISTS payout_created_by bigint,
    ADD COLUMN IF NOT EXISTS payout_decided_at timestamptz,
    ADD COLUMN IF NOT EXISTS payout_decided_by bigint;

-- One outstanding payout per inviter lets another admin resume safely after
-- a browser is closed or a response is lost. Never auto-cancel an offline payout.
CREATE UNIQUE INDEX IF NOT EXISTS idx_ual_pending_payout
    ON user_affiliate_ledger (user_id) WHERE action = 'payout_reserved';
