package admin

import (
	"net/http"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// GetProbeStats returns hourly decision counts, never individual request identifiers.
func (h *OpsHandler) GetProbeStats(c *gin.Context) {
	if h.opsService == nil {
		response.Error(c, http.StatusServiceUnavailable, "Ops service not available")
		return
	}
	ctx := c.Request.Context()
	if err := h.opsService.RequireMonitoringEnabled(ctx); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	start, end, err := parseOpsTimeRange(c, "24h")
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if !start.Before(end) || end.Sub(start) > 7*24*time.Hour {
		response.BadRequest(c, "Probe time range must be positive and no longer than 7 days")
		return
	}
	groupID, err := parseOptionalPositiveID(c, "group_id")
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	items, err := h.opsService.GetProbeStats(ctx, &service.OpsProbeFilter{StartTime: start, EndTime: end, GroupID: groupID})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"items": items})
}
