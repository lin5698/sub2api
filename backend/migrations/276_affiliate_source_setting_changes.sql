-- A bulk settings save touches updated_at even when a value did not change.
-- Keep a small change clock for the quote inputs, including deleted overrides.
-- Never copy setting values into the clock or into administrator diagnostics.
CREATE TABLE IF NOT EXISTS affiliate_source_setting_changes (
    setting_key TEXT PRIMARY KEY,
    changed_at TIMESTAMPTZ NOT NULL
);

CREATE OR REPLACE FUNCTION mark_affiliate_source_setting_change() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'UPDATE' AND OLD.key = NEW.key AND OLD.value IS NOT DISTINCT FROM NEW.value THEN
        RETURN NULL;
    END IF;
    -- On rename both the former and the new key have changed. UNION keeps a
    -- value-only update from attempting to upsert the same key twice.
    INSERT INTO affiliate_source_setting_changes (setting_key, changed_at)
    SELECT k, clock_timestamp()
      FROM (SELECT OLD.key AS k UNION SELECT NEW.key) AS affected
     WHERE k = ANY (TG_ARGV)
    ON CONFLICT (setting_key) DO UPDATE SET changed_at = EXCLUDED.changed_at;
    RETURN NULL;
END;
$$;

DROP TRIGGER IF EXISTS trg_affiliate_source_setting_change ON settings;
CREATE TRIGGER trg_affiliate_source_setting_change
    AFTER INSERT OR UPDATE OF key, value OR DELETE ON settings
    FOR EACH ROW EXECUTE FUNCTION mark_affiliate_source_setting_change(
        'affiliate_enabled', 'affiliate_rebate_rate', 'affiliate_rebate_duration_days',
        'affiliate_rebate_per_invitee_cap', 'affiliate_rebate_freeze_hours', 'affiliate_admin_recharge_enabled'
    );
