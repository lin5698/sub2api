//go:build unit

package service

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestProxyResponsesWebSocketFromClientNativePartialUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name     string
		usage    string
		failover bool
	}{
		{name: "measured", usage: `,"usage":{"input_tokens":5,"output_tokens":1}`},
		{name: "unmetered"},
		{name: "rate_limit_before_output", failover: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := newOpenAIWSExecutionScopeTestConfig()
			capture := &openAIWSCaptureConn{events: [][]byte{
				[]byte(`{"type":"response.in_progress","response":{"id":"resp_partial","model":"gpt-5.1"` + tc.usage + `}}`),
				[]byte(`{"type":"response.output_text.delta","response_id":"resp_partial","delta":"hi"}`),
			}}
			if tc.failover {
				capture.events = [][]byte{
					[]byte(`{"type":"error","error":{"type":"rate_limit_error","message":"rate limit exceeded"},"usage":{"input_tokens":5,"output_tokens":1}}`),
				}
			}
			pool := newOpenAIWSConnPool(cfg)
			pool.setClientDialerForTest(&openAIWSCaptureDialer{conn: capture})
			defer pool.Close()
			svc := &OpenAIGatewayService{
				cfg:              cfg,
				httpUpstream:     &httpUpstreamRecorder{},
				cache:            &stubGatewayCache{},
				openaiWSResolver: NewOpenAIWSProtocolResolver(cfg),
				toolCorrector:    NewCodexToolCorrector(),
				openaiWSPool:     pool,
			}
			account := &Account{
				ID:          454,
				Platform:    PlatformOpenAI,
				Type:        AccountTypeAPIKey,
				Status:      StatusActive,
				Schedulable: true,
				Concurrency: 1,
				Credentials: map[string]any{"api_key": "sk-test"},
				Extra:       map[string]any{"responses_websockets_v2_enabled": true},
			}
			var calls int
			var result *OpenAIForwardResult
			var hookErr error
			hooks := &OpenAIWSIngressHooks{AfterTurn: func(_ int, r *OpenAIForwardResult, err error) {
				calls++
				result, hookErr = r, err
			}}
			server, serverErr := startPassthroughLifecycleServerWithHooks(t, context.Background(), svc, account, func(*gin.Context) *OpenAIWSIngressHooks {
				return hooks
			})
			defer server.Close()
			client := dialOpenAIWSExecutionScopeClient(t, server.URL, "")
			defer func() { _ = client.CloseNow() }()
			writeOpenAIWSExecutionScopeRequest(t, client, `{"type":"response.create","model":"gpt-5.1","input":"test","stream":true}`)

			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if !tc.failover {
				for _, event := range []string{"response.in_progress", "response.output_text.delta"} {
					_, frame, err := client.Read(ctx)
					require.NoError(t, err)
					require.Equal(t, event, gjson.GetBytes(frame, "type").String())
				}
			}
			var relayErr error
			select {
			case relayErr = <-serverErr:
			case <-ctx.Done():
				t.Fatal("timed out waiting for the native WebSocket relay to finish")
			}
			require.Equal(t, 1, calls)
			if tc.failover {
				var failover *UpstreamFailoverError
				require.ErrorAs(t, relayErr, &failover)
				require.ErrorAs(t, hookErr, &failover)
				require.Nil(t, result)
				return
			}
			require.ErrorIs(t, relayErr, io.EOF)
			require.ErrorIs(t, hookErr, io.EOF)
			require.False(t, isOpenAIWSIngressTurnRetryable(hookErr))
			if tc.usage == "" {
				require.Nil(t, result)
				return
			}
			require.NotNil(t, result)
			require.Equal(t, "resp_partial", result.RequestID)
			require.Equal(t, "gpt-5.1", result.Model)
			require.True(t, result.OpenAIWSMode)
			require.Equal(t, 5, result.Usage.InputTokens)
			require.Equal(t, 1, result.Usage.OutputTokens)
			require.Empty(t, result.UpstreamTerminalEvent)
			require.False(t, result.wsReplayInputExists)
		})
	}
}
