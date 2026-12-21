-- One recognized probe per HTTP request or WebSocket turn.
CREATE TABLE ops_probe_events (
    id bigserial PRIMARY KEY,
    created_at timestamptz NOT NULL,
    group_id bigint NOT NULL,
    protocol text NOT NULL,
    stream boolean NOT NULL,
    rule text NOT NULL,
    action text NOT NULL CHECK (action IN ('block', 'mark')),
    source text NOT NULL,
    request_id text NOT NULL,
    turn integer NOT NULL
);

CREATE INDEX ops_probe_events_time_idx ON ops_probe_events (created_at);
CREATE INDEX ops_probe_events_group_time_idx ON ops_probe_events (group_id, created_at);
