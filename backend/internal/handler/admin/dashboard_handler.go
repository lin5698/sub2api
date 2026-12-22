package admin

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
)

// DashboardHandler handles admin dashboard statistics
type DashboardHandler struct {
	dashboardService   *service.DashboardService
	aggregationService *service.DashboardAggregationService
	startTime          time.Time // Server start time for uptime calculation
}

// NewDashboardHandler creates a new admin dashboard handler
func NewDashboardHandler(dashboardService *service.DashboardService, aggregationService *service.DashboardAggregationService) *DashboardHandler {
	return &DashboardHandler{
		dashboardService:   dashboardService,
		aggregationService: aggregationService,
		startTime:          time.Now(),
	}
}

// Only display endpoints use this context. Export and repair paths keep the
// full verification requirement, including when a client adds usage_basis.
func dashboardUsageContext(c *gin.Context) context.Context {
	ctx := c.Request.Context()
	if c.Query("usage_basis") == "local" {
		return usagestats.WithLocalUsage(ctx)
	}
	return ctx
}

func dashboardLocation(c *gin.Context) (*time.Location, bool) {
	userTZ := c.Query("timezone")
	loc := timezone.Location()
	if userTZ != "" {
		var err error
		loc, err = time.LoadLocation(userTZ)
		if err != nil || userTZ == "Local" {
			response.BadRequest(c, "Invalid timezone")
			return nil, false
		}
	}
	return loc, true
}

// parseDashboardTimeRange accepts an inclusive pair of calendar dates or a precise
// [start_time, end_time) window. Precise windows and local views read raw logs.
func parseDashboardTimeRange(c *gin.Context) (time.Time, time.Time, bool) {
	loc, ok := dashboardLocation(c)
	if !ok {
		return time.Time{}, time.Time{}, false
	}
	startRaw, hasStart := c.GetQuery("start_time")
	endRaw, hasEnd := c.GetQuery("end_time")
	if hasStart || hasEnd {
		_, hasStartDate := c.GetQuery("start_date")
		_, hasEndDate := c.GetQuery("end_date")
		start, startErr := time.Parse(time.RFC3339Nano, startRaw)
		end, endErr := time.Parse(time.RFC3339Nano, endRaw)
		if hasStartDate || hasEndDate || startErr != nil || endErr != nil || !end.After(start) || end.Sub(start) > 168*time.Hour {
			response.BadRequest(c, "Use start_time and end_time alone as an increasing RFC3339 range of at most 168 hours")
			return time.Time{}, time.Time{}, false
		}
		c.Request = c.Request.WithContext(usagestats.WithExactDashboardZone(c.Request.Context(), loc.String()))
		return start.In(loc), end.In(loc), true
	}

	// Only omitted bounds use the calendar defaults. An invalid explicit date
	// must never be converted into a different, apparently complete window.
	now := time.Now().In(loc)
	start, end := timezone.CalendarDayStart(now, -7), timezone.CalendarDayStart(now, 1)
	if raw, has := c.GetQuery("start_date"); has {
		var err error
		start, err = timezone.ParseDayBoundary(raw, loc, 0)
		if err != nil {
			response.BadRequest(c, "Invalid start_date format, use YYYY-MM-DD")
			return time.Time{}, time.Time{}, false
		}
	}
	if raw, has := c.GetQuery("end_date"); has {
		var err error
		end, err = timezone.ParseDayBoundary(raw, loc, 1)
		if err != nil {
			response.BadRequest(c, "Invalid end_date format, use YYYY-MM-DD")
			return time.Time{}, time.Time{}, false
		}
	}
	if !start.Before(end) {
		response.BadRequest(c, "end_date must not precede start_date")
		return time.Time{}, time.Time{}, false
	}
	return start, end, true
}

func dashboardRangePayload(start, end time.Time, coverage *usagestats.UsageStatsCoverage, data gin.H) gin.H {
	if coverage != nil {
		data["usage_coverage"] = coverage
		if coverage.Basis != "" {
			data["usage_basis"] = coverage.Basis
		}
	}
	data["start_date"] = start.Format(time.DateOnly)
	data["end_date"] = end.Add(-time.Nanosecond).Format(time.DateOnly)
	data["start_time"] = start.UTC().Format(time.RFC3339Nano)
	data["end_time"] = end.UTC().Format(time.RFC3339Nano)
	return data
}

func parseOptionalBoolDashboardFilter(c *gin.Context, name string) (*bool, error) {
	raw := strings.TrimSpace(c.Query(name))
	if raw == "" {
		return nil, nil
	}
	value, err := strconv.ParseBool(raw)
	if err != nil {
		return nil, err
	}
	return &value, nil
}

// GetStats handles getting dashboard statistics
// GET /api/v1/admin/dashboard/stats
func (h *DashboardHandler) GetStats(c *gin.Context) {
	stats, err := h.dashboardService.GetDashboardStats(dashboardUsageContext(c))
	if err != nil {
		// N-02：同一业务态统一口径（其余真实故障仍是 500）。
		if respondUsageStatsIncomplete(c, err) {
			return
		}
		response.Error(c, 500, "Failed to get dashboard statistics")
		return
	}

	// Calculate uptime in seconds
	uptime := int64(time.Since(h.startTime).Seconds())

	response.Success(c, dashboardSnapshotV2Stats{DashboardStats: *stats, Uptime: uptime})
}

type DashboardAggregationBackfillRequest struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

// BackfillAggregation handles triggering aggregation backfill
// POST /api/v1/admin/dashboard/aggregation/backfill
func (h *DashboardHandler) BackfillAggregation(c *gin.Context) {
	if h.aggregationService == nil {
		response.InternalError(c, "Aggregation service not available")
		return
	}

	var req DashboardAggregationBackfillRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request body")
		return
	}
	start, err := time.Parse(time.RFC3339, req.Start)
	if err != nil {
		response.BadRequest(c, "Invalid start time")
		return
	}
	end, err := time.Parse(time.RFC3339, req.End)
	if err != nil {
		response.BadRequest(c, "Invalid end time")
		return
	}

	if err := h.aggregationService.TriggerBackfill(start, end); err != nil {
		if errors.Is(err, service.ErrDashboardBackfillDisabled) {
			response.Forbidden(c, "Backfill is disabled")
			return
		}
		if errors.Is(err, service.ErrDashboardBackfillTooLarge) {
			response.BadRequest(c, "Backfill range too large")
			return
		}
		response.InternalError(c, "Failed to trigger backfill")
		return
	}

	response.Success(c, gin.H{
		"status": "accepted",
	})
}

// GetRealtimeMetrics handles getting real-time system metrics
// GET /api/v1/admin/dashboard/realtime
func (h *DashboardHandler) GetRealtimeMetrics(c *gin.Context) {
	// Return mock data for now
	response.Success(c, gin.H{
		"active_requests":       0,
		"requests_per_minute":   0,
		"average_response_time": 0,
		"error_rate":            0.0,
	})
}

// GetUsageTrend handles getting usage trend data
// GET /api/v1/admin/dashboard/trend
// Query params: start_date/end_date or start_time/end_time, granularity (day/hour), user_id, api_key_id, model, account_id, group_id, request_type, stream, billing_type
func (h *DashboardHandler) GetUsageTrend(c *gin.Context) {
	startTime, endTime, ok := parseDashboardTimeRange(c)
	if !ok {
		return
	}
	granularity := c.DefaultQuery("granularity", "day")

	// Parse optional filter params
	filters, err := parseDashboardUsageFilters(c)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	trend, hit, err := h.getUsageTrendCached(dashboardUsageContext(c), startTime, endTime, granularity, *filters)
	if err != nil {
		// N-02：历史统计未完成对账是预期业务态，走 503 + usage_stats_incomplete，
		// 与 snapshot-v2 的 degraded 口径一致；只有真实故障才是 500。
		if respondUsageStatsIncomplete(c, err) {
			return
		}
		response.Error(c, 500, "Failed to get usage trend")
		return
	}
	c.Header("X-Snapshot-Cache", cacheStatusValue(hit))

	response.Success(c, dashboardRangePayload(startTime, endTime, trend.Coverage, gin.H{
		"trend":       trend.Points,
		"granularity": granularity,
	}))
}

// GetModelStats handles getting model usage statistics
// GET /api/v1/admin/dashboard/models
// Query params: start_date/end_date or start_time/end_time, user_id, api_key_id, account_id, group_id, request_type, stream, billing_type
func (h *DashboardHandler) GetModelStats(c *gin.Context) {
	startTime, endTime, ok := parseDashboardTimeRange(c)
	if !ok {
		return
	}

	// Parse optional filter params
	filters, err := parseDashboardUsageFilters(c)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	modelSource := usagestats.ModelSourceRequested
	if rawModelSource := strings.TrimSpace(c.Query("model_source")); rawModelSource != "" {
		if !usagestats.IsValidModelSource(rawModelSource) {
			response.BadRequest(c, "Invalid model_source, use requested/upstream/mapping")
			return
		}
		modelSource = rawModelSource
	}
	stats, hit, err := h.getModelStatsCached(dashboardUsageContext(c), startTime, endTime, modelSource, *filters)
	if err != nil {
		if respondUsageStatsIncomplete(c, err) {
			return
		}
		response.Error(c, 500, "Failed to get model statistics")
		return
	}
	c.Header("X-Snapshot-Cache", cacheStatusValue(hit))

	response.Success(c, dashboardRangePayload(startTime, endTime, stats.Coverage, gin.H{
		"models": stats.Points,
	}))
}

// GetGroupStats handles getting group usage statistics
// GET /api/v1/admin/dashboard/groups
// Query params: start_date/end_date or start_time/end_time, user_id, api_key_id, account_id, group_id, request_type, stream, billing_type
func (h *DashboardHandler) GetGroupStats(c *gin.Context) {
	startTime, endTime, ok := parseDashboardTimeRange(c)
	if !ok {
		return
	}

	filters, err := parseDashboardUsageFilters(c)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	stats, hit, err := h.getGroupStatsCached(dashboardUsageContext(c), startTime, endTime, *filters)
	if err != nil {
		if respondUsageStatsIncomplete(c, err) {
			return
		}
		response.Error(c, 500, "Failed to get group statistics")
		return
	}
	c.Header("X-Snapshot-Cache", cacheStatusValue(hit))

	response.Success(c, dashboardRangePayload(startTime, endTime, stats.Coverage, gin.H{
		"groups": stats.Points,
	}))
}

// GetAPIKeyUsageTrend handles getting API key usage trend data
// GET /api/v1/admin/dashboard/api-keys-trend
// Query params: start_date/end_date or start_time/end_time, granularity (day/hour), limit (default 5)
func (h *DashboardHandler) GetAPIKeyUsageTrend(c *gin.Context) {
	startTime, endTime, ok := parseDashboardTimeRange(c)
	if !ok {
		return
	}
	granularity := c.DefaultQuery("granularity", "day")
	limitStr := c.DefaultQuery("limit", "5")
	limit, err := strconv.Atoi(limitStr)
	if err != nil || limit <= 0 {
		limit = 5
	}

	filters, err := parseDashboardUsageFilters(c)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	trend, hit, err := h.getAPIKeyUsageTrendCached(dashboardUsageContext(c), startTime, endTime, granularity, limit, *filters)
	if err != nil {
		if respondUsageStatsIncomplete(c, err) {
			return
		}
		response.Error(c, 500, "Failed to get API key usage trend")
		return
	}
	c.Header("X-Snapshot-Cache", cacheStatusValue(hit))

	response.Success(c, dashboardRangePayload(startTime, endTime, trend.Coverage, gin.H{
		"trend":       trend.Points,
		"granularity": granularity,
	}))
}

// GetUserUsageTrend handles getting user usage trend data
// GET /api/v1/admin/dashboard/users-trend
// Query params: start_date/end_date or start_time/end_time, granularity (day/hour), limit (default 12)
func (h *DashboardHandler) GetUserUsageTrend(c *gin.Context) {
	startTime, endTime, ok := parseDashboardTimeRange(c)
	if !ok {
		return
	}
	granularity := c.DefaultQuery("granularity", "day")
	limitStr := c.DefaultQuery("limit", "12")
	limit, err := strconv.Atoi(limitStr)
	if err != nil || limit <= 0 {
		limit = 12
	}

	metric := c.DefaultQuery("metric", "tokens")
	if metric != "tokens" && metric != "actual_cost" {
		metric = "tokens"
	}
	filters, err := parseDashboardUsageFilters(c)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	trend, hit, err := h.getUserUsageTrendCached(dashboardUsageContext(c), startTime, endTime, granularity, limit, metric, *filters)
	if err != nil {
		if respondUsageStatsIncomplete(c, err) {
			return
		}
		response.Error(c, 500, "Failed to get user usage trend")
		return
	}
	c.Header("X-Snapshot-Cache", cacheStatusValue(hit))

	response.Success(c, dashboardRangePayload(startTime, endTime, trend.Coverage, gin.H{
		"trend":       trend.Points,
		"granularity": granularity,
	}))
}

// BatchUsersUsageRequest represents the request body for batch user usage stats
type BatchUsersUsageRequest struct {
	UserIDs []int64 `json:"user_ids" binding:"required"`
}

var dashboardUsersRankingCache = newSnapshotCache(5 * time.Minute)
var dashboardBatchUsersUsageCache = newSnapshotCache(30 * time.Second)
var dashboardBatchAPIKeysUsageCache = newSnapshotCache(30 * time.Second)

func parseRankingLimit(raw string) int {
	limit, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || limit <= 0 {
		return 12
	}
	if limit > 50 {
		return 50
	}
	return limit
}

// GetUserSpendingRanking handles getting user spending ranking data.
// GET /api/v1/admin/dashboard/users-ranking
func (h *DashboardHandler) GetUserSpendingRanking(c *gin.Context) {
	startTime, endTime, ok := parseDashboardTimeRange(c)
	if !ok {
		return
	}
	limit := parseRankingLimit(c.DefaultQuery("limit", "12"))

	ctx := dashboardUsageContext(c)
	key := struct {
		Start, End time.Time
		Limit      int
	}{startTime.UTC(), endTime.UTC(), limit}
	ranking, hit, err := getDashboardChartCached(ctx, h.dashboardService, dashboardUsersRankingCache, key, startTime, endTime, func(s *service.DashboardService) (*usagestats.UserSpendingRankingResponse, error) {
		return s.GetUserSpendingRanking(ctx, startTime, endTime, limit)
	})
	if err != nil {
		if respondUsageStatsIncomplete(c, err) {
			return
		}
		response.Error(c, 500, "Failed to get user spending ranking")
		return
	}

	c.Header("X-Snapshot-Cache", cacheStatusValue(hit))
	response.Success(c, dashboardRangePayload(startTime, endTime, ranking.Coverage, gin.H{
		"ranking":           ranking.Points.Ranking,
		"total_actual_cost": ranking.Points.TotalActualCost,
		"total_requests":    ranking.Points.TotalRequests,
		"total_tokens":      ranking.Points.TotalTokens,
	}))
}

// GetBatchUsersUsage handles getting usage stats for multiple users
// POST /api/v1/admin/dashboard/users-usage
func (h *DashboardHandler) GetBatchUsersUsage(c *gin.Context) {
	var req BatchUsersUsageRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}

	userIDs := normalizeInt64IDList(req.UserIDs)
	if len(userIDs) == 0 {
		response.Success(c, gin.H{"stats": map[string]any{}})
		return
	}

	// cacheKey 必须包含当日日期，否则跨午夜后 30s 内会复用昨天的 "today_*" 结果。
	keyRaw, _ := json.Marshal(struct {
		V       int     `json:"v"`
		Day     string  `json:"day"`
		UserIDs []int64 `json:"user_ids"`
	}{
		V:       2, // bump 当响应结构变化（如加入 by_platform 时）
		Day:     timezone.Today().Format("2006-01-02"),
		UserIDs: userIDs,
	})
	cacheKey := string(keyRaw)
	if cached, ok := dashboardBatchUsersUsageCache.Get(cacheKey); ok {
		c.Header("X-Snapshot-Cache", "hit")
		response.Success(c, cached.Payload)
		return
	}

	stats, err := h.dashboardService.GetBatchUserUsageStats(c.Request.Context(), userIDs, time.Time{}, time.Time{})
	if err != nil {
		// 批量统计不经 completeness 守卫，err 不会是 ErrUsageStatsIncomplete。
		response.Error(c, 500, "Failed to get user usage stats")
		return
	}

	payload := gin.H{"stats": stats}
	dashboardBatchUsersUsageCache.Set(cacheKey, payload)
	c.Header("X-Snapshot-Cache", "miss")
	response.Success(c, payload)
}

// BatchAPIKeysUsageRequest represents the request body for batch api key usage stats
type BatchAPIKeysUsageRequest struct {
	APIKeyIDs []int64 `json:"api_key_ids" binding:"required"`
}

// GetBatchAPIKeysUsage handles getting usage stats for multiple API keys
// POST /api/v1/admin/dashboard/api-keys-usage
func (h *DashboardHandler) GetBatchAPIKeysUsage(c *gin.Context) {
	var req BatchAPIKeysUsageRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}

	apiKeyIDs := normalizeInt64IDList(req.APIKeyIDs)
	if len(apiKeyIDs) == 0 {
		response.Success(c, gin.H{"stats": map[string]any{}})
		return
	}

	keyRaw, _ := json.Marshal(struct {
		APIKeyIDs []int64 `json:"api_key_ids"`
	}{
		APIKeyIDs: apiKeyIDs,
	})
	cacheKey := string(keyRaw)
	if cached, ok := dashboardBatchAPIKeysUsageCache.Get(cacheKey); ok {
		c.Header("X-Snapshot-Cache", "hit")
		response.Success(c, cached.Payload)
		return
	}

	stats, err := h.dashboardService.GetBatchAPIKeyUsageStats(c.Request.Context(), apiKeyIDs, time.Time{}, time.Time{})
	if err != nil {
		// 批量统计不经 completeness 守卫，err 不会是 ErrUsageStatsIncomplete。
		response.Error(c, 500, "Failed to get API key usage stats")
		return
	}

	payload := gin.H{"stats": stats}
	dashboardBatchAPIKeysUsageCache.Set(cacheKey, payload)
	c.Header("X-Snapshot-Cache", "miss")
	response.Success(c, payload)
}

// GetUserBreakdown handles getting per-user usage breakdown within a dimension.
// GET /api/v1/admin/dashboard/user-breakdown
// Query params: start_date/end_date or start_time/end_time, group_id, model, endpoint, endpoint_type, limit
func (h *DashboardHandler) GetUserBreakdown(c *gin.Context) {
	startTime, endTime, ok := parseDashboardTimeRange(c)
	if !ok {
		return
	}

	filters, err := parseDashboardUsageFilters(c)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	dim := usagestats.UserBreakdownDimension{
		Model: filters.Model, RequestedModel: strings.TrimSpace(c.Query("requested_model")),
		UserID: filters.UserID, APIKeyID: filters.APIKeyID, AccountID: filters.AccountID, GroupID: filters.GroupID,
		RequestType: filters.RequestType, Stream: filters.Stream, NativeCompactionV2: filters.NativeCompactionV2,
		BillingType: filters.BillingType, BillingMode: filters.BillingMode, UpstreamModelMismatch: filters.UpstreamModelMismatch,
	}
	rawModelSource := strings.TrimSpace(c.DefaultQuery("model_source", usagestats.ModelSourceRequested))
	if !usagestats.IsValidModelSource(rawModelSource) {
		response.BadRequest(c, "Invalid model_source, use requested/upstream/mapping")
		return
	}
	dim.ModelType = rawModelSource
	dim.Endpoint = c.Query("endpoint")
	dim.EndpointType = c.DefaultQuery("endpoint_type", "inbound")

	// sort_by 由 repo 层 allowlist 校验;非法值静默回退默认排序(actual_cost)。
	dim.SortBy = strings.TrimSpace(c.Query("sort_by"))

	limit := 50
	if v := c.Query("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}

	ctx := dashboardUsageContext(c)
	stats, err := readDashboardChart(ctx, h.dashboardService, startTime, endTime, func(s *service.DashboardService) ([]usagestats.UserBreakdownItem, error) {
		return s.GetUserBreakdownStats(ctx, startTime, endTime, dim, limit)
	})
	if err != nil {
		if respondUsageStatsIncomplete(c, err) {
			return
		}
		response.Error(c, 500, "Failed to get user breakdown stats")
		return
	}

	response.Success(c, dashboardRangePayload(startTime, endTime, stats.Coverage, gin.H{
		"users": stats.Points,
	}))
}
