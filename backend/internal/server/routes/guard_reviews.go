package routes

import (
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
)

// Keep policy changes and one-off exceptions behind the same step-up gate.
func registerGuardReviewRoutes(admin *gin.RouterGroup, h *handler.Handlers, stepUp middleware.StepUpAuthMiddleware) {
	guard := admin.Group("/guard")
	guard.Use(func(c *gin.Context) { c.Header("Cache-Control", "no-store"); c.Next() })
	guard.GET("/policy", h.Admin.Setting.GetGuardPolicy)
	guard.PUT("/policy", gin.HandlerFunc(stepUp), h.Admin.Setting.UpdateGuardPolicy)
	guard.GET("/affiliate-reviews", h.Admin.Affiliate.ListGuardReviews)
	guard.GET("/affiliate-sources", h.Admin.Affiliate.ListGuardSources)
	guard.POST("/affiliate-reviews/:id/decision", gin.HandlerFunc(stepUp), h.Admin.Affiliate.DecideGuardReview)
	guard.GET("/affiliate-payouts", h.Admin.Affiliate.ListAffiliatePayouts)
	guard.POST("/affiliate-payouts", gin.HandlerFunc(stepUp), h.Admin.Affiliate.ReserveAffiliatePayout)
	guard.POST("/affiliate-payouts/:id/decision", gin.HandlerFunc(stepUp), h.Admin.Affiliate.DecideAffiliatePayout)
	guard.GET("/device-reviews", h.Auth.AdminListDeviceGuardReviews)
	guard.POST("/device-reviews/:id/decision", gin.HandlerFunc(stepUp), h.Auth.AdminDecideDeviceGuardReview)

	captcha := admin.Group("/local-captcha", func(c *gin.Context) { c.Header("Cache-Control", "no-store"); c.Next() })
	captcha.GET("/records", h.Auth.AdminListLocalCaptchaRecords)
	captcha.POST("/records/:id/decision", gin.HandlerFunc(stepUp), h.Auth.AdminDecideLocalCaptcha)
}
