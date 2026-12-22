package handler

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/handler/dto"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
)

type userUsageFilters struct {
	Filters   usagestats.UsageLogFilters
	StartTime time.Time
	EndTime   time.Time
}

type userModelStat struct {
	Model               string  `json:"model"`
	Requests            int64   `json:"requests"`
	InputTokens         int64   `json:"input_tokens"`
	OutputTokens        int64   `json:"output_tokens"`
	CacheCreationTokens int64   `json:"cache_creation_tokens"`
	CacheReadTokens     int64   `json:"cache_read_tokens"`
	TotalTokens         int64   `json:"total_tokens"`
	Cost                float64 `json:"cost"`
	ActualCost          float64 `json:"actual_cost"`
}

type userGroupStat struct {
	GroupID     int64   `json:"group_id"`
	GroupName   string  `json:"group_name"`
	Requests    int64   `json:"requests"`
	TotalTokens int64   `json:"total_tokens"`
	Cost        float64 `json:"cost"`
	ActualCost  float64 `json:"actual_cost"`
}

// UsageHandler handles usage-related requests
type UsageHandler struct {
	usageService   *service.UsageService
	apiKeyService  *service.APIKeyService
	opsService     *service.OpsService
	settingService *service.SettingService
	channelService *service.ChannelService
}

// NewUsageHandler creates a new UsageHandler
func NewUsageHandler(
	usageService *service.UsageService,
	apiKeyService *service.APIKeyService,
	opsService *service.OpsService,
	settingService *service.SettingService,
	channelService *service.ChannelService,
) *UsageHandler {
	return &UsageHandler{
		usageService:   usageService,
		apiKeyService:  apiKeyService,
		opsService:     opsService,
		settingService: settingService,
		channelService: channelService,
	}
}

// userUsageLogs 将使用记录转换为普通用户 DTO。对于所属渠道开启了
// "向用户显示实际响应模型"的记录，额外填充 response_model。
// 渠道开关一次性从渠道内存缓存中批量读取，不产生额外数据库查询。
func (h *UsageHandler) userUsageLogs(c *gin.Context, records []service.UsageLog) []dto.UsageLog {
	var exposed map[int64]bool
	if h.channelService != nil && len(records) > 0 {
		seen := make(map[int64]struct{}, 2)
		ids := make([]int64, 0, 2)
		for i := range records {
			if records[i].ChannelID == nil {
				continue
			}
			id := *records[i].ChannelID
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			ids = append(ids, id)
		}
		exposed = h.channelService.ResponseModelExposedChannels(c.Request.Context(), ids)
	}

	acceptLanguage := c.GetHeader("Accept-Language")
	out := make([]dto.UsageLog, 0, len(records))
	for i := range records {
		item := dto.UsageLogFromService(&records[i]).Localized(acceptLanguage)
		if records[i].ChannelID != nil && exposed[*records[i].ChannelID] {
			item.ApplyResponseModel(&records[i])
		}
		out = append(out, *item)
	}
	return out
}

func (h *UsageHandler) parseUserUsageFilters(c *gin.Context, requireRange bool) (*userUsageFilters, bool) {
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return nil, false
	}

	var apiKeyID int64
	if apiKeyIDStr := strings.TrimSpace(c.Query("api_key_id")); apiKeyIDStr != "" {
		id, err := strconv.ParseInt(apiKeyIDStr, 10, 64)
		if err != nil {
			response.BadRequest(c, "Invalid api_key_id")
			return nil, false
		}
		if h.apiKeyService == nil {
			response.InternalError(c, "API key service not available")
			return nil, false
		}
		apiKey, err := h.apiKeyService.GetByID(c.Request.Context(), id)
		if err != nil {
			response.ErrorFrom(c, err)
			return nil, false
		}
		if apiKey.UserID != subject.UserID {
			response.Forbidden(c, "Not authorized to access this API key's usage records")
			return nil, false
		}
		apiKeyID = id
	}

	var groupID int64
	if groupIDStr := strings.TrimSpace(c.Query("group_id")); groupIDStr != "" {
		id, err := strconv.ParseInt(groupIDStr, 10, 64)
		if err != nil {
			response.BadRequest(c, "Invalid group_id")
			return nil, false
		}
		groupID = id
	}

	var requestType *int16
	var stream *bool
	if requestTypeStr := strings.TrimSpace(c.Query("request_type")); requestTypeStr != "" {
		parsed, err := service.ParseUsageRequestType(requestTypeStr)
		if err != nil {
			response.BadRequest(c, err.Error())
			return nil, false
		}
		value := int16(parsed)
		requestType = &value
	} else if streamStr := strings.TrimSpace(c.Query("stream")); streamStr != "" {
		val, err := strconv.ParseBool(streamStr)
		if err != nil {
			response.BadRequest(c, "Invalid stream value, use true or false")
			return nil, false
		}
		stream = &val
	}

	var nativeCompactionV2 *bool
	if raw := strings.TrimSpace(c.Query("native_compaction_v2")); raw != "" {
		value, err := strconv.ParseBool(raw)
		if err != nil {
			response.BadRequest(c, "Invalid native_compaction_v2 value, use true or false")
			return nil, false
		}
		nativeCompactionV2 = &value
	}

	var billingType *int8
	if billingTypeStr := strings.TrimSpace(c.Query("billing_type")); billingTypeStr != "" {
		val, err := strconv.ParseInt(billingTypeStr, 10, 8)
		if err != nil {
			response.BadRequest(c, "Invalid billing_type")
			return nil, false
		}
		bt := int8(val)
		billingType = &bt
	}

	billingMode := strings.TrimSpace(c.Query("billing_mode"))
	if billingMode != "" && !service.BillingMode(billingMode).IsValidUsageFilter() {
		response.BadRequest(c, "Invalid billing_mode")
		return nil, false
	}

	startPtr, endPtr, ok := parseUserUsageRange(c, requireRange)
	if !ok {
		return nil, false
	}
	return &userUsageFilters{
		Filters: usagestats.UsageLogFilters{
			UserID:             subject.UserID,
			APIKeyID:           apiKeyID,
			GroupID:            groupID,
			Model:              strings.TrimSpace(c.Query("model")),
			ModelFilterSource:  usagestats.ModelSourceRequested,
			RequestType:        requestType,
			Stream:             stream,
			NativeCompactionV2: nativeCompactionV2,
			BillingType:        billingType,
			BillingMode:        billingMode,
			StartTime:          startPtr,
			EndTime:            endPtr,
		},
		StartTime: derefTime(startPtr),
		EndTime:   derefTime(endPtr),
	}, true
}

func userUsageLocation(c *gin.Context) (*time.Location, bool) {
	zone := c.Query("timezone")
	if zone == "" {
		return timezone.Location(), true
	}
	loc, err := time.LoadLocation(zone)
	if err != nil || zone == "Local" {
		response.BadRequest(c, "Invalid timezone")
		return nil, false
	}
	return loc, true
}

// Usage records, error records, and chart queries share the same half-open bounds.
func parseUserUsageRange(c *gin.Context, requireRange bool) (*time.Time, *time.Time, bool) {
	loc, ok := userUsageLocation(c)
	if !ok {
		return nil, nil, false
	}
	startDate := strings.TrimSpace(c.Query("start_date"))
	endDate := strings.TrimSpace(c.Query("end_date"))
	startRaw, hasStart := c.GetQuery("start_time")
	endRaw, hasEnd := c.GetQuery("end_time")
	period := c.Query("period")
	if hasStart || hasEnd {
		start, startErr := time.Parse(time.RFC3339Nano, startRaw)
		end, endErr := time.Parse(time.RFC3339Nano, endRaw)
		if startErr != nil || endErr != nil || !start.Before(end) || startDate != "" || endDate != "" || period != "" {
			response.BadRequest(c, "Use start_time and end_time alone as an increasing RFC3339 range")
			return nil, nil, false
		}
		start, end = start.In(loc), end.In(loc)
		return &start, &end, true
	}
	var start, end *time.Time
	if startDate != "" {
		d, err := timezone.ParseDayBoundary(startDate, loc, 0)
		if err != nil {
			response.BadRequest(c, "Invalid start_date format, use YYYY-MM-DD")
			return nil, nil, false
		}
		start = &d
	}
	if endDate != "" {
		d, err := timezone.ParseDayBoundary(endDate, loc, 1)
		if err != nil {
			response.BadRequest(c, "Invalid end_date format, use YYYY-MM-DD")
			return nil, nil, false
		}
		end = &d
	}
	if requireRange && (start == nil || end == nil) {
		now := time.Now().In(loc)
		today := timezone.CalendarDayStart(now, 0)
		if start == nil {
			var from time.Time
			switch period {
			case "today":
				from = today
			case "week":
				from = now.AddDate(0, 0, -7)
			case "month":
				from = now.AddDate(0, -1, 0)
			default:
				from = timezone.CalendarDayStart(today, -7)
			}
			start = &from
		}
		if end == nil {
			to := now
			if strings.TrimSpace(period) == "" {
				to = timezone.CalendarDayStart(today, 1)
			}
			end = &to
		}
	}
	if start != nil && end != nil && !start.Before(*end) {
		response.BadRequest(c, "The end of the query must be after the start")
		return nil, nil, false
	}
	return start, end, true
}

func derefTime(value *time.Time) time.Time {
	if value == nil {
		return time.Time{}
	}
	return *value
}

// List handles listing usage records with pagination
// GET /api/v1/usage
func (h *UsageHandler) List(c *gin.Context) {
	page, pageSize := response.ParsePagination(c)
	parsed, ok := h.parseUserUsageFilters(c, false)
	if !ok {
		return
	}
	parsed.Filters.RequireComplete, ok = parseBoolQueryWithDefault(c, "require_complete", false)
	if !ok {
		return
	}
	if parsed.Filters.RequireComplete && (parsed.Filters.StartTime == nil || parsed.Filters.EndTime == nil) {
		response.BadRequest(c, "require_complete requires both start and end")
		return
	}

	params := pagination.PaginationParams{
		Page:      page,
		PageSize:  pageSize,
		SortBy:    c.DefaultQuery("sort_by", "created_at"),
		SortOrder: c.DefaultQuery("sort_order", "desc"),
	}

	records, result, err := h.usageService.ListUserWithFilters(c.Request.Context(), params, parsed.Filters)
	if err != nil {
		if respondUsageStatsIncomplete(c, err) {
			return
		}
		response.ErrorFrom(c, err)
		return
	}

	response.Paginated(c, h.userUsageLogs(c, records), result.Total, page, pageSize)
}

// ListErrors handles listing the current user's failed requests (redacted).
// GET /api/v1/usage/errors
func (h *UsageHandler) ListErrors(c *gin.Context) {
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return
	}

	// Visibility switch (fail-closed). Defense-in-depth: frontend also hides the tab.
	if h.settingService == nil || !h.settingService.IsUserErrorViewAllowed(c.Request.Context()) {
		response.Forbidden(c, "Error requests view is disabled")
		return
	}
	if h.opsService == nil {
		response.Error(c, http.StatusServiceUnavailable, "Ops service not available")
		return
	}

	page, pageSize := response.ParsePagination(c)
	if pageSize > 100 {
		pageSize = 100
	}

	filter := &service.OpsErrorLogFilter{Page: page, PageSize: pageSize}

	filter.StartTime, filter.EndTime, ok = parseUserUsageRange(c, false)
	if !ok {
		return
	}
	filter.Model = strings.TrimSpace(c.Query("model"))

	if k := strings.TrimSpace(c.Query("api_key_id")); k != "" {
		n, err := strconv.ParseInt(k, 10, 64)
		if err != nil || n < 0 {
			response.BadRequest(c, "Invalid api_key_id")
			return
		}
		if n > 0 {
			filter.APIKeyID = &n
		}
	}

	if sc := strings.TrimSpace(c.Query("status_code")); sc != "" {
		n, err := strconv.Atoi(sc)
		if err != nil || n < 0 {
			response.BadRequest(c, "Invalid status_code")
			return
		}
		filter.StatusCodes = []int{n}
	}

	if cat := strings.TrimSpace(c.Query("category")); cat != "" {
		phases, types := service.CategoryToFilter(cat)
		filter.ErrorPhasesAny = phases
		filter.ErrorTypesAny = types
	}

	// 排序对齐用量明细:列白名单与方向归一在 repo 层,非法值回退 created_at DESC。
	filter.SetSort(c.Query("sort_by"), c.Query("sort_order"))

	result, err := h.opsService.ListUserErrorRequests(c.Request.Context(), subject.UserID, filter)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Paginated(c, result.Items, int64(result.Total), result.Page, result.PageSize)
}

// GetErrorDetail handles fetching one of the current user's failed-request details (redacted).
// GET /api/v1/usage/errors/:id
func (h *UsageHandler) GetErrorDetail(c *gin.Context) {
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	if h.settingService == nil || !h.settingService.IsUserErrorViewAllowed(c.Request.Context()) {
		response.Forbidden(c, "Error requests view is disabled")
		return
	}
	if h.opsService == nil {
		response.Error(c, http.StatusServiceUnavailable, "Ops service not available")
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid id")
		return
	}
	detail, err := h.opsService.GetUserErrorRequestDetail(c.Request.Context(), subject.UserID, id)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, detail)
}

// GetByID handles getting a single usage record
// GET /api/v1/usage/:id
func (h *UsageHandler) GetByID(c *gin.Context) {
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return
	}

	usageID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		response.BadRequest(c, "Invalid usage ID")
		return
	}

	record, err := h.usageService.GetByID(c.Request.Context(), usageID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	// 验证所有权（F-07）。
	//
	// 越权访问必须与"记录不存在"**同码同体**，一律按 USAGE_LOG_NOT_FOUND 处理：
	// 此前返回 403 "Not authorized to access this record"，而 /usage/999999 返回
	// 404 USAGE_LOG_NOT_FOUND，两者的差异构成存在性 oracle——任何登录用户都能据此
	// 枚举全站 usage_log 的 id（线上已实测复现）。
	//
	// 这里刻意不区分"不存在"与"不属于你"：调用方无从判断 id 是否真实存在。
	if record.UserID != subject.UserID {
		response.ErrorFrom(c, service.ErrUsageLogNotFound)
		return
	}

	response.Success(c, &h.userUsageLogs(c, []service.UsageLog{*record})[0])
}

// Only read-only dashboard and summary requests opt into local totals.
// List exports keep their own completeness requirement.
func userUsageContext(c *gin.Context) context.Context {
	ctx := c.Request.Context()
	if c.Query("usage_basis") == "local" {
		return usagestats.WithLocalUsage(ctx)
	}
	return ctx
}

func addLocalUsageBasis(resp gin.H, coverage *usagestats.UsageStatsCoverage) {
	if coverage.Basis == "local" {
		resp["usage_basis"] = coverage.Basis
		resp["usage_coverage"] = coverage
	}
}

// Stats handles getting usage statistics
// GET /api/v1/usage/stats
func (h *UsageHandler) Stats(c *gin.Context) {
	parsed, ok := h.parseUserUsageFilters(c, true)
	if !ok {
		return
	}

	stats, err := h.usageService.GetUserStatsWithFilters(userUsageContext(c), parsed.Filters)
	if err != nil {
		if respondUsageStatsIncomplete(c, err) {
			return
		}
		response.ErrorFrom(c, err)
		return
	}
	stats.TotalAccountCost = nil
	for i := range stats.Endpoints {
		stats.Endpoints[i].AccountCost = 0
	}
	stats.UpstreamEndpoints = nil
	stats.EndpointPaths = nil

	response.Success(c, stats)
}

const (
	defaultAPIKeyDailyUsageDays = 30
	maxAPIKeyDailyUsageDays     = 90
)

func parseAPIKeyDailyUsageDays(raw string) (int, bool) {
	if strings.TrimSpace(raw) == "" {
		return defaultAPIKeyDailyUsageDays, true
	}
	days, err := strconv.Atoi(raw)
	if err != nil || days <= 0 || days > maxAPIKeyDailyUsageDays {
		return 0, false
	}
	return days, true
}

func apiKeyDailyUsageRange(days int, userTZ string) (time.Time, time.Time) {
	now := timezone.NowInUserLocation(userTZ)
	startTime := timezone.CalendarDayStart(now, 1-days)
	endTime := timezone.CalendarDayStart(now, 1)
	return startTime, endTime
}

// DashboardStats handles getting user dashboard statistics
// GET /api/v1/usage/dashboard/stats
func (h *UsageHandler) DashboardStats(c *gin.Context) {
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return
	}

	stats, err := h.usageService.GetUserDashboardStats(userUsageContext(c), subject.UserID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	response.Success(c, stats)
}

// DashboardTrend handles getting user usage trend data
// GET /api/v1/usage/dashboard/trend
func (h *UsageHandler) DashboardTrend(c *gin.Context) {
	parsed, ok := h.parseUserUsageFilters(c, true)
	if !ok {
		return
	}
	granularity := c.DefaultQuery("granularity", "day")

	dashboard, err := h.usageService.GetUserUsageDashboard(userUsageContext(c), parsed.Filters, service.UserUsageDashboardQuery{
		Granularity: granularity, Trend: true, AllowPartial: true,
	})
	if err == nil {
		err = dashboard.Errors["trend"]
	}
	if err != nil {
		// N-02：与管理端同一契约（503 + usage_stats_incomplete），不得静默返回空数组。
		if respondUsageStatsIncomplete(c, err) {
			return
		}
		response.ErrorFrom(c, err)
		return
	}

	resp := gin.H{
		"trend":          dashboard.Trend,
		"usage_coverage": dashboard.Coverage,
		"start_date":     parsed.StartTime.Format("2006-01-02"),
		"end_date":       parsed.EndTime.Add(-time.Nanosecond).Format("2006-01-02"),
		"granularity":    granularity,
	}
	addLocalUsageBasis(resp, dashboard.Coverage)
	response.Success(c, resp)
}

// DashboardModels handles getting user model usage statistics
// GET /api/v1/usage/dashboard/models
func (h *UsageHandler) DashboardModels(c *gin.Context) {
	parsed, ok := h.parseUserUsageFilters(c, true)
	if !ok {
		return
	}

	modelSource := strings.TrimSpace(c.Query("model_source"))
	if modelSource != "" && modelSource != usagestats.ModelSourceRequested {
		response.BadRequest(c, "Invalid model_source, user usage only supports requested")
		return
	}

	dashboard, err := h.usageService.GetUserUsageDashboard(userUsageContext(c), parsed.Filters, service.UserUsageDashboardQuery{Models: true})
	if err != nil {
		// N-02：与管理端同一契约（503 + usage_stats_incomplete），不得静默返回空数组。
		if respondUsageStatsIncomplete(c, err) {
			return
		}
		response.ErrorFrom(c, err)
		return
	}

	resp := gin.H{
		"models":     userModelStatsFromUsageStats(dashboard.Models),
		"start_date": parsed.StartTime.Format("2006-01-02"),
		"end_date":   parsed.EndTime.Add(-time.Nanosecond).Format("2006-01-02"),
	}
	addLocalUsageBasis(resp, dashboard.Coverage)
	response.Success(c, resp)
}

// DashboardSnapshotV2 returns usage-page chart data scoped to the current user.
// GET /api/v1/usage/dashboard/snapshot-v2
func (h *UsageHandler) DashboardSnapshotV2(c *gin.Context) {
	parsed, ok := h.parseUserUsageFilters(c, true)
	if !ok {
		return
	}

	granularity := strings.TrimSpace(c.DefaultQuery("granularity", "day"))
	if granularity != "hour" {
		granularity = "day"
	}
	includeTrend, ok := parseBoolQueryWithDefault(c, "include_trend", true)
	if !ok {
		return
	}
	includeModels, ok := parseBoolQueryWithDefault(c, "include_model_stats", true)
	if !ok {
		return
	}
	includeGroups, ok := parseBoolQueryWithDefault(c, "include_group_stats", false)
	if !ok {
		return
	}

	resp := gin.H{
		"generated_at": time.Now().UTC().Format(time.RFC3339),
		"start_date":   parsed.StartTime.Format("2006-01-02"),
		"end_date":     parsed.EndTime.Add(-time.Nanosecond).Format("2006-01-02"),
		"granularity":  granularity,
	}

	// Only clients that render section errors can safely accept a partial snapshot.
	allowPartial, ok := parseBoolQueryWithDefault(c, "allow_partial", false)
	if !ok {
		return
	}
	dashboard, err := h.usageService.GetUserUsageDashboard(userUsageContext(c), parsed.Filters, service.UserUsageDashboardQuery{
		Granularity: granularity, Trend: includeTrend, Models: includeModels, Groups: includeGroups, AllowPartial: allowPartial,
	})
	if err != nil {
		if !respondUsageStatsIncomplete(c, err) {
			response.ErrorFrom(c, err)
		}
		return
	}
	resp["usage_coverage"] = dashboard.Coverage
	addLocalUsageBasis(resp, dashboard.Coverage)
	if includeTrend && dashboard.Errors["trend"] == nil {
		resp["trend"] = dashboard.Trend
	}
	if includeModels && dashboard.Errors["models"] == nil {
		resp["models"] = userModelStatsFromUsageStats(dashboard.Models)
	}
	if includeGroups && dashboard.Errors["groups"] == nil {
		resp["groups"] = userGroupStatsFromUsageStats(dashboard.Groups)
	}
	if len(dashboard.Errors) > 0 {
		sectionErrors := make(map[string]string, len(dashboard.Errors))
		for section, err := range dashboard.Errors {
			if errors.Is(err, service.ErrUsageStatsIncomplete) {
				sectionErrors[section] = service.UsageStatsIncompleteReason
			} else {
				sectionErrors[section] = "failed"
				slog.ErrorContext(c.Request.Context(), "usage snapshot section failed", "section", section, "error", err)
			}
		}
		resp["section_errors"] = sectionErrors
	}
	response.Success(c, resp)
}

func userModelStatsFromUsageStats(stats []usagestats.ModelStat) []userModelStat {
	out := make([]userModelStat, 0, len(stats))
	for _, stat := range stats {
		out = append(out, userModelStat{
			Model:               stat.Model,
			Requests:            stat.Requests,
			InputTokens:         stat.InputTokens,
			OutputTokens:        stat.OutputTokens,
			CacheCreationTokens: stat.CacheCreationTokens,
			CacheReadTokens:     stat.CacheReadTokens,
			TotalTokens:         stat.TotalTokens,
			Cost:                stat.Cost,
			ActualCost:          stat.ActualCost,
		})
	}
	return out
}

func userGroupStatsFromUsageStats(stats []usagestats.GroupStat) []userGroupStat {
	out := make([]userGroupStat, 0, len(stats))
	for _, stat := range stats {
		out = append(out, userGroupStat{
			GroupID:     stat.GroupID,
			GroupName:   stat.GroupName,
			Requests:    stat.Requests,
			TotalTokens: stat.TotalTokens,
			Cost:        stat.Cost,
			ActualCost:  stat.ActualCost,
		})
	}
	return out
}

func parseBoolQueryWithDefault(c *gin.Context, key string, fallback bool) (bool, bool) {
	raw := c.Query(key)
	if strings.TrimSpace(raw) == "" {
		return fallback, true
	}
	parsed, err := strconv.ParseBool(raw)
	if err != nil {
		response.BadRequest(c, "Invalid "+key+" value, use true or false")
		return false, false
	}
	return parsed, true
}

// BatchAPIKeysUsageRequest represents the request for batch API keys usage
type BatchAPIKeysUsageRequest struct {
	APIKeyIDs []int64 `json:"api_key_ids" binding:"required"`
}

// DashboardAPIKeysUsage handles getting usage stats for user's own API keys
// POST /api/v1/usage/dashboard/api-keys-usage
func (h *UsageHandler) DashboardAPIKeysUsage(c *gin.Context) {
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return
	}

	var req BatchAPIKeysUsageRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}

	if len(req.APIKeyIDs) == 0 {
		response.Success(c, gin.H{"stats": map[string]any{}})
		return
	}

	// Limit the number of API key IDs to prevent SQL parameter overflow
	if len(req.APIKeyIDs) > 100 {
		response.BadRequest(c, "Too many API key IDs (maximum 100 allowed)")
		return
	}

	validAPIKeyIDs, err := h.apiKeyService.VerifyOwnership(c.Request.Context(), subject.UserID, req.APIKeyIDs)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	if len(validAPIKeyIDs) == 0 {
		response.Success(c, gin.H{"stats": map[string]any{}})
		return
	}

	ctx := userUsageContext(c)
	stats, err := h.usageService.GetUserAPIKeyUsageStats(ctx, subject.UserID, validAPIKeyIDs)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	resp := gin.H{"stats": stats}
	if usagestats.IsLocalUsage(ctx) {
		resp["usage_basis"] = "local"
	}
	response.Success(c, resp)
}

// GetMyAPIKeyDailyUsage handles getting daily usage details for the current user's API key.
// GET /api/v1/user/api-keys/:id/usage/daily?days=30
func (h *UsageHandler) GetMyAPIKeyDailyUsage(c *gin.Context) {
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return
	}

	apiKeyID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		response.BadRequest(c, "Invalid API key ID")
		return
	}

	days, ok := parseAPIKeyDailyUsageDays(c.DefaultQuery("days", ""))
	if !ok {
		response.BadRequest(c, "Invalid days, allowed range is 1-90")
		return
	}

	if h.apiKeyService == nil {
		response.InternalError(c, "API key service is not configured")
		return
	}

	apiKey, err := h.apiKeyService.GetByID(c.Request.Context(), apiKeyID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if apiKey.UserID != subject.UserID {
		response.Forbidden(c, "Not authorized to access this API key's usage")
		return
	}

	loc, ok := userUsageLocation(c)
	if !ok {
		return
	}
	startTime, endTime := apiKeyDailyUsageRange(days, loc.String())
	ctx := userUsageContext(c)
	items, err := h.usageService.GetAPIKeyDailyUsage(ctx, subject.UserID, apiKeyID, startTime, endTime)
	if err != nil {
		if respondUsageStatsIncomplete(c, err) {
			return
		}
		response.ErrorFrom(c, err)
		return
	}

	resp := gin.H{
		"items":      items,
		"days":       days,
		"start_date": startTime.Format("2006-01-02"),
		"end_date":   endTime.Add(-time.Nanosecond).Format(time.DateOnly),
	}
	if usagestats.IsLocalUsage(ctx) {
		resp["usage_basis"] = "local"
	}
	response.Success(c, resp)
}
