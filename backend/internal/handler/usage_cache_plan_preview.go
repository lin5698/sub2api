package handler

import (
	"net/url"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"

	"github.com/gin-gonic/gin"
)

// Binding a group does not grant visibility into its model catalogue. Return
// only its baseline scenario, independently of historical usage and billing.
type userCachePlanPreview struct {
	GroupID        int64   `json:"group_id"`
	TargetPct      float64 `json:"target_pct"`
	IncludeWrites  bool    `json:"include_writes"`
	DynamicEnabled bool    `json:"dynamic_enabled"`
}

// GetCachePlanPreviews lists opted-in scenarios for the authenticated viewer.
// GET /api/v1/groups/cache-plan-previews
func (h *UsageHandler) GetCachePlanPreviews(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	ctx := c.Request.Context()
	groups, err := h.apiKeyService.GetAvailableGroups(ctx, subject.UserID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	ids := make([]int64, len(groups))
	for i := range groups {
		ids[i] = groups[i].ID
	}
	previews, err := h.settingService.GetGroupCachePlanPreviews(ctx, ids)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	out := make([]userCachePlanPreview, 0, len(previews))
	for _, id := range ids {
		if plan, found := previews[id]; found {
			out = append(out, userCachePlanPreview{
				GroupID: id, TargetPct: plan.TargetPct,
				IncludeWrites: plan.IncludeWrites, DynamicEnabled: plan.DynamicEnabled,
			})
		}
	}
	response.Success(c, out)
}

// GetCachePlanPeriod returns only the current viewer's aggregate simulation for
// one opted-in group. The server owns the observation window and model targets.
// GET /api/v1/groups/cache-plan-previews/:id/period
func (h *UsageHandler) GetCachePlanPeriod(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	groupID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || groupID <= 0 {
		response.BadRequest(c, "Invalid group ID")
		return
	}
	// The shared client appends a timezone to GETs. It cannot change the window.
	query, err := url.ParseQuery(c.Request.URL.RawQuery)
	if err != nil || len(query) > 1 || (len(query) == 1 && len(query["timezone"]) != 1) {
		response.BadRequest(c, "Only a single timezone parameter is allowed")
		return
	}
	if _, ok := userUsageLocation(c); !ok {
		return
	}
	ctx := usagestats.WithVerifiedUsage(c.Request.Context())
	groups, err := h.apiKeyService.GetAvailableGroups(ctx, subject.UserID)
	if response.ErrorFrom(c, err) {
		return
	}
	const notFound = "Cache plan preview not found"
	allowed := false
	for i := range groups {
		if groups[i].ID == groupID {
			allowed = true
			break
		}
	}
	if !allowed {
		response.NotFound(c, notFound)
		return
	}
	previews, err := h.settingService.GetGroupCachePlanPreviews(ctx, []int64{groupID})
	if response.ErrorFrom(c, err) {
		return
	}
	plan, found := previews[groupID]
	if !found || !plan.DynamicEnabled {
		response.NotFound(c, notFound)
		return
	}
	period, err := h.usageService.GetCachePlanPeriod(ctx, subject.UserID, groupID, plan, time.Now())
	if err != nil {
		if !respondUsageStatsIncomplete(c, err) {
			response.ErrorFrom(c, err)
		}
		return
	}
	response.Success(c, period)
}
