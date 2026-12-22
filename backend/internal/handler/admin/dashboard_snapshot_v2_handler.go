package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

var dashboardSnapshotV2Cache = newSnapshotCache(30 * time.Second)

type dashboardSnapshotV2Stats struct {
	usagestats.DashboardStats
	Uptime int64 `json:"uptime"`
}

// Explicitly preserve uptime: promoting DashboardStats.MarshalJSON from the
// embedded field would otherwise silently omit fields on this response wrapper.
func (s dashboardSnapshotV2Stats) MarshalJSON() ([]byte, error) {
	data, err := json.Marshal(s.DashboardStats)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	fields["uptime"], err = json.Marshal(s.Uptime)
	if err != nil {
		return nil, err
	}
	return json.Marshal(fields)
}

type dashboardSnapshotV2Response struct {
	UsageBasis  string `json:"usage_basis,omitempty"`
	GeneratedAt string `json:"generated_at"`

	StartTime           string                         `json:"start_time"`
	EndTime             string                         `json:"end_time"`
	StartDate           string                         `json:"start_date"`
	EndDate             string                         `json:"end_date"`
	Granularity         string                         `json:"granularity"`
	UsageCoverage       *usagestats.UsageStatsCoverage `json:"usage_coverage,omitempty"`
	UnavailableSections []string                       `json:"unavailable_sections,omitempty"`

	Stats      *dashboardSnapshotV2Stats        `json:"stats,omitempty"`
	Trend      []usagestats.TrendDataPoint      `json:"trend,omitempty"`
	Models     []usagestats.ModelStat           `json:"models,omitempty"`
	Groups     []usagestats.GroupStat           `json:"groups,omitempty"`
	UsersTrend []usagestats.UserUsageTrendPoint `json:"users_trend,omitempty"`
}

type dashboardSnapshotV2CacheKey struct {
	Timezone          string                     `json:"timezone"`
	StartTime         string                     `json:"start_time"`
	EndTime           string                     `json:"end_time"`
	Granularity       string                     `json:"granularity"`
	Filters           usagestats.UsageLogFilters `json:"filters"`
	IncludeStats      bool                       `json:"include_stats"`
	IncludeTrend      bool                       `json:"include_trend"`
	IncludeModels     bool                       `json:"include_models"`
	IncludeGroups     bool                       `json:"include_groups"`
	IncludeUsersTrend bool                       `json:"include_users_trend"`
	UsersTrendLimit   int                        `json:"users_trend_limit"`
}

func (h *DashboardHandler) GetSnapshotV2(c *gin.Context) {
	startTime, endTime, ok := parseDashboardTimeRange(c)
	if !ok {
		return
	}
	granularity := strings.TrimSpace(c.DefaultQuery("granularity", "day"))
	if granularity != "hour" {
		granularity = "day"
	}

	includeStats := parseBoolQueryWithDefault(c.Query("include_stats"), true)
	includeTrend := parseBoolQueryWithDefault(c.Query("include_trend"), true)
	includeModels := parseBoolQueryWithDefault(c.Query("include_model_stats"), true)
	includeGroups := parseBoolQueryWithDefault(c.Query("include_group_stats"), false)
	includeUsersTrend := parseBoolQueryWithDefault(c.Query("include_users_trend"), false)
	usersTrendLimit := 12
	if raw := strings.TrimSpace(c.Query("users_trend_limit")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 && parsed <= 50 {
			usersTrendLimit = parsed
		}
	}

	filters, err := parseDashboardUsageFilters(c)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}

	keyRaw, _ := json.Marshal(dashboardSnapshotV2CacheKey{
		Timezone:          startTime.Location().String(),
		StartTime:         startTime.UTC().Format(time.RFC3339Nano),
		EndTime:           endTime.UTC().Format(time.RFC3339Nano),
		Granularity:       granularity,
		Filters:           *filters,
		IncludeStats:      includeStats,
		IncludeTrend:      includeTrend,
		IncludeModels:     includeModels,
		IncludeGroups:     includeGroups,
		IncludeUsersTrend: includeUsersTrend,
		UsersTrendLimit:   usersTrendLimit,
	})
	cacheKey := string(keyRaw)
	// Refresh cards against the current publication state: a late write can
	// invalidate a verified day. Only calendar charts have reusable cutoffs.
	if _, exact := usagestats.ExactDashboardZone(c.Request.Context()); includeStats || exact {
		cacheKey = ""
	}

	cached, hit, err := h.buildSnapshotV2Response(dashboardUsageContext(c), cacheKey, startTime, endTime, granularity, filters,
		includeStats, includeTrend, includeModels, includeGroups, includeUsersTrend, usersTrendLimit)
	if err != nil {
		// N-02：snapshot-v2 内部已把 ErrUsageStatsIncomplete 转成 degraded 区块，
		// 这里兜住其余仍以该 sentinel 冒出的路径（例如仅请求 stats 区块时），保持同一口径。
		if respondUsageStatsIncomplete(c, err) {
			return
		}
		response.Error(c, 500, err.Error())
		return
	}
	if cached.ETag != "" {
		c.Header("ETag", cached.ETag)
		c.Header("Vary", "If-None-Match")
		if ifNoneMatchMatched(c.GetHeader("If-None-Match"), cached.ETag) {
			c.Status(http.StatusNotModified)
			return
		}
	}
	c.Header("X-Snapshot-Cache", cacheStatusValue(hit))
	response.Success(c, cached.Payload)
}

func (h *DashboardHandler) buildSnapshotV2Response(
	ctx context.Context, cacheKey string,
	startTime, endTime time.Time,
	granularity string,
	filters *usagestats.UsageLogFilters,
	includeStats, includeTrend, includeModels, includeGroups, includeUsersTrend bool,
	usersTrendLimit int,
) (snapshotCacheEntry, bool, error) {
	return getDashboardRangeCached(ctx, h.dashboardService, dashboardSnapshotV2Cache, cacheKey, startTime, endTime,
		func(snapshot *service.DashboardService, coverage *usagestats.UsageStatsCoverage, blocked error) (any, error) {
			scoped := *h
			scoped.dashboardService = snapshot
			return scoped.buildSnapshotV2InUsageSnapshot(ctx, coverage, blocked, startTime, endTime, granularity, filters, includeStats, includeTrend, includeModels, includeGroups, includeUsersTrend, usersTrendLimit)
		})
}

func (h *DashboardHandler) buildSnapshotV2InUsageSnapshot(
	ctx context.Context, coverage *usagestats.UsageStatsCoverage, blocked error,
	startTime, endTime time.Time,
	granularity string,
	filters *usagestats.UsageLogFilters,
	includeStats, includeTrend, includeModels, includeGroups, includeUsersTrend bool,
	usersTrendLimit int,
) (*dashboardSnapshotV2Response, error) {
	resp := &dashboardSnapshotV2Response{
		UsageCoverage: coverage,
		GeneratedAt:   time.Now().UTC().Format(time.RFC3339),
		StartTime:     startTime.UTC().Format(time.RFC3339Nano),
		EndTime:       endTime.UTC().Format(time.RFC3339Nano),
		StartDate:     startTime.Format(time.DateOnly),
		EndDate:       endTime.Add(-time.Nanosecond).Format(time.DateOnly),
		Granularity:   granularity,
	}

	if coverage != nil {
		resp.UsageBasis = coverage.Basis
	}

	if includeStats {
		stats, err := h.dashboardService.GetDashboardStats(ctx)
		if err != nil {
			return nil, errors.New("failed to get dashboard statistics")
		}
		resp.Stats = &dashboardSnapshotV2Stats{
			DashboardStats: *stats,
			Uptime:         int64(time.Since(h.startTime).Seconds()),
		}
	}

	// Whole-window distributions and rankings cannot represent a partial range.
	if blocked != nil {
		hasTrend := includeTrend && coverage != nil && len(coverage.Covered) > 0
		for _, section := range []struct {
			name        string
			unavailable bool
		}{
			{"trend", includeTrend && !hasTrend}, {"models", includeModels}, {"groups", includeGroups}, {"users_trend", includeUsersTrend},
		} {
			if section.unavailable {
				resp.UnavailableSections = append(resp.UnavailableSections, section.name)
			}
		}
		if !hasTrend {
			return resp, nil
		}
	}

	// Cache the complete response in GetSnapshotV2. Section caches may describe
	// another committed state, so bypass them while constructing this snapshot.
	if includeTrend {
		trend, err := readDashboardTrend(ctx, h.dashboardService, startTime, endTime, granularity, *filters, coverage, blocked)
		if err != nil {
			return nil, err
		}
		resp.Trend = trend
	}
	if blocked != nil {
		return resp, nil
	}
	if includeModels {
		models, err := h.dashboardService.GetModelStatsWithUsageFiltersBySource(ctx, startTime, endTime, *filters, usagestats.ModelSourceRequested)
		if err != nil {
			return nil, err
		}
		resp.Models = models
	}
	if includeGroups {
		groups, err := h.dashboardService.GetGroupStatsWithUsageFilters(ctx, startTime, endTime, *filters)
		if err != nil {
			return nil, err
		}
		resp.Groups = groups
	}
	if includeUsersTrend {
		usersTrend, err := h.dashboardService.GetUserUsageTrend(ctx, startTime, endTime, granularity, usersTrendLimit, "tokens", *filters)
		if err != nil {
			return nil, err
		}
		resp.UsersTrend = usersTrend
	}

	return resp, nil
}

func parseDashboardUsageFilters(c *gin.Context) (*usagestats.UsageLogFilters, error) {
	filters := &usagestats.UsageLogFilters{
		Model:       strings.TrimSpace(c.Query("model")),
		BillingMode: strings.TrimSpace(c.Query("billing_mode")),
	}

	if c.Query("usage_basis") == "local" {
		// Match the requested name used by the usage list and totals, regardless of the chart dimension.
		filters.ModelFilterSource = usagestats.ModelSourceRequested
	}

	if userIDStr := strings.TrimSpace(c.Query("user_id")); userIDStr != "" {
		id, err := strconv.ParseInt(userIDStr, 10, 64)
		if err != nil {
			return nil, err
		}
		filters.UserID = id
	}
	if apiKeyIDStr := strings.TrimSpace(c.Query("api_key_id")); apiKeyIDStr != "" {
		id, err := strconv.ParseInt(apiKeyIDStr, 10, 64)
		if err != nil {
			return nil, err
		}
		filters.APIKeyID = id
	}
	if accountIDStr := strings.TrimSpace(c.Query("account_id")); accountIDStr != "" {
		id, err := strconv.ParseInt(accountIDStr, 10, 64)
		if err != nil {
			return nil, err
		}
		filters.AccountID = id
	}
	if groupIDStr := strings.TrimSpace(c.Query("group_id")); groupIDStr != "" {
		id, err := strconv.ParseInt(groupIDStr, 10, 64)
		if err != nil {
			return nil, err
		}
		filters.GroupID = id
	}

	if requestTypeStr := strings.TrimSpace(c.Query("request_type")); requestTypeStr != "" {
		parsed, err := service.ParseUsageRequestType(requestTypeStr)
		if err != nil {
			return nil, err
		}
		value := int16(parsed)
		filters.RequestType = &value
	} else if streamStr := strings.TrimSpace(c.Query("stream")); streamStr != "" {
		streamVal, err := strconv.ParseBool(streamStr)
		if err != nil {
			return nil, err
		}
		filters.Stream = &streamVal
	}

	if nativeCompactionV2Str := strings.TrimSpace(c.Query("native_compaction_v2")); nativeCompactionV2Str != "" {
		value, err := strconv.ParseBool(nativeCompactionV2Str)
		if err != nil {
			return nil, err
		}
		filters.NativeCompactionV2 = &value
	}

	if billingTypeStr := strings.TrimSpace(c.Query("billing_type")); billingTypeStr != "" {
		v, err := strconv.ParseInt(billingTypeStr, 10, 8)
		if err != nil {
			return nil, err
		}
		bt := int8(v)
		filters.BillingType = &bt
	}

	if mismatchStr := strings.TrimSpace(c.Query("upstream_model_mismatch")); mismatchStr != "" {
		value, err := strconv.ParseBool(mismatchStr)
		if err != nil {
			return nil, err
		}
		filters.UpstreamModelMismatch = &value
	}

	return filters, nil
}
