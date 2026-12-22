//go:build unit

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestReview29DashboardExactWindowPostgres(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db := review29DB(t)
	review29Exec(t, db, `CREATE TABLE users(id bigint PRIMARY KEY, email text, username text);
 CREATE TABLE api_keys(id bigint PRIMARY KEY, name text);
 ALTER TABLE groups ADD COLUMN name text;
 ALTER TABLE usage_logs ADD COLUMN api_key_id bigint DEFAULT 1, ADD COLUMN requested_model text, ADD COLUMN model text DEFAULT 'm';
 UPDATE usage_stats_repair_control SET raw_safe_from='2026-10-01 00:00+08';
 INSERT INTO usage_logs (created_at,input_tokens,actual_cost,user_id,api_key_id) VALUES
 ('2026-11-01 04:30:00.333+00',100,100,1,1),
 ('2026-11-01 04:30:00.334+00',1,1,1,1),
 ('2026-11-01 05:59:59.999+00',2,2,1,1),
 ('2026-11-01 06:00:00+00',3,3,2,2),
 ('2026-11-01 07:00:00+00',4,4,1,1),
 ('2026-11-01 07:30:00.334+00',200,200,1,1)`)
	ctx := usagestats.WithExactDashboardZone(context.Background(), "America/New_York")
	loc, err := time.LoadLocation("America/New_York")
	require.NoError(t, err)
	start := time.Date(2026, 11, 1, 0, 30, 0, 334000000, loc)
	end := start.Add(3 * time.Hour)
	repo := newUsageLogRepositoryWithSQL(nil, db)
	require.NoError(t, repo.CheckUsageStatsAvailable(ctx, start, end))
	t.Run("repeated hour", func(t *testing.T) {
		trend, err := repo.GetUsageTrendWithUsageFilters(ctx, start, end, "hour", UsageLogFilters{})
		require.NoError(t, err)
		users, err := repo.GetUserUsageTrend(ctx, start, end, "hour", 10, "tokens", UsageLogFilters{})
		require.NoError(t, err)
		keys, err := repo.GetAPIKeyUsageTrend(ctx, start, end, "hour", 10, UsageLogFilters{})
		require.NoError(t, err)
		labels := []string{"2026-11-01 00:00", "2026-11-01 01:00", "2026-11-01 01:00 (2)", "2026-11-01 02:00"}
		require.Len(t, trend, len(labels))
		require.Len(t, users, len(labels))
		require.Len(t, keys, len(labels))
		for i, label := range labels {
			require.Equal(t, label, trend[i].Date)
			require.Equal(t, label, users[i].Date)
			require.Equal(t, label, keys[i].Date)
			require.Equal(t, int64(i+1), trend[i].TotalTokens)
			require.Equal(t, int64(i+1), users[i].Tokens)
			require.Equal(t, int64(i+1), keys[i].Tokens)
		}
		require.Equal(t, int64(2), users[2].UserID)
		require.Equal(t, int64(2), keys[2].APIKeyID)
		cutoff := time.Date(2026, 11, 1, 6, 0, 0, 0, time.UTC).In(loc)
		second, err := repo.GetUsageTrendWithUsageFilters(ctx, cutoff, cutoff.Add(time.Hour), "hour", UsageLogFilters{})
		require.NoError(t, err)
		require.Len(t, second, 1)
		require.Equal(t, labels[2], second[0].Date)
		require.Equal(t, int64(3), second[0].TotalTokens)
	})
	t.Run("filter before selecting top entity", func(t *testing.T) {
		users, err := repo.GetUserUsageTrend(ctx, start, end, "hour", 1, "actual_cost", UsageLogFilters{APIKeyID: 2})
		require.NoError(t, err)
		require.Len(t, users, 1)
		require.Equal(t, int64(2), users[0].UserID)
		require.Equal(t, "2026-11-01 01:00 (2)", users[0].Date)
		keys, err := repo.GetAPIKeyUsageTrend(ctx, start, end, "hour", 1, UsageLogFilters{UserID: 2})
		require.NoError(t, err)
		require.Len(t, keys, 1)
		require.Equal(t, int64(2), keys[0].APIKeyID)
		require.Equal(t, users[0].Date, keys[0].Date)
	})
	daily, err := repo.GetUsageTrendWithUsageFilters(ctx, start, end, "day", UsageLogFilters{})
	require.NoError(t, err)
	require.Len(t, daily, 1)
	require.Equal(t, int64(10), daily[0].TotalTokens)
	models, err := repo.GetModelStatsWithUsageFiltersBySource(ctx, start, end, UsageLogFilters{}, usagestats.ModelSourceRequested)
	require.NoError(t, err)
	require.Len(t, models, 1)
	require.Equal(t, int64(10), models[0].TotalTokens)
	groups, err := repo.GetGroupStatsWithUsageFilters(ctx, start, end, UsageLogFilters{})
	require.NoError(t, err)
	require.Len(t, groups, 1)
	require.Equal(t, int64(10), groups[0].TotalTokens)
	ranking, err := repo.GetUserSpendingRanking(ctx, start, end, 10)
	require.NoError(t, err)
	require.Equal(t, int64(10), ranking.TotalTokens)
	detail, err := repo.GetUserBreakdownStats(ctx, start, end, usagestats.UserBreakdownDimension{Model: "m"}, 10)
	require.NoError(t, err)
	require.Len(t, detail, 2)
	require.Equal(t, int64(10), detail[0].TotalTokens+detail[1].TotalTokens)
	review29Exec(t, db, `UPDATE usage_stats_repair_days SET state='quarantine',reason_code='raw_history_incomplete'`)
	require.ErrorIs(t, repo.CheckUsageStatsAvailable(ctx, start, end), service.ErrUsageStatsIncomplete)
	boundary := time.Date(2026, 11, 1, 16, 0, 0, 0, time.UTC)
	require.NoError(t, repo.CheckUsageStatsAvailable(ctx, boundary, boundary.Add(time.Hour)))
	require.ErrorIs(t, repo.CheckUsageStatsAvailable(ctx, boundary.Add(-time.Millisecond), boundary.Add(time.Hour)), service.ErrUsageStatsIncomplete)
}

func TestReview29DashboardExactWindowTwoHourRollbackPostgres(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db := review29DB(t)
	review29Exec(t, db, `CREATE TABLE users(id bigint PRIMARY KEY, email text, username text);
 CREATE TABLE api_keys(id bigint PRIMARY KEY, name text);
 ALTER TABLE usage_logs ADD COLUMN api_key_id bigint;
 UPDATE usage_stats_repair_control SET raw_safe_from='2026-10-01 00:00+08';
 INSERT INTO usage_logs(created_at,input_tokens,user_id,api_key_id) VALUES
 ('2026-10-24 23:00+00',1,1,1), ('2026-10-25 00:00+00',2,1,1),
 ('2026-10-25 01:00+00',3,1,1), ('2026-10-25 01:10+00',8,2,2),
 ('2026-10-25 02:00+00',4,1,1), ('2026-10-25 03:00+00',5,1,1)`)
	loc, err := time.LoadLocation("Antarctica/Troll")
	require.NoError(t, err)
	ctx := usagestats.WithExactDashboardZone(context.Background(), loc.String())
	start := time.Date(2026, 10, 24, 23, 0, 0, 0, time.UTC).In(loc)
	end := start.Add(5 * time.Hour)
	repo := newUsageLogRepositoryWithSQL(nil, db)
	trend, err := repo.GetUsageTrendWithUsageFilters(ctx, start, end, "hour", UsageLogFilters{})
	require.NoError(t, err)
	users, err := repo.GetUserUsageTrend(ctx, start, end, "hour", 10, "tokens", UsageLogFilters{})
	require.NoError(t, err)
	keys, err := repo.GetAPIKeyUsageTrend(ctx, start, end, "hour", 10, UsageLogFilters{})
	require.NoError(t, err)
	labels := []string{"2026-10-25 01:00", "2026-10-25 02:00", "2026-10-25 01:00 (2)", "2026-10-25 02:00 (2)", "2026-10-25 03:00"}
	require.Len(t, trend, len(labels))
	for i, label := range labels {
		require.Equal(t, label, trend[i].Date)
	}
	require.Len(t, users, 6)
	require.Len(t, keys, 6)
	for i, index := range []int{0, 1, 2, 2, 3, 4} {
		require.Equal(t, labels[index], users[i].Date)
		require.Equal(t, labels[index], keys[i].Date)
	}
	require.Equal(t, int64(8), users[2].Tokens)
	require.Equal(t, int64(8), keys[2].Tokens)
}
