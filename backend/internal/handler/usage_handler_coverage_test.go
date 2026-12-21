package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type userDashboardCardsCapture struct {
	service.UsageLogRepository
	userID int64
	local  bool
}

func (s *userDashboardCardsCapture) GetUserDashboardStats(ctx context.Context, id int64) (*usagestats.UserDashboardStats, error) {
	s.userID, s.local = id, usagestats.IsLocalUsage(ctx)
	return &usagestats.UserDashboardStats{}, nil
}

type localUsageKeys struct{ service.APIKeyRepository }

func (localUsageKeys) VerifyOwnership(_ context.Context, _ int64, _ []int64) ([]int64, error) {
	return []int64{7}, nil
}

func (s *userDashboardCardsCapture) GetUserAPIKeyUsageStats(ctx context.Context, userID int64, ids []int64) (map[int64]*service.UserAPIKeyUsageStats, error) {
	s.userID, s.local = userID, usagestats.IsLocalUsage(ctx)
	stats := make(map[int64]*service.UserAPIKeyUsageStats)
	for _, id := range ids {
		stats[id] = &service.UserAPIKeyUsageStats{APIKeyID: id}
	}
	return stats, nil
}

func TestUserUsageLocalKeyScope(t *testing.T) {
	repo := &userDashboardCardsCapture{}
	keys := service.NewAPIKeyService(localUsageKeys{}, nil, nil, nil, nil, nil, nil)
	h := NewUsageHandler(service.NewUsageService(repo, nil, nil, nil), keys, nil, nil, nil)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 42})
	c.Request = httptest.NewRequest(http.MethodPost, "/usage/dashboard/api-keys-usage?usage_basis=local", strings.NewReader(`{"api_key_ids":[7,8]}`))
	h.DashboardAPIKeysUsage(c)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, int64(42), repo.userID)
	require.True(t, repo.local)
	require.Contains(t, rec.Body.String(), `"usage_basis":"local"`)
	require.Contains(t, rec.Body.String(), `"api_key_id":7`)
	require.NotContains(t, rec.Body.String(), `"api_key_id":8`)
}

func TestUserUsageLocalDashboardCardsScope(t *testing.T) {
	repo := &userDashboardCardsCapture{}
	h := NewUsageHandler(service.NewUsageService(repo, nil, nil, nil), nil, nil, nil, nil)
	for _, query := range []string{"?usage_basis=local", "", "?usage_basis=other"} {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 42})
		c.Request = httptest.NewRequest(http.MethodGet, "/usage/dashboard/stats"+query, nil)
		h.DashboardStats(c)
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, int64(42), repo.userID)
		require.Equal(t, query == "?usage_basis=local", repo.local)
	}
}

func (s *userUsageRepoCapture) WithUserUsageCoverage(_ context.Context, userID, _ int64, start, end time.Time, read func(service.UserUsageSnapshot) error) error {
	s.checkedUserID, s.checkedStart, s.checkedEnd = userID, start, end
	coverage := &usagestats.UsageStatsCoverage{Timezone: start.Location().String()}
	if errors.Is(s.checkErr, service.ErrUsageStatsIncomplete) {
		coverage.Excluded = []usagestats.UsageCoverageSegment{{Start: start, End: end, Reason: "quarantine"}}
	} else if s.checkErr != nil {
		return s.checkErr
	} else {
		coverage.Covered = []usagestats.UsageCoverageSegment{{Start: start, End: end}}
	}
	return read(service.UserUsageSnapshot{Repository: s, Coverage: coverage, Start: start, ReadSection: func(query func() error) error { return query() }})
}

func (s *userUsageStatsUnavailableRepo) WithUserUsageCoverage(_ context.Context, _, _ int64, start, end time.Time, read func(service.UserUsageSnapshot) error) error {
	return read(service.UserUsageSnapshot{Repository: s, Start: start, Coverage: &usagestats.UsageStatsCoverage{Timezone: start.Location().String()}, ReadSection: func(query func() error) error { return query() }})
}

func TestUserUsagePreciseRangeIsSharedByListStatsAndCharts(t *testing.T) {
	repo := &userUsageRepoCapture{}
	router := newUserUsageRequestTypeTestRouter(repo)
	const query = "?start_time=2026-11-10T22:05:08.276Z&end_time=2026-12-21T07:05:08.276Z&timezone=Asia%2FShanghai"
	for _, path := range []string{"/usage", "/usage/stats", "/usage/dashboard/models", "/usage/dashboard/trend", "/usage/dashboard/snapshot-v2"} {
		t.Run(path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path+query, nil))
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			start, end := repo.checkedStart, repo.checkedEnd
			if path == "/usage" {
				require.NotNil(t, repo.listFilters.StartTime)
				require.NotNil(t, repo.listFilters.EndTime)
				start, end = *repo.listFilters.StartTime, *repo.listFilters.EndTime
			}
			require.Equal(t, "2026-11-11T06:05:08.276+08:00", start.Format(time.RFC3339Nano))
			require.Equal(t, "2026-12-21T15:05:08.276+08:00", end.Format(time.RFC3339Nano))
		})
	}
}

func TestUserUsageMidnightTransition(t *testing.T) {
	const query = "?start_date=2026-09-06&end_date=2026-09-06&timezone=America/Santiago"
	for _, path := range []string{"/usage", "/usage/stats", "/usage/dashboard/snapshot-v2"} {
		t.Run(path, func(t *testing.T) {
			repo := &userUsageRepoCapture{}
			rec := httptest.NewRecorder()
			newUserUsageRequestTypeTestRouter(repo).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path+query, nil))
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			start, end := repo.checkedStart, repo.checkedEnd
			if path == "/usage" {
				start, end = *repo.listFilters.StartTime, *repo.listFilters.EndTime
			}
			require.Equal(t, "2026-09-06T04:00:00Z", start.UTC().Format(time.RFC3339))
			require.Equal(t, "2026-09-07T03:00:00Z", end.UTC().Format(time.RFC3339))
		})
	}
}

func TestUserUsageRejectsAmbiguousRangeOrTimezone(t *testing.T) {
	router := newUserUsageRequestTypeTestRouter(&userUsageRepoCapture{})
	const valid = "start_time=2026-12-20T16:00:00Z&end_time=2026-12-20T16:00:00.001Z"
	for _, q := range []string{"start_time=2026-12-20T16:00:00Z", "end_time=2026-12-20T16:00:00Z", "start_time=2026-12-20T16:00:00Z&end_time=2026-12-20T16:00:00Z", valid + "&start_date=2026-12-20", valid + "&end_date=2026-12-20", valid + "&period=today", valid + "&timezone=unknown", "timezone=Local", "start_date=2026-12-22&end_date=2026-12-20"} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/usage/dashboard/snapshot-v2?"+q, nil))
		require.Equal(t, http.StatusBadRequest, rec.Code, q)
	}
}

func TestUserUsageDailyRejectsUnknownTimezone(t *testing.T) {
	repo := &dailyUsageRepoStub{}
	router := newDailyUsageTestRouter(repo, &dailyUsageAPIKeyRepoStub{keys: map[int64]*service.APIKey{7: {ID: 7, UserID: 42}}}, 42)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/user/api-keys/7/usage/daily?timezone=bad", nil))
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.False(t, repo.called)
}

func TestUserUsageExportsCheckTheScopedWindowOnEveryPage(t *testing.T) {
	repo := &userUsageRepoCapture{checkErr: service.ErrUsageStatsIncomplete}
	router := newUserUsageRequestTypeTestRouter(repo)
	for _, tc := range []struct {
		query  string
		status int
	}{
		{"?require_complete=true", 400},
		{"?require_complete=unknown", 400},
		{"?require_complete=true&start_date=2026-12-20", 400},
		{"?start_date=2026-12-20&end_date=2026-12-21", 200},
		{"?start_date=2026-12-20&end_date=2026-12-21&require_complete=true&page=2", 503},
		{"?start_time=2026-12-20T12:00:00Z&end_time=2026-12-21T12:00:00Z&require_complete=true", 503},
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/usage"+tc.query, nil))
		require.Equal(t, tc.status, rec.Code, tc.query)
		if tc.status == 503 {
			require.Contains(t, rec.Body.String(), service.UsageStatsIncompleteReason)
			require.Equal(t, int64(42), repo.checkedUserID)
		}
	}
	repo.checkErr = nil
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/usage?start_date=2026-12-21&end_date=2026-12-21&require_complete=true&page=2&sort_by=id&sort_order=asc", nil))
	require.Equal(t, 200, rec.Code)
	require.Equal(t, 2, repo.listParams.Page)
	require.Equal(t, "asc", repo.listParams.SortOrder)
	require.Equal(t, int64(42), repo.listFilters.UserID)
	require.Equal(t, "2026-12-21", repo.checkedStart.Format(time.DateOnly))
	require.False(t, repo.listFilters.RequireComplete)
}

type userUsageErrorCapture struct {
	service.OpsRepository
	service.SettingRepository
	filter *service.OpsErrorLogFilter
}

func (r *userUsageErrorCapture) GetMultiple(context.Context, []string) (map[string]string, error) {
	return map[string]string{service.SettingKeyAllowUserViewErrorRequests: "true"}, nil
}

func (r *userUsageErrorCapture) ListErrorLogs(_ context.Context, f *service.OpsErrorLogFilter) (*service.OpsErrorLogList, error) {
	r.filter = f
	return &service.OpsErrorLogList{Page: f.Page, PageSize: f.PageSize}, nil
}

func TestUserUsageErrorListKeepsPreciseRange(t *testing.T) {
	repo := &userUsageErrorCapture{}
	ops := service.NewOpsService(repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	h := NewUsageHandler(nil, nil, ops, service.NewSettingService(repo, nil), nil)
	get := func(query string) int {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 42})
		c.Request = httptest.NewRequest(http.MethodGet, "/usage/errors?"+query, nil)
		h.ListErrors(c)
		return rec.Code
	}
	const window = "start_time=2026-12-20T07:05:08.276Z&end_time=2026-12-21T07:05:08.276Z&timezone=Asia%2FShanghai&api_key_id=11"
	require.Equal(t, 200, get(window))
	require.NotNil(t, repo.filter.StartTime)
	require.Equal(t, "2026-12-20T15:05:08.276+08:00", repo.filter.StartTime.Format(time.RFC3339Nano))
	require.Equal(t, "2026-12-21T15:05:08.276+08:00", repo.filter.EndTime.Format(time.RFC3339Nano))
	require.Equal(t, int64(42), *repo.filter.UserID)
	require.Equal(t, int64(11), *repo.filter.APIKeyID)
	require.Equal(t, 400, get(window+"&end_date=2026-12-21"))
	require.Equal(t, 200, get("start_date=2026-03-08&end_date=2026-03-08&timezone=America%2FNew_York"))
	require.Equal(t, 23*time.Hour, repo.filter.EndTime.Sub(*repo.filter.StartTime))
}
