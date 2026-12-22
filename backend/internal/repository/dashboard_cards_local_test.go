//go:build unit

package repository

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/stretchr/testify/require"
)

func TestDashboardLocalCardsPostgres(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db := review29DB(t)
	review29Exec(t, db, `CREATE TABLE users(id bigint PRIMARY KEY, created_at timestamptz, deleted_at timestamptz);
 INSERT INTO users VALUES(1,now()-interval '90 days',NULL),(2,now()-interval '1 day',NULL);
 CREATE TABLE api_keys(id bigint, user_id bigint, status text, deleted_at timestamptz);
 INSERT INTO api_keys VALUES(11,1,'active',NULL);
 ALTER TABLE groups ADD COLUMN platform text;
 INSERT INTO groups(id,platform) VALUES(1,'openai');
 CREATE TABLE accounts(id bigint, platform text, status text, schedulable bool, rate_limited_at timestamptz,
 rate_limit_reset_at timestamptz, overload_until timestamptz, deleted_at timestamptz);
 ALTER TABLE usage_logs ADD COLUMN account_id bigint, ADD COLUMN billing_type smallint DEFAULT 0;
 UPDATE usage_stats_repair_control SET raw_safe_from=now()-interval '30 days';
 INSERT INTO usage_logs(user_id,group_id,created_at,actual_cost,input_tokens,duration_ms,total_cost) VALUES
 (1,1,now()-interval '60 days',11,100,40,12),(1,1,now()-interval '3 days',7,300,60,8),
 (1,1,now(),2,60,100,3),(2,1,now(),0,40,200,1);
 UPDATE usage_stats_repair_days SET state='quarantine',reason_code='billing_usage_gap';
 UPDATE usage_stats_repair_days SET state='clean',reason_code='',applied_generation=generation
 WHERE now()-interval '3 days' >= day_start AND now()-interval '3 days' < day_end;
 INSERT INTO usage_dashboard_daily(bucket_date,total_requests,input_tokens,actual_cost)
 VALUES ((now() AT TIME ZONE 'Asia/Shanghai')::date-3,1,300,7),((now() AT TIME ZONE 'Asia/Shanghai')::date,999,999,999)`)
	repo := newUsageLogRepositoryWithSQL(nil, db)
	ctx := usagestats.WithLocalUsage(context.Background())
	payload := func(stats any, err error) map[string]any {
		t.Helper()
		require.NoError(t, err)
		data, err := json.Marshal(stats)
		require.NoError(t, err)
		var fields map[string]any
		require.NoError(t, json.Unmarshal(data, &fields))
		return fields
	}
	admin := payload(repo.GetDashboardStats(ctx))
	require.Equal(t, "local", admin["usage_basis"])
	require.Equal(t, float64(4), admin["total_requests"])
	require.Equal(t, float64(500), admin["total_tokens"])
	require.Equal(t, float64(20), admin["total_actual_cost"])
	require.Equal(t, float64(24), admin["total_account_cost"])
	require.Equal(t, float64(100), admin["average_duration_ms"])
	require.Equal(t, float64(2), admin["today_requests"])
	require.Equal(t, float64(2), admin["active_users"])
	require.Equal(t, float64(2), admin["hourly_active_users"])
	require.Equal(t, float64(20), admin["tpm"])
	require.Equal(t, float64(300), admin["verified_totals"].(map[string]any)["total_tokens"])
	availability := admin["usage_availability"].(map[string]any)
	for _, window := range []string{"total", "today", "hourly", "performance"} {
		require.Equal(t, false, availability[window], window)
		require.Equal(t, "billing_usage_gap", availability["reasons"].(map[string]any)[window], window)
	}
	var start, end time.Time
	require.NoError(t, db.QueryRow("SELECT min(created_at),max(created_at) FROM usage_logs WHERE created_at < now()-interval '1 day'").Scan(&start, &end))
	selected := payload(repo.GetDashboardStatsWithRange(ctx, start, end))
	require.Equal(t, "local", selected["usage_basis"])
	require.Equal(t, float64(100), selected["total_tokens"], "selected range includes its start and excludes its end")
	require.Equal(t, false, selected["usage_availability"].(map[string]any)["total"])
	empty := payload(repo.GetDashboardStatsWithRange(ctx, start.Add(-time.Hour), start))
	require.Equal(t, false, empty["usage_availability"].(map[string]any)["total"])
	require.Equal(t, float64(0), empty["total_requests"])
	strict := payload(repo.GetDashboardStats(context.Background()))
	require.NotContains(t, strict, "usage_basis")
	require.Nil(t, strict["total_requests"])
	require.Nil(t, strict["tpm"])

	review29Exec(t, db, "UPDATE usage_stats_repair_days SET state='dirty',reason_code='' WHERE day_end > now()")
	admin = payload(repo.GetDashboardStats(ctx))
	availability = admin["usage_availability"].(map[string]any)
	require.Equal(t, false, availability["total"])
	for _, window := range []string{"today", "hourly", "performance"} {
		require.Equal(t, true, availability[window], window)
	}
	require.Equal(t, float64(4), admin["total_requests"])
	require.Equal(t, float64(500), admin["total_tokens"])
	require.Equal(t, float64(20), admin["total_actual_cost"])
	require.Equal(t, float64(24), admin["total_account_cost"])
	require.Equal(t, float64(24), admin["total_cost"])
	require.Equal(t, float64(100), admin["average_duration_ms"])
	require.Equal(t, float64(300), admin["verified_totals"].(map[string]any)["total_tokens"])
	strict = payload(repo.GetUserDashboardStats(context.Background(), 1))
	require.Contains(t, strict, "safe_since")
	require.Equal(t, float64(360), strict["total_tokens"])
	local := payload(repo.GetUserDashboardStats(ctx, 1))
	require.NotContains(t, local, "safe_since")
	require.Equal(t, float64(460), local["total_tokens"])
	require.Equal(t, false, local["usage_availability"].(map[string]any)["total"])
	require.Equal(t, true, local["usage_availability"].(map[string]any)["today"])
	newUser := payload(repo.GetUserDashboardStats(ctx, 2))
	require.Equal(t, true, newUser["usage_availability"].(map[string]any)["total"])
	require.Equal(t, float64(40), newUser["total_tokens"])
	review29Exec(t, db, "UPDATE usage_stats_repair_days SET state='dirty',reason_code='' WHERE state='quarantine'")
	admin = payload(repo.GetDashboardStats(ctx))
	availability = admin["usage_availability"].(map[string]any)
	require.Equal(t, false, availability["total"], "raw history starts before the verified boundary")
	require.Equal(t, "raw_history_incomplete", availability["reasons"].(map[string]any)["total"])
	require.Equal(t, float64(500), admin["total_tokens"], "the verification flag cannot exclude stored records")
	review29Exec(t, db, "UPDATE usage_stats_repair_control SET raw_safe_from=now()-interval '100 days'")
	admin = payload(repo.GetDashboardStats(ctx))
	require.Equal(t, true, admin["usage_availability"].(map[string]any)["total"])
	require.Equal(t, float64(500), admin["total_tokens"], "even complete local windows use logs, never a stale aggregate")
	review29Exec(t, db, "UPDATE usage_stats_repair_days SET state='quarantine',reason_code='billing_usage_gap' WHERE day_end > now()")
	for _, setup := range []string{
		"UPDATE usage_stats_repair_control SET raw_safe_from=now()",
		"UPDATE usage_stats_repair_control SET timezone_name='UTC'",
		"DELETE FROM usage_stats_repair_control",
	} {
		review29Exec(t, db, setup)
		user := payload(repo.GetUserDashboardStats(ctx, 1))
		require.Equal(t, "local", user["usage_basis"])
		require.NotContains(t, user, "safe_since")
		require.Equal(t, float64(1), user["active_api_keys"])
		require.Equal(t, float64(3), user["total_requests"])
		require.Equal(t, float64(460), user["total_tokens"])
		require.Equal(t, float64(20), user["total_actual_cost"])
		require.Equal(t, float64(60), user["today_tokens"])
		require.Equal(t, float64(12), user["tpm"])
		require.Equal(t, float64(2), user["wallet_cost_24h"])
		require.Equal(t, float64(9), user["wallet_cost_7d"])
		require.Equal(t, float64(9), user["wallet_cost_30d"])
		platform := user["by_platform"].([]any)[0].(map[string]any)
		require.Equal(t, float64(460), platform["total_tokens"])
		require.Equal(t, float64(60), platform["today_tokens"])
		for _, window := range []string{"total", "today", "performance", "wallet_cost_24h", "wallet_cost_7d", "wallet_cost_30d"} {
			require.Equal(t, false, user["usage_availability"].(map[string]any)[window], window)
		}
		admin = payload(repo.GetDashboardStats(ctx))
		require.Equal(t, float64(20), admin["tpm"])
		require.Equal(t, float64(4), admin["total_requests"])
		strict = payload(repo.GetUserDashboardStats(context.Background(), 1))
		require.Nil(t, strict["total_tokens"])
	}
}

func TestDashboardLatestVerifiedEmptyDayPostgres(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db := review29DB(t)
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET raw_safe_from='2026-12-15 00:00+08';
 INSERT INTO usage_stats_repair_days(timezone_name,day_start,day_end,generation,applied_generation,state,reason_code) VALUES
 ('Asia/Shanghai','2026-12-19 00:00+08','2026-12-20 00:00+08',1,1,'clean',''),
 ('Asia/Shanghai','2026-12-20 00:00+08','2026-12-21 00:00+08',1,0,'quarantine','billing_usage_gap'),
 ('Asia/Shanghai','2026-12-21 00:00+08','2026-12-22 00:00+08',1,1,'clean','');
 INSERT INTO usage_dashboard_daily(bucket_date,total_requests,total_duration_ms) VALUES('2026-12-19',2,800),('2026-12-21',0,0)`)
	repo := newUsageLogRepositoryWithSQL(nil, db)
	today := time.Date(2026, 12, 22, 0, 0, 0, 0, time.FixedZone("CST", 8*3600))
	totals, err := repo.verifiedDashboardTotals(context.Background(), today)
	require.NoError(t, err)
	require.Equal(t, &usagestats.DashboardVerifiedTotals{
		StartDate: "2026-12-21", EndDate: "2026-12-21", Timezone: "Asia/Shanghai",
	}, totals)
}
