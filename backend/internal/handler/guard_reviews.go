package handler

import (
	"errors"
	"net/url"
	"regexp"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// ReviewSummary exposes only this user's pending totals. The investigation
// details, related accounts and reviewer notes remain on the admin routes.
func (h *UserHandler) ReviewSummary(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	summary, err := h.affiliateService.GetAffiliateReviewSummary(c.Request.Context(), subject.UserID)
	if response.ErrorFrom(c, err) {
		return
	}
	response.Success(c, summary)
}

var deviceReviewRefPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// A missing reference keeps older clients working. Never interpret a broken,
// duplicated or explicitly empty reference as a request for the latest review.
func (h *AuthHandler) CurrentDeviceGuardReview(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	query, err := url.ParseQuery(c.Request.URL.RawQuery)
	refs, provided := query["review_ref"]
	if err != nil || (provided && (len(refs) != 1 || !deviceReviewRefPattern.MatchString(refs[0]))) {
		response.Success(c, gin.H(nil))
		return
	}
	review, err := h.authService.CurrentDeviceGuardReview(c.Request.Context(), query.Get("review_ref"))
	if errors.Is(err, service.ErrDeviceReviewNotFound) {
		response.Success(c, gin.H(nil))
		return
	}
	if response.ErrorFrom(c, err) {
		return
	}
	var status gin.H
	if review != nil {
		status = gin.H{"operation": review.Action, "status": review.Status, "created_at": review.CreatedAt, "expires_at": review.ExpiresAt}
	}
	response.Success(c, status)
}

func (h *AuthHandler) AdminListDeviceGuardReviews(c *gin.Context) {
	page, size := response.ParsePagination(c)
	size = min(size, 100)
	items, total, err := h.authService.ListDeviceGuardReviews(c.Request.Context(), strings.TrimSpace(c.Query("status")), page, size)
	if response.ErrorFrom(c, err) {
		return
	}
	if items == nil {
		items = []service.DeviceGuardReview{}
	}
	response.Paginated(c, items, total, page, size)
}

func (h *AuthHandler) AdminDecideDeviceGuardReview(c *gin.Context) {
	d, ok := admin.ParseGuardReviewDecision(c)
	if !ok {
		return
	}
	if err := h.authService.ReviewDeviceGuard(c.Request.Context(), d.ID, d.ActorID, d.Approve, d.Reason); response.ErrorFrom(c, err) {
		return
	}
	response.Success(c, gin.H{"id": d.ID, "approved": d.Approve})
}
