package admin

import (
	"context"
	"encoding/json/v2"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type upstreamBalanceService interface {
	List(context.Context, []service.Account) (*service.UpstreamBalanceList, error)
	Save(context.Context, int64, service.UpstreamBalanceSettings) error
	Test(context.Context, int64, service.UpstreamBalanceSettings) (*service.UpstreamBalanceReading, error)
	Refresh(context.Context, []int64) (*service.UpstreamBalanceBatch, error)
}

// Read persisted snapshots for the whole pool. The status selector is applied
// only to paginated account results, so the summary can show all status counts.
func (h *AccountHandler) balanceSnapshots(c *gin.Context, f accountListFilters) (*service.UpstreamBalanceList, []service.Account) {
	if h.adminService == nil || h.upstreamBalance == nil {
		response.ErrorFrom(c, service.ErrUpstreamBalanceUnavailable)
		return nil, nil
	}
	ctx := c.Request.Context()
	if f.groupID > 0 {
		if err := h.adminService.ValidateAccountGroupBindings(ctx, []int64{f.groupID}); response.ErrorFrom(c, err) {
			return nil, nil
		}
	}
	accounts, err := h.adminService.ListAccountsForSchedulerScoreFilter(ctx, f.platform, f.accountType, f.status, f.search, f.groupID, f.privacyMode)
	if response.ErrorFrom(c, err) {
		return nil, nil
	}
	result, err := h.upstreamBalance.List(ctx, accounts)
	if writeBalanceError(c, err) {
		return nil, nil
	}
	return result, accounts
}

func (h *AccountHandler) GetUpstreamBalances(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	f, ok := parseAccountListFilters(c)
	if !ok {
		return
	}
	if snapshot, _ := h.balanceSnapshots(c, f); snapshot != nil {
		response.Success(c, snapshot)
	}
}

// Apply IDs before database count, sorting and pagination, including the empty
// set. Regular list reads avoid both the full-pool and snapshot queries.
func (h *AccountHandler) accountBalanceFilterContext(c *gin.Context, f accountListFilters, includeScore bool) (context.Context, []service.Account, bool) {
	ctx := c.Request.Context()
	state := c.Query("balance_status")
	switch state {
	case "", "all":
		return ctx, nil, true
	case "ok", "low", "empty", "failed", "off", "pending", "unsupported":
	default:
		response.BadRequest(c, "Invalid balance status")
		return nil, nil, false
	}
	list, accounts := h.balanceSnapshots(c, f)
	if list == nil {
		return nil, nil, false
	}
	ids := make([]int64, 0, len(list.Items))
	for _, item := range list.Items {
		if item.State == state {
			ids = append(ids, item.AccountID)
		}
	}
	// When scores are shown, reuse the matching candidates from every page.
	// Loading the pool again would lose the balance filter and double the query.
	var scorePool []service.Account
	if includeScore {
		selected := make(map[int64]bool, len(ids))
		for _, id := range ids {
			selected[id] = true
		}
		scorePool = make([]service.Account, 0, len(ids))
		for i := range accounts {
			if accounts[i].Platform == service.PlatformOpenAI && selected[accounts[i].ID] {
				scorePool = append(scorePool, accounts[i])
			}
		}
	}
	return service.WithUpstreamBalanceAccountIDs(ctx, ids), scorePool, true
}

// The empty template deliberately disables monitoring. Require every core
// member so an empty, truncated or ambiguous write cannot disable it.
func (h *AccountHandler) readBalanceSettings(c *gin.Context) (int64, service.UpstreamBalanceSettings, bool) {
	c.Header("Cache-Control", "private, no-store")
	var empty service.UpstreamBalanceSettings
	if h.upstreamBalance == nil {
		response.ErrorFrom(c, service.ErrUpstreamBalanceUnavailable)
		return 0, empty, false
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid account ID")
		return 0, empty, false
	}
	var req struct {
		Template        *string  `json:"template"`
		Threshold       *float64 `json:"threshold"`
		IntervalMinutes *int     `json:"interval_minutes"`
		Version         *int64   `json:"version"`
		UserID          int64    `json:"user_id"`
		AccessToken     string   `json:"access_token"`
		ExpectedSource  string   `json:"expected_source"`
		TargetRevision  string   `json:"target_revision"`
	}
	err = json.UnmarshalRead(http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10), &req, json.RejectUnknownMembers(true))
	if err != nil || req.Template == nil || req.Threshold == nil || req.IntervalMinutes == nil || req.Version == nil {
		response.BadRequest(c, "Invalid upstream balance settings")
		return 0, empty, false
	}
	return id, service.UpstreamBalanceSettings{
		Template: *req.Template, Threshold: *req.Threshold, IntervalMinutes: *req.IntervalMinutes, Version: *req.Version,
		UserID: req.UserID, AccessToken: req.AccessToken, ExpectedSource: req.ExpectedSource, TargetRevision: req.TargetRevision,
	}, true
}

func (h *AccountHandler) SaveUpstreamBalance(c *gin.Context) {
	id, settings, ok := h.readBalanceSettings(c)
	if !ok {
		return
	}
	if err := h.upstreamBalance.Save(c.Request.Context(), id, settings); !writeBalanceError(c, err) {
		response.Success(c, nil)
	}
}

func (h *AccountHandler) TestUpstreamBalance(c *gin.Context) {
	id, settings, ok := h.readBalanceSettings(c)
	if !ok {
		return
	}
	reading, err := h.upstreamBalance.Test(c.Request.Context(), id, settings)
	if !writeBalanceError(c, err) {
		response.Success(c, reading)
	}
}

func (h *AccountHandler) RefreshUpstreamBalances(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	if h.upstreamBalance == nil {
		response.ErrorFrom(c, service.ErrUpstreamBalanceUnavailable)
		return
	}
	var req struct {
		IDs []int64 `json:"account_ids"`
	}
	err := json.UnmarshalRead(http.MaxBytesReader(c.Writer, c.Request.Body, 4096), &req, json.RejectUnknownMembers(true))
	if err != nil || len(req.IDs) == 0 || len(req.IDs) > service.UpstreamBalanceBatchLimit {
		response.BadRequest(c, "Invalid balance refresh batch")
		return
	}
	seen := make(map[int64]bool, len(req.IDs))
	ids := make([]int64, 0, len(req.IDs))
	for _, id := range req.IDs {
		if id <= 0 {
			response.BadRequest(c, "Invalid account ID")
			return
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	result, err := h.upstreamBalance.Refresh(c.Request.Context(), ids)
	if !writeBalanceError(c, err) {
		response.Success(c, result)
	}
}

// A remote failure can contain access tokens or response text. Only return
// known error codes. Never pass a raw probe error to the generic 5xx logger.
func writeBalanceError(c *gin.Context, err error) bool {
	if err == nil {
		return false
	}
	var probe *service.UpstreamBalanceProbeError
	if errors.As(err, &probe) {
		status, code := http.StatusBadGateway, probe.Code
		switch code {
		case "unsupported", "invalid_source", "missing_credentials":
			status = http.StatusBadRequest
		case "source_changed":
			status = http.StatusConflict
		case "rate_limited":
			status = http.StatusTooManyRequests
			if probe.RetryAfter > 0 {
				c.Header("Retry-After", strconv.Itoa(int(math.Ceil(probe.RetryAfter.Seconds()))))
			}
		case "timeout":
			status = http.StatusGatewayTimeout
		case "proxy_unavailable", "unauthorized", "unavailable", "invalid_response":
		default:
			code = "unavailable"
		}
		response.ErrorWithDetails(c, status, "Upstream balance query failed", "UPSTREAM_BALANCE_"+strings.ToUpper(code), nil)
		return true
	}
	switch infraerrors.Code(err) {
	case http.StatusBadRequest:
		response.ErrorWithDetails(c, http.StatusBadRequest, "Invalid upstream balance settings", "UPSTREAM_BALANCE_INVALID", nil)
	case http.StatusForbidden:
		response.Forbidden(c, "Access denied")
	case http.StatusNotFound:
		response.NotFound(c, "Account not found")
	case http.StatusConflict:
		response.ErrorFrom(c, service.ErrUpstreamBalanceChanged)
	case http.StatusServiceUnavailable:
		response.ErrorFrom(c, service.ErrUpstreamBalanceUnavailable)
	default:
		response.InternalError(c, "Upstream balance operation failed")
	}
	return true
}
