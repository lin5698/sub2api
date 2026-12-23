-- Only scheduled retention can carry a daily report across a source deletion.
-- This does not publish a repair or clear a billing quarantine. Later writes
-- change the repair generation, and removing the report expires its marker.
CREATE TABLE usage_dashboard_retained_days (
    bucket_date DATE PRIMARY KEY REFERENCES usage_dashboard_daily(bucket_date) ON DELETE CASCADE,
    timezone_name TEXT NOT NULL CHECK (timezone_name <> ''),
    generation BIGINT NOT NULL CHECK (generation > 0),
    computed_at TIMESTAMPTZ NOT NULL
);
