package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

var (
	dashboardTrendCache        = newSnapshotCache(30 * time.Second)
	dashboardModelStatsCache   = newSnapshotCache(30 * time.Second)
	dashboardGroupStatsCache   = newSnapshotCache(30 * time.Second)
	dashboardUsersTrendCache   = newSnapshotCache(30 * time.Second)
	dashboardAPIKeysTrendCache = newSnapshotCache(30 * time.Second)
)

type dashboardTrendCacheKey struct {
	Timezone    string                     `json:"timezone"`
	StartTime   string                     `json:"start_time"`
	EndTime     string                     `json:"end_time"`
	Granularity string                     `json:"granularity"`
	Filters     usagestats.UsageLogFilters `json:"filters"`
}

type dashboardModelGroupCacheKey struct {
	StartTime   string                     `json:"start_time"`
	EndTime     string                     `json:"end_time"`
	ModelSource string                     `json:"model_source,omitempty"`
	Filters     usagestats.UsageLogFilters `json:"filters"`
}

type dashboardEntityTrendCacheKey struct {
	Timezone    string                     `json:"timezone"`
	StartTime   string                     `json:"start_time"`
	EndTime     string                     `json:"end_time"`
	Granularity string                     `json:"granularity"`
	Limit       int                        `json:"limit"`
	Metric      string                     `json:"metric,omitempty"`
	Filters     usagestats.UsageLogFilters `json:"filters"`
}

func cacheStatusValue(hit bool) string {
	if hit {
		return "hit"
	}
	return "miss"
}

func mustMarshalDashboardCacheKey(value any) string {
	raw, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	return string(raw)
}

func snapshotPayloadAs[T any](payload any) (T, error) {
	typed, ok := payload.(T)
	if !ok {
		var zero T
		return zero, fmt.Errorf("unexpected cache payload type %T", payload)
	}
	return typed, nil
}

// Check the requested interval and read the chart in the same snapshot.
func readDashboardChart[T any](ctx context.Context, svc *service.DashboardService, start, end time.Time, read func(*service.DashboardService) (T, error)) (result dashboardChart[T], err error) {
	err = svc.WithUsageStatsSnapshot(ctx, func(snapshot *service.DashboardService) error {
		var readErr error
		result.Coverage, readErr = snapshot.CheckDashboardCoverage(ctx, start, end)
		if readErr != nil {
			return readErr
		}
		result.Points, readErr = read(snapshot)
		return readErr
	})
	return result, err
}

func usagePublicationCacheKey(key string, coverage *usagestats.UsageStatsCoverage) string {
	if key == "" || coverage == nil {
		return ""
	}
	return mustMarshalDashboardCacheKey([]any{key, coverage.Timezone, coverage.Generation, coverage.RawSafeFrom})
}

// Check before looking in the process cache. A reconciliation or rollback
// changes the control generation, even across multiple server processes.
func getDashboardRangeCached(ctx context.Context, svc *service.DashboardService, cache *snapshotCache, key string, start, end time.Time,
	load func(*service.DashboardService, *usagestats.UsageStatsCoverage, error) (any, error),
) (entry snapshotCacheEntry, hit bool, err error) {
	err = svc.WithUsageStatsSnapshot(ctx, func(snapshot *service.DashboardService) error {
		coverage, blocked := snapshot.CheckDashboardCoverage(ctx, start, end)
		if blocked != nil && !errors.Is(blocked, service.ErrUsageStatsIncomplete) {
			return blocked
		}
		if _, exact := usagestats.ExactDashboardZone(ctx); exact || blocked != nil || usagestats.IsLocalUsage(ctx) {
			key = ""
		}
		if coverage != nil {
			key = usagePublicationCacheKey(key, coverage)
		}
		var readErr error
		entry, hit, readErr = cache.GetOrLoad(key, func() (any, error) { return load(snapshot, coverage, blocked) })
		return readErr
	})
	return entry, hit, err
}

func getDashboardChartCached[T any](ctx context.Context, svc *service.DashboardService, cache *snapshotCache, key any, start, end time.Time, read func(*service.DashboardService) (T, error)) (dashboardChart[T], bool, error) {
	entry, hit, err := getDashboardRangeCached(ctx, svc, cache, mustMarshalDashboardCacheKey(key), start, end, func(s *service.DashboardService, coverage *usagestats.UsageStatsCoverage, blocked error) (any, error) {
		if blocked != nil {
			return nil, blocked
		}
		points, err := read(s)
		return dashboardChart[T]{Points: points, Coverage: coverage}, err
	})
	if err != nil {
		return dashboardChart[T]{}, hit, err
	}
	result, err := snapshotPayloadAs[dashboardChart[T]](entry.Payload)
	return result, hit, err
}

type dashboardChart[T any] struct {
	Points   T
	Coverage *usagestats.UsageStatsCoverage
}

func readDashboardTrend(ctx context.Context, svc *service.DashboardService, start, end time.Time, granularity string, filters usagestats.UsageLogFilters, coverage *usagestats.UsageStatsCoverage, blocked error) ([]usagestats.TrendDataPoint, error) {
	if blocked == nil {
		return svc.GetUsageTrendWithUsageFilters(ctx, start, end, granularity, filters)
	}
	if coverage == nil || len(coverage.Covered) == 0 {
		return nil, blocked
	}
	return usagestats.ReadCoveredTrend(ctx, coverage, func(ctx context.Context, a, b time.Time) ([]usagestats.TrendDataPoint, error) {
		return svc.GetUsageTrendWithUsageFilters(ctx, a, b, granularity, filters)
	})
}

func (h *DashboardHandler) getUsageTrendCached(
	ctx context.Context,
	startTime, endTime time.Time,
	granularity string,
	filters usagestats.UsageLogFilters,
) (dashboardChart[[]usagestats.TrendDataPoint], bool, error) {
	key := dashboardTrendCacheKey{
		Timezone:    startTime.Location().String(),
		StartTime:   startTime.UTC().Format(time.RFC3339Nano),
		EndTime:     endTime.UTC().Format(time.RFC3339Nano),
		Granularity: granularity,
		Filters:     filters,
	}
	entry, hit, err := getDashboardRangeCached(ctx, h.dashboardService, dashboardTrendCache, mustMarshalDashboardCacheKey(key), startTime, endTime, func(s *service.DashboardService, coverage *usagestats.UsageStatsCoverage, blocked error) (any, error) {
		points, err := readDashboardTrend(ctx, s, startTime, endTime, granularity, filters, coverage, blocked)
		return dashboardChart[[]usagestats.TrendDataPoint]{Points: points, Coverage: coverage}, err
	})
	if err != nil {
		return dashboardChart[[]usagestats.TrendDataPoint]{}, hit, err
	}
	result, err := snapshotPayloadAs[dashboardChart[[]usagestats.TrendDataPoint]](entry.Payload)
	return result, hit, err
}

func (h *DashboardHandler) getModelStatsCached(
	ctx context.Context,
	startTime, endTime time.Time,
	modelSource string,
	filters usagestats.UsageLogFilters,
) (dashboardChart[[]usagestats.ModelStat], bool, error) {
	key := dashboardModelGroupCacheKey{
		StartTime:   startTime.UTC().Format(time.RFC3339Nano),
		EndTime:     endTime.UTC().Format(time.RFC3339Nano),
		ModelSource: usagestats.NormalizeModelSource(modelSource),
		Filters:     filters,
	}
	return getDashboardChartCached(ctx, h.dashboardService, dashboardModelStatsCache, key, startTime, endTime, func(s *service.DashboardService) ([]usagestats.ModelStat, error) {
		return s.GetModelStatsWithUsageFiltersBySource(ctx, startTime, endTime, filters, modelSource)
	})
}

func (h *DashboardHandler) getGroupStatsCached(
	ctx context.Context,
	startTime, endTime time.Time,
	filters usagestats.UsageLogFilters,
) (dashboardChart[[]usagestats.GroupStat], bool, error) {
	key := dashboardModelGroupCacheKey{
		StartTime: startTime.UTC().Format(time.RFC3339Nano),
		EndTime:   endTime.UTC().Format(time.RFC3339Nano),
		Filters:   filters,
	}
	return getDashboardChartCached(ctx, h.dashboardService, dashboardGroupStatsCache, key, startTime, endTime, func(s *service.DashboardService) ([]usagestats.GroupStat, error) {
		return s.GetGroupStatsWithUsageFilters(ctx, startTime, endTime, filters)
	})
}

func (h *DashboardHandler) getAPIKeyUsageTrendCached(ctx context.Context, startTime, endTime time.Time, granularity string, limit int, filters usagestats.UsageLogFilters) (dashboardChart[[]usagestats.APIKeyUsageTrendPoint], bool, error) {
	key := dashboardEntityTrendCacheKey{
		Timezone:    startTime.Location().String(),
		StartTime:   startTime.UTC().Format(time.RFC3339Nano),
		EndTime:     endTime.UTC().Format(time.RFC3339Nano),
		Granularity: granularity,
		Limit:       limit,
		Filters:     filters,
	}
	return getDashboardChartCached(ctx, h.dashboardService, dashboardAPIKeysTrendCache, key, startTime, endTime, func(s *service.DashboardService) ([]usagestats.APIKeyUsageTrendPoint, error) {
		return s.GetAPIKeyUsageTrend(ctx, startTime, endTime, granularity, limit, filters)
	})
}

func (h *DashboardHandler) getUserUsageTrendCached(ctx context.Context, startTime, endTime time.Time, granularity string, limit int, metric string, filters usagestats.UsageLogFilters) (dashboardChart[[]usagestats.UserUsageTrendPoint], bool, error) {
	key := dashboardEntityTrendCacheKey{
		Timezone:    startTime.Location().String(),
		StartTime:   startTime.UTC().Format(time.RFC3339Nano),
		EndTime:     endTime.UTC().Format(time.RFC3339Nano),
		Granularity: granularity,
		Limit:       limit,
		Filters:     filters,
		Metric:      metric,
	}
	return getDashboardChartCached(ctx, h.dashboardService, dashboardUsersTrendCache, key, startTime, endTime, func(s *service.DashboardService) ([]usagestats.UserUsageTrendPoint, error) {
		return s.GetUserUsageTrend(ctx, startTime, endTime, granularity, limit, metric, filters)
	})
}
