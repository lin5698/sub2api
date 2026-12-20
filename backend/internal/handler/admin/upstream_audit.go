package admin

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

// UpstreamAudit reads local snapshots only. Simple mode can record nonzero costs
// even when no balance was deducted. Use the configured account handler’s mode.
func standardUpstreamAudit(accounts *AccountHandler, handle gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		role, _ := middleware.GetUserRoleFromContext(c)
		subject, ok := middleware.GetAuthSubjectFromContext(c)
		if !ok || subject.UserID <= 0 || role != service.RoleAdmin || accounts == nil || accounts.cfg == nil || accounts.cfg.RunMode != config.RunModeStandard {
			response.Forbidden(c, "Upstream audit requires unrestricted admin access in standard mode")
			return
		}
		handle(c)
	}
}

func (h *UsageHandler) UpstreamAudit(accounts *AccountHandler) gin.HandlerFunc {
	return standardUpstreamAudit(accounts, func(c *gin.Context) {
		page, _ := response.ParsePagination(c)
		items, total, err := h.usageService.UpstreamAudit(c.Request.Context(), strings.TrimSpace(c.Query("search")), page, time.Now())
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		response.Paginated(c, items, total, page, service.UpstreamAuditPageSize)
	})
}

func (h *UsageHandler) UpstreamAuditOverview(accounts *AccountHandler) gin.HandlerFunc {
	return standardUpstreamAudit(accounts, func(c *gin.Context) {
		from, until, err := upstreamAuditRange(c, time.Now())
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		overview, err := h.usageService.UpstreamAuditOverview(c.Request.Context(), from, until)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		response.Success(c, overview)
	})
}

// All administrators see the same Shanghai calendar days, regardless of browser timezone.
func upstreamAuditRange(c *gin.Context, now time.Time) (*time.Time, time.Time, error) {
	zone, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return nil, time.Time{}, err
	}
	now = now.In(zone)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, zone)
	from, until := today, now
	switch c.DefaultQuery("period", "today") {
	case "today":
	case "yesterday":
		from, until = today.AddDate(0, 0, -1), today
	case "7d":
		from = today.AddDate(0, 0, -6)
	case "month":
		from = today.AddDate(0, 0, 1-today.Day())
	case "all":
		return nil, now, nil
	case "custom":
		start, startErr := time.ParseInLocation(time.DateOnly, c.Query("start_date"), zone)
		end, endErr := time.ParseInLocation(time.DateOnly, c.Query("end_date"), zone)
		if startErr != nil || endErr != nil || start.Year() == 0 || start.After(end) || start.After(today) {
			return nil, time.Time{}, infraerrors.BadRequest("INVALID_AUDIT_DATES", "Expected YYYY-MM-DD dates with start_date no later than today or end_date")
		}
		from = start
		if end.Before(today) {
			until = end.AddDate(0, 0, 1)
		}
	default:
		return nil, time.Time{}, infraerrors.BadRequest("INVALID_AUDIT_PERIOD", "Invalid audit period")
	}
	return &from, until, nil
}

var auditPricePattern = regexp.MustCompile(`^[0-9]{1,10}([.][0-9]{1,10})?$`)

func (h *UsageHandler) SaveUpstreamAuditPrices(accounts *AccountHandler) gin.HandlerFunc {
	return standardUpstreamAudit(accounts, func(c *gin.Context) {
		id, err := strconv.ParseInt(c.Param("id"), 10, 64)
		if err != nil || id < 1 {
			response.BadRequest(c, "Invalid account ID")
			return
		}
		var raw map[string]*json.RawMessage
		if err := c.ShouldBindJSON(&raw); err != nil || len(raw) == 0 {
			response.BadRequest(c, "Invalid audit prices")
			return
		}
		prices := make(map[string]*string, len(raw))
		for key, value := range raw {
			if key != "purchase_price" && key != "sale_price" && key != "usd_to_credits" {
				response.BadRequest(c, "Invalid audit price key")
				return
			}
			if value == nil {
				prices[key] = nil
				continue
			}
			text := string(*value)
			if text[0] == '"' {
				if err := json.Unmarshal(*value, &text); err != nil {
					response.BadRequest(c, "Invalid audit price")
					return
				}
			} else if strings.ContainsAny(text, "eE") {
				// Older clients encode small JSON numbers in scientific notation.
				n, err := decimal.NewFromString(text)
				if err != nil || n.Exponent() < -10 || n.Exponent() > 9 {
					response.BadRequest(c, "Invalid audit price precision")
					return
				}
				text = n.String()
			}
			if !auditPricePattern.MatchString(text) || (key == "usd_to_credits" && strings.Trim(text, "0.") == "") {
				response.BadRequest(c, "Expected non-negative prices and a positive USD conversion, up to 10 integer and 10 fractional digits")
				return
			}
			prices[key] = &text
		}
		if err := h.usageService.SaveUpstreamAuditPrices(c.Request.Context(), id, prices); err != nil {
			response.ErrorFrom(c, err)
			return
		}
		response.Success(c, gin.H{"id": id})
	})
}
