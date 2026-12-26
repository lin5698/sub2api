package admin

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// GuardReviewDecision contains only server-confirmed identities. A rejection
// must be explicit: a missing boolean is never interpreted as false.
type GuardReviewDecision struct {
	ID, ActorID int64
	Approve     bool
	Reason      string
}

func ParseGuardReviewDecision(c *gin.Context) (GuardReviewDecision, bool) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "Administrator not authenticated")
		return GuardReviewDecision{}, false
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid review ID")
		return GuardReviewDecision{}, false
	}
	var req struct {
		Approve *bool  `json:"approve"`
		Reason  string `json:"reason"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Approve == nil {
		response.BadRequest(c, "An explicit review decision is required")
		return GuardReviewDecision{}, false
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" || utf8.RuneCountInString(reason) > 500 || strings.IndexByte(reason, 0) >= 0 {
		response.BadRequest(c, "Review reason must contain 1 to 500 characters")
		return GuardReviewDecision{}, false
	}
	return GuardReviewDecision{ID: id, ActorID: subject.UserID, Approve: *req.Approve, Reason: reason}, true
}

func (h *AffiliateHandler) ListGuardReviews(c *gin.Context) {
	page, size := response.ParsePagination(c)
	filter := service.AffiliateReviewFilter{Page: page, PageSize: min(size, 100), Status: strings.TrimSpace(c.Query("status"))}
	if raw := strings.TrimSpace(c.Query("inviter_id")); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			response.BadRequest(c, "Invalid inviter ID")
			return
		}
		filter.InviterID = id
	}
	items, total, err := h.affiliateService.AdminListAffiliateReviews(c.Request.Context(), filter)
	if response.ErrorFrom(c, err) {
		return
	}
	if items == nil {
		items = []service.AffiliateReview{}
	}
	response.Paginated(c, items, total, filter.Page, filter.PageSize)
}

func (h *AffiliateHandler) ListGuardSources(c *gin.Context) {
	page, size := response.ParsePagination(c)
	size = min(size, 100)
	items, total, err := h.affiliateService.AdminListAffiliateSources(c.Request.Context(), page, size)
	if response.ErrorFrom(c, err) {
		return
	}
	if items == nil {
		items = []service.AffiliateSourceEvent{}
	}
	response.Paginated(c, items, total, page, size)
}

func (h *AffiliateHandler) DecideGuardReview(c *gin.Context) {
	d, ok := ParseGuardReviewDecision(c)
	if !ok {
		return
	}
	review, err := h.affiliateService.AdminDecideAffiliateReview(c.Request.Context(), d.ID, d.ActorID, d.Approve, d.Reason)
	if response.ErrorFrom(c, err) {
		return
	}
	response.Success(c, review)
}
