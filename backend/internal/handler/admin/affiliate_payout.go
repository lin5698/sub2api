package admin

import (
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *AffiliateHandler) ListAffiliatePayouts(c *gin.Context) {
	userID, err := strconv.ParseInt(c.Query("user_id"), 10, 64)
	if err != nil || userID <= 0 {
		response.BadRequest(c, "Invalid user_id")
		return
	}
	items, err := h.affiliateService.AdminListAffiliatePayouts(c.Request.Context(), userID)
	if response.ErrorFrom(c, err) {
		return
	}
	response.Success(c, items)
}

func payoutResponse(c *gin.Context, p *service.AffiliatePayout, err error) {
	if response.ErrorFrom(c, err) {
		return
	}
	if p.Replayed {
		c.Header("X-Idempotency-Replayed", "true")
	}
	response.Success(c, p)
}

func (h *AffiliateHandler) ReserveAffiliatePayout(c *gin.Context) {
	actor, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || actor.UserID <= 0 {
		response.Unauthorized(c, "Administrator not authenticated")
		return
	}
	var req struct {
		UserID int64   `json:"user_id"`
		Amount float64 `json:"amount"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid payout reservation")
		return
	}
	p, err := h.affiliateService.AdminReserveAffiliatePayout(c.Request.Context(), req.UserID, actor.UserID, req.Amount, c.GetHeader("Idempotency-Key"))
	payoutResponse(c, p, err)
}

func (h *AffiliateHandler) DecideAffiliatePayout(c *gin.Context) {
	actor, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || actor.UserID <= 0 {
		response.Unauthorized(c, "Administrator not authenticated")
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid payout ID")
		return
	}
	var req struct {
		UserID   int64  `json:"user_id"`
		Decision string `json:"decision"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid payout decision")
		return
	}
	p, err := h.affiliateService.AdminDecideAffiliatePayout(c.Request.Context(), req.UserID, id, actor.UserID, req.Decision)
	payoutResponse(c, p, err)
}
