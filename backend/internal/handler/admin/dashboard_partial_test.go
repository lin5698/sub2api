package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type partialDashboardRepo struct {
	dashboardUsageRepoCapture
	availabilityErr error
	statsErr        error
	verified        *usagestats.DashboardVerifiedTotals
}

func (r *partialDashboardRepo) CheckUsageStatsAvailable(context.Context, time.Time, time.Time) error {
	return r.availabilityErr
}

func (r *partialDashboardRepo) GetDashboardStats(context.Context) (*usagestats.DashboardStats, error) {
	return &usagestats.DashboardStats{
		TotalUsers: 8, TotalActualCost: 999, TodayActualCost: 5,
		VerifiedTotals:    r.verified,
		UsageAvailability: &usagestats.DashboardUsageAvailability{Today: true, Hourly: true, Performance: true},
	}, r.statsErr
}

func TestDashboardPartialHTTPPreservesCardsAndUptime(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, path := range []string{"/stats", "/snapshot?include_users_trend=true&include_group_stats=true"} {
		t.Run(path, func(t *testing.T) {
			resetDashboardReadCachesForTest()
			t.Cleanup(resetDashboardReadCachesForTest)
			repo := &partialDashboardRepo{availabilityErr: service.ErrUsageStatsIncomplete}
			handler := NewDashboardHandler(service.NewDashboardService(repo, nil, nil, nil), nil)
			handler.startTime = time.Now().Add(-time.Minute)
			router := gin.New()
			router.GET("/stats", handler.GetStats)
			router.GET("/snapshot", handler.GetSnapshotV2)
			for i := 0; i < 2; i++ {
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
				require.Equal(t, 200, rec.Code, rec.Body.String())
				var body struct {
					Data map[string]any `json:"data"`
				}
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
				stats := body.Data
				if path != "/stats" {
					require.ElementsMatch(t, []any{"trend", "models", "groups", "users_trend"}, body.Data["unavailable_sections"])
					for _, section := range []string{"trend", "models", "groups", "users_trend"} {
						require.NotContains(t, body.Data, section)
					}
					statsRaw, statsOK := body.Data["stats"].(map[string]any)
					require.True(t, statsOK)
					stats = statsRaw
				}
				require.Nil(t, stats["total_actual_cost"])
				require.Equal(t, float64(5), stats["today_actual_cost"])
				require.Equal(t, float64(8), stats["total_users"])
				require.GreaterOrEqual(t, stats["uptime"], float64(59))
				usageAvail, availOK := stats["usage_availability"].(map[string]any)
				require.True(t, availOK)
				require.Equal(t, false, usageAvail["total"])
			}
		})
	}
}

func TestDashboardRefreshRechecksPublishedDays(t *testing.T) {
	resetDashboardReadCachesForTest()
	t.Cleanup(resetDashboardReadCachesForTest)
	repo := &partialDashboardRepo{verified: &usagestats.DashboardVerifiedTotals{
		StartDate: "2026-08-11", EndDate: "2026-08-12", TotalRequests: 5,
	}}
	handler := NewDashboardHandler(service.NewDashboardService(repo, nil, nil, nil), nil)
	router := gin.New()
	router.GET("/snapshot", handler.GetSnapshotV2)
	const path = "/snapshot?start_date=2026-08-11&end_date=2026-08-12&include_trend=false&include_model_stats=false"
	first := httptest.NewRecorder()
	router.ServeHTTP(first, httptest.NewRequest("GET", path, nil))
	require.Equal(t, 200, first.Code)
	require.Contains(t, first.Body.String(), `"verified_totals"`)
	require.NotEmpty(t, first.Header().Get("ETag"))

	// A late write invalidated the report since the previous request.
	repo.verified = nil
	refresh := httptest.NewRequest("GET", path, nil)
	refresh.Header.Set("If-None-Match", first.Header().Get("ETag"))
	second := httptest.NewRecorder()
	router.ServeHTTP(second, refresh)
	require.Equal(t, 200, second.Code)
	require.NotContains(t, second.Body.String(), `"verified_totals"`)
	require.Contains(t, second.Body.String(), `"total_requests":null`)
}

func TestDashboardPartialDoesNotHideDatabaseErrors(t *testing.T) {
	repo := &partialDashboardRepo{availabilityErr: errors.New("database unavailable")}
	handler := NewDashboardHandler(service.NewDashboardService(repo, nil, nil, nil), nil)
	_, _, err := handler.buildSnapshotV2Response(context.Background(), "", time.Now().Add(-time.Hour), time.Now(), "hour", &usagestats.UsageLogFilters{}, true, true, false, false, false, 12)
	require.ErrorContains(t, err, "database unavailable")
}

type snapshotChartRepo struct {
	partialDashboardRepo
	cost float64
}

func (r *snapshotChartRepo) GetUsageTrendWithUsageFilters(context.Context, time.Time, time.Time, string, usagestats.UsageLogFilters) ([]usagestats.TrendDataPoint, error) {
	return []usagestats.TrendDataPoint{{ActualCost: r.cost}}, nil
}

func TestDashboardPartialSnapshotDoesNotMixSectionCaches(t *testing.T) {
	resetDashboardReadCachesForTest()
	t.Cleanup(resetDashboardReadCachesForTest)
	repo := &snapshotChartRepo{cost: 999}
	handler := NewDashboardHandler(service.NewDashboardService(repo, nil, nil, nil), nil)
	start := time.Date(2026, 10, 29, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 1)
	ctx := context.Background()
	_, _, err := handler.getUsageTrendCached(ctx, start, end, "day", usagestats.UsageLogFilters{})
	require.NoError(t, err)
	repo.cost = 5
	entry, _, err := handler.buildSnapshotV2Response(ctx, "", start, end, "day", &usagestats.UsageLogFilters{}, false, true, false, false, false, 12)
	require.NoError(t, err)
	resp, ok := entry.Payload.(*dashboardSnapshotV2Response)
	require.True(t, ok, "unexpected snapshot payload type %T", entry.Payload)
	require.NotNil(t, resp)
	require.Len(t, resp.Trend, 1)
	require.Equal(t, float64(5), resp.Trend[0].ActualCost, "the entire response cache is allowed; unrelated section caches must not override snapshot reads")
}
