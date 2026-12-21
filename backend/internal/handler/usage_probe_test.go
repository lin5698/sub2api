package handler

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestUsageProbePolicy(t *testing.T) {
	for _, blocked := range []bool{true, false} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
		key := &service.APIKey{Group: &service.Group{BlockProbes: blocked}}
		marked, stop := applyGatewayProbePolicy(c, nil, key, service.ContentModerationProtocolOpenAIChat, []byte(`{"model":"example","max_tokens":50,"messages":[{"role":"user","content":"Calculate and respond with ONLY the number, nothing else.\n\nQ: 3 + 5 = ?\nA: 8\n\nQ: 12 - 7 = ?\nA: 5\n\nQ: 4 + 2 = ?\nA:"}]}`), false)
		require.True(t, marked.IsProbe)
		require.False(t, key.IsProbe)
		require.Equal(t, blocked, stop)
		require.Equal(t, blocked, c.IsAborted())
		if blocked {
			require.Equal(t, 403, w.Code)
			require.Contains(t, w.Body.String(), "本站禁止测活探针")
			require.Contains(t, w.Body.String(), "probe_blocked")
		} else {
			require.False(t, c.Writer.Written())
		}
		_, stop = applyGatewayProbePolicy(c, nil, key, service.ContentModerationProtocolOpenAIChat, []byte(`{"messages":[{"role":"assistant","content":"ok"},{"role":"user","content":"你好"}]}`), false)
		require.False(t, stop)
	}
}

func TestBlockedProbeStopsBeforeForwarding(t *testing.T) {
	// No upstream or billing services are wired: a blocked request must never need them.
	h := &GatewayHandler{}
	for path, serve := range map[string]gin.HandlerFunc{"/v1/messages": h.Messages, "/v1/chat/completions": h.ChatCompletions} {
		t.Run(path, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest("POST", path, strings.NewReader(`{"model":"example","max_tokens":50,"messages":[{"role":"user","content":"Calculate and respond with ONLY the number, nothing else.\n\nQ: 3 + 5 = ?\nA: 8\n\nQ: 12 - 7 = ?\nA: 5\n\nQ: 4 + 2 = ?\nA:"}]}`))
			c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{Group: &service.Group{BlockProbes: true}})
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 1})
			serve(c)
			require.True(t, c.GetBool("is_probe"))
			require.Equal(t, 403, w.Code)
			if path == "/v1/messages" {
				require.JSONEq(t, `{"type":"error","error":{"type":"permission_error","code":"probe_blocked","message":"probe_blocked: 本站禁止测活探针"}}`, w.Body.String())
			} else {
				require.JSONEq(t, `{"error":{"type":"permission_error","code":"probe_blocked","message":"probe_blocked: 本站禁止测活探针"}}`, w.Body.String())
			}
		})
	}
}
