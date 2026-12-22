//go:build unit

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestRebuildBillingUsageDayPostgres(t *testing.T) {
	db := review29MigratedDB(t)
	ctx := context.Background()
	queue := NewUsageStatsRepairQueue(db)
	repo := newUsageLogRepositoryWithSQL(nil, db)
	day := time.Date(2026, 8, 12, 0, 0, 0, 0, timezone.Location())
	end := day.AddDate(0, 0, 1)
	review29Exec(t, db, `INSERT INTO users(id,email,password_hash,balance) VALUES(42,'fixture@example.invalid','fixture',12.34);
 INSERT INTO groups(id,name) VALUES(42,'group');
 INSERT INTO accounts(id,name,platform,type) VALUES(42,'test','openai','apikey');
 INSERT INTO api_keys(id,user_id,key,name,group_id) VALUES(42,42,'fixture','test',42);
 UPDATE usage_stats_repair_control SET raw_safe_from='2026-08-10 00:00+08',timezone_name='Asia/Shanghai';
 UPDATE usage_group_rollup_state SET expired_before='2026-08-11 00:00+08',closed_before='2026-08-11';
 INSERT INTO usage_logs(user_id,api_key_id,account_id,group_id,request_id,model,created_at,input_tokens,total_cost,actual_cost)
 VALUES(42,42,42,42,'recorded','fixture','2026-08-12 12:00+08',7,0.2,0);
 UPDATE usage_stats_repair_days SET state='quarantine',reason_code='billing_usage_gap',next_retry_at='2026-08-12 00:00+08';
 INSERT INTO usage_stats_repair_days(timezone_name,day_start,day_end,state,reason_code,generation,next_retry_at)
 SELECT 'Asia/Shanghai',d,d+INTERVAL '1 day','quarantine',reason,1,d FROM (VALUES
   ('2026-08-09'::timestamptz,'billing_usage_gap'),('2026-08-10','billing_usage_gap'),('2026-08-11','timezone_changed'),
   ('2026-08-13','billing_usage_gap'),(CURRENT_DATE,'billing_usage_gap')) days(d,reason);
 INSERT INTO usage_dashboard_daily(bucket_date,total_requests) VALUES('2026-08-12',91);
 ALTER TABLE usage_group_daily_rollups ADD CONSTRAINT reject_rebuild CHECK(bucket_date<>'2026-08-12')`)
	// A failed write rolls back every bucket. Its next attempt follows other due days.
	require.ErrorContains(t, queue.RebuildBillingUsageDay(ctx), "reject_rebuild")
	var ok bool
	require.NoError(t, db.QueryRow(`SELECT (SELECT total_requests=91 FROM usage_dashboard_daily WHERE bucket_date='2026-08-12')
 AND NOT EXISTS(SELECT FROM usage_dashboard_hourly) AND NOT EXISTS(SELECT FROM usage_stats_repair_audit)`).Scan(&ok))
	require.True(t, ok)
	require.NoError(t, queue.RebuildBillingUsageDay(ctx))
	require.NoError(t, db.QueryRow(`SELECT total_requests=0 AND input_tokens=0 FROM usage_dashboard_daily WHERE bucket_date='2026-08-13'`).Scan(&ok))
	require.True(t, ok)
	review29Exec(t, db, `ALTER TABLE usage_group_daily_rollups DROP CONSTRAINT reject_rebuild`)
	// No key list, settlement scan or local evidence is needed to compute usage.
	blocker, err := db.Begin()
	require.NoError(t, err)
	defer blocker.Rollback()
	_, err = blocker.Exec(`LOCK TABLE usage_billing_dedup,usage_billing_dedup_archive IN ACCESS EXCLUSIVE MODE`)
	require.NoError(t, err)
	bounded, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	require.NoError(t, queue.RebuildBillingUsageDay(bounded))
	require.NoError(t, blocker.Rollback())
	local := usagestats.WithLocalUsage(ctx)
	c, err := repo.UsageStatsCoverage(local, day, end, true)
	require.NoError(t, err)
	require.Empty(t, c.Excluded)
	require.NotNil(t, c.BillingReviewUntil)
	require.ErrorIs(t, repo.CheckUsageStatsAvailable(ctx, day, end), service.ErrUsageStatsIncomplete)
	// A late write advances generation and must immediately invalidate the old check.
	review29Exec(t, db, `INSERT INTO usage_logs(user_id,api_key_id,account_id,group_id,request_id,model,created_at,input_tokens,total_cost,actual_cost)
 VALUES(42,42,42,42,'late','fixture','2026-08-12 12:10+08',5,0.3,0.1)`)
	c, err = repo.UsageStatsCoverage(local, day, end, true)
	require.NoError(t, err)
	require.Len(t, c.Excluded, 1)
	require.Nil(t, c.BillingReviewUntil)
	// Hold the first worker at a bucket read. Other workers must skip its day,
	// and an ordinary insert for a different day must be able to commit.
	blocker, err = db.Begin()
	require.NoError(t, err)
	defer blocker.Rollback()
	_, err = blocker.Exec(`LOCK TABLE usage_dashboard_hourly IN ACCESS EXCLUSIVE MODE`)
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() { done <- queue.RebuildBillingUsageDay(ctx) }()
	require.Eventually(t, func() bool {
		var waiting bool
		err := db.QueryRow(`SELECT EXISTS (SELECT FROM pg_locks WHERE relation='usage_dashboard_hourly'::regclass AND NOT granted)`).Scan(&waiting)
		return err == nil && waiting
	}, 5*time.Second, 10*time.Millisecond)
	other, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	require.NoError(t, queue.RebuildBillingUsageDay(other))
	_, err = db.ExecContext(other, `INSERT INTO usage_logs(user_id,api_key_id,account_id,group_id,request_id,model,created_at)
 VALUES(42,42,42,42,'unrelated','fixture','2026-08-14 11:00+08')`)
	require.NoError(t, err)
	require.NoError(t, blocker.Rollback())
	require.NoError(t, <-done)
	require.NoError(t, queue.RebuildBillingUsageDay(ctx))
	require.NoError(t, db.QueryRow(`SELECT (SELECT total_requests=2 AND input_tokens=12 AND actual_cost=0.1 FROM usage_dashboard_daily WHERE bucket_date='2026-08-12')
 AND (SELECT COUNT(*)=3 AND bool_and(operation='rebuild' AND cardinality(restored_ids)=0 AND jsonb_array_length(plan->'decisions')=0) FROM usage_stats_repair_audit)
 AND (SELECT COUNT(*)=2 FROM usage_stats_repair_audit WHERE day_start='2026-08-12')
 AND (SELECT balance=12.34 FROM users WHERE id=42)
 AND (SELECT COUNT(*)=3 FROM usage_logs) AND NOT EXISTS(SELECT FROM usage_billing_dedup)
 AND (SELECT generation=1 AND raw_safe_from='2026-08-10 00:00+08' FROM usage_stats_repair_control)
 AND (SELECT COUNT(*)=6 FROM usage_stats_repair_days WHERE state='quarantine')`).Scan(&ok))
	require.True(t, ok)
	c, err = repo.UsageStatsCoverage(local, day, end, true)
	require.NoError(t, err)
	require.Empty(t, c.Excluded)

	// Moving a log across midnight invalidates both previously checked days.
	review29Exec(t, db, `UPDATE usage_logs SET created_at='2026-08-13 00:00+08' WHERE request_id='late'`)
	next := end.AddDate(0, 0, 1)
	c, err = repo.UsageStatsCoverage(local, day, next, true)
	require.NoError(t, err)
	require.Len(t, c.Excluded, 2)
	require.Nil(t, c.BillingReviewUntil)
	for remaining := 1; remaining >= 0; remaining-- {
		require.NoError(t, queue.RebuildBillingUsageDay(ctx))
		c, err = repo.UsageStatsCoverage(local, day, next, true)
		require.NoError(t, err)
		require.Len(t, c.Excluded, remaining)
	}
	require.NotNil(t, c.BillingReviewUntil)
	require.True(t, c.BillingReviewUntil.Equal(next))
	require.ErrorIs(t, repo.CheckUsageStatsAvailable(ctx, day, end), service.ErrUsageStatsIncomplete)
	require.ErrorIs(t, repo.CheckUsageStatsAvailable(ctx, end, next), service.ErrUsageStatsIncomplete)
	require.NoError(t, db.QueryRow(`SELECT (SELECT total_requests=1 AND input_tokens=7 AND actual_cost=0 FROM usage_dashboard_daily WHERE bucket_date='2026-08-12')
 AND (SELECT total_requests=1 AND input_tokens=5 AND actual_cost=0.1 FROM usage_dashboard_daily WHERE bucket_date='2026-08-13')`).Scan(&ok))
	require.True(t, ok)
}
