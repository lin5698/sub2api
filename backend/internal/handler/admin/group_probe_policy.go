package admin

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/gin-gonic/gin"
)

// GetProbePolicy exposes the effective switches, never trusted key identities.
func (h *GroupHandler) GetProbePolicy(c *gin.Context) {
	if h.rejectUnsupportedSimpleModeOperation(c, "probe_policy") {
		return
	}
	guard := h.cfg.Gateway.ProbeGuard
	response.Success(c, gin.H{"enabled": guard.Enabled, "observe_new_rules": guard.ObserveNewRules})
}
