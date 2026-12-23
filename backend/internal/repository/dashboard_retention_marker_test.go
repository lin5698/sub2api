//go:build unit

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/stretchr/testify/require"
)

func TestDashboardRetentionMarkerPostgres(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db := review29DB(t)
	ctx := usagestats.WithLocalUsage(context.Background())
	day := time.Date(2020, 6, 9, 0, 0, 0, 0, timezone.Location())
	repo := newUsageLogRepositoryWithSQL(nil, db)
	// Retention removes rows in batches even within one hour. Replacing
	// only some batches, or reviving a stale marker, would corrupt totals.
	review29Exec(t, db, `SET TIME ZONE 'UTC';
        UPDATE usage_stats_repair_control SET raw_safe_from='2020-05-01 00:00+08';
        INSERT INTO usage_logs(created_at,input_tokens) SELECT '2020-06-01 10:00+08'::timestamptz,1 FROM generate_series(1,10001);
        INSERT INTO usage_logs(created_at,input_tokens) SELECT ('2020-06-01 11:00+08'::timestamptz + n * interval '1 day'),1 FROM generate_series(1,7) n;
        INSERT INTO usage_dashboard_hourly(bucket_start,total_requests,input_tokens,active_users)
            SELECT date_trunc('hour',created_at),count(*),sum(input_tokens),1 FROM usage_logs GROUP BY 1;
        INSERT INTO usage_dashboard_daily(bucket_date,total_requests,input_tokens,active_users)
            SELECT (created_at AT TIME ZONE 'Asia/Shanghai')::date,count(*),sum(input_tokens),1 FROM usage_logs GROUP BY 1;
        INSERT INTO usage_dashboard_daily_users SELECT bucket_date,1 FROM usage_dashboard_daily;
        DELETE FROM usage_stats_repair_days WHERE day_start='2020-06-02 00:00+08';
        UPDATE usage_stats_repair_days SET state='clean',applied_generation=generation WHERE day_start IN ('2020-06-01 00:00+08','2020-06-08 00:00+08');
        UPDATE usage_stats_repair_days SET state='quarantine',reason_code='billing_usage_gap' WHERE day_start IN ('2020-06-03 00:00+08','2020-06-04 00:00+08');
        INSERT INTO usage_stats_repair_audit (timezone_name,day_start,day_end,operation,operator_name,prior_state,prior_reason_code,prior_generation,
            prior_applied_generation,generation,plan,fingerprint,before_totals,after_totals,bucket_backup,restored_ids)
        SELECT timezone_name,day_start,day_end,'rebuild','test',state,reason_code,generation,0,generation,'{}','fixture','{}','{}','{}','{}'
            FROM usage_stats_repair_days WHERE day_start='2020-06-03 00:00+08';
        UPDATE usage_stats_repair_days SET state='clean',applied_generation=0 WHERE day_start='2020-06-06 00:00+08';
        UPDATE usage_dashboard_daily SET computed_at='2020-06-07 17:00+08' WHERE bucket_date='2020-06-07';
        DELETE FROM usage_stats_repair_days WHERE day_start='2020-06-07 00:00+08';`)
	read := func(wantDays, wantRequests int64) {
		t.Helper()
		var stats DashboardStats
		require.NoError(t, repo.fillDashboardUsageStatsAggregated(ctx, &stats, day, day.Add(time.Hour)))
		require.Equal(t, wantDays, stats.ArchivedDailyDays)
		require.Equal(t, wantRequests, stats.TotalRequests)
		require.Equal(t, wantRequests, stats.TotalTokens)
		require.False(t, stats.UsageAvailability.Total)
	}
	expire := func(want int64) {
		t.Helper()
		deleted, err := cleanupUsageLogsBatchWithRollupInvalidation(ctx, db, day)
		require.NoError(t, err)
		require.Equal(t, want, deleted)
	}
	expire(usageLogsCleanupBatchSize)
	read(1, 10008)
	// Legacy, published and rebuilt days survive. A dirty day, stale
	// generation, unchecked billing gap and unfinished report do not.
	expire(8)
	expire(0)
	read(4, 10004)
	var result bool
	require.NoError(t, db.QueryRow(`SELECT COUNT(*)=4 AND BOOL_AND(m.generation=q.generation AND m.computed_at=d.computed_at AND q.state='quarantine')
        AND BOOL_OR(m.bucket_date='2020-06-01' AND m.generation=3) AND BOOL_OR(m.bucket_date='2020-06-03' AND q.reason_code='billing_usage_gap')
        FROM usage_dashboard_retained_days m JOIN usage_dashboard_daily d USING(bucket_date)
        JOIN usage_stats_repair_days q ON q.timezone_name=m.timezone_name AND q.day_start=m.bucket_date::timestamp AT TIME ZONE m.timezone_name`).Scan(&result))
	require.True(t, result)
	review29Exec(t, db, `INSERT INTO usage_logs(created_at,input_tokens) VALUES('2020-06-01 09:00+08',1)`)
	read(3, 4)
	expire(1)
	read(3, 3)
	review29Exec(t, db, `UPDATE usage_dashboard_daily SET computed_at=computed_at+interval '1 second' WHERE bucket_date='2020-06-03'`)
	read(2, 2)
	review29Exec(t, db, `DELETE FROM usage_dashboard_daily WHERE bucket_date='2020-06-02'`)
	read(1, 1)
	require.NoError(t, db.QueryRow(`SELECT NOT EXISTS(SELECT FROM usage_dashboard_retained_days WHERE bucket_date='2020-06-02')`).Scan(&result))
	require.True(t, result)
}
