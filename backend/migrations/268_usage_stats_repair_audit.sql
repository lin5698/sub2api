-- The decision file contains evidence references and digests, never raw billing credentials.
-- Reversals append an event pointing to the reviewed publication; they do not rewrite history.
CREATE TABLE usage_stats_repair_audit (
    id BIGSERIAL PRIMARY KEY,
    timezone_name TEXT NOT NULL,
    day_start TIMESTAMPTZ NOT NULL,
    day_end TIMESTAMPTZ NOT NULL,
    operation TEXT NOT NULL CHECK (operation IN ('apply', 'rollback', 'rebuild')),
    operator_name TEXT NOT NULL CHECK (btrim(operator_name) <> ''),
    prior_state TEXT NOT NULL,
    prior_reason_code TEXT NOT NULL,
    prior_generation BIGINT NOT NULL,
    prior_applied_generation BIGINT NOT NULL,
    generation BIGINT NOT NULL,
    plan JSONB NOT NULL,
    fingerprint TEXT NOT NULL,
    before_totals JSONB NOT NULL,
    after_totals JSONB NOT NULL,
    bucket_backup JSONB NOT NULL,
    restored_ids BIGINT[] NOT NULL,
    reverses_id BIGINT UNIQUE REFERENCES usage_stats_repair_audit(id),
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    CHECK ((operation = 'rollback') = (reverses_id IS NOT NULL))
);

-- Rebuilding usage aggregates never clears the separate billing quarantine.
CREATE UNIQUE INDEX usage_stats_repair_handled_generation
    ON usage_stats_repair_audit (timezone_name, day_start, generation)
    WHERE operation IN ('rebuild', 'rollback');
