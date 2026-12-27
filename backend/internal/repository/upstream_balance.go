package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

type upstreamBalanceRepository struct{ db *sql.DB }

func NewUpstreamBalanceRepository(db *sql.DB) service.UpstreamBalanceRepository {
	return &upstreamBalanceRepository{db: db}
}

func (r *upstreamBalanceRepository) Configs(ctx context.Context, accountIDs []int64) (map[int64]service.UpstreamBalanceConfig, error) {
	result := make(map[int64]service.UpstreamBalanceConfig, len(accountIDs))
	if len(accountIDs) == 0 {
		return result, nil
	}
	rows, err := r.db.QueryContext(ctx, `
        SELECT c.account_id, c.version, c.template, c.source_key, c.binding,
               c.threshold, c.interval_minutes, c.user_id, c.encrypted_token
        FROM account_upstream_balances c
        JOIN accounts a ON a.id = c.account_id AND a.deleted_at IS NULL
        WHERE c.account_id = ANY($1)`, pq.Array(accountIDs))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var c service.UpstreamBalanceConfig
		if err := rows.Scan(&c.AccountID, &c.Version, &c.Template, &c.SourceKey, &c.Binding,
			&c.Threshold, &c.IntervalMinutes, &c.UserID, &c.EncryptedToken); err != nil {
			return nil, err
		}
		result[c.AccountID] = c
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

func (r *upstreamBalanceRepository) Snapshots(ctx context.Context, keys []string) (map[string]service.UpstreamBalanceSnapshot, error) {
	result := make(map[string]service.UpstreamBalanceSnapshot, len(keys))
	if len(keys) == 0 {
		return result, nil
	}
	rows, err := r.db.QueryContext(ctx, `
        SELECT s.source_key, s.reading, s.checked_at, s.success_at, s.retry_at, s.error_code
        FROM upstream_balance_snapshots s
        WHERE s.source_key = ANY($1) AND EXISTS (
            SELECT 1 FROM account_upstream_balances c
            JOIN accounts a ON a.id = c.account_id AND a.deleted_at IS NULL
            WHERE c.source_key = s.source_key
        )`, pq.Array(keys))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var s service.UpstreamBalanceSnapshot
		var raw []byte
		if err := rows.Scan(&s.SourceKey, &raw, &s.CheckedAt, &s.SuccessAt, &s.RetryAt, &s.ErrorCode); err != nil {
			return nil, err
		}
		if raw != nil {
			if err := json.Unmarshal(raw, &s.Reading); err != nil {
				return nil, err
			}
		}
		result[s.SourceKey] = s
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

// Keep a versioned tombstone when disabled. A stale browser cannot recreate a
// removed configuration or accidentally reactivate its saved credentials.
func (r *upstreamBalanceRepository) SaveConfig(ctx context.Context, cfg service.UpstreamBalanceConfig, expectedVersion int64) error {
	if cfg.Template == "" {
		cfg.SourceKey, cfg.Binding, cfg.IntervalMinutes = "", "", 0
	}
	if cfg.Template != "newapi" {
		cfg.UserID, cfg.EncryptedToken = 0, ""
	}
	res, err := r.db.ExecContext(ctx, `
        INSERT INTO account_upstream_balances AS c
          (account_id, template, source_key, binding, threshold, interval_minutes, user_id, encrypted_token, next_check_at)
        SELECT a.id, $2, $3, $4, $5, $6, $7, $8,
               CASE WHEN $6::integer > 0 THEN now() + make_interval(mins => $6) END
        FROM accounts a
        WHERE a.id = $1 AND a.deleted_at IS NULL
          AND ($9::bigint = 0 OR EXISTS (
              SELECT 1 FROM account_upstream_balances old WHERE old.account_id = a.id AND old.version = $9
          ))
        FOR SHARE OF a
        ON CONFLICT (account_id) DO UPDATE SET
          version = c.version + 1, template = EXCLUDED.template, source_key = EXCLUDED.source_key,
          binding = EXCLUDED.binding, threshold = EXCLUDED.threshold, interval_minutes = EXCLUDED.interval_minutes,
          user_id = EXCLUDED.user_id, encrypted_token = EXCLUDED.encrypted_token,
          next_check_at = EXCLUDED.next_check_at, claimed_until = NULL
        WHERE c.version = $9`,
		cfg.AccountID, cfg.Template, cfg.SourceKey, cfg.Binding, cfg.Threshold,
		cfg.IntervalMinutes, cfg.UserID, cfg.EncryptedToken, expectedVersion)
	return balanceWriteResult(res, err)
}

// Lock the live account and the specific configuration until the snapshot is
// committed. A failure only updates attempt metadata; it never replaces the
// last successful reading, even if the caller observed an older snapshot.
func (r *upstreamBalanceRepository) SaveSnapshot(ctx context.Context, accountID, version int64, s service.UpstreamBalanceSnapshot) error {
	var reading any
	var successAt *time.Time
	if s.ErrorCode == "" && s.Reading != nil {
		raw, err := json.Marshal(s.Reading)
		if err != nil {
			return err
		}
		reading = string(raw)
		successAt = s.SuccessAt
		if successAt == nil {
			successAt = &s.CheckedAt
		}
	}
	res, err := r.db.ExecContext(ctx, `
        INSERT INTO upstream_balance_snapshots AS s (source_key, reading, checked_at, success_at, retry_at, error_code)
        SELECT c.source_key, $4::jsonb, $5, $6, $7, $8
        FROM account_upstream_balances c
        JOIN accounts a ON a.id = c.account_id AND a.deleted_at IS NULL
        WHERE c.account_id = $1 AND c.version = $2 AND c.source_key = $3 AND c.template <> ''
        FOR SHARE OF c, a
        ON CONFLICT (source_key) DO UPDATE SET
          checked_at = EXCLUDED.checked_at, error_code = EXCLUDED.error_code, retry_at = EXCLUDED.retry_at,
          reading = COALESCE(EXCLUDED.reading, s.reading), success_at = COALESCE(EXCLUDED.success_at, s.success_at)
        WHERE s.checked_at < EXCLUDED.checked_at`,
		accountID, version, s.SourceKey, reading, s.CheckedAt, successAt, s.RetryAt, s.ErrorCode)
	return balanceWriteResult(res, err)
}

func balanceWriteResult(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return service.ErrUpstreamBalanceChanged
	}
	return nil
}

// Choose a single representative before locking: another worker must skip the
// entire wallet if the representative is busy. Only its schedule is advanced,
// so a second account can take over if the first one's binding is no longer
// valid. A short source lease bridges the time until a new snapshot arrives.
func (r *upstreamBalanceRepository) ClaimDue(ctx context.Context, now time.Time, limit int) ([]int64, error) {
	if limit <= 0 {
		return nil, nil
	}
	rows, err := r.db.QueryContext(ctx, `
        WITH candidates AS (
            SELECT DISTINCT ON (c.source_key) c.account_id, c.source_key
            FROM account_upstream_balances c
            JOIN accounts a ON a.id = c.account_id AND a.deleted_at IS NULL
            LEFT JOIN upstream_balance_snapshots s ON s.source_key = c.source_key
            WHERE c.next_check_at <= $1 AND c.interval_minutes > 0 AND c.template <> ''
              AND (s.retry_at IS NULL OR s.retry_at <= $1)
              AND (s.checked_at IS NULL OR s.checked_at + make_interval(mins => c.interval_minutes) <= $1)
              AND NOT EXISTS (
                  SELECT 1 FROM account_upstream_balances lease
                  JOIN accounts owner ON owner.id = lease.account_id AND owner.deleted_at IS NULL
                  WHERE lease.source_key = c.source_key AND lease.claimed_until > $1
              )
            ORDER BY c.source_key, c.next_check_at, c.account_id
        ), due AS (
            SELECT c.account_id
            FROM candidates k
            JOIN account_upstream_balances c USING (account_id, source_key)
            WHERE c.next_check_at <= $1
            ORDER BY c.next_check_at, c.account_id LIMIT $2
            FOR UPDATE OF c SKIP LOCKED
        )
        UPDATE account_upstream_balances c
        SET next_check_at = $1::timestamptz + make_interval(mins => c.interval_minutes),
            claimed_until = $1::timestamptz + INTERVAL '1 minute'
        FROM due WHERE c.account_id = due.account_id
        RETURNING c.account_id`, now, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return ids, nil
}
