package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type cachePreviewUsers struct{ service.UserRepository }

func (cachePreviewUsers) GetByID(_ context.Context, id int64) (*service.User, error) {
	user := &service.User{ID: id}
	if id == 12 {
		user.AllowedGroups = []int64{2}
	}
	return user, nil
}

type cachePreviewSubscriptions struct {
	service.UserSubscriptionRepository
}

func (cachePreviewSubscriptions) ListActiveByUserID(_ context.Context, id int64) ([]service.UserSubscription, error) {
	if id == 12 {
		return []service.UserSubscription{{UserID: id, GroupID: 3}}, nil
	}
	return nil, nil
}

type cachePreviewGroups struct{ service.GroupRepository }

func (cachePreviewGroups) ListActive(context.Context) ([]service.Group, error) {
	return []service.Group{
		{ID: 1}, {ID: 2, IsExclusive: true}, {ID: 3, SubscriptionType: service.SubscriptionTypeSubscription},
		{ID: 4, IsExclusive: true}, {ID: 5, SubscriptionType: service.SubscriptionTypeSubscription}, {ID: 6},
	}, nil
}

func (cachePreviewGroups) GetByID(_ context.Context, id int64) (*service.Group, error) {
	return &service.Group{ID: id}, nil
}

type cachePreviewSettings struct {
	service.SettingRepository
	keys           []string
	err            error
	disableDynamic bool
	disablePlan    bool
}

func (s *cachePreviewSettings) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	s.keys = keys
	values := make(map[string]string, len(keys))
	for _, key := range keys {
		plan := service.CachePlan{Mode: "custom", ShowToUsers: key != "cache_plan_group_6", TargetPct: 93.25,
			ModelTargets: map[string]float64{"private-model": 77}, UpstreamMultiplier: .15, MarginPct: 21,
			IncludeWrites: true, DynamicEnabled: !s.disableDynamic, WindowHours: 24, LossPct: 2}
		if s.disablePlan {
			plan.Mode = "off"
		}
		value, err := json.Marshal(plan)
		if err != nil {
			return nil, err
		}
		values[key] = string(value)
	}
	return values, s.err
}

func TestCachePlanPreviewsUseBindableGroupsAndPublicFieldsOnly(t *testing.T) {
	repo := &cachePreviewSettings{}
	settings := service.NewSettingService(repo, nil)
	settings.SetDefaultSubscriptionGroupReader(cachePreviewGroups{})
	keys := service.NewAPIKeyService(nil, cachePreviewUsers{}, cachePreviewGroups{}, cachePreviewSubscriptions{}, nil, nil, nil)
	h := NewUsageHandler(nil, keys, nil, settings, nil)
	fetch := func(viewer int64) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/groups/cache-plan-previews?user_id=12&group_id=4", nil)
		if viewer != 0 {
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: viewer})
		}
		h.GetCachePlanPreviews(c)
		require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
		return w
	}
	require.Equal(t, http.StatusUnauthorized, fetch(0).Code)
	require.Empty(t, repo.keys)
	for _, viewer := range []int64{12, 13} {
		w := fetch(viewer)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var result struct{ Data []map[string]any }
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		ids := []int{1}
		if viewer == 12 {
			ids = []int{1, 2, 3}
		}
		require.Len(t, result.Data, len(ids))
		for i, id := range ids {
			require.Equal(t, map[string]any{"group_id": float64(id), "target_pct": 93.25, "include_writes": true, "dynamic_enabled": true}, result.Data[i])
		}
		require.NotContains(t, repo.keys, "cache_plan_group_4")
		require.NotContains(t, repo.keys, "cache_plan_group_5")
		require.NotContains(t, w.Body.String(), "private-model")
	}
	repo.err = errors.New("private settings unavailable")
	w := fetch(12)
	require.Equal(t, http.StatusInternalServerError, w.Code)
	require.NotContains(t, w.Body.String(), "private settings unavailable")
}

type cachePeriodUsage struct {
	service.UsageLogRepository
	filters          usagestats.UsageLogFilters
	userID, apiKeyID int64
	start, end       time.Time
	local, gap       bool
	reads, snapshots int
	source           string
	err              error
}

func (s *cachePeriodUsage) WithUserUsageCoverage(ctx context.Context, userID, apiKeyID int64, start, end time.Time, read func(service.UserUsageSnapshot) error) error {
	s.snapshots++
	s.local = usagestats.IsLocalUsage(ctx)
	s.userID, s.apiKeyID, s.start, s.end = userID, apiKeyID, start, end
	span := usagestats.UsageCoverageSegment{Start: start, End: end}
	coverage := &usagestats.UsageStatsCoverage{Timezone: "UTC", Covered: []usagestats.UsageCoverageSegment{span}}
	if s.gap {
		span.Reason = "billing_usage_gap"
		coverage.Covered = nil
		coverage.Excluded = []usagestats.UsageCoverageSegment{span}
	}
	return read(service.UserUsageSnapshot{Repository: s, Start: start, Coverage: coverage})
}

func (s *cachePeriodUsage) GetModelStatsWithUsageFiltersBySource(ctx context.Context, _, _ time.Time, filters usagestats.UsageLogFilters, source string) ([]usagestats.ModelStat, error) {
	s.reads++
	s.filters, s.source = filters, source
	s.local = s.local || usagestats.IsLocalUsage(ctx)
	return []usagestats.ModelStat{{Model: "private-model", Requests: 3, InputTokens: 50, CacheReadTokens: 30, CacheCreationTokens: 20, TotalTokens: 100, AccountCost: 123.45}}, s.err
}

func cachePeriodFixture() (*cachePreviewSettings, *cachePeriodUsage, func(int64, string) *httptest.ResponseRecorder) {
	plans, usage := &cachePreviewSettings{}, &cachePeriodUsage{}
	settings := service.NewSettingService(plans, nil)
	settings.SetDefaultSubscriptionGroupReader(cachePreviewGroups{})
	keys := service.NewAPIKeyService(nil, cachePreviewUsers{}, cachePreviewGroups{}, cachePreviewSubscriptions{}, nil, nil, nil)
	h := NewUsageHandler(service.NewUsageService(usage, nil, nil, nil), keys, nil, settings, nil)
	return plans, usage, func(viewer int64, suffix string) *httptest.ResponseRecorder {
		router := gin.New()
		router.GET("/groups/cache-plan-previews/:id/period", func(c *gin.Context) {
			if viewer > 0 {
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: viewer})
			}
			h.GetCachePlanPeriod(c)
		})
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/groups/cache-plan-previews/"+suffix, nil)
		router.ServeHTTP(w, req.WithContext(usagestats.WithLocalUsage(req.Context())))
		return w
	}
}

func TestCachePlanPeriodUsesCurrentViewerAndVerifiedServerWindow(t *testing.T) {
	plans, usage, fetch := cachePeriodFixture()
	before := time.Now()
	w := fetch(12, "3/period?timezone=Asia%2FShanghai")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
	require.Equal(t, []string{"cache_plan_group_3"}, plans.keys)
	require.Equal(t, int64(12), usage.userID)
	require.Zero(t, usage.apiKeyID)
	require.Equal(t, int64(12), usage.filters.UserID)
	require.Equal(t, int64(3), usage.filters.GroupID)
	require.Equal(t, "token", usage.filters.BillingMode)
	require.Equal(t, usagestats.ModelSourceRequested, usage.source)
	require.False(t, usage.local)
	require.WithinRange(t, usage.end, before, time.Now())
	require.Equal(t, 24*time.Hour, usage.end.Sub(usage.start))
	var result struct{ Data map[string]any }
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
	require.Equal(t, map[string]any{
		"group_id": 3.0, "window_hours": 24.0, "include_writes": true,
		"start_time": usage.start.Format(time.RFC3339Nano), "end_time": usage.end.Format(time.RFC3339Nano),
		"requests": 3.0, "eligible_tokens": 100.0, "read_tokens": 30.0, "additional_tokens": 47.0,
	}, result.Data)
	require.NotContains(t, w.Body.String(), "private-model")
}

func TestCachePlanPeriodRechecksAuthorizationAndOptIn(t *testing.T) {
	plans, usage, fetch := cachePeriodFixture()
	require.Equal(t, http.StatusUnauthorized, fetch(0, "1/period").Code)
	missing := fetch(12, "999/period")
	require.Equal(t, http.StatusNotFound, missing.Code)
	checkHidden := func(viewer int64, suffix string) {
		t.Helper()
		w := fetch(viewer, suffix)
		require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
		require.Equal(t, missing.Code, w.Code, suffix)
		require.JSONEq(t, missing.Body.String(), w.Body.String(), suffix)
	}
	checkHidden(12, "4/period")
	checkHidden(13, "3/period")
	require.Empty(t, plans.keys, "an unauthorized group must not reach the setting store")
	checkHidden(12, "6/period")
	plans.disableDynamic = true
	checkHidden(12, "1/period")
	plans.disableDynamic, plans.disablePlan = false, true
	checkHidden(12, "1/period")
	require.Zero(t, usage.snapshots)
	plans.disablePlan = false
	require.Equal(t, http.StatusOK, fetch(12, "2/period").Code)
	checkHidden(13, "2/period")
	plans.disableDynamic = true
	checkHidden(12, "2/period")
	require.Equal(t, 1, usage.snapshots)
}

func TestCachePlanPeriodRejectsOverriddenScopeAndTime(t *testing.T) {
	plans, usage, fetch := cachePeriodFixture()
	for _, path := range []string{"0/period", "x/period", "-1/period", "9223372036854775808/period"} {
		require.Equal(t, http.StatusBadRequest, fetch(12, path).Code, path)
	}
	for _, query := range []string{"user_id=13", "group_id=1", "start_time=2026-01-01", "end_time=now", "model=m", "api_key_id=1", "window_hours=1", "usage_basis=local", "timezone=UTC&user_id=13", "timezone=UTC&timezone=UTC", "timezone=bad", "timezone=%ZZ"} {
		require.Equal(t, http.StatusBadRequest, fetch(12, "2/period?"+query).Code, query)
	}
	require.Empty(t, plans.keys)
	require.Zero(t, usage.snapshots)
}

func TestCachePlanPeriodPreservesIncompleteUsageContract(t *testing.T) {
	plans, usage, fetch := cachePeriodFixture()
	usage.gap = true
	w := fetch(12, "1/period")
	require.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
	require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
	var result struct {
		Reason  string
		Details usagestats.UsageStatsCoverage
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
	require.Equal(t, service.UsageStatsIncompleteReason, result.Reason)
	require.Len(t, result.Details.Excluded, 1)
	require.Equal(t, "billing_usage_gap", result.Details.Excluded[0].Reason)
	require.Zero(t, usage.reads)
	usage.gap, usage.err = false, errors.New("private model stats unavailable")
	w = fetch(12, "1/period")
	require.Equal(t, http.StatusInternalServerError, w.Code)
	require.NotContains(t, w.Body.String(), usage.err.Error())
	plans.err = errors.New("private settings unavailable")
	w = fetch(12, "1/period")
	require.Equal(t, http.StatusInternalServerError, w.Code)
	require.Equal(t, 2, usage.snapshots)
}
