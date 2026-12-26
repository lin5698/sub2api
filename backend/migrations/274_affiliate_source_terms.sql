-- A balance movement also touches user_affiliates.updated_at. Only a change to
-- the binding or commission rate can invalidate an incomplete funding quote.
ALTER TABLE user_affiliates ADD COLUMN IF NOT EXISTS guard_terms_changed_at TIMESTAMPTZ;

CREATE OR REPLACE FUNCTION mark_affiliate_terms_changed() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NEW.inviter_id IS NOT NULL OR NEW.aff_rebate_rate_percent IS NOT NULL THEN
            NEW.guard_terms_changed_at := clock_timestamp();
        END IF;
    ELSIF NEW.inviter_id IS DISTINCT FROM OLD.inviter_id
       OR NEW.aff_rebate_rate_percent IS DISTINCT FROM OLD.aff_rebate_rate_percent THEN
        NEW.guard_terms_changed_at := clock_timestamp();
    END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS trg_affiliate_terms_changed ON user_affiliates;
CREATE TRIGGER trg_affiliate_terms_changed
    BEFORE INSERT OR UPDATE OF inviter_id, aff_rebate_rate_percent ON user_affiliates
    FOR EACH ROW EXECUTE FUNCTION mark_affiliate_terms_changed();
