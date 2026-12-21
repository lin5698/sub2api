//go:build unit

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestReview29DashboardAcceptBoundaryDay(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db := review29DB(t)
	ctx := context.Background()
	day := time.Date(2026, 8, 14, 0, 0, 0, 0, timezone.Location())
	today := day.AddDate(0, 0, 2)
	repo := newUsageLogRepositoryWithSQL(nil, db)
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET raw_safe_from='2026-08-14 06:00+08';
		INSERT INTO usage_logs(created_at,input_tokens,output_tokens,cache_creation_tokens,cache_read_tokens,total_cost,actual_cost,duration_ms) VALUES
			('2026-08-13 23:59:59+08',100,100,0,0,100,100,100),
			('2026-08-14 00:00:00+08',1,2,1,0,4,2.0000000001,100),
			('2026-08-14 23:59:59+08',2,3,0,1,5,3,300),
			('2026-08-15 00:00:00+08',4,3,0,0,6,9,50);
		INSERT INTO usage_dashboard_daily(bucket_date,total_requests,input_tokens,output_tokens,total_cost,actual_cost,account_cost,total_duration_ms) VALUES
			('2026-08-14',99,90,90,999,99,999,999),
			('2026-08-15',1,4,3,6,9,6,50);
		UPDATE usage_stats_repair_days SET state='clean', applied_generation=generation
			WHERE day_start='2026-08-15 00:00:00+08'`)

	preview, err := AcceptDashboardDay(ctx, db, day, nil)
	require.NoError(t, err)
	require.Equal(t, DashboardDaySummary{Requests: 2, Tokens: 10, ActualCost: "5.0000000001"}, preview)
	for _, wrong := range []DashboardDaySummary{
		{3, 10, "5.0000000001"}, {2, 11, "5.0000000001"}, {2, 10, "5.0000000002"},
	} {
		_, err = AcceptDashboardDay(ctx, db, day, &wrong)
		require.ErrorContains(t, err, "totals differ")
	}
	_, err = AcceptDashboardDay(ctx, db, day.AddDate(0, 0, -1), nil)
	require.Error(t, err, "an older quarantine must not be accepted")
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET timezone_name='UTC'`)
	_, err = AcceptDashboardDay(ctx, db, day, nil)
	require.Error(t, err)
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET timezone_name='Asia/Shanghai';
		ALTER TABLE usage_dashboard_daily ADD CONSTRAINT reject_rebuild CHECK (total_requests<>2)`)
	_, err = AcceptDashboardDay(ctx, db, day, &preview)
	require.ErrorContains(t, err, "reject_rebuild")
	review29Exec(t, db, `ALTER TABLE usage_dashboard_daily DROP CONSTRAINT reject_rebuild`)
	var requests int64
	require.NoError(t, db.QueryRow(`SELECT total_requests FROM usage_dashboard_daily WHERE bucket_date='2026-08-14'`).Scan(&requests))
	require.Equal(t, int64(99), requests, "a failed rebuild must roll back the bucket deletion")

	for i := 0; i < 2; i++ {
		accepted, err := AcceptDashboardDay(ctx, db, day, &preview)
		require.NoError(t, err)
		require.Equal(t, preview, accepted)
	}
	require.NoError(t, db.QueryRow(`SELECT SUM(total_requests) FROM usage_dashboard_hourly`).Scan(&requests))
	require.Equal(t, int64(2), requests)
	// Scanning the same blocked day from the group rollup job is not a log edit.
	require.NoError(t, quarantineUsageRepairDay(ctx, db, day, day.AddDate(0, 0, 1), "raw_history_incomplete"))
	require.ErrorIs(t, repo.CheckUsageStatsAvailable(ctx, day, today), service.ErrUsageStatsIncomplete)
	var stats DashboardStats
	require.NoError(t, repo.fillDashboardUsageStatsAggregated(ctx, &stats, today, today.Add(time.Hour)))
	require.False(t, stats.UsageAvailability.Total, "acceptance does not certify all-time history")
	totals := stats.VerifiedTotals
	require.NotNil(t, totals)
	require.Equal(t, "2026-08-14", totals.AcceptedDate)
	require.Equal(t, totals.AcceptedDate, totals.StartDate)
	require.Equal(t, "2026-08-15", totals.EndDate)
	require.Equal(t, int64(3), totals.TotalRequests)
	require.Equal(t, int64(17), totals.TotalTokens)
	require.Equal(t, float64(15), totals.TotalCost)
	require.InDelta(t, 14.0000000001, totals.TotalActualCost, 1e-11)
	require.Equal(t, float64(15), totals.TotalAccountCost)
	require.Equal(t, float64(150), totals.AverageDurationMs)

	review29Exec(t, db, `UPDATE usage_logs SET duration_ms=200 WHERE created_at='2026-08-14 00:00:00+08'`)
	totals, err = repo.verifiedDashboardTotals(ctx, today)
	require.NoError(t, err)
	require.NotNil(t, totals)
	require.Empty(t, totals.AcceptedDate, "a later detail change revokes the published day")
	require.Equal(t, int64(1), totals.TotalRequests)
}
