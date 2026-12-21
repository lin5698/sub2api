package handler

import (
	"net/http"
	"slices"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const (
	probeBlockedCode    = "probe_blocked"
	probeBlockedMessage = "probe_blocked: 本站禁止测活探针"
	probeMarkerHeader   = "X-Sub2API-Probe"
)

// Classify once at admission. A WebSocket has one admission per logical turn,
// even when that turn is replayed on a different upstream connection.
func decideGatewayProbe(c *gin.Context, cfg *config.Config, key *service.APIKey, protocol string, body []byte, stream bool, turn int) (matched, blocked bool) {
	var guard config.ProbeGuardConfig
	if cfg != nil {
		guard = cfg.Gateway.ProbeGuard
	}
	// A marker must not downgrade an existing block during observation.
	rule := service.ClassifyGatewayProbe(cfg, protocol, body)
	groupOnly := rule == "account_health" || (rule == "channel_challenge" && !guard.ChannelChallenge)
	if turn <= 1 {
		markers := c.Request.Header.Values(probeMarkerHeader)
		c.Request.Header.Del(probeMarkerHeader)
		if (rule == "" || groupOnly) && len(markers) == 1 && markers[0] == "1" && slices.Contains(guard.TrustedAPIKeyIDs, key.ID) {
			rule = "trusted_marker"
			groupOnly = false
		}
	}
	if rule == "" {
		return false, false
	}

	action, source := key.Group.ProbePolicyMode(), "group"
	if action == service.ProbePolicyInherit {
		source = "global"
		switch {
		case !guard.Enabled || groupOnly:
			action = service.ProbePolicyMark
		// The previous global guard only covered HTTP. WebSocket matches are new.
		case guard.ObserveNewRules && (turn > 0 || !service.IsLegacyGlobalProbeRule(rule)):
			action, source = service.ProbePolicyMark, "observe"
		default:
			action = service.ProbePolicyBlock
		}
	}
	if turn > 0 {
		protocol = "openai_responses_ws"
	}
	raw, _ := c.Get(opsProbeServiceKey)
	if ops, ok := raw.(*service.OpsService); ok && ops.IsMonitoringEnabled(c.Request.Context()) {
		requestID, _ := c.Request.Context().Value(ctxkey.ClientRequestID).(string)
		event := &service.OpsProbeEvent{
			CreatedAt: time.Now(), RequestID: requestID, Turn: turn,
			GroupID: derefGroupID(key.GroupID), Protocol: protocol, Stream: stream,
			Rule: rule, Action: action, Source: source,
		}
		enqueueOpsJob(opsErrorLogJob{ops: ops, probe: event, queuedBytes: int64(256 + len(requestID) + len(protocol) + len(rule))})
	}
	blocked = action == service.ProbePolicyBlock
	if blocked {
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalPolicyDenied)
		service.SetOpsLocalErrorType(c, "permission_error", probeBlockedCode)
	}
	return true, blocked
}

func applyGatewayProbePolicy(c *gin.Context, cfg *config.Config, key *service.APIKey, protocol string, body []byte, stream bool) (*service.APIKey, bool) {
	matched, blocked := decideGatewayProbe(c, cfg, key, protocol, body, stream, 0)
	if !matched {
		return key, false
	}
	c.Set("is_probe", true)
	marked := *key
	marked.IsProbe = true
	if blocked {
		c.Abort()
		if protocol == service.ContentModerationProtocolGemini {
			googleErrorWithType(c, http.StatusForbidden, "permission_error", probeBlockedCode, probeBlockedMessage)
		} else {
			payload := gin.H{"error": gin.H{"type": "permission_error", "code": probeBlockedCode, "message": probeBlockedMessage}}
			if protocol == service.ContentModerationProtocolAnthropicMessages {
				payload["type"] = "error"
			}
			c.JSON(http.StatusForbidden, payload)
		}
	}
	return &marked, blocked
}
