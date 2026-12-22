//go:build unit

package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type userCoverageKeys struct {
	service.APIKeyRepository
	db *sql.DB
}

func (k userCoverageKeys) GetByID(ctx context.Context, id int64) (*service.APIKey, error) {
	key := &service.APIKey{ID: id}
	err := k.db.QueryRowContext(ctx, "SELECT user_id FROM api_keys WHERE id=$1", id).Scan(&key.UserID)
	return key, err
}

func TestUserUsageCoverageHTTPPostgres(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db := review29DB(t)
	review29Exec(t, db, `CREATE TABLE users(id bigint PRIMARY KEY,created_at timestamptz);
 INSERT INTO users VALUES(1,'2026-12-10 00:00+08'),(2,'2026-12-21 00:00+08');
 CREATE TABLE api_keys(id bigint PRIMARY KEY,user_id bigint,created_at timestamptz);
 INSERT INTO api_keys VALUES(11,1,'2026-12-10 00:00+08'),(12,1,'2026-12-21 00:00+08'),(22,2,'2026-12-21 00:00+08');
 ALTER TABLE groups ADD COLUMN name text;
 INSERT INTO groups(id,name) VALUES (7,'Team');
 ALTER TABLE usage_logs ADD COLUMN api_key_id bigint, ADD COLUMN requested_model text, ADD COLUMN model text DEFAULT 'm',
 ADD COLUMN inbound_endpoint text, ADD COLUMN upstream_endpoint text;
 UPDATE usage_stats_repair_control SET raw_safe_from='2026-12-15 00:00+08';
 INSERT INTO usage_logs(user_id,api_key_id,group_id,created_at,input_tokens) VALUES
 (1,11,7,'2026-12-19 21:00+08',1), (1,11,7,'2026-12-20 16:00+08',1000),
 (1,11,7,'2026-12-21 00:00+08',2), (1,12,7,'2026-12-21 15:05:08.275+08',4),
 (1,11,7,'2026-12-21 15:05:08.276+08',8), (2,22,7,'2026-12-21 12:00+08',16),
 (1,11,8,'2026-12-21 10:00+08',32);
 UPDATE usage_logs SET actual_cost=0.25,total_cost=2,account_stats_cost=1 WHERE input_tokens=1000;
 UPDATE usage_stats_repair_days SET state='quarantine',reason_code='billing_usage_gap' WHERE day_start='2026-12-20 00:00+08'`)
	repo := newUsageLogRepositoryWithSQL(nil, db)
	svc := service.NewUsageService(repo, nil, nil, nil)
	keys := service.NewAPIKeyService(userCoverageKeys{db: db}, nil, nil, nil, nil, nil, nil)
	h := handler.NewUsageHandler(svc, keys, nil, nil, nil)
	router := gin.New()
	var userID int64 = 1
	router.Use(func(c *gin.Context) { c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: userID}) })
	router.GET("/snapshot", h.DashboardSnapshotV2)
	router.GET("/trend", h.DashboardTrend)
	router.GET("/models", h.DashboardModels)
	router.GET("/stats", h.Stats)
	router.GET("/list", h.List)
	type response struct {
		Reason  string
		Details *usagestats.UsageStatsCoverage
		Data    struct {
			Basis    string                         `json:"usage_basis"`
			Tokens   int64                          `json:"total_tokens"`
			Requests int64                          `json:"total_requests"`
			Actual   float64                        `json:"total_actual_cost"`
			Coverage *usagestats.UsageStatsCoverage `json:"usage_coverage"`
			Errors   map[string]string              `json:"section_errors"`
			Trend    []usagestats.TrendDataPoint
			Models   []usagestats.ModelStat
			Groups   []usagestats.GroupStat
		}
	}
	get := func(t *testing.T, path string, status int) response {
		t.Helper()
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, status, rec.Code, rec.Body.String())
		require.NotContains(t, rec.Body.String(), "account_cost")
		require.NotContains(t, rec.Body.String(), "requested_model")
		var body response
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		if body.Data.Basis == "local" {
			require.NotNil(t, body.Data.Coverage)
			require.Equal(t, "local", body.Data.Coverage.Basis)
		}
		return body
	}
	const window = "?start_time=2026-12-20T07:05:08.276Z&end_time=2026-12-21T07:05:08.276Z&timezone=Asia%2FShanghai&granularity=hour&group_id=7"
	const partial = "&allow_partial=true&include_group_stats=true"
	const gap = "?start_date=2026-12-20&end_date=2026-12-20&timezone=Asia%2FShanghai"
	const incomplete = service.UsageStatsIncompleteReason
	const local = "&usage_basis=local"
	t.Run("local precise window includes quarantined records in every section", func(t *testing.T) {
		snap := get(t, "/snapshot"+window+local+"&include_group_stats=true", 200).Data
		require.Equal(t, "local", snap.Basis)
		require.Empty(t, snap.Errors)
		require.NotNil(t, snap.Coverage)
		require.Len(t, snap.Coverage.Excluded, 1)
		require.Equal(t, "billing_usage_gap", snap.Coverage.Excluded[0].Reason)
		require.Len(t, snap.Trend, 3)
		require.Equal(t, "2026-12-20 16:00", snap.Trend[0].Date)
		require.Equal(t, int64(1000), snap.Trend[0].TotalTokens)
		require.Len(t, snap.Models, 1)
		require.Equal(t, int64(1006), snap.Models[0].TotalTokens)
		require.Equal(t, 0.25, snap.Models[0].ActualCost)
		require.Len(t, snap.Groups, 1)
		require.Equal(t, int64(1006), snap.Groups[0].TotalTokens)
		for _, path := range []string{"/trend", "/models", "/stats"} {
			data := get(t, path+window+local, 200).Data
			require.Equal(t, "local", data.Basis, path)
			require.Equal(t, snap.Coverage, data.Coverage, path)
			switch path {
			case "/trend":
				require.Equal(t, snap.Trend, data.Trend)
			case "/models":
				require.Equal(t, snap.Models, data.Models)
			case "/stats":
				require.Equal(t, int64(3), data.Requests)
				require.Equal(t, int64(1006), data.Tokens)
				require.Equal(t, 0.25, data.Actual)
			}
		}
		get(t, "/list"+window+local+"&require_complete=true", 503)
		get(t, "/snapshot"+window+local+"&api_key_id=22", 403)
		key := get(t, "/stats"+window+local+"&api_key_id=12", 200).Data
		require.Empty(t, key.Coverage.Excluded)
		require.Equal(t, int64(4), key.Tokens)
	})
	t.Run("local all quarantined and before raw retention", func(t *testing.T) {
		snap := get(t, "/snapshot"+gap+local+partial, 200).Data
		require.Equal(t, "local", snap.Basis)
		require.Empty(t, snap.Errors)
		require.Empty(t, snap.Coverage.Covered)
		require.Len(t, snap.Trend, 1)
		require.Equal(t, int64(1000), snap.Trend[0].TotalTokens)
		require.Equal(t, int64(1000), snap.Models[0].TotalTokens)
		require.Equal(t, int64(1000), snap.Groups[0].TotalTokens)
		review29Exec(t, db, `UPDATE usage_stats_repair_control SET raw_safe_from='2026-12-20 00:00+08'`)
		t.Cleanup(func() {
			review29Exec(t, db, `UPDATE usage_stats_repair_control SET raw_safe_from='2026-12-15 00:00+08'`)
		})
		const early = "?start_date=2026-12-19&end_date=2026-12-19&timezone=Asia%2FShanghai"
		stats := get(t, "/stats"+early+local, 200).Data
		require.Equal(t, "local", stats.Basis)
		require.Equal(t, "raw_history_incomplete", stats.Coverage.Excluded[0].Reason)
		require.Equal(t, int64(1), stats.Tokens)
		get(t, "/stats"+early, 503)
	})
	t.Run("rolling window", func(t *testing.T) {
		snap := get(t, "/snapshot"+window+partial, 200).Data
		require.NotNil(t, snap.Coverage)
		require.Equal(t, "Asia/Shanghai", snap.Coverage.Timezone)
		require.Len(t, snap.Coverage.Segments, 2)
		require.Len(t, snap.Coverage.Excluded, 1)
		require.Equal(t, "billing_usage_gap", snap.Coverage.Excluded[0].Reason)
		require.Equal(t, "2026-12-20", snap.Coverage.Excluded[0].Date)
		require.Equal(t, "2026-12-20T15:05:08.276+08:00", snap.Coverage.Excluded[0].Start.Format(time.RFC3339Nano))
		require.Len(t, snap.Coverage.Covered, 1)
		require.Equal(t, "2026-12-21T00:00:00+08:00", snap.Coverage.Covered[0].Start.Format(time.RFC3339))
		require.Equal(t, map[string]string{"models": incomplete, "groups": incomplete}, snap.Errors)
		require.Nil(t, snap.Models)
		require.Nil(t, snap.Groups)
		require.Len(t, snap.Trend, 2)
		require.Equal(t, "2026-12-21 00:00", snap.Trend[0].Date)
		require.Equal(t, int64(2), snap.Trend[0].TotalTokens)
		require.Equal(t, "2026-12-21 15:00", snap.Trend[1].Date)
		require.Equal(t, int64(4), snap.Trend[1].TotalTokens)
		require.Equal(t, 1, snap.Trend[1].CoverageIndex)
		single := get(t, "/trend"+window, 200).Data
		require.Equal(t, snap.Coverage, single.Coverage)
		require.Equal(t, snap.Trend, single.Trend)
	})
	t.Run("strict windows", func(t *testing.T) {
		for _, path := range []string{"/snapshot" + window, "/snapshot" + window + "&include_model_stats=false", "/models" + window, "/stats" + window, "/list" + window + "&require_complete=true&page=2", "/trend" + gap} {
			result := get(t, path, 503)
			require.Equal(t, incomplete, result.Reason)
			require.NotNil(t, result.Details, path)
			require.Equal(t, "billing_usage_gap", result.Details.Excluded[0].Reason)
		}
	})
	t.Run("strict daily key query uses the selected timezone", func(t *testing.T) {
		start := time.Date(2026, 12, 21, 0, 0, 0, 0, timezone.Location())
		points, err := svc.GetAPIKeyDailyUsage(context.Background(), 1, 11, start, start.AddDate(0, 0, 1))
		require.NoError(t, err)
		require.Len(t, points, 1)
		require.Equal(t, "2026-12-21", points[0].Date)
		require.Equal(t, int64(42), points[0].TotalTokens)
		_, err = svc.GetAPIKeyDailyUsage(context.Background(), 1, 11, start.AddDate(0, 0, -1), start.AddDate(0, 0, 1))
		require.ErrorIs(t, err, service.ErrUsageStatsIncomplete)
		points, err = svc.GetAPIKeyDailyUsage(usagestats.WithLocalUsage(context.Background()), 1, 11, start.AddDate(0, 0, -3), start.AddDate(0, 0, 2))
		require.NoError(t, err)
		require.Len(t, points, 5)
		require.Equal(t, usagestats.APIKeyDailyUsagePoint{Date: "2026-12-18"}, points[0])
		require.Equal(t, int64(1), points[1].TotalTokens)
		require.Equal(t, int64(1000), points[2].TotalTokens)
		require.Equal(t, 0.25, points[2].ActualCost)
		require.Equal(t, int64(42), points[3].TotalTokens)
		require.Equal(t, usagestats.APIKeyDailyUsagePoint{Date: "2026-12-22"}, points[4])
	})
	t.Run("local daily key usage across midnight transition", func(t *testing.T) {
		loc, err := time.LoadLocation("America/Santiago")
		require.NoError(t, err)
		start := time.Date(2026, 9, 5, 0, 0, 0, 0, loc)
		end := time.Date(2026, 9, 8, 0, 0, 0, 0, loc)
		points, err := svc.GetAPIKeyDailyUsage(usagestats.WithLocalUsage(context.Background()), 1, 11, start, end)
		require.NoError(t, err)
		require.Equal(t, []usagestats.APIKeyDailyUsagePoint{{Date: "2026-09-05"}, {Date: "2026-09-06"}, {Date: "2026-09-07"}}, points)
	})
	t.Run("no covered data", func(t *testing.T) {
		snap := get(t, "/snapshot"+gap+partial, 200).Data
		require.NotNil(t, snap.Coverage)
		require.Empty(t, snap.Coverage.Covered)
		require.Nil(t, snap.Trend)
		require.Equal(t, map[string]string{"trend": incomplete, "models": incomplete, "groups": incomplete}, snap.Errors)
	})
	t.Run("two covered segments and requested zone", func(t *testing.T) {
		snap := get(t, "/snapshot?start_time=2026-12-19T13:00:00Z&end_time=2026-12-21T07:05:08.276Z&timezone=UTC&group_id=7&api_key_id=11&model=m"+partial, 200).Data
		require.NotNil(t, snap.Coverage)
		require.Equal(t, "UTC", snap.Coverage.Timezone)
		require.Len(t, snap.Coverage.Covered, 2)
		require.Len(t, snap.Trend, 2)
		for i, point := range snap.Trend {
			require.Equal(t, i+1, point.CoverageIndex)
			require.Equal(t, int64(i+1), point.TotalTokens)
		}
		require.Equal(t, "2026-12-19", snap.Trend[0].Date)
		require.Equal(t, "2026-12-20", snap.Trend[1].Date)
	})
	t.Run("key and user creation", func(t *testing.T) {
		t.Cleanup(func() { userID = 1 })
		get(t, "/snapshot"+window+"&api_key_id=22"+partial, 403)
		for _, tc := range []struct {
			user   int64
			suffix string
			tokens int64
		}{{1, "&api_key_id=12", 4}, {2, "", 16}} {
			userID = tc.user
			snap := get(t, "/snapshot"+window+tc.suffix+partial, 200).Data
			require.NotNil(t, snap.Coverage)
			require.Empty(t, snap.Coverage.Excluded)
			require.Len(t, snap.Coverage.Covered, 1)
			require.Equal(t, "2026-12-20T15:05:08.276+08:00", snap.Coverage.Covered[0].Start.Format(time.RFC3339Nano))
			require.Equal(t, snap.Coverage.Covered, snap.Coverage.Segments)
			require.Empty(t, snap.Errors)
			require.Len(t, snap.Trend, 1)
			require.Equal(t, tc.tokens, snap.Trend[0].TotalTokens)
			require.Len(t, snap.Models, 1)
			require.Equal(t, tc.tokens, snap.Models[0].TotalTokens)
			require.Len(t, snap.Groups, 1)
			require.Equal(t, tc.tokens, snap.Groups[0].TotalTokens)
			before := get(t, "/snapshot"+gap+tc.suffix+partial, 200).Data
			require.Empty(t, before.Errors)
			require.NotNil(t, before.Trend)
			require.Empty(t, before.Trend)
		}
	})
	t.Run("registration preserves the chart window and segment indices", func(t *testing.T) {
		review29Exec(t, db, `UPDATE api_keys SET created_at='2026-12-19 12:00+08' WHERE id=11;
 UPDATE api_keys SET created_at='2026-12-20 17:00+08' WHERE id=12`)
		t.Cleanup(func() {
			review29Exec(t, db, `UPDATE api_keys SET created_at='2026-12-10 00:00+08' WHERE id=11;
 UPDATE api_keys SET created_at='2026-12-21 00:00+08' WHERE id=12`)
		})
		snap := get(t, "/snapshot?start_date=2026-12-19&end_date=2026-12-21&timezone=Asia%2FShanghai&api_key_id=11"+partial, 200).Data
		require.Len(t, snap.Coverage.Segments, 3)
		require.Len(t, snap.Coverage.Covered, 2)
		require.Equal(t, "2026-12-19T00:00:00+08:00", snap.Coverage.Covered[0].Start.Format(time.RFC3339))
		require.Equal(t, snap.Coverage.Covered[0], snap.Coverage.Segments[0])
		require.Equal(t, "2026-12-22T00:00:00+08:00", snap.Coverage.Segments[2].End.Format(time.RFC3339))
		require.Len(t, snap.Trend, 2)
		require.Equal(t, 1, snap.Trend[0].CoverageIndex)
		require.Equal(t, 2, snap.Trend[1].CoverageIndex)

		snap = get(t, "/snapshot"+window+"&api_key_id=12"+partial, 200).Data
		require.Len(t, snap.Coverage.Segments, 3)
		require.Len(t, snap.Coverage.Covered, 2)
		require.Equal(t, "2026-12-20T15:05:08.276+08:00", snap.Coverage.Covered[0].Start.Format(time.RFC3339Nano))
		require.Equal(t, "2026-12-20T17:00:00+08:00", snap.Coverage.Covered[0].End.Format(time.RFC3339))
		require.Equal(t, snap.Coverage.Covered[0].End, snap.Coverage.Excluded[0].Start)
		require.Len(t, snap.Trend, 1)
		require.Equal(t, 2, snap.Trend[0].CoverageIndex)
		require.Equal(t, int64(4), snap.Trend[0].TotalTokens)
	})
	t.Run("same window after the quarantine is cleared", func(t *testing.T) {
		review29Exec(t, db, `UPDATE usage_stats_repair_days SET state='clean',applied_generation=generation WHERE day_start='2026-12-20 00:00+08'`)
		t.Cleanup(func() {
			review29Exec(t, db, `UPDATE usage_stats_repair_days SET state='quarantine' WHERE day_start='2026-12-20 00:00+08'`)
		})
		snap := get(t, "/snapshot"+window+partial, 200).Data
		require.Empty(t, snap.Coverage.Excluded)
		require.Empty(t, snap.Errors)
		require.Len(t, snap.Trend, 3)
		require.Equal(t, int64(1006), snap.Models[0].TotalTokens)
		require.Equal(t, int64(1006), snap.Groups[0].TotalTokens)
		require.Equal(t, snap.Trend, get(t, "/trend"+window, 200).Data.Trend)
	})
	t.Run("control configuration mismatch", func(t *testing.T) {
		review29Exec(t, db, `UPDATE usage_stats_repair_control SET timezone_name='UTC'`)
		t.Cleanup(func() { review29Exec(t, db, `UPDATE usage_stats_repair_control SET timezone_name='Asia/Shanghai'`) })
		snap := get(t, "/snapshot"+window+partial, 200).Data
		require.NotNil(t, snap.Coverage)
		require.Equal(t, "timezone_mismatch", snap.Coverage.Excluded[0].Reason)
		require.Nil(t, snap.Trend)
		require.Len(t, snap.Errors, 3)
		beforeKeyCreation := get(t, "/snapshot"+gap+"&api_key_id=12"+partial, 200).Data
		require.Len(t, beforeKeyCreation.Coverage.Excluded, 1)
		require.Equal(t, "timezone_mismatch", beforeKeyCreation.Coverage.Excluded[0].Reason)
		require.Nil(t, beforeKeyCreation.Trend)
		localSnap := get(t, "/snapshot"+window+local, 200).Data
		require.Equal(t, "local", localSnap.Basis)
		require.Equal(t, "timezone_mismatch", localSnap.Coverage.Excluded[0].Reason)
		require.Equal(t, int64(1006), localSnap.Models[0].TotalTokens)
	})
	t.Run("SQL failure only prevents the failed section", func(t *testing.T) {
		review29Exec(t, db, `ALTER TABLE usage_logs DROP COLUMN requested_model`)
		snap := get(t, "/snapshot?start_date=2026-12-21&end_date=2026-12-21&timezone=Asia%2FShanghai&group_id=7"+partial, 200).Data
		require.Equal(t, map[string]string{"models": "failed"}, snap.Errors)
		require.Len(t, snap.Trend, 1)
		require.Len(t, snap.Groups, 1)
		require.Equal(t, int64(14), snap.Groups[0].TotalTokens)
		localSnap := get(t, "/snapshot"+window+local+partial, 200).Data
		require.Equal(t, map[string]string{"models": "failed"}, localSnap.Errors)
		require.Len(t, localSnap.Trend, 3)
		require.Equal(t, int64(1006), localSnap.Groups[0].TotalTokens)
	})
	t.Run("missing control", func(t *testing.T) {
		review29Exec(t, db, `DELETE FROM usage_stats_repair_control`)
		snap := get(t, "/snapshot"+window+partial, 200).Data
		require.Len(t, snap.Coverage.Excluded, 1)
		require.Equal(t, "control_missing", snap.Coverage.Excluded[0].Reason)
		require.Nil(t, snap.Trend)
		require.Len(t, snap.Errors, 3)
		data := get(t, "/trend"+window+local, 200).Data
		require.Equal(t, "local", data.Basis)
		require.Equal(t, "control_missing", data.Coverage.Excluded[0].Reason)
		require.Len(t, data.Trend, 3)
		stats := get(t, "/stats"+window+local, 200).Data
		require.Equal(t, int64(1006), stats.Tokens)
		require.Equal(t, data.Coverage, stats.Coverage)
	})
}

func TestUserUsageRebuiltBillingDayPostgres(t *testing.T) {
	db := review29MigratedDB(t)
	ctx := context.Background()
	local := usagestats.WithLocalUsage(ctx)
	review29Exec(t, db, `INSERT INTO users(id,email,password_hash,created_at) VALUES
 (42,'old@example.invalid','fixture',CURRENT_DATE-6), (43,'new@example.invalid','fixture',CURRENT_DATE-2);
 INSERT INTO api_keys(id,user_id,key,name,created_at) VALUES(42,42,'fixture','Key',CURRENT_DATE-2);
 UPDATE usage_stats_repair_control SET raw_safe_from=CURRENT_DATE-10;
 INSERT INTO usage_stats_repair_days(timezone_name,day_start,day_end,generation,state,reason_code)
 VALUES ('Asia/Shanghai',CURRENT_DATE-3,CURRENT_DATE-2,1,'quarantine','billing_usage_gap')`)
	repo := newUsageLogRepositoryWithSQL(nil, db)
	svc := service.NewUsageService(repo, nil, nil, nil)
	admin := service.NewDashboardService(repo, nil, nil, nil)
	var start, end time.Time
	require.NoError(t, db.QueryRow("SELECT day_start,day_end FROM usage_stats_repair_days WHERE state='quarantine'").Scan(&start, &end))
	filters := usagestats.UsageLogFilters{UserID: 42, StartTime: &start, EndTime: &end}
	cards, err := svc.GetUserDashboardStats(local, 42)
	require.NoError(t, err)
	require.False(t, cards.UsageAvailability.Total)
	require.NoError(t, NewUsageStatsRepairQueue(db).RebuildBillingUsageDay(ctx))
	stats, err := svc.GetUserStatsWithFilters(local, filters)
	require.NoError(t, err)
	require.Empty(t, stats.UsageCoverage.Excluded)
	require.NotNil(t, stats.UsageCoverage.BillingReviewUntil)
	require.True(t, stats.UsageCoverage.BillingReviewUntil.Equal(end))
	t.Run("local cards", func(t *testing.T) {
		cards, err := svc.GetUserDashboardStats(local, 42)
		require.NoError(t, err)
		require.True(t, cards.UsageAvailability.Total)
		require.True(t, cards.UsageAvailability.WalletCost7d)
		require.Zero(t, cards.TotalRequests)
		strict, err := svc.GetUserDashboardStats(ctx, 42)
		require.NoError(t, err)
		require.False(t, strict.UsageAvailability.WalletCost7d)
		require.True(t, strict.SafeSince.Equal(end))
	})
	t.Run("before registration", func(t *testing.T) {
		for _, scope := range []usagestats.UsageLogFilters{{UserID: 43}, {UserID: 42, APIKeyID: 42}} {
			scope.StartTime, scope.EndTime = &start, &end
			snapshot, err := svc.GetUserUsageDashboard(local, scope, service.UserUsageDashboardQuery{Trend: true})
			require.NoError(t, err)
			require.Empty(t, snapshot.Coverage.Excluded)
			require.Nil(t, snapshot.Coverage.BillingReviewUntil)
		}
	})
	filters.RequireComplete = true
	for name, check := range map[string]func() error{
		"personal export": func() error {
			_, _, err := svc.ListUserWithFilters(local, pagination.PaginationParams{Page: 1, PageSize: 10}, filters)
			return err
		},
		"admin check":      func() error { return admin.CheckUsageStatsAvailable(local, start, end) },
		"repository check": func() error { return repo.CheckUsageStatsAvailable(local, start, end) },
	} {
		t.Run(name, func(t *testing.T) {
			err := check()
			require.ErrorIs(t, err, service.ErrUsageStatsIncomplete)
			details := service.UsageStatsErrorCoverage(err)
			require.Len(t, details.Excluded, 1)
			require.Equal(t, "billing_usage_gap", details.Excluded[0].Reason)
		})
	}
	review29Exec(t, db, "UPDATE usage_stats_repair_days SET generation=generation+1 WHERE state='quarantine'")
	cards, err = svc.GetUserDashboardStats(local, 42)
	require.NoError(t, err)
	require.False(t, cards.UsageAvailability.Total)
}

func TestUserUsageExportAndSnapshotPostgres(t *testing.T) {
	db := review29MigratedDB(t)
	ctx := context.Background()
	review29Exec(t, db, `INSERT INTO users(id,email,password_hash,created_at) VALUES(42,'export@example.invalid','fixture','2026-12-01 00:00+08');
 INSERT INTO groups(id,name) VALUES (42,'Team');
 INSERT INTO accounts(id,name,platform,type) VALUES(42,'test','openai','apikey');
 INSERT INTO api_keys(id,user_id,key,name,group_id,created_at) VALUES(42,42,'fixture','Key',42,'2026-12-21 00:00+08');
 UPDATE usage_stats_repair_control SET raw_safe_from='2026-12-14 00:00+08',timezone_name='Asia/Shanghai';
 INSERT INTO usage_logs(user_id,api_key_id,account_id,group_id,request_id,model,created_at,input_tokens) VALUES
 (42,42,42,42,'before','m','2026-12-21 12:00+08',8);
 INSERT INTO usage_stats_repair_days(timezone_name,day_start,day_end,generation,state,reason_code) VALUES
 ('Asia/Shanghai','2026-12-20 00:00+08','2026-12-21 00:00+08',1,'quarantine','billing_usage_gap')`)
	repo := newUsageLogRepositoryWithSQL(nil, db)
	svc := service.NewUsageService(repo, nil, nil, nil)
	start := time.Date(2026, 12, 20, 15, 5, 8, 276000000, timezone.Location())
	end := start.Add(24 * time.Hour)
	filters := usagestats.UsageLogFilters{UserID: 42, StartTime: &start, EndTime: &end, RequireComplete: true}
	params := pagination.PaginationParams{Page: 1, PageSize: 10}
	_, _, err := svc.ListUserWithFilters(ctx, params, filters)
	require.ErrorIs(t, err, service.ErrUsageStatsIncomplete)
	filters.APIKeyID = 42
	logs, page, err := svc.ListUserWithFilters(ctx, params, filters)
	require.NoError(t, err)
	require.Equal(t, int64(1), page.Total)
	require.Len(t, logs, 1)
	require.Equal(t, "before", logs[0].RequestID)
	require.Equal(t, "Team", logs[0].Group.Name)
	require.Equal(t, "Key", logs[0].APIKey.Name)
	require.Equal(t, "export@example.invalid", logs[0].User.Email)
	err = repo.WithUserUsageCoverage(ctx, 42, 42, start, end, func(snapshot service.UserUsageSnapshot) error {
		require.Empty(t, snapshot.Coverage.Excluded)
		require.Equal(t, "2026-12-21T00:00:00+08:00", snapshot.Start.Format(time.RFC3339))
		review29Exec(t, db, `UPDATE api_keys SET name='Changed' WHERE id=42;
     INSERT INTO usage_logs(user_id,api_key_id,account_id,group_id,request_id,model,created_at,input_tokens) VALUES
     (42,42,42,42,'after','m','2026-12-21 14:00+08',4);
     UPDATE usage_stats_repair_days SET state='quarantine',reason_code='billing_usage_gap' WHERE day_start='2026-12-21 00:00+08'`)
		readFilters := filters
		readFilters.RequireComplete = false
		rows, page, err := snapshot.Repository.ListWithFilters(ctx, params, readFilters)
		require.NoError(t, err)
		require.Equal(t, int64(1), page.Total)
		require.Len(t, rows, 1)
		require.Equal(t, "Key", rows[0].APIKey.Name)
		trend, err := snapshot.Repository.GetUsageTrendWithFilters(ctx, snapshot.Start, end, "day", 42, 42, 0, 0, "", nil, nil, nil)
		require.NoError(t, err)
		require.Len(t, trend, 1)
		require.Equal(t, int64(8), trend[0].TotalTokens)
		return nil
	})
	require.NoError(t, err)
	params.Page = 2
	_, _, err = svc.ListUserWithFilters(ctx, params, filters)
	require.ErrorIs(t, err, service.ErrUsageStatsIncomplete)
	require.Equal(t, "2026-12-21", service.UsageStatsErrorCoverage(err).Excluded[0].Date)
}
