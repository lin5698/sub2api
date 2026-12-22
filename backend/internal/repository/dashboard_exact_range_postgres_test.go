//go:build unit

package repository

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestDashboardExactRangePostgres(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db := review29DB(t)
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET raw_safe_from='2026-12-01 00:00+08';
	ALTER TABLE groups ADD COLUMN name TEXT;
	ALTER TABLE usage_logs ADD COLUMN api_key_id BIGINT DEFAULT 1,
		ADD COLUMN inbound_endpoint TEXT, ADD COLUMN upstream_endpoint TEXT,
		ADD COLUMN requested_model TEXT, ADD COLUMN model TEXT DEFAULT 'test-model';
	CREATE TABLE users(id BIGINT PRIMARY KEY, email TEXT, username TEXT);
	CREATE TABLE api_keys(id BIGINT PRIMARY KEY, name TEXT);
	INSERT INTO usage_logs(created_at,input_tokens,actual_cost,is_probe) VALUES
		('2026-12-19 20:56:54.333999+08',100,100,false),
		('2026-12-19 20:56:54.334+08',1,1,true),
		('2026-12-20 08:00:00+08',2,2,false),
		('2026-12-20 20:56:54.333999+08',4,4,false),
		('2026-12-20 20:56:54.334+08',8,8,false);
	INSERT INTO usage_dashboard_hourly(bucket_start,total_requests,actual_cost) VALUES
		('2026-12-19 20:00+08',2,101),('2026-12-20 08:00+08',1,2),('2026-12-20 20:00+08',2,12);
	INSERT INTO usage_dashboard_daily(bucket_date,total_requests,actual_cost) VALUES
		('2026-12-19',2,101),('2026-12-20',3,14)`)
	repo := NewUsageLogRepository(nil, db)
	h := admin.NewDashboardHandler(service.NewDashboardService(repo, nil, nil, nil), nil)
	usage := admin.NewUsageHandler(service.NewUsageService(repo, nil, nil, nil), nil, nil, nil)
	router := gin.New()
	router.GET("/usage/stats", usage.Stats)
	router.GET("/usage", usage.List)
	router.GET("/snapshot", h.GetSnapshotV2)
	router.GET("/trend", h.GetUsageTrend)
	router.GET("/users-trend", h.GetUserUsageTrend)
	router.GET("/api-keys-trend", h.GetAPIKeyUsageTrend)
	router.GET("/models", h.GetModelStats)
	router.GET("/groups", h.GetGroupStats)
	router.GET("/users-ranking", h.GetUserSpendingRanking)
	router.GET("/user-breakdown", h.GetUserBreakdown)

	type point struct {
		Date              string  `json:"date"`
		Requests          int     `json:"requests"`
		ActualCost        float64 `json:"actual_cost"`
		ProbePromptTokens int     `json:"probe_prompt_tokens"`
	}
	type result struct {
		Start       string   `json:"start_time"`
		End         string   `json:"end_time"`
		Trend       []point  `json:"trend"`
		Models      []point  `json:"models"`
		Groups      []point  `json:"groups"`
		UsersTrend  []point  `json:"users_trend"`
		Ranking     []point  `json:"ranking"`
		Users       []point  `json:"users"`
		Unavailable []string `json:"unavailable_sections"`
	}
	fetch := func(path, query string) result {
		t.Helper()
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path+"?"+query, nil))
		require.Equal(t, http.StatusOK, rec.Code, "%s: %s", path, rec.Body.String())
		var body struct {
			Data result `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		require.Equal(t, "2026-12-19T12:56:54.334Z", body.Data.Start)
		require.Equal(t, "2026-12-20T12:56:54.334Z", body.Data.End)
		return body.Data
	}
	const window = "start_time=2026-12-19T20:56:54.334%2B08:00&end_time=2026-12-20T12:56:54.334Z&timezone=Asia/Shanghai&granularity=hour"
	const options = "&include_stats=false&include_users_trend=true&include_group_stats=true"
	snapshot := fetch("/snapshot", window+options)
	for _, series := range [][]point{snapshot.Trend, snapshot.UsersTrend, fetch("/trend", window).Trend, fetch("/users-trend", window+"&metric=actual_cost").Trend, fetch("/api-keys-trend", window).Trend} {
		require.Len(t, series, 3)
		require.Equal(t, []string{"2026-12-19 20:00", "2026-12-20 08:00", "2026-12-20 20:00"}, []string{series[0].Date, series[1].Date, series[2].Date})
		require.Equal(t, 3, series[0].Requests+series[1].Requests+series[2].Requests)
	}
	require.Equal(t, 1, snapshot.Trend[0].ProbePromptTokens)
	require.Equal(t, 7.0, snapshot.Trend[0].ActualCost+snapshot.Trend[1].ActualCost+snapshot.Trend[2].ActualCost)
	for _, series := range [][]point{snapshot.Models, snapshot.Groups, fetch("/models", window).Models, fetch("/groups", window).Groups, fetch("/users-ranking", window).Ranking, fetch("/user-breakdown", window+"&model=test-model").Users} {
		require.Equal(t, []point{{Requests: 3, ActualCost: 7}}, series)
	}
	daily := fetch("/snapshot", strings.Replace(window, "granularity=hour", "granularity=day", 1)+options)
	require.Equal(t, []point{{Date: "2026-12-19", Requests: 1, ActualCost: 1, ProbePromptTokens: 1}, {Date: "2026-12-20", Requests: 2, ActualCost: 6}}, daily.Trend)
	utc := fetch("/trend", strings.Replace(window, "Asia/Shanghai", "UTC", 1))
	require.Equal(t, "2026-12-19 12:00", utc.Trend[0].Date)
	t.Run("calendar buckets in the requested timezone", func(t *testing.T) {
		for _, path := range []string{"/trend", "/users-trend", "/api-keys-trend", "/snapshot"} {
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path+"?start_date=2026-12-19&end_date=2026-12-19&timezone=America/New_York&granularity=day"+options, nil))
			require.Equal(t, 200, rec.Code, rec.Body.String())
			var body struct{ Data result }
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			require.Len(t, body.Data.Trend, 1, path)
			require.Equal(t, "2026-12-19", body.Data.Trend[0].Date, path)
			require.Equal(t, 3, body.Data.Trend[0].Requests, path)
			if path == "/snapshot" {
				require.Len(t, body.Data.UsersTrend, 1)
				require.Equal(t, 3, body.Data.UsersTrend[0].Requests)
			}
		}
	})
	t.Run("entity trend cache separates filters", func(t *testing.T) {
		for _, path := range []string{"/users-trend", "/api-keys-trend"} {
			for _, tc := range []struct {
				model, cache string
				requests     int
			}{
				{"test-model", "miss", 3}, {"absent", "miss", 0}, {"test-model", "hit", 3},
			} {
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path+"?start_date=2026-12-20&end_date=2026-12-20&timezone=Asia/Shanghai&model="+tc.model, nil))
				require.Equal(t, 200, rec.Code, rec.Body.String())
				require.Equal(t, tc.cache, rec.Header().Get("X-Snapshot-Cache"), path)
				var body struct{ Data result }
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
				var requests int
				for _, row := range body.Data.Trend {
					requests += row.Requests
				}
				require.Equal(t, tc.requests, requests, path)
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path+"?user_id=invalid", nil))
			require.Equal(t, http.StatusBadRequest, rec.Code, path)
		}
	})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/usage/stats?user_id=1&"+window, nil))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var summary struct {
		Data UsageStats `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &summary))
	require.Equal(t, int64(3), summary.Data.TotalRequests)
	require.Equal(t, 7.0, summary.Data.TotalActualCost)
	review29Exec(t, db, `UPDATE usage_stats_repair_days SET state='quarantine' WHERE day_start='2026-12-19 00:00+08'`)
	partial := fetch("/snapshot", window+options)
	require.ElementsMatch(t, []string{"models", "groups", "users_trend"}, partial.Unavailable)
	require.Equal(t, snapshot.Trend[1:], partial.Trend)
	require.Equal(t, partial.Trend, fetch("/trend", window).Trend)
	for _, path := range []string{"/users-ranking?", "/usage/stats?user_id=1&", "/users-trend?", "/models?", "/groups?", "/usage?require_complete=true&page=2&"} {
		for _, query := range []string{window, "start_date=2026-12-19&end_date=2026-12-20&timezone=Asia/Shanghai"} {
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path+query, nil))
			require.Equal(t, http.StatusServiceUnavailable, rec.Code)
			require.Contains(t, rec.Body.String(), service.UsageStatsIncompleteReason)
			require.Contains(t, rec.Body.String(), `"excluded"`)
		}
	}
}

func TestDashboardExactWindowPostgres(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db := review29DB(t)
	review29Exec(t, db, `CREATE TABLE users(id bigint PRIMARY KEY, email text, username text);
 CREATE TABLE api_keys(id bigint PRIMARY KEY, name text);
 ALTER TABLE usage_logs ADD COLUMN api_key_id bigint DEFAULT 1;
 UPDATE usage_stats_repair_control SET raw_safe_from='2026-10-01 00:00+08';
 INSERT INTO usage_logs (created_at,input_tokens,actual_cost,user_id,api_key_id) VALUES
 ('2026-10-25 07:30:00.333+00',500,500,1,1),
 ('2026-10-25 07:30:00.334+00',10,10,1,1),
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
	daily, err := repo.GetUsageTrendWithUsageFilters(ctx, start, end, "day", UsageLogFilters{})
	require.NoError(t, err)
	require.Len(t, daily, 1)
	require.Equal(t, int64(10), daily[0].TotalTokens)
	week, err := repo.GetUsageTrendWithUsageFilters(ctx, end.Add(-168*time.Hour), end, "day", UsageLogFilters{})
	require.NoError(t, err)
	require.Len(t, week, 2)
	require.Equal(t, "2026-10-25", week[0].Date)
	require.Equal(t, int64(10), week[0].TotalTokens)
	require.Equal(t, "2026-11-01", week[1].Date)
	require.Equal(t, int64(110), week[1].TotalTokens)
	review29Exec(t, db, `UPDATE usage_stats_repair_days SET state='quarantine',reason_code='raw_history_incomplete'`)
	require.ErrorIs(t, repo.CheckUsageStatsAvailable(ctx, start, end), service.ErrUsageStatsIncomplete)
	boundary := time.Date(2026, 11, 1, 16, 0, 0, 0, time.UTC)
	require.NoError(t, repo.CheckUsageStatsAvailable(ctx, boundary, boundary.Add(time.Hour)))
	require.ErrorIs(t, repo.CheckUsageStatsAvailable(ctx, boundary.Add(-time.Millisecond), boundary.Add(time.Hour)), service.ErrUsageStatsIncomplete)
}

func TestDashboardExactWindowTwoHourRollbackPostgres(t *testing.T) {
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
