//go:build unit

package repository

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestReview29DashboardContinuesAfterUpgradeGap(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db := review29DB(t)
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET raw_safe_from='2026-08-13 06:00+08';
	INSERT INTO usage_dashboard_daily(bucket_date,actual_cost) VALUES('2026-08-13',99);
	INSERT INTO usage_logs(created_at,actual_cost) VALUES('2026-08-13 10:15+08',3),('2026-08-14 10:15+08',5)`)
	loc := time.FixedZone("CST", 8*3600)
	day := time.Date(2026, 8, 14, 0, 0, 0, 0, loc)
	repo := newDashboardAggregationRepositoryWithSQL(db)
	repo.clock = func() time.Time { return day.Add(12 * time.Hour) }
	for i := 0; i < 2; i++ {
		err := repo.AggregateRange(context.Background(), day.AddDate(0, 0, -1), day.Add(11*time.Hour))
		require.ErrorIs(t, err, service.ErrUsageStatsIncomplete)
		var oldCost, newCost float64
		require.NoError(t, db.QueryRow(`SELECT actual_cost FROM usage_dashboard_daily WHERE bucket_date='2026-08-13'`).Scan(&oldCost))
		require.NoError(t, db.QueryRow(`SELECT actual_cost FROM usage_dashboard_daily WHERE bucket_date='2026-08-14'`).Scan(&newCost))
		require.Equal(t, float64(99), oldCost, "preserve the unproven old bucket")
		require.Equal(t, float64(5), newCost, "later safe days must still commit despite the earlier gap")
	}
	require.NoError(t, repo.AggregateRange(context.Background(), day, day.Add(11*time.Hour)))
}

func TestReview29DashboardReadersRejectQuarantine(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db := review29DB(t)
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET raw_safe_from='2026-08-14 06:00+08';
	INSERT INTO usage_logs(created_at,actual_cost) VALUES('2026-08-14 10:15+08',5)`)
	repo := newUsageLogRepositoryWithSQL(nil, db)
	day := time.Date(2026, 8, 14, 0, 0, 0, 0, time.FixedZone("CST", 8*3600))
	_, publicErr := repo.GetUsageTrendWithFilters(context.Background(), day, day.AddDate(0, 0, 1), "day", 0, 0, 0, 0, "", nil, nil, nil)
	require.ErrorIs(t, publicErr, service.ErrUsageStatsIncomplete, "the public entry must not fall back to incomplete raw logs")
	_, err := repo.getUsageTrendFromAggregates(context.Background(), day, day.AddDate(0, 0, 1), "day")
	require.ErrorIs(t, err, service.ErrUsageStatsIncomplete)
	stats := &DashboardStats{}
	err = repo.fillDashboardUsageStatsAggregated(context.Background(), stats, day, day.Add(12*time.Hour))
	require.NoError(t, err)
	require.False(t, stats.UsageAvailability.Total)
	require.False(t, stats.UsageAvailability.Today)
	// A later range must recover independently, without clearing the unsafe day.
	_, err = repo.getUsageTrendFromAggregates(context.Background(), day.AddDate(0, 0, 1), day.AddDate(0, 0, 2), "day")
	require.NoError(t, err)
}

func TestReview29DashboardPartialHistoryKeepsSafeToday(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db := review29DB(t)
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET raw_safe_from='2026-08-13 06:00+08';
	INSERT INTO usage_dashboard_daily(bucket_date,total_requests,actual_cost) VALUES('2026-08-13',99,999),('2026-08-14',2,5);
	INSERT INTO usage_logs(created_at,actual_cost) VALUES('2026-08-13 10:15+08',3),('2026-08-14 10:15+08',5)`)
	day := time.Date(2026, 8, 14, 0, 0, 0, 0, time.FixedZone("CST", 8*3600))
	repo := newUsageLogRepositoryWithSQL(nil, db)
	stats := &DashboardStats{}
	require.NoError(t, repo.fillDashboardUsageStatsAggregated(context.Background(), stats, day, day.Add(12*time.Hour)))
	require.False(t, stats.UsageAvailability.Total)
	require.True(t, stats.UsageAvailability.Today)
	require.Equal(t, float64(5), stats.TodayActualCost)
	require.Zero(t, stats.TotalActualCost, "do not read the preserved unproven bucket")
	// An upgrade-day insert must hide only that day's metrics, not entity cards.
	require.NoError(t, repo.fillDashboardUsageStatsAggregated(context.Background(), stats, day.AddDate(0, 0, -1), day.Add(-12*time.Hour)))
	require.False(t, stats.UsageAvailability.Today)
	require.False(t, stats.UsageAvailability.Performance)
	// A raw chart range after the gap remains independently available.
	require.NoError(t, repo.CheckUsageStatsAvailable(context.Background(), day, day.AddDate(0, 0, 1)))
	require.ErrorIs(t, repo.CheckUsageStatsAvailable(context.Background(), day.AddDate(0, 0, -1), day), service.ErrUsageStatsIncomplete)
	// Exercise the public aggregated and aggregation-disabled dashboard entries,
	// including entity cards, against actual SQL rather than mocked responses.
	review29Exec(t, db, `CREATE TABLE users(created_at timestamptz, deleted_at timestamptz);
	CREATE TABLE api_keys(status text, deleted_at timestamptz);
	CREATE TABLE accounts(status text, schedulable boolean, rate_limited_at timestamptz, rate_limit_reset_at timestamptz, overload_until timestamptz, deleted_at timestamptz);
	INSERT INTO users(created_at) VALUES(clock_timestamp());
	UPDATE usage_stats_repair_days SET state='clean',applied_generation=generation WHERE state='dirty'`)
	for _, raw := range []bool{false, true} {
		var got *DashboardStats
		var err error
		if raw {
			got, err = repo.GetDashboardStatsWithRange(context.Background(), day.AddDate(0, 0, -1), day.AddDate(0, 0, 1))
		} else {
			got, err = repo.GetDashboardStats(context.Background())
		}
		require.NoError(t, err)
		require.Equal(t, int64(1), got.TotalUsers)
		require.False(t, got.UsageAvailability.Total)
		require.True(t, got.UsageAvailability.Today)
		data, err := json.Marshal(got)
		require.NoError(t, err)
		var payload map[string]any
		require.NoError(t, json.Unmarshal(data, &payload))
		require.Nil(t, payload["total_actual_cost"])
		if raw {
			require.NotContains(t, payload, "verified_totals")
		} else {
			require.Contains(t, payload, "verified_totals")
			require.Equal(t, float64(5), payload["verified_totals"].(map[string]any)["total_actual_cost"])
		}
	}
	review29Exec(t, db, `DELETE FROM usage_stats_repair_control`)
	got, err := repo.GetDashboardStats(context.Background())
	require.NoError(t, err)
	require.Equal(t, int64(1), got.TotalUsers)
	require.False(t, got.UsageAvailability.Today, "missing completeness control must never become a normal zero")
}

func TestReview29DashboardSnapshotKeepsRangeCheckAndReadTogether(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db := review29DB(t)
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET raw_safe_from='2026-08-01 00:00+08';
	INSERT INTO usage_logs(created_at,actual_cost) VALUES('2026-08-14 10:15+08',5)`)
	repo := newUsageLogRepositoryWithSQL(nil, db)
	svc := service.NewDashboardService(repo, nil, nil, nil)
	day := time.Date(2026, 8, 14, 0, 0, 0, 0, time.FixedZone("CST", 8*3600))
	ctx := context.Background()
	err := svc.WithUsageStatsSnapshot(ctx, func(snapshot *service.DashboardService) error {
		require.NoError(t, snapshot.CheckUsageStatsAvailable(ctx, day, day.AddDate(0, 0, 1)))
		// Concurrent committed cleanup/correction after the range check.
		review29Exec(t, db, `UPDATE usage_logs SET actual_cost=100;
		UPDATE usage_stats_repair_days SET state='quarantine'`)
		trend, err := snapshot.GetUsageTrendWithFilters(ctx, day, day.AddDate(0, 0, 1), "day", 0, 0, 0, 0, "", nil, nil, nil)
		require.NoError(t, err)
		require.Len(t, trend, 1)
		require.Equal(t, float64(5), trend[0].ActualCost, "availability and data must come from the same committed snapshot")
		return nil
	})
	require.NoError(t, err)
	require.ErrorIs(t, svc.CheckUsageStatsAvailable(ctx, day, day.AddDate(0, 0, 1)), service.ErrUsageStatsIncomplete)
}

func TestReview29GroupSummaryCompleteness(t *testing.T) {
	for _, tc := range []struct {
		name        string
		boundary    string
		quarantined string
		unavailable bool
	}{
		{"safe", "2026-08-01 00:00+08", "", false},
		{"unmarked raw gap", "2026-08-13 06:00+08", "", true},
		{"published quarantine", "2026-08-01 00:00+08", "2026-08-12 00:00+08", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setGroupUsageRollupTestTimezone(t)
			db := review29DB(t)
			_, err := db.Exec(`UPDATE usage_stats_repair_control SET raw_safe_from=$1`, tc.boundary)
			require.NoError(t, err)
			review29Exec(t, db, `INSERT INTO groups VALUES(7);
			INSERT INTO usage_group_daily_rollups(bucket_date,group_id,actual_cost) VALUES('2026-08-12',7,10);
			INSERT INTO usage_logs(group_id,created_at,actual_cost) VALUES(7,'2026-08-13 12:00+08',5);
			UPDATE usage_group_rollup_state SET closed_before='2026-08-13'`)
			if tc.quarantined != "" {
				_, err = db.Exec(`INSERT INTO usage_stats_repair_days(timezone_name,day_start,day_end,generation,state)
				VALUES('Asia/Shanghai',$1::timestamptz,$1::timestamptz+INTERVAL '1 day',1,'quarantine')`, tc.quarantined)
				require.NoError(t, err)
			}
			day := time.Date(2026, 8, 14, 0, 0, 0, 0, time.FixedZone("CST", 8*3600))
			rows, err := newUsageLogRepositoryWithSQL(nil, db).GetAllGroupUsageSummary(context.Background(), day)
			if tc.unavailable {
				require.ErrorIs(t, err, service.ErrUsageStatsIncomplete)
				require.Nil(t, rows)
			} else {
				require.NoError(t, err)
				require.Len(t, rows, 1)
				require.Equal(t, float64(15), rows[0].TotalCost)
			}
		})
	}
}

// Production interleaving: a dirty empty day is claimed, retention of another
// day quarantines it without changing its generation, then the worker fails its
// recompute. Fail must not undo that persistent quarantine.
func TestReview29QueueFailPreservesRetentionQuarantine(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db := review29DB(t)
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET raw_safe_from='2026-08-01 00:00+08';
	INSERT INTO usage_logs(created_at) VALUES('2026-08-10 12:00+08');
	DELETE FROM usage_logs;
	INSERT INTO usage_logs(created_at) VALUES('2026-08-12 12:00+08')`)
	ctx := context.Background()
	queue := NewUsageStatsRepairQueue(db)
	claims, err := queue.ClaimDue(ctx, "worker-a", 1, time.Minute)
	require.NoError(t, err)
	require.Len(t, claims, 1)
	c := claims[0]
	require.Equal(t, "2026-08-10", service.GroupUsageDate(c.DayStart))
	cutoff := time.Date(2026, 8, 13, 0, 0, 0, 0, time.FixedZone("CST", 8*3600))
	deleted, err := cleanupUsageLogsBatchWithRollupInvalidation(ctx, db, cutoff)
	require.NoError(t, err)
	require.Equal(t, int64(1), deleted)
	require.Error(t, newDashboardAggregationRepositoryWithSQL(db).RecomputeRange(ctx, c.DayStart, c.DayEnd))
	err = queue.Fail(ctx, c.TimezoneName, c.DayStart, c.Generation, c.Owner, c.Fence, "recompute rejected", time.Second)
	require.ErrorIs(t, err, service.ErrUsageRepairLostLease)
	var state string
	require.NoError(t, db.QueryRow(`SELECT state FROM usage_stats_repair_days WHERE day_start=$1`, c.DayStart).Scan(&state))
	require.Equal(t, "quarantine", state)
}

func TestReview29RepairTriggerAndManualDeletion(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db := review29DB(t)
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET raw_safe_from='2026-08-01 00:00+08';
	INSERT INTO groups VALUES(7);
	INSERT INTO usage_logs(group_id,created_at,actual_cost) VALUES(7,'2026-08-13 12:00+08',5)`)
	ctx := context.Background()
	day := time.Date(2026, 8, 13, 0, 0, 0, 0, time.FixedZone("CST", 8*3600))
	repo := newDashboardAggregationRepositoryWithSQL(db)
	repo.clock = func() time.Time { return day.AddDate(0, 0, 1).Add(12 * time.Hour) }
	review29Exec(t, db, `UPDATE usage_group_rollup_state SET closed_before='2026-08-13'`)
	require.NoError(t, repo.AggregateRange(ctx, day, day.AddDate(0, 0, 1)))
	require.NoError(t, repo.SyncGroupUsageRollups(ctx, day.AddDate(0, 0, 1)))
	cleanup := &usageCleanupRepository{sql: db}
	count, err := cleanup.DeleteUsageLogsBatch(ctx, service.UsageCleanupFilters{StartTime: day, EndTime: day.AddDate(0, 0, 1)}, 100)
	require.NoError(t, err)
	require.Equal(t, int64(1), count)
	var state string
	require.NoError(t, db.QueryRow(`SELECT state FROM usage_stats_repair_days`).Scan(&state))
	require.Equal(t, "dirty", state, "manual deletion leaves complete source and schedules repair")
	require.NoError(t, repo.RecomputeRange(ctx, day, day.AddDate(0, 0, 1)))
	var buckets int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM usage_dashboard_daily WHERE bucket_date='2026-08-13'`).Scan(&buckets))
	require.Zero(t, buckets, "the deleted amount must disappear from the dashboard")
	var cost float64
	require.NoError(t, db.QueryRow(`SELECT COALESCE(SUM(actual_cost),0) FROM usage_group_daily_rollups`).Scan(&cost))
	require.Zero(t, cost, "the deleted amount must disappear from group totals")
	future := time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)
	count, err = cleanup.DeleteUsageLogsBatch(ctx, service.UsageCleanupFilters{StartTime: future, EndTime: future.AddDate(0, 0, 1)}, 100)
	require.NoError(t, err)
	require.Zero(t, count)
	var boundaryUnchanged bool
	require.NoError(t, db.QueryRow(`SELECT raw_safe_from='2026-08-01 00:00+08'::timestamptz AND generation=1 FROM usage_stats_repair_control`).Scan(&boundaryUnchanged))
	require.True(t, boundaryUnchanged, "a future empty manual cleanup must not change completeness")
	// P1-13: an inconsistent day_end must become explicit quarantine, rather
	// than an ON CONFLICT ... WHERE silently dropping the dirty event.
	review29Exec(t, db, `UPDATE usage_stats_repair_days SET day_end=day_end+INTERVAL '1 hour';
	INSERT INTO usage_logs(created_at) VALUES('2026-08-13 14:00+08')`)
	var reason string
	require.NoError(t, db.QueryRow(`SELECT state,reason_code FROM usage_stats_repair_days`).Scan(&state, &reason))
	require.Equal(t, "quarantine", state)
	require.Equal(t, "day_end_mismatch", reason)
}

func TestReview29QueueReclaimFencesOldWorker(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db := review29DB(t)
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET raw_safe_from='2026-08-01 00:00+08';
	INSERT INTO usage_logs(created_at) VALUES('2026-08-13 12:00+08')`)
	ctx := context.Background()
	queue := NewUsageStatsRepairQueue(db)
	first, err := queue.ClaimDue(ctx, "worker-a", 1, time.Minute)
	require.NoError(t, err)
	require.Len(t, first, 1)
	busy, err := queue.ClaimDue(ctx, "worker-b", 1, time.Minute)
	require.NoError(t, err)
	require.Empty(t, busy)
	review29Exec(t, db, `UPDATE usage_stats_repair_days SET lease_until=clock_timestamp()-INTERVAL '1 second'`)
	second, err := queue.ClaimDue(ctx, "worker-b", 1, time.Minute)
	require.NoError(t, err)
	require.Len(t, second, 1)
	a, b := first[0], second[0]
	require.Greater(t, b.Fence, a.Fence)
	require.NoError(t, queue.Ack(ctx, b.TimezoneName, b.DayStart, b.Generation, b.Owner, b.Fence))
	require.ErrorIs(t, queue.Fail(ctx, a.TimezoneName, a.DayStart, a.Generation, a.Owner, a.Fence, "stale", time.Second), service.ErrUsageRepairLostLease)
	require.ErrorIs(t, queue.Ack(ctx, a.TimezoneName, a.DayStart, a.Generation, a.Owner, a.Fence), service.ErrUsageRepairLostLease)
}

func TestReview29GroupContinuousPrefixAndExplicitReconciliation(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db := review29DB(t)
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET raw_safe_from='2026-08-01 00:00+08';
	UPDATE usage_group_rollup_state SET closed_before='2026-08-09';
	INSERT INTO groups VALUES(7);
	INSERT INTO usage_logs(group_id,created_at,actual_cost) VALUES
	(7,'2026-08-09 12:00+08',1),(7,'2026-08-10 12:00+08',2),(7,'2026-08-11 12:00+08',8);
	UPDATE usage_stats_repair_days SET state='quarantine' WHERE day_start='2026-08-11 00:00+08'`)
	ctx := context.Background()
	day := time.Date(2026, 8, 14, 0, 0, 0, 0, time.FixedZone("CST", 8*3600))
	repo := newDashboardAggregationRepositoryWithSQL(db)
	repo.clock = func() time.Time { return day.Add(12 * time.Hour) }
	for i := 0; i < 2; i++ {
		require.NoError(t, repo.SyncGroupUsageRollups(ctx, day))
		var watermark string
		require.NoError(t, db.QueryRow(`SELECT closed_before::text FROM usage_group_rollup_state`).Scan(&watermark))
		require.Equal(t, "2026-08-11", watermark, "only the complete continuous prefix is published, including on retry")
	}
	_, err := newUsageLogRepositoryWithSQL(nil, db).GetAllGroupUsageSummary(ctx, day)
	require.ErrorIs(t, err, service.ErrUsageStatsIncomplete)
	// Model an explicit operator reconciliation after the original source has
	// been verified/restored. Normal aggregation must never clear quarantine.
	review29Exec(t, db, `UPDATE usage_stats_repair_days SET state='dirty',reason_code='' WHERE day_start='2026-08-11 00:00+08'`)
	repairStart := day.AddDate(0, 0, -3)
	require.NoError(t, repo.RecomputeRange(ctx, repairStart, repairStart.AddDate(0, 0, 1)))
	rows, err := newUsageLogRepositoryWithSQL(nil, db).GetAllGroupUsageSummary(ctx, day)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, float64(11), rows[0].TotalCost)
}

func TestDashboardVerifiedTotalsOnlyIncludeConsecutivePublishedDays(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db := review29DB(t)
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET raw_safe_from='2026-08-12 06:00+08';
	INSERT INTO usage_logs(created_at,input_tokens,output_tokens,cache_creation_tokens,cache_read_tokens,total_cost,actual_cost,account_stats_cost,account_rate_multiplier,duration_ms) VALUES
	('2026-08-12 10:00+08',999,0,0,0,90,90,90,1,1),
	('2026-08-13 01:00+08',5,3,1,1,3,2,1,2,100),
	('2026-08-14 15:00+08',2,1,1,1,4,1,3,2,200),
	('2026-08-14 18:00+08',2,1,1,1,5,1,1,2,901),
	('2026-08-15 01:00+08',321,0,0,0,100,80,90,1,7000);
	INSERT INTO usage_dashboard_daily(bucket_date,total_requests,actual_cost) VALUES('2026-08-12',431,999)`)
	today := time.Date(2026, 8, 15, 0, 0, 0, 0, time.FixedZone("CST", 8*3600))
	ctx := context.Background()
	agg := newDashboardAggregationRepositoryWithSQL(db)
	require.NoError(t, agg.AggregateRange(ctx, today.AddDate(0, 0, -2), today.Add(2*time.Hour)))
	review29Exec(t, db, `UPDATE usage_stats_repair_days SET state='clean',applied_generation=generation WHERE state='dirty'`)
	repo := newUsageLogRepositoryWithSQL(nil, db)
	read := func() map[string]any {
		t.Helper()
		var stats DashboardStats
		require.NoError(t, repo.fillDashboardUsageStatsAggregated(ctx, &stats, today, today.Add(12*time.Hour)))
		data, err := json.Marshal(stats)
		require.NoError(t, err)
		var payload map[string]any
		require.NoError(t, json.Unmarshal(data, &payload))
		require.False(t, stats.UsageAvailability.Total)
		for _, field := range []string{"total_requests", "total_tokens", "total_cost", "total_actual_cost", "total_account_cost", "average_duration_ms"} {
			require.Contains(t, payload, field)
			require.Nil(t, payload[field])
		}
		return payload
	}
	got := read()
	require.Equal(t, float64(321), got["today_tokens"])
	require.Equal(t, map[string]any{
		"start_date": "2026-08-13", "end_date": "2026-08-14", "timezone": "Asia/Shanghai",
		"total_requests": float64(3), "total_tokens": float64(20), "total_cost": float64(12),
		"total_actual_cost": float64(4), "total_account_cost": float64(10), "average_duration_ms": 1201.0 / 3,
	}, got["verified_totals"])
	review29Exec(t, db, `UPDATE usage_stats_repair_days SET applied_generation=0 WHERE day_start='2026-08-13 00:00+08'`)
	require.Equal(t, "2026-08-14", read()["verified_totals"].(map[string]any)["start_date"])
	review29Exec(t, db, `UPDATE usage_stats_repair_days SET state='dirty' WHERE day_start='2026-08-14 00:00+08'`)
	require.NotContains(t, read(), "verified_totals")
	review29Exec(t, db, `UPDATE usage_stats_repair_days SET state='clean',applied_generation=generation WHERE state<>'quarantine';
	UPDATE usage_stats_repair_control SET raw_safe_from='2026-08-14 00:00+08'`)
	require.Equal(t, float64(2), read()["verified_totals"].(map[string]any)["total_requests"])
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET raw_safe_from='2026-08-14 00:01+08'`)
	require.NotContains(t, read(), "verified_totals")
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET timezone_name='UTC',raw_safe_from='2026-08-13 00:00+08'`)
	require.NotContains(t, read(), "verified_totals")
}

func TestDashboardVerifiedTotalsDoNotBridgeMissingDailyReport(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db := review29DB(t)
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET raw_safe_from='2026-08-10 12:00+08';
	INSERT INTO usage_logs(created_at) VALUES('2026-08-10 15:00+08'),('2026-08-11 15:00+08'),('2026-08-12 15:00+08'),('2026-08-13 15:00+08');
	UPDATE usage_stats_repair_days SET state='clean',applied_generation=generation WHERE state='dirty';
	INSERT INTO usage_dashboard_daily(bucket_date,total_requests) VALUES('2026-08-11',7),('2026-08-13',2)`)
	today := time.Date(2026, 8, 14, 0, 0, 0, 0, time.FixedZone("CST", 8*3600))
	var stats DashboardStats
	repo := newUsageLogRepositoryWithSQL(nil, db)
	require.NoError(t, repo.fillDashboardUsageStatsAggregated(context.Background(), &stats, today, today.Add(12*time.Hour)))
	data, err := json.Marshal(stats)
	require.NoError(t, err)
	var payload map[string]any
	require.NoError(t, json.Unmarshal(data, &payload))
	require.Contains(t, payload, "verified_totals")
	totals := payload["verified_totals"].(map[string]any)
	require.Equal(t, "2026-08-13", totals["start_date"])
	require.Equal(t, "2026-08-13", totals["end_date"])
	require.Equal(t, float64(2), totals["total_requests"])

	// A quarantined day in an earlier timezone still invalidates overlapping reports.
	review29Exec(t, db, `INSERT INTO usage_stats_repair_days(timezone_name,day_start,day_end,generation,state)
		VALUES('UTC','2026-08-12 00:00+00','2026-08-13 00:00+00',1,'quarantine')`)
	require.NoError(t, repo.fillDashboardUsageStatsAggregated(context.Background(), &stats, today, today.Add(12*time.Hour)))
	require.NotNil(t, stats.VerifiedTotals)
	require.Equal(t, "2026-08-11", stats.VerifiedTotals.EndDate)
	require.Equal(t, int64(7), stats.VerifiedTotals.TotalRequests)
}

// A quarantined day pins the global watermark. Repeating that range must not
// rewrite already-repaired days, but an actual late insert must still refresh.
func TestDashboardGapLeavesVerifiedBucketsUntouched(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db := review29DB(t)
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET raw_safe_from='2026-08-11 00:00+08';
	INSERT INTO usage_logs(created_at,actual_cost) VALUES
		('2026-08-11 13:00+08',5),('2026-08-12 13:00+08',7),
		('2026-08-13 13:00+08',11),('2026-08-14 10:00+08',13);
	UPDATE usage_stats_repair_days SET state='quarantine',reason_code='billing_usage_gap' WHERE day_start='2026-08-12 00:00+08'`)
	day := time.Date(2026, 8, 11, 0, 0, 0, 0, time.FixedZone("CST", 8*3600))
	ctx := context.Background()
	repo := newDashboardAggregationRepositoryWithSQL(db)
	now := day.Add(84 * time.Hour)
	repo.clock = func() time.Time { return now }
	require.ErrorIs(t, repo.AggregateRange(ctx, day, now), service.ErrUsageStatsIncomplete)
	review29Exec(t, db, `UPDATE usage_stats_repair_days SET state='clean',applied_generation=generation WHERE state='dirty';
	UPDATE usage_dashboard_daily SET computed_at='epoch';
	UPDATE usage_dashboard_hourly SET computed_at='epoch'`)
	require.ErrorIs(t, repo.AggregateRange(ctx, day, now), service.ErrUsageStatsIncomplete)
	var days, hours, refreshed int
	require.NoError(t, db.QueryRow(`SELECT
		(SELECT COUNT(*) FROM usage_dashboard_daily WHERE computed_at='epoch'),
		(SELECT COUNT(*) FROM usage_dashboard_hourly WHERE computed_at='epoch'),
		(SELECT COUNT(*) FROM usage_dashboard_daily WHERE bucket_date='2026-08-14' AND computed_at>'epoch')`).Scan(&days, &hours, &refreshed))
	require.Equal(t, 2, days)
	require.Equal(t, 2, hours)
	require.Equal(t, 1, refreshed)
	review29Exec(t, db, `DELETE FROM usage_dashboard_daily WHERE bucket_date='2026-08-13'`)
	require.ErrorIs(t, repo.AggregateRange(ctx, day, now), service.ErrUsageStatsIncomplete)
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM usage_dashboard_daily
		WHERE bucket_date='2026-08-13' AND actual_cost=11`).Scan(&refreshed))
	require.Equal(t, 1, refreshed, "a missing report must be rebuilt even with a clean marker")
	review29Exec(t, db, `UPDATE usage_dashboard_daily SET computed_at='epoch'`)
	review29Exec(t, db, `INSERT INTO usage_logs(created_at,actual_cost) VALUES('2026-08-11 13:30+08',18);
	UPDATE usage_stats_repair_days SET applied_generation=0 WHERE day_start='2026-08-13 00:00+08'`)
	require.ErrorIs(t, repo.AggregateRange(ctx, day, now), service.ErrUsageStatsIncomplete)
	var amount float64
	require.NoError(t, db.QueryRow(`SELECT SUM(actual_cost),COUNT(*) FILTER (WHERE computed_at>'epoch')
		FROM usage_dashboard_daily WHERE bucket_date<'2026-08-14'`).Scan(&amount, &refreshed))
	require.Equal(t, 34.0, amount)
	require.Equal(t, 2, refreshed)

	review29Exec(t, db, `UPDATE usage_stats_repair_days SET state='clean',applied_generation=generation WHERE day_start='2026-08-11 00:00+08';
	UPDATE usage_dashboard_daily SET computed_at='epoch'`)
	require.NoError(t, repo.AggregateRange(ctx, day, day.AddDate(0, 0, 1)))
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM usage_dashboard_daily
		WHERE bucket_date='2026-08-11' AND computed_at>'epoch'`).Scan(&refreshed))
	require.Equal(t, 1, refreshed, "ordinary backfills still rebuild a clean day")
}

func TestReview29DashboardVerifiedTotalsOnlyIncludeConsecutivePublishedDays(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db := review29DB(t)
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET raw_safe_from='2026-08-12 06:00+08';
	INSERT INTO usage_logs(created_at,input_tokens,output_tokens,cache_creation_tokens,cache_read_tokens,total_cost,actual_cost,account_stats_cost,account_rate_multiplier,duration_ms) VALUES
	('2026-08-12 10:00+08',999,0,0,0,90,90,90,1,1),
	('2026-08-13 01:00+08',5,3,1,1,3,2,1,2,100),
	('2026-08-14 15:00+08',2,1,1,1,4,1,3,2,200),
	('2026-08-14 18:00+08',2,1,1,1,5,1,1,2,900),
	('2026-08-15 01:00+08',321,0,0,0,100,80,90,1,7000);
	INSERT INTO usage_dashboard_daily(bucket_date,total_requests,actual_cost) VALUES('2026-08-12',21,999)`)
	today := time.Date(2026, 8, 15, 0, 0, 0, 0, time.FixedZone("CST", 8*3600))
	ctx := context.Background()
	agg := newDashboardAggregationRepositoryWithSQL(db)
	require.NoError(t, agg.AggregateRange(ctx, today.AddDate(0, 0, -2), today.Add(2*time.Hour)))
	review29Exec(t, db, `UPDATE usage_stats_repair_days SET state='clean',applied_generation=generation WHERE state='dirty'`)
	repo := newUsageLogRepositoryWithSQL(nil, db)
	read := func() map[string]any {
		t.Helper()
		var stats DashboardStats
		require.NoError(t, repo.fillDashboardUsageStatsAggregated(ctx, &stats, today, today.Add(12*time.Hour)))
		data, err := json.Marshal(stats)
		require.NoError(t, err)
		var payload map[string]any
		require.NoError(t, json.Unmarshal(data, &payload))
		require.False(t, stats.UsageAvailability.Total)
		require.Nil(t, payload["total_requests"])
		require.Nil(t, payload["average_duration_ms"])
		return payload
	}
	got := read()
	require.Equal(t, float64(321), got["today_tokens"])
	require.Equal(t, map[string]any{
		"start_date": "2026-08-13", "end_date": "2026-08-14", "timezone": "Asia/Shanghai",
		"total_requests": float64(3), "total_tokens": float64(20), "total_cost": float64(12),
		"total_actual_cost": float64(4), "total_account_cost": float64(10), "average_duration_ms": float64(400),
	}, got["verified_totals"])
	review29Exec(t, db, `UPDATE usage_stats_repair_days SET applied_generation=0 WHERE day_start='2026-08-13 00:00+08'`)
	require.Equal(t, "2026-08-14", read()["verified_totals"].(map[string]any)["start_date"])
	review29Exec(t, db, `UPDATE usage_stats_repair_days SET state='dirty' WHERE day_start='2026-08-14 00:00+08'`)
	require.NotContains(t, read(), "verified_totals")
	review29Exec(t, db, `UPDATE usage_stats_repair_days SET state='clean',applied_generation=generation WHERE state<>'quarantine';
	UPDATE usage_stats_repair_control SET raw_safe_from='2026-08-14 00:00+08'`)
	require.Equal(t, float64(2), read()["verified_totals"].(map[string]any)["total_requests"])
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET raw_safe_from='2026-08-14 00:01+08'`)
	require.NotContains(t, read(), "verified_totals")
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET timezone_name='UTC',raw_safe_from='2026-08-13 00:00+08'`)
	require.NotContains(t, read(), "verified_totals")
}

func TestReview29DashboardVerifiedTotalsDoNotBridgeMissingDailyReport(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db := review29DB(t)
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET raw_safe_from='2026-08-10 12:00+08';
	INSERT INTO usage_logs(created_at) VALUES('2026-08-10 15:00+08'),('2026-08-11 15:00+08'),('2026-08-12 15:00+08'),('2026-08-13 15:00+08');
	UPDATE usage_stats_repair_days SET state='clean',applied_generation=generation WHERE state='dirty';
	INSERT INTO usage_dashboard_daily(bucket_date,total_requests) VALUES('2026-08-11',7),('2026-08-13',2)`)
	today := time.Date(2026, 8, 14, 0, 0, 0, 0, time.FixedZone("CST", 8*3600))
	var stats DashboardStats
	repo := newUsageLogRepositoryWithSQL(nil, db)
	require.NoError(t, repo.fillDashboardUsageStatsAggregated(context.Background(), &stats, today, today.Add(12*time.Hour)))
	data, err := json.Marshal(stats)
	require.NoError(t, err)
	var payload map[string]any
	require.NoError(t, json.Unmarshal(data, &payload))
	require.Contains(t, payload, "verified_totals")
	totals := payload["verified_totals"].(map[string]any)
	require.Equal(t, "2026-08-13", totals["start_date"])
	require.Equal(t, "2026-08-13", totals["end_date"])
	require.Equal(t, float64(2), totals["total_requests"])
}
