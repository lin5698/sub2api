package admin

import (
	"io"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *SettingHandler) GetGuardPolicy(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	p, err := h.settingService.GetGuardPolicy(c.Request.Context())
	if response.ErrorFrom(c, err) {
		return
	}
	response.Success(c, p)
}

// PUT replaces all settings. Omitting a limit must not accidentally clear a
// monetary hold; the caller must explicitly send null for an unlimited value.
func (h *SettingHandler) UpdateGuardPolicy(c *gin.Context) {
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 8192))
	if err != nil {
		response.BadRequest(c, "Invalid guard policy")
		return
	}
	p, err := service.ParseGuardPolicy(body)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if err := h.settingService.SetGuardPolicy(c.Request.Context(), p); response.ErrorFrom(c, err) {
		return
	}
	response.Success(c, p)
}
