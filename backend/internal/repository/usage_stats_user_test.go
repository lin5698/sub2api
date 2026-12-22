//go:build unit

package repository

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestUserUsageRangeCompleteness(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db := review29DB(t)
	review29Exec(t, db, `CREATE TABLE users(id bigint PRIMARY KEY, created_at timestamptz);
    INSERT INTO users VALUES(1,'2026-08-01 00:00+08'),(2,'2026-08-15 08:00+08');
    CREATE TABLE api_keys(id bigint PRIMARY KEY, user_id bigint, created_at timestamptz);
    INSERT INTO api_keys VALUES(11,1,'2026-08-15 08:00+08');
    ALTER TABLE usage_logs ADD COLUMN api_key_id bigint;
    UPDATE usage_stats_repair_control SET raw_safe_from='2026-08-13 00:00+08';
    INSERT INTO usage_logs(created_at,actual_cost) VALUES('2026-08-14 10:00+08',1), ('2026-08-15 12:00+08',2);
    UPDATE usage_stats_repair_days SET state='quarantine' WHERE day_start='2026-08-14 00:00+08'`)
	svc := service.NewUsageService(newUsageLogRepositoryWithSQL(nil, db), nil, nil, nil)
	day := time.Date(2026, 8, 14, 0, 0, 0, 0, timezone.Location())
	for _, tc := range []struct {
		name        string
		user, key   int64
		from, to    int
		unavailable bool
		count       int
	}{
		{"before retention", 1, 0, -2, -1, true, 0},
		{"confirmed empty day", 1, 0, -1, 0, false, 0},
		{"partial", 1, 0, 0, 1, true, 0},
		{"safe next day", 1, 0, 1, 2, false, 1},
		{"crosses quarantine", 1, 0, -1, 2, true, 0},
		{"before registration", 2, 0, -2, 1, false, 0},
		{"registered after gap", 2, 0, -2, 2, false, 0},
		{"key created after gap", 1, 11, -2, 2, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			from, to := day.AddDate(0, 0, tc.from), day.AddDate(0, 0, tc.to)
			got, err := svc.GetUsageTrendWithFilters(context.Background(), from, to, "day", usagestats.UsageLogFilters{UserID: tc.user, APIKeyID: tc.key, StartTime: &from, EndTime: &to})
			if tc.unavailable {
				require.ErrorIs(t, err, service.ErrUsageStatsIncomplete)
				require.Nil(t, got)
				return
			}
			require.NoError(t, err)
			require.Len(t, got, tc.count)
		})
	}
	review29Exec(t, db, `DELETE FROM usage_logs WHERE created_at < '2026-08-15 00:00+08'`)
	end := day.AddDate(0, 0, 1)
	_, err := svc.GetUsageTrendWithFilters(context.Background(), day, end, "day", usagestats.UsageLogFilters{UserID: 1, StartTime: &day, EndTime: &end})
	require.ErrorIs(t, err, service.ErrUsageStatsIncomplete)
}

func TestUserDashboardIndependentWindows(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db := review29DB(t)
	review29Exec(t, db, `CREATE TABLE users(id bigint PRIMARY KEY, created_at timestamptz);
    INSERT INTO users VALUES(1,now()-interval '90 days'), (2,now()-interval '1 hour');
    CREATE TABLE api_keys(id bigint, user_id bigint, status text, deleted_at timestamptz);
    INSERT INTO api_keys VALUES(11,1,'active',NULL);
    ALTER TABLE groups ADD COLUMN platform text;
    INSERT INTO groups(id,platform) VALUES(1,'openai');
    CREATE TABLE accounts(id bigint, platform text);
    ALTER TABLE usage_logs ADD COLUMN account_id bigint, ADD COLUMN billing_type smallint DEFAULT 0;
    UPDATE usage_stats_repair_control SET raw_safe_from=now()-interval '35 days';
    INSERT INTO usage_logs(group_id,created_at,actual_cost,input_tokens,duration_ms) VALUES
        (1,now()-interval '3 days',19,900,4500),(1,now(),2,24,110);
    UPDATE usage_stats_repair_days SET state='quarantine' WHERE day_start < now()-interval '1 day'`)
	repo := newUsageLogRepositoryWithSQL(nil, db)
	read := func(id int64) map[string]any {
		stats, err := repo.GetUserDashboardStats(context.Background(), id)
		require.NoError(t, err)
		data, err := json.Marshal(stats)
		require.NoError(t, err)
		var fields map[string]any
		require.NoError(t, json.Unmarshal(data, &fields))
		return fields
	}
	got := read(1)
	require.Equal(t, float64(1), got["active_api_keys"])
	require.Equal(t, float64(2), got["today_actual_cost"])
	require.Equal(t, float64(2), got["wallet_cost_24h"])
	var endOfGap time.Time
	require.NoError(t, db.QueryRow("SELECT day_end FROM usage_stats_repair_days WHERE state='quarantine'").Scan(&endOfGap))
	require.Equal(t, endOfGap.In(timezone.Location()).Format(time.RFC3339Nano), got["safe_since"])
	require.Equal(t, true, got["usage_availability"].(map[string]any)["total"])
	require.Equal(t, float64(1), got["total_requests"])
	require.Equal(t, float64(24), got["total_tokens"])
	require.Equal(t, float64(2), got["total_actual_cost"])
	require.Equal(t, float64(110), got["average_duration_ms"])
	for _, key := range []string{"wallet_cost_7d", "wallet_cost_30d"} {
		require.Contains(t, got, key)
		require.Nil(t, got[key], key)
	}
	platform := got["by_platform"].([]any)[0].(map[string]any)
	require.Equal(t, float64(2), platform["total_actual_cost"])
	require.Equal(t, float64(24), platform["total_tokens"])
	require.Equal(t, float64(1), platform["total_requests"])
	require.Equal(t, float64(2), platform["today_actual_cost"])
	require.NotContains(t, read(2), "safe_since")
	require.Equal(t, float64(0), read(2)["total_requests"])
	review29Exec(t, db, `UPDATE usage_stats_repair_days SET state='dirty'`)
	got = read(1)
	var boundary time.Time
	require.NoError(t, db.QueryRow("SELECT raw_safe_from FROM usage_stats_repair_control").Scan(&boundary))
	require.Equal(t, boundary.In(timezone.Location()).Format(time.RFC3339Nano), got["safe_since"])
	require.Equal(t, float64(2), got["total_requests"])
	require.Equal(t, float64(21), got["wallet_cost_7d"])
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET raw_safe_from=(SELECT MAX(created_at) FROM usage_logs)`)
	got = read(1)
	require.Equal(t, float64(1), got["total_requests"], "usage at the trusted boundary is included")
	platform = got["by_platform"].([]any)[0].(map[string]any)
	require.Equal(t, float64(1), platform["total_requests"])
	require.Nil(t, got["wallet_cost_24h"], "a verified suffix is not a complete billing window")
	require.Nil(t, got["rpm"])
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET raw_safe_from=now()-interval '120 days';
    INSERT INTO usage_stats_repair_days(timezone_name,day_start,day_end,generation,state)
    VALUES ('Asia/Shanghai',now()+interval '2 days',now()+interval '3 days',1,'quarantine')`)
	require.Equal(t, float64(2), read(1)["total_requests"], "future quarantine cannot overlap the dashboard")
	require.NotContains(t, read(1), "safe_since")
	review29Exec(t, db, `UPDATE usage_stats_repair_days SET state='quarantine' WHERE day_end>now()`)
	got = read(1)
	require.Nil(t, got["total_requests"], "an open quarantine leaves no trusted trailing range")
	require.NotContains(t, got, "safe_since")
	require.Nil(t, got["today_requests"])
	require.Nil(t, got["rpm"])
	require.Nil(t, got["wallet_cost_24h"])
	require.Equal(t, float64(1), got["total_api_keys"])

	review29Exec(t, db, `UPDATE usage_stats_repair_days SET state='dirty' WHERE day_end>now();
    UPDATE usage_stats_repair_days SET state='quarantine' WHERE day_end<now();
    UPDATE users SET created_at=(SELECT MAX(day_end) FROM usage_stats_repair_days WHERE state='quarantine') WHERE id=2`)
	require.Equal(t, float64(0), read(2)["total_requests"], "quarantine ends exactly at registration")
	require.NotContains(t, read(2), "safe_since")
	// A verified zero-charge usage record still contributes its tokens and request.
	review29Exec(t, db, `INSERT INTO usage_logs(user_id,group_id,created_at,actual_cost,total_cost,input_tokens) VALUES (1,1,now(),0,0.8,11)`)
	got = read(1)
	platform = got["by_platform"].([]any)[0].(map[string]any)
	require.Equal(t, float64(35), got["total_tokens"])
	require.Equal(t, got["total_tokens"], platform["total_tokens"])
	require.Equal(t, got["total_requests"], platform["total_requests"])
	require.Equal(t, got["total_actual_cost"], platform["total_actual_cost"])
	for _, tc := range []struct{ name, setup string }{
		{"timezone mismatch", `UPDATE usage_stats_repair_control SET timezone_name='UTC'`},
		{"missing control", `DELETE FROM usage_stats_repair_control`},
	} {
		review29Exec(t, db, tc.setup)
		got = read(1)
		require.NotContains(t, got, "safe_since", tc.name)
		require.Equal(t, float64(1), got["active_api_keys"], tc.name)
		require.Equal(t, map[string]any{
			"total": false, "today": false, "performance": false,
			"wallet_cost_24h": false, "wallet_cost_7d": false, "wallet_cost_30d": false,
		}, got["usage_availability"], tc.name)
		for _, key := range []string{"total_requests", "today_requests", "rpm", "wallet_cost_24h", "wallet_cost_7d", "wallet_cost_30d"} {
			require.Contains(t, got, key, tc.name)
			require.Nil(t, got[key], "%s: %s", tc.name, key)
		}
	}
}
