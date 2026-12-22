package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestDashboardExactRangeValidation(t *testing.T) {
	resetDashboardReadCachesForTest()
	t.Cleanup(resetDashboardReadCachesForTest)
	h := NewDashboardHandler(service.NewDashboardService(&partialDashboardRepo{}, nil, nil, nil), nil)
	router := gin.New()
	router.GET("/snapshot", h.GetSnapshotV2)
	router.GET("/trend", h.GetUsageTrend)
	for _, query := range []string{
		"start_time=2026-12-19T12:56:54Z",
		"end_time=2026-12-20T12:56:54Z",
		"start_time=&end_time=",
		"start_time=2026-12-19&end_time=2026-12-20T12:56:54Z",
		"start_time=2026-12-19T12:56:54Z&end_time=garbage",
		"start_time=2026-12-19T12:56:54Z&end_time=2026-12-19T12:56:54Z",
		"start_time=2026-12-20T12:56:54Z&end_time=2026-12-19T12:56:54Z",
		"start_time=2026-12-13T12:56:54Z&end_time=2026-12-20T12:56:54.001Z",
		"start_time=2026-12-19T12:56:54Z&end_time=2026-12-20T12:56:54Z&start_date=2026-12-19",
		"start_time=2026-12-19T12:56:54Z&end_time=2026-12-20T12:56:54Z&end_date=2026-12-20",
		"start_time=2026-12-19T12:56:54Z&end_time=2026-12-20T12:56:54Z&timezone=bad/zone",
	} {
		for _, path := range []string{"/snapshot", "/trend"} {
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path+"?"+query, nil))
			require.Equal(t, http.StatusBadRequest, rec.Code, "%s?%s", path, query)
		}
	}
}

func TestDashboardExactRangeAndCalendarDayAcrossDST(t *testing.T) {
	resetDashboardReadCachesForTest()
	t.Cleanup(resetDashboardReadCachesForTest)
	repo := &partialDashboardRepo{availabilityErr: service.ErrUsageStatsIncomplete}
	h := NewDashboardHandler(service.NewDashboardService(repo, nil, nil, nil), nil)
	router := gin.New()
	router.GET("/snapshot", h.GetSnapshotV2)
	for _, tc := range []struct {
		zone, query, start, end, startDate, endDate string
	}{
		{"America/New_York", "start_time=2026-03-07T12:00:00.334-05:00&end_time=2026-03-08T13:00:00.334-04:00", "2026-03-07T17:00:00.334Z", "2026-03-08T17:00:00.334Z", "2026-03-07", "2026-03-08"},
		{"America/New_York", "start_time=2026-03-01T12:00:00.335-05:00&end_time=2026-03-08T13:00:00.335-04:00", "2026-03-01T17:00:00.335Z", "2026-03-08T17:00:00.335Z", "2026-03-01", "2026-03-08"},
		{"America/New_York", "start_time=2026-10-25T12:00:00.335-04:00&end_time=2026-11-01T11:00:00.335-05:00", "2026-10-25T16:00:00.335Z", "2026-11-01T16:00:00.335Z", "2026-10-25", "2026-11-01"},
		{"America/New_York", "start_date=2026-03-08&end_date=2026-03-08", "2026-03-08T05:00:00Z", "2026-03-09T04:00:00Z", "2026-03-08", "2026-03-08"},
		{"America/New_York", "start_date=2026-11-01&end_date=2026-11-01", "2026-11-01T04:00:00Z", "2026-11-02T05:00:00Z", "2026-11-01", "2026-11-01"},
		{"America/Santiago", "start_date=2026-09-06&end_date=2026-09-06", "2026-09-06T04:00:00Z", "2026-09-07T03:00:00Z", "2026-09-06", "2026-09-06"},
		{"America/Santiago", "start_date=2026-09-05&end_date=2026-09-05", "2026-09-05T04:00:00Z", "2026-09-06T04:00:00Z", "2026-09-05", "2026-09-05"},
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/snapshot?timezone="+tc.zone+"&"+tc.query, nil))
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var body struct {
			Data map[string]any `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		require.Equal(t, tc.start, body.Data["start_time"])
		require.Equal(t, tc.end, body.Data["end_time"])
		require.Equal(t, tc.startDate, body.Data["start_date"])
		require.Equal(t, tc.endDate, body.Data["end_date"])
		require.ElementsMatch(t, []string{"trend", "models"}, body.Data["unavailable_sections"])
		stats, ok := body.Data["stats"].(map[string]any)
		require.True(t, ok)
		require.Equal(t, 5.0, stats["today_actual_cost"])
	}
}

func TestDashboardExactRangeChecksIndependentCharts(t *testing.T) {
	resetDashboardReadCachesForTest()
	t.Cleanup(resetDashboardReadCachesForTest)
	repo := &partialDashboardRepo{availabilityErr: service.ErrUsageStatsIncomplete}
	h := NewDashboardHandler(service.NewDashboardService(repo, nil, nil, nil), nil)
	for path, handler := range map[string]gin.HandlerFunc{
		"/trend": h.GetUsageTrend, "/models": h.GetModelStats, "/groups": h.GetGroupStats,
		"/users-ranking": h.GetUserSpendingRanking, "/user-breakdown": h.GetUserBreakdown,
		"/users-trend": h.GetUserUsageTrend, "/api-keys-trend": h.GetAPIKeyUsageTrend,
	} {
		t.Run(path, func(t *testing.T) {
			router := gin.New()
			router.GET(path, handler)
			for _, query := range []string{
				"start_time=2026-12-19T12:56:54.334Z&end_time=2026-12-20T12:56:54.334Z",
				"start_time=2026-12-13T12:56:54.334Z&end_time=2026-12-20T12:56:54.334Z",
				"start_date=2026-12-13&end_date=2026-12-19&user_id=42",
			} {
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path+"?"+query, nil))
				require.Equal(t, http.StatusServiceUnavailable, rec.Code, "%s %s", query, rec.Body.String())
				require.Contains(t, rec.Body.String(), service.UsageStatsIncompleteReason)
			}
		})
	}
}

func TestDashboardExactRangeBypassesCalendarCache(t *testing.T) {
	resetDashboardReadCachesForTest()
	t.Cleanup(resetDashboardReadCachesForTest)
	repo := &snapshotChartRepo{cost: 7}
	handler := NewDashboardHandler(service.NewDashboardService(repo, nil, nil, nil), nil)
	router := gin.New()
	router.GET("/snapshot", handler.GetSnapshotV2)
	router.GET("/trend", handler.GetUsageTrend)
	const date = "start_date=2026-12-19&end_date=2026-12-19"
	const exact = "start_time=2026-12-19T00:00:00Z&end_time=2026-12-20T00:00:00Z"
	for _, path := range []string{"/trend", "/snapshot"} {
		for _, tc := range []struct {
			query, cache string
			cost, want   float64
		}{
			{date, "miss", 7, 7},
			{exact, "miss", 8, 8},
			{exact, "miss", 9, 9},
			{"start_time=2026-12-13T00:00:00.334Z&end_time=2026-12-20T00:00:00.334Z", "miss", 10, 10},
			{date, "hit", 11, 7},
		} {
			repo.cost = tc.cost
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path+"?timezone=UTC&include_stats=false&include_model_stats=false&"+tc.query, nil))
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.Equal(t, tc.cache, rec.Header().Get("X-Snapshot-Cache"))
			if path == "/snapshot" {
				require.NotEmpty(t, rec.Header().Get("ETag"))
			}
			var body struct {
				Data dashboardSnapshotV2Response `json:"data"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			require.Len(t, body.Data.Trend, 1)
			require.Equal(t, tc.want, body.Data.Trend[0].ActualCost)
		}
	}
}

func TestDashboardCalendarCachesDistinguishTimezones(t *testing.T) {
	resetDashboardReadCachesForTest()
	t.Cleanup(resetDashboardReadCachesForTest)
	repo := &snapshotChartRepo{}
	h := NewDashboardHandler(service.NewDashboardService(repo, nil, nil, nil), nil)
	router := gin.New()
	router.GET("/trend", h.GetUsageTrend)
	router.GET("/snapshot", h.GetSnapshotV2)
	for _, path := range []string{"/trend", "/snapshot"} {
		// These local dates have identical UTC bounds but different labels.
		for _, tc := range []struct{ zone, date, cache string }{
			{"Pacific/Honolulu", "2026-12-19", "miss"},
			{"Pacific/Kiritimati", "2026-12-20", "miss"},
			{"Pacific/Honolulu", "2026-12-19", "hit"},
		} {
			url := path + "?include_stats=false&include_model_stats=false&timezone=" + tc.zone + "&start_date=" + tc.date + "&end_date=" + tc.date
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.Equal(t, tc.cache, rec.Header().Get("X-Snapshot-Cache"), url)
			var body struct {
				Data dashboardSnapshotV2Response `json:"data"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			require.Equal(t, tc.date, body.Data.StartDate)
			require.Equal(t, tc.date, body.Data.EndDate)
		}
	}
}
