package admin

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type dashboardCoverageRepo struct {
	dashboardUsageRepoCapture
	coverage *usagestats.UsageStatsCoverage
	reads    []usagestats.UsageCoverageSegment
}

func (r *dashboardCoverageRepo) UsageStatsCoverage(context.Context, time.Time, time.Time, bool) (*usagestats.UsageStatsCoverage, error) {
	return r.coverage, nil
}
func (r *dashboardCoverageRepo) GetUsageTrendWithUsageFilters(ctx context.Context, start, end time.Time, granularity string, filters usagestats.UsageLogFilters) ([]usagestats.TrendDataPoint, error) {
	r.reads = append(r.reads, usagestats.UsageCoverageSegment{Start: start, End: end})
	return []usagestats.TrendDataPoint{{Date: start.Format(time.DateOnly), Requests: r.coverage.Generation}}, nil
}
func TestDashboardCoverageAndCache(t *testing.T) {
	resetDashboardReadCachesForTest()
	t.Cleanup(resetDashboardReadCachesForTest)
	start := time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 3)
	full := usagestats.UsageCoverageSegment{Start: start, End: end}
	gap := usagestats.UsageCoverageSegment{Start: start.AddDate(0, 0, 1), End: start.AddDate(0, 0, 2), Date: "2026-12-20", Reason: "billing_usage_gap"}
	before := usagestats.UsageCoverageSegment{Start: start, End: gap.Start}
	after := usagestats.UsageCoverageSegment{Start: gap.End, End: end}
	complete := usagestats.UsageStatsCoverage{Timezone: "UTC", Generation: 1, Covered: []usagestats.UsageCoverageSegment{full}, Segments: []usagestats.UsageCoverageSegment{full}}
	repo := &dashboardCoverageRepo{coverage: &complete}
	h := NewDashboardHandler(service.NewDashboardService(repo, nil, nil, nil), nil)
	router := gin.New()
	router.GET("/snapshot", h.GetSnapshotV2)
	router.GET("/trend", h.GetUsageTrend)
	router.GET("/models", h.GetModelStats)
	object := func(value any) map[string]any {
		t.Helper()
		obj, ok := value.(map[string]any)
		require.True(t, ok, "expected JSON object, got %T", value)
		return obj
	}
	nonEmptyArray := func(value any) []any {
		t.Helper()
		items, ok := value.([]any)
		require.True(t, ok, "expected JSON array, got %T", value)
		require.NotEmpty(t, items)
		return items
	}
	get := func(path string, status int, hit string) map[string]any {
		t.Helper()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", path+"?start_date=2026-12-19&end_date=2026-12-21&timezone=UTC&include_stats=false&include_group_stats=true", nil))
		require.Equal(t, status, w.Code, w.Body.String())
		require.Equal(t, hit, w.Header().Get("X-Snapshot-Cache"))
		var body map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		if status == 503 {
			return body
		}
		return object(body["data"])
	}
	for _, path := range []string{"/snapshot", "/trend", "/models"} {
		get(path, 200, "miss")
		get(path, 200, "hit")
	}
	repo.reads = nil
	repo.coverage = &usagestats.UsageStatsCoverage{Timezone: "UTC", Generation: 1, Segments: []usagestats.UsageCoverageSegment{before, gap, after}, Covered: []usagestats.UsageCoverageSegment{before, after}, Excluded: []usagestats.UsageCoverageSegment{gap}}
	for _, path := range []string{"/snapshot", "/trend"} {
		data := get(path, 200, "miss")
		if path == "/snapshot" {
			require.ElementsMatch(t, []any{"models", "groups"}, data["unavailable_sections"])
		}
		require.Len(t, object(data["usage_coverage"])["covered"], 2)
		points := nonEmptyArray(data["trend"])
		require.Len(t, points, 2)
		require.Equal(t, float64(2), object(points[1])["coverage_index"])
	}
	require.Equal(t, []usagestats.UsageCoverageSegment{before, after, before, after}, repo.reads)
	rejected := get("/models", 503, "")
	require.Equal(t, "usage_stats_incomplete", rejected["reason"])
	require.Equal(t, float64(503), rejected["code"])
	excluded := nonEmptyArray(object(rejected["details"])["excluded"])
	require.Equal(t, "billing_usage_gap", object(excluded[0])["reason_code"])
	complete.Generation++
	repo.coverage = &complete
	for _, path := range []string{"/snapshot", "/trend"} {
		data := get(path, 200, "miss")
		require.NotContains(t, data, "unavailable_sections")
		points := nonEmptyArray(data["trend"])
		require.Equal(t, float64(2), object(points[0])["requests"])
	}
	get("/models", 200, "miss")
}

func TestDashboardDistributionCacheKeepsRequestZone(t *testing.T) {
	resetDashboardReadCachesForTest()
	t.Cleanup(resetDashboardReadCachesForTest)
	repo := &dashboardCoverageRepo{}
	h := NewDashboardHandler(service.NewDashboardService(repo, nil, nil, nil), nil)
	router := gin.New()
	router.GET("/models", h.GetModelStats)
	router.GET("/groups", h.GetGroupStats)
	router.GET("/users-ranking", h.GetUserSpendingRanking)
	// Same UTC instants and publication, different requested timezone names.
	for _, zone := range []string{"Asia/Shanghai", "Asia/Singapore"} {
		repo.coverage = &usagestats.UsageStatsCoverage{Timezone: zone, Generation: 1}
		for _, path := range []string{"/models", "/groups", "/users-ranking"} {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest("GET", path+"?start_date=2026-12-19&end_date=2026-12-19&timezone="+zone, nil))
			require.Equal(t, 200, w.Code, w.Body.String())
			var body struct {
				Data struct {
					Coverage usagestats.UsageStatsCoverage `json:"usage_coverage"`
				}
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			assert.Equal(t, zone, body.Data.Coverage.Timezone, path)
		}
	}
}

func TestAdminUsageRejectsInvalidCalendarRange(t *testing.T) {
	router := newAdminUsageRequestTypeTestRouter(&adminUsageRepoCapture{})
	h := NewDashboardHandler(service.NewDashboardService(&partialDashboardRepo{}, nil, nil, nil), nil)
	router.GET("/snapshot", h.GetSnapshotV2)
	router.GET("/trend", h.GetUsageTrend)
	for _, path := range []string{"/snapshot", "/trend", "/admin/usage/stats", "/admin/usage"} {
		for _, query := range []string{"start_date=2026-12-21&end_date=2026-12-20", "start_date=invalid&end_date=2026-12-20", "start_date=2026-12-20&end_date=2026-12-20&timezone=bad/zone"} {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest("GET", path+"?"+query+"&require_complete=true", nil))
			assert.Equal(t, 400, w.Code, "%s %s", path, query)
		}
	}
}

func TestAdminUsagePeriodBypassesCache(t *testing.T) {
	repo := &adminUsageRepoCapture{}
	router := newAdminUsageRequestTypeTestRouter(repo)
	for _, query := range []string{"", "?period=week", "?period=month"} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", "/admin/usage/stats"+query, nil))
		require.Equal(t, 200, w.Code, w.Body.String())
		assert.Equal(t, "bypass", w.Header().Get("X-Usage-Stats-Cache"), query)
		assert.True(t, repo.statsFilters.RequireComplete)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/admin/usage/stats?period=week&timezone=bad/zone", nil))
	assert.Equal(t, 400, w.Code)
}

func TestAdminUsageExportRequiresCompleteRange(t *testing.T) {
	repo := &adminUsageRepoCapture{}
	router := newAdminUsageRequestTypeTestRouter(repo)
	for _, tc := range []struct {
		query    string
		code     int
		required bool
	}{
		{"start_date=2026-12-20&end_date=2026-12-21", 200, false},
		{"require_complete=true&start_date=2026-12-20&end_date=2026-12-21&page=2", 200, true},
		{"require_complete=true&start_time=2026-12-20T07:05:08.276Z&end_time=2026-12-21T07:05:08.276Z", 200, true},
		{"require_complete=true&start_date=2026-12-20", 400, false},
		{"require_complete=true&start_date=2026-12-21&end_date=2026-12-20", 400, false},
		{"require_complete=unknown", 400, false},
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", "/admin/usage?"+tc.query, nil))
		require.Equal(t, tc.code, w.Code, tc.query)
		if tc.code == 200 {
			require.Equal(t, tc.required, repo.listFilters.RequireComplete, tc.query)
		}
	}
}
