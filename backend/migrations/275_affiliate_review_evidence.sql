-- Preserve the facts available when a reward was flagged. Do not copy raw
-- device identifiers, IP addresses, payer details, or the IDs of other users.
ALTER TABLE user_affiliate_ledger ADD COLUMN IF NOT EXISTS guard_evidence JSONB;
