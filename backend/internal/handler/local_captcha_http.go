package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// Read one bounded JSON object. Never reflect a submitted field or answer in
// error messages, including on malformed or oversized requests.
func readLocalCaptchaJSON[T any](c *gin.Context) *T {
	var req *T
	dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10))
	dec.DisallowUnknownFields()
	err := dec.Decode(&req)
	if err == nil && req != nil && c.ContentType() == gin.MIMEJSON {
		if err = dec.Decode(new(json.RawMessage)); err == io.EOF {
			return req
		}
	}
	status := http.StatusBadRequest
	var limit *http.MaxBytesError
	if errors.As(err, &limit) {
		status = http.StatusRequestEntityTooLarge
	}
	response.ErrorWithDetails(c, status, "Invalid verification request", "LOCAL_CAPTCHA_INVALID", nil)
	return nil
}

func (h *AuthHandler) runLocalCaptcha(c *gin.Context, action func(context.Context, service.LocalCaptchaScope, service.LocalCaptchaRequest) (*service.LocalCaptchaResult, error)) {
	req := readLocalCaptchaJSON[service.LocalCaptchaRequest](c)
	if req == nil {
		return
	}
	scope, cookie, err := h.localCaptchaScope(c)
	if response.ErrorFrom(c, err) {
		return
	}
	result, err := action(c.Request.Context(), scope, *req)
	if response.ErrorFrom(c, err) {
		return
	}
	if cookie != nil {
		http.SetCookie(c.Writer, cookie)
	}
	response.Success(c, result)
}

func (h *AuthHandler) NewLocalCaptchaChallenge(c *gin.Context) {
	h.runLocalCaptcha(c, h.authService.NewLocalCaptchaChallenge)
}

func (h *AuthHandler) SolveLocalCaptcha(c *gin.Context) {
	h.runLocalCaptcha(c, h.authService.SolveLocalCaptcha)
}

func (h *AuthHandler) RequestLocalCaptchaAssistance(c *gin.Context) {
	h.runLocalCaptcha(c, h.authService.RequestLocalCaptchaAssistance)
}

func (h *AuthHandler) ClaimLocalCaptchaAssistance(c *gin.Context) {
	h.runLocalCaptcha(c, h.authService.ClaimLocalCaptchaAssistance)
}

// A server API key can be attributed to an administrator, but cannot act as
// that person in the human review queue, even when site step-up is disabled.
func localCaptchaReviewer(c *gin.Context) (int64, bool) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "Administrator not authenticated")
		return 0, false
	}
	role, _ := middleware.GetUserRoleFromContext(c)
	if role != service.RoleAdmin || c.GetString("auth_method") != service.AuditAuthMethodJWT {
		response.Forbidden(c, "An administrator browser session is required")
		return 0, false
	}
	return subject.UserID, true
}

func (h *AuthHandler) AdminListLocalCaptchaRecords(c *gin.Context) {
	if _, ok := localCaptchaReviewer(c); !ok {
		return
	}
	page, size := response.ParsePagination(c)
	size = min(size, 100)
	items, total, err := h.authService.ListLocalCaptchaRecords(c.Request.Context(), strings.TrimSpace(c.Query("status")), page, size)
	if response.ErrorFrom(c, err) {
		return
	}
	if items == nil {
		items = []service.LocalCaptchaRecord{}
	}
	response.Paginated(c, items, total, page, size)
}

type localCaptchaDecision struct {
	Approve *bool  `json:"approve"`
	Reason  string `json:"reason"`
}

func (h *AuthHandler) AdminDecideLocalCaptcha(c *gin.Context) {
	actor, ok := localCaptchaReviewer(c)
	if !ok {
		return
	}
	req := readLocalCaptchaJSON[localCaptchaDecision](c)
	if req == nil {
		return
	}
	if req.Approve == nil {
		response.BadRequest(c, "An explicit review decision is required")
		return
	}
	status, err := h.authService.DecideLocalCaptcha(c.Request.Context(), c.Param("id"), *req.Approve, actor, req.Reason)
	if response.ErrorFrom(c, err) {
		return
	}
	middleware.SetAuditExtra(c, map[string]any{"result": status})
	response.Success(c, gin.H{"status": status})
}
