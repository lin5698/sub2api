package handler

import (
	"log/slog"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// CanvasModels returns only the public names and customer prices that the
// authenticated key can use. Never accept a group or a platform from the URL.
func (h *GatewayHandler) CanvasModels(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	key, ok := middleware.GetAPIKeyFromContext(c)
	if !ok || key == nil || key.ID <= 0 || key.UserID <= 0 {
		h.errorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid API key")
		return
	}
	group := key.Group
	if group == nil || key.GroupID == nil || *key.GroupID != group.ID || !group.AllowImageGeneration ||
		(h.cfg != nil && h.cfg.RunMode == config.RunModeSimple && (group.Platform == service.PlatformGrok || group.Platform == service.PlatformComposite)) {
		h.errorResponse(c, http.StatusForbidden, "permission_error", "This key does not have access to this canvas")
		return
	}
	rate, ok := h.resolveKeyBillingRate(c, key)
	if !ok || h.gatewayService == nil {
		h.errorResponse(c, http.StatusServiceUnavailable, "api_error", "Canvas pricing is unavailable")
		return
	}
	models, err := h.gatewayService.CanvasModels(c.Request.Context(), key, h.openAIGatewayService)
	if err != nil {
		slog.ErrorContext(c.Request.Context(), "load canvas models", "group_id", group.ID, "error", err)
		h.errorResponse(c, http.StatusServiceUnavailable, "api_error", "Canvas models are unavailable")
		return
	}
	items := make([]modelPlazaModel, 0, len(models))
	for _, m := range models {
		items = append(items, modelPlazaModel{Name: m.Name, Platform: m.Platform, Pricing: toUserPricing(m.Pricing)})
	}
	c.JSON(http.StatusOK, gin.H{
		"key_id": key.ID, "id": group.ID, "platform": group.Platform, "models": items,
		"rate_multiplier":        rate,
		"image_rate_independent": group.ImageRateIndependent, "image_rate_multiplier": group.ImageRateMultiplier,
		"video_rate_independent": group.VideoRateIndependent, "video_rate_multiplier": group.VideoRateMultiplier,
	})
}
