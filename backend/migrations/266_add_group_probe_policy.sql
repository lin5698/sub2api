ALTER TABLE groups
    ADD COLUMN IF NOT EXISTS probe_mark_only boolean NOT NULL DEFAULT false;
