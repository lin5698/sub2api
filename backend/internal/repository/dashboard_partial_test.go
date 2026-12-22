//go:build unit

package repository

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/stretchr/testify/require"
)

func TestDashboardPartialKeepsSafeTodayAndHidesUnknownTotals(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db, mock := newSQLMock(t)
	repo := newUsageLogRepositoryWithSQL(nil, db)
	day := time.Date(2026, 10, 28, 16, 0, 0, 0, time.UTC) // Midnight on October 29 in Shanghai.
	mock.ExpectBegin()
	for _, available := range []bool{false, true, true, true} {
		rows := sqlmock.NewRows([]string{"timezone_name", "raw_safe_from", "generation", "day_start", "day_end", "reason_code", "attempts", "rebuilt"})
		if available {
			rows.AddRow("Asia/Shanghai", day, 1, nil, nil, "", 0, false)
		} else {
			rows.AddRow("Asia/Shanghai", day, 1, day.AddDate(0, 0, -1), day, "billing_usage_gap", 0, false)
		}
		mock.ExpectQuery(`(?s)SELECT.*usage_stats_repair_control.*usage_stats_repair_days`).
			WillReturnRows(rows)
	}
	mock.ExpectQuery(`(?s)WITH published AS .*FROM usage_dashboard_daily.*GROUP BY run`).
		WithArgs("Asia/Shanghai", "2026-10-29").WillReturnRows(sqlmock.NewRows([]string{"start_date"}))
	mock.ExpectQuery(`(?s)SELECT.*FROM usage_dashboard_daily\s+WHERE bucket_date`).
		WithArgs(day).WillReturnRows(sqlmock.NewRows([]string{"requests", "input", "output", "cache_create", "cache_read", "cost", "actual_cost", "account_cost", "active_users"}).AddRow(2, 100, 20, 0, 0, 3, 2, 1, 1))
	mock.ExpectQuery(`(?s)SELECT active_users.*FROM usage_dashboard_hourly`).
		WillReturnRows(sqlmock.NewRows([]string{"active_users"}).AddRow(1))
	mock.ExpectQuery(`(?s)SELECT.*COUNT\(\*\).*FROM usage_logs`).
		// 性能统计现在同时读取覆盖边界（raw_safe_from），用于把分母换成实际覆盖分钟数。
		// 边界为零值表示未知，分母回落到整窗口 5 分钟，与旧实现一致（10 次 → 2 RPM）。
		WillReturnRows(sqlmock.NewRows([]string{"requests", "tokens", "coverage_start"}).AddRow(10, 500, nil))
	mock.ExpectCommit()
	stats := &DashboardStats{TotalUsers: 9}
	require.NoError(t, repo.fillDashboardUsageStatsAggregated(context.Background(), stats, day, day.Add(12*time.Hour)))
	data, err := json.Marshal(stats)
	require.NoError(t, err)
	var payload map[string]any
	require.NoError(t, json.Unmarshal(data, &payload))
	require.Nil(t, payload["total_actual_cost"])
	require.NotContains(t, payload, "verified_totals")
	require.Nil(t, payload["average_duration_ms"])
	require.Equal(t, float64(2), payload["today_actual_cost"])
	require.Equal(t, float64(9), payload["total_users"])
	require.Equal(t, float64(2), payload["rpm"])
	require.Equal(t, map[string]any{
		"total": false, "today": true, "hourly": true, "performance": true,
		"reasons": map[string]any{"total": "billing_usage_gap"},
	}, payload["usage_availability"])
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDashboardCardReasonsFollowIndependentWindows(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db := review29DB(t)
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET raw_safe_from='2026-12-15 00:00+08';
	INSERT INTO usage_stats_repair_days(timezone_name,day_start,day_end,generation,state,reason_code)
	VALUES ('Asia/Shanghai','2026-12-20 00:00+08','2026-12-21 00:00+08',1,'quarantine','billing_usage_gap')`)
	repo := newUsageLogRepositoryWithSQL(nil, db)
	day := time.Date(2026, 12, 21, 0, 0, 0, 0, timezone.Location())
	read := func(now time.Time) map[string]any {
		stats := &DashboardStats{}
		require.NoError(t, repo.fillDashboardUsageStatsAggregated(context.Background(), stats, day, now))
		data, err := json.Marshal(stats.UsageAvailability)
		require.NoError(t, err)
		var fields map[string]any
		require.NoError(t, json.Unmarshal(data, &fields))
		return fields
	}
	require.Equal(t, map[string]any{
		"total": false, "today": true, "hourly": true, "performance": false,
		"reasons": map[string]any{"total": "billing_usage_gap", "performance": "billing_usage_gap"},
	}, read(day.Add(4*time.Minute)))
	require.Equal(t, map[string]any{"total": "billing_usage_gap"}, read(day.Add(5 * time.Minute))["reasons"])
	review29Exec(t, db, `UPDATE usage_stats_repair_days SET state='clean', reason_code='', applied_generation=generation`)
	require.NotContains(t, read(day.Add(5*time.Minute)), "reasons")
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET raw_safe_from='2026-12-21 00:02+08'`)
	require.Equal(t, map[string]any{"total": "raw_history_incomplete", "today": "raw_history_incomplete"}, read(day.Add(time.Hour))["reasons"])
	for _, tc := range []struct{ setup, reason string }{
		{`UPDATE usage_stats_repair_control SET timezone_name='UTC'`, "timezone_mismatch"},
		{`DELETE FROM usage_stats_repair_control`, "control_missing"},
	} {
		review29Exec(t, db, tc.setup)
		require.Equal(t, map[string]any{
			"total": tc.reason, "today": tc.reason, "hourly": tc.reason, "performance": tc.reason,
		}, read(day.Add(time.Hour))["reasons"])
	}
}
