-- Keep the bounded retry sweep independent of historical payment audit volume.
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_payment_audit_affiliate_queue
    ON payment_audit_logs (id)
    WHERE action IN ('AFFILIATE_REBATE_QUEUED', 'AFFILIATE_REFUND_QUEUED');
