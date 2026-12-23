//go:build unit

package repository

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/stretchr/testify/require"
)

func TestDashboardRetainedDailyPostgres(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db := review29DB(t)
	// The first log is partway through an hour. An earlier hour and a
	// later, complete hour are both still present in dashboard history.
	review29Exec(t, db, `SET TIME ZONE 'UTC';
    CREATE TABLE users(id bigint PRIMARY KEY, created_at timestamptz, deleted_at timestamptz);
    CREATE TABLE api_keys(id bigint, user_id bigint, status text, deleted_at timestamptz);
    CREATE TABLE accounts(id bigint, status text, schedulable bool, rate_limited_at timestamptz,
        rate_limit_reset_at timestamptz, overload_until timestamptz, deleted_at timestamptz);
    UPDATE usage_stats_repair_control SET raw_safe_from='2020-06-05 00:00+08';
    INSERT INTO usage_logs(created_at,input_tokens,output_tokens,cache_creation_tokens,cache_read_tokens,total_cost,actual_cost,account_stats_cost,account_rate_multiplier,duration_ms) VALUES
    ('2020-06-02 21:20+08',1,2,3,4,0.5,0.2,0.1,2,10),
    ('2020-06-02 23:15+08',2,4,6,8,1,0.4,0.2,2,20),
    ('2020-06-03 00:00+08',3,6,9,12,1.5,0.6,0.3,2,30),
    ('2020-06-05 10:00+08',4,8,12,16,2,0.8,0.4,2,40),
    ('2020-06-06 11:58+08',5,10,15,20,2.5,1,0.5,2,50),
    ('2020-06-06 12:00+08',999,0,0,0,999,999,999,1,999);
    -- Legacy reports predate the repair queue. A real tracked clean day
    -- remains separately reportable through the strict window.
    DELETE FROM usage_stats_repair_days WHERE day_start<'2020-06-05 00:00+08';
    UPDATE usage_stats_repair_days SET state='clean',applied_generation=generation WHERE day_start='2020-06-05 00:00+08';
    INSERT INTO usage_dashboard_hourly(bucket_start,total_requests,input_tokens,output_tokens,cache_creation_tokens,cache_read_tokens,total_cost,actual_cost,account_cost,total_duration_ms,active_users) VALUES
    ('2020-06-01 01:00+08',5,10,20,30,40,5,2,2,1000,1),
    ('2020-06-02 01:00+08',3,6,12,18,24,3,1.2,1.2,60,1),
    ('2020-06-02 21:00+08',2,3,6,9,12,1.5,0.6,0.6,30,1),
    ('2020-06-02 23:00+08',1,2,4,6,8,1,0.4,0.4,20,1),
    ('2020-06-03 00:00+08',1,3,6,9,12,1.5,0.6,0.6,30,1),
    ('2020-06-05 10:00+08',1,4,8,12,16,2,0.8,0.8,40,1),
    ('2020-06-06 10:00+08',999,999,0,0,0,999,999,999,999,1);
    INSERT INTO usage_dashboard_daily(bucket_date,total_requests,input_tokens,output_tokens,cache_creation_tokens,cache_read_tokens,total_cost,actual_cost,account_cost,total_duration_ms,active_users)
    SELECT (bucket_start AT TIME ZONE 'Asia/Shanghai')::date,sum(total_requests),sum(input_tokens),sum(output_tokens),sum(cache_creation_tokens),sum(cache_read_tokens),sum(total_cost),sum(actual_cost),sum(account_cost),sum(total_duration_ms),1 FROM usage_dashboard_hourly GROUP BY 1;
    INSERT INTO usage_dashboard_daily_users SELECT bucket_date,1 FROM usage_dashboard_daily;
    INSERT INTO usage_dashboard_daily(bucket_date,total_requests,input_tokens) VALUES('2020-05-30',999,999);`)
	repo := newUsageLogRepositoryWithSQL(nil, db)
	ctx := usagestats.WithLocalUsage(context.Background())
	today := time.Date(2020, 6, 6, 0, 0, 0, 0, timezone.Location())
	read := func(t *testing.T, ctx context.Context) DashboardStats {
		t.Helper()
		var stats DashboardStats
		require.NoError(t, repo.fillDashboardUsageStatsAggregated(ctx, &stats, today, today.Add(12*time.Hour-time.Second)))
		return stats
	}
	days := func(t *testing.T, stats DashboardStats) int {
		t.Helper()
		b, err := json.Marshal(stats)
		require.NoError(t, err)
		var payload struct {
			Days int `json:"archived_daily_days"`
		}
		require.NoError(t, json.Unmarshal(b, &payload))
		return payload.Days
	}
	t.Run("whole days combine once and include the boundary midnight", func(t *testing.T) {
		s := read(t, ctx)
		require.Equal(t, 2, days(t, s))
		require.Equal(t, int64(14), s.TotalRequests)
		require.Equal(t, int64(33), s.TotalInputTokens)
		require.Equal(t, int64(66), s.TotalOutputTokens)
		require.Equal(t, int64(99), s.TotalCacheCreationTokens)
		require.Equal(t, int64(132), s.TotalCacheReadTokens)
		require.Equal(t, int64(330), s.TotalTokens)
		require.InDelta(t, 16.5, s.TotalCost, 1e-10)
		require.InDelta(t, 6.6, s.TotalActualCost, 1e-10)
		require.InDelta(t, 6.6, s.TotalAccountCost, 1e-10)
		require.InDelta(t, 1230.0/14, s.AverageDurationMs, 1e-10)
		require.Equal(t, int64(1), s.TodayRequests)
		require.Equal(t, int64(50), s.TodayTokens)
		require.Equal(t, int64(1), s.ActiveUsers)
		require.Equal(t, int64(1), s.HourlyActiveUsers)
		require.Equal(t, int64(3), s.Tpm)
		require.False(t, s.UsageAvailability.Total)
		require.Equal(t, "raw_history_incomplete", s.UsageAvailability.Reasons["total"])
		require.NotNil(t, s.VerifiedTotals)
		require.Equal(t, int64(1), s.VerifiedTotals.TotalRequests)
		require.Equal(t, int64(40), s.VerifiedTotals.TotalTokens)
	})
	t.Run("strict and exact ranges do not use archive", func(t *testing.T) {
		require.Zero(t, days(t, read(t, context.Background())))
		selected, err := repo.GetDashboardStatsWithRange(ctx, today.AddDate(0, 0, -5), today.AddDate(0, 0, -3))
		require.NoError(t, err)
		require.Zero(t, days(t, *selected))
		require.Equal(t, int64(2), selected.TotalRequests)
		require.Equal(t, int64(30), selected.TotalTokens)
	})
	// Run each fault in its own transaction so the production triggers fire
	// without leaking an intentionally inconsistent fixture into other cases.
	for _, tc := range []struct {
		name, change string
		days         int
		requests     int64
	}{
		{"daily hourly disagreement", `UPDATE usage_dashboard_daily SET total_cost=90 WHERE bucket_date='2020-06-01'`, 1, 9},
		{"incomplete active user index", `DELETE FROM usage_dashboard_daily_users WHERE bucket_date='2020-06-01'`, 1, 9},
		{"not closed at computation", `UPDATE usage_dashboard_daily SET computed_at='2020-06-01 15:00+08' WHERE bucket_date='2020-06-01'`, 1, 9},
		{"quarantined history", `INSERT INTO usage_stats_repair_days(timezone_name,day_start,day_end,generation,state,reason_code) VALUES('Asia/Shanghai','2020-06-01 00:00+08','2020-06-02 00:00+08',1,'quarantine','billing_usage_gap')`, 1, 9},
		{"stale publication generation", `INSERT INTO usage_stats_repair_days(timezone_name,day_start,day_end,generation,applied_generation,state) VALUES('Asia/Shanghai','2020-06-01 00:00+08','2020-06-02 00:00+08',2,1,'clean')`, 1, 9},
		{"unmatched surviving hour", `UPDATE usage_dashboard_hourly SET input_tokens=input_tokens+1 WHERE bucket_start='2020-06-02 23:00+08'; UPDATE usage_dashboard_daily SET input_tokens=input_tokens+1 WHERE bucket_date='2020-06-02'`, 1, 10},
		{"first hour smaller than surviving log", `UPDATE usage_dashboard_hourly SET input_tokens=0 WHERE bucket_start='2020-06-02 21:00+08'; UPDATE usage_dashboard_daily SET input_tokens=input_tokens-3 WHERE bucket_date='2020-06-02'`, 1, 10},
		{"new write cannot be masked by the old boundary report", `INSERT INTO usage_logs(created_at,input_tokens) VALUES('2020-06-02 23:30+08',1)`, 1, 11},
		{"orphan marker cannot cover a late write", `INSERT INTO usage_logs(created_at,input_tokens) VALUES('2020-06-02 23:30+08',1); DELETE FROM usage_stats_repair_days WHERE day_start='2020-06-02 00:00+08'; INSERT INTO usage_dashboard_retained_days SELECT bucket_date,'Asia/Shanghai',1,computed_at FROM usage_dashboard_daily WHERE bucket_date='2020-06-02'`, 1, 11},
		{"orphan marker is not a legacy report", `INSERT INTO usage_dashboard_retained_days SELECT bucket_date,'Asia/Shanghai',1,computed_at FROM usage_dashboard_daily WHERE bucket_date='2020-06-01'`, 1, 9},
		{"clean day cannot revive an earlier expiry", `INSERT INTO usage_logs(created_at,input_tokens) VALUES('2020-06-02 23:30+08',1); UPDATE usage_stats_repair_days SET state='clean',generation=2,applied_generation=2 WHERE day_start='2020-06-02 00:00+08'; INSERT INTO usage_dashboard_retained_days SELECT bucket_date,'Asia/Shanghai',1,computed_at FROM usage_dashboard_daily WHERE bucket_date='2020-06-02'`, 1, 11},
		{"fully retained boundary day", `INSERT INTO usage_logs(created_at,input_tokens,output_tokens,cache_creation_tokens,cache_read_tokens,total_cost,actual_cost,account_stats_cost,duration_ms) VALUES ('2020-06-02 01:01+08',2,4,6,8,1,0.4,0.4,20),('2020-06-02 01:02+08',2,4,6,8,1,0.4,0.4,20),('2020-06-02 01:03+08',2,4,6,8,1,0.4,0.4,20),('2020-06-02 21:01+08',2,4,6,8,1,0.4,0.4,20); DELETE FROM usage_stats_repair_days WHERE day_start<'2020-06-05 00:00+08'`, 1, 14},
		{"isolated older log leaves later archive intact", `INSERT INTO usage_logs(created_at,input_tokens) VALUES('2020-05-01 10:30+08',1)`, 2, 15},
		{"earlier complete report leaves later mixed day intact", `
			INSERT INTO usage_logs(created_at,input_tokens,output_tokens,cache_creation_tokens,cache_read_tokens,total_cost,actual_cost,account_stats_cost,duration_ms)
			VALUES ('2020-05-01 10:30+08',7,8,9,10,1.25,0.5,0.5,70);
			DELETE FROM usage_stats_repair_days WHERE day_start='2020-05-01 00:00+08';
			INSERT INTO usage_dashboard_hourly(bucket_start,total_requests,input_tokens,output_tokens,cache_creation_tokens,cache_read_tokens,total_cost,actual_cost,account_cost,total_duration_ms,active_users)
			VALUES ('2020-05-01 10:00+08',1,7,8,9,10,1.25,0.5,0.5,70,1);
			INSERT INTO usage_dashboard_daily(bucket_date,total_requests,input_tokens,output_tokens,cache_creation_tokens,cache_read_tokens,total_cost,actual_cost,account_cost,total_duration_ms,active_users)
			VALUES ('2020-05-01',1,7,8,9,10,1.25,0.5,0.5,70,1);
			INSERT INTO usage_dashboard_daily_users VALUES ('2020-05-01',1)`, 2, 15},
		{"nonconsecutive mixed days preserve intervening raw day", `
			INSERT INTO usage_logs(created_at,input_tokens) VALUES ('2020-06-04 08:12+08',1),('2020-06-04 12:00+08',2);
			DELETE FROM usage_stats_repair_days WHERE day_start='2020-06-04 00:00+08';
			INSERT INTO usage_dashboard_hourly(bucket_start,total_requests,input_tokens,active_users)
			VALUES ('2020-06-04 08:00+08',3,4,1),('2020-06-04 12:00+08',1,2,1);
			INSERT INTO usage_dashboard_daily(bucket_date,total_requests,input_tokens,active_users) VALUES ('2020-06-04',4,6,1);
			INSERT INTO usage_dashboard_daily_users VALUES ('2020-06-04',1)`, 3, 18},
		{"older hourlies expired", `DELETE FROM usage_dashboard_hourly WHERE bucket_start < '2020-06-02 12:00+08'`, 2, 14},
		{"all hourlies expired, keep logs on mixed day", `DELETE FROM usage_dashboard_hourly`, 1, 10},
		{"two independently rounded hours", `UPDATE usage_dashboard_daily SET account_cost=account_cost-0.0000000001 WHERE bucket_date='2020-06-02'`, 2, 14},
		{"account cost change beyond rounding", `UPDATE usage_dashboard_daily SET account_cost=account_cost-0.0000000002 WHERE bucket_date='2020-06-02'`, 1, 10},
		{"manual deletion invalidates remaining report", `DELETE FROM usage_logs WHERE created_at < '2020-06-03 00:00+08'`, 1, 8},
		{"timezone mismatch", `UPDATE usage_stats_repair_control SET timezone_name='UTC'`, 0, 5},
		{"no control", `DELETE FROM usage_stats_repair_control`, 0, 5},
		{"trusted logs take precedence", `UPDATE usage_stats_repair_control SET raw_safe_from='2020-05-01 00:00+08'`, 0, 5},
		{"no remaining logs", `TRUNCATE usage_logs; DELETE FROM usage_stats_repair_days`, 3, 12},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx, err := db.BeginTx(ctx, nil)
			require.NoError(t, err)
			defer func() { _ = tx.Rollback() }()
			_, err = tx.Exec(tc.change)
			require.NoError(t, err)
			r := newUsageLogRepositoryWithSQL(nil, tx)
			var s DashboardStats
			require.NoError(t, r.fillDashboardUsageStatsAggregated(ctx, &s, today, today.Add(12*time.Hour-time.Second)))
			require.Equal(t, tc.days, days(t, s))
			require.Equal(t, tc.requests, s.TotalRequests)
		})
	}
}
