package admin

import (
	"encoding/json/v2"
	"net/http"
	"net/url"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// Only an omitted group_id selects the global plan. A malformed or ambiguous
// selector must never turn a group edit into a global replacement.
func cachePlanScope(c *gin.Context) (int64, bool) {
	query, err := url.ParseQuery(c.Request.URL.RawQuery)
	if c.Request.Method == http.MethodGet {
		// The shared frontend client attaches timezone to every GET request.
		query.Del("timezone")
	}
	if err == nil && len(query) == 0 {
		return 0, true
	}
	if values := query["group_id"]; err == nil && len(query) == 1 && len(values) == 1 {
		id, parseErr := strconv.ParseInt(values[0], 10, 64)
		if parseErr == nil && id > 0 {
			return id, true
		}
	}
	response.BadRequest(c, "Expected a single positive group_id or an omitted group selector")
	return 0, false
}

func (h *SettingHandler) GetCachePlan(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	id, ok := cachePlanScope(c)
	if !ok {
		return
	}
	settings, err := h.settingService.GetCachePlan(c.Request.Context(), id)
	if response.ErrorFrom(c, err) {
		return
	}
	response.Success(c, settings)
}

func (h *SettingHandler) UpdateCachePlan(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	id, ok := cachePlanScope(c)
	if !ok {
		return
	}
	var plan service.CachePlan
	if err := json.UnmarshalRead(http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20), &plan); err != nil {
		response.BadRequest(c, "Expected a complete cache plan with valid numbers and unique model IDs")
		return
	}
	settings, err := h.settingService.SetCachePlan(c.Request.Context(), id, plan)
	if response.ErrorFrom(c, err) {
		return
	}
	response.Success(c, settings)
}
