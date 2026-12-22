package repository

import (
	"context"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

// Both windows end at now, so only the latest overlapping quarantine end
// and the retention boundary can limit their coverage. One statement keeps
// key ownership, creation times, coverage and charges in the same snapshot.
func (r *usageLogRepository) GetUserAPIKeyUsageStats(ctx context.Context, userID int64, apiKeyIDs []int64) (map[int64]*service.UserAPIKeyUsageStats, error) {
	now := timezone.Now()
	rows, err := r.sql.QueryContext(ctx, `
		WITH coverage AS (
			SELECT GREATEST(raw_safe_from, (
				SELECT MAX(day_end) FROM usage_stats_repair_days
				WHERE state = 'quarantine' AND day_start < $3 AND day_end > $4
			)) AS safe_from
			FROM usage_stats_repair_control WHERE id = 1 AND timezone_name = $6
		)
		SELECT k.id,
			CASE WHEN $7 OR GREATEST(k.created_at, $5) >= (SELECT safe_from FROM coverage)
				THEN COALESCE(SUM(ul.actual_cost) FILTER (WHERE ul.created_at >= $5), 0) END,
			CASE WHEN $7 OR GREATEST(k.created_at, $4) >= (SELECT safe_from FROM coverage)
				THEN COALESCE(SUM(ul.actual_cost), 0) END
		FROM api_keys k
		LEFT JOIN usage_logs ul ON ul.api_key_id = k.id AND ul.user_id = k.user_id
			AND ul.created_at >= GREATEST(k.created_at, $4) AND ul.created_at < $3
		WHERE k.user_id = $1 AND k.id = ANY($2) AND k.deleted_at IS NULL
		GROUP BY k.id, k.created_at`,
		userID, pq.Array(apiKeyIDs), now, now.AddDate(0, 0, -30), timezone.StartOfDay(now), timezone.Name(), usagestats.IsLocalUsage(ctx))
	if err != nil {
		return nil, err
	}
	stats := make(map[int64]*service.UserAPIKeyUsageStats, len(apiKeyIDs))
	for rows.Next() {
		var item service.UserAPIKeyUsageStats
		if err := rows.Scan(&item.APIKeyID, &item.TodayActualCost, &item.TotalActualCost); err != nil {
			return nil, errors.Join(err, rows.Close())
		}
		stats[item.APIKeyID] = &item
	}
	return stats, rows.Err()
}
