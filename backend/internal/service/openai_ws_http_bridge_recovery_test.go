//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestProxyOpenAIWSHTTPBridgeTurnBareErrorRecovery(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const (
		created   = `{"type":"response.created","response":{"id":"resp_bridge","status":"in_progress"}}`
		bare      = `{"type":"error","error":{"code":"invalid_prompt","message":"bad prompt"},"usage":{"input_tokens":3}}`
		delta     = `{"type":"response.output_text.delta","delta":"hello"}`
		tool      = `{"type":"response.output_item.done","item":{"id":"fc_a","type":"function_call","call_id":"call_a","name":"weather","arguments":"{}"}}`
		completed = `{"type":"response.completed","response":{"id":"resp_bridge","status":"completed","output":[],"usage":{"input_tokens":8,"output_tokens":4}}}`
		failed    = `{"type":"response.failed","response":{"id":"resp_bridge","status":"failed","error":{"code":"invalid_prompt","message":"final rejection"},"usage":{"input_tokens":8,"output_tokens":4}}}`
	)
	for _, tc := range []struct {
		name     string
		turn     int
		terminal string
		overflow bool
	}{
		{"completed_after_staged_prelude", 1, completed, false},
		{"done_after_visible_prelude", 2, strings.Replace(completed, "response.completed", "response.done", 1), false},
		{"authoritative_failure", 1, failed, false},
		{"eof", 2, "", false},
		{"overflow_preserves_terminal_usage", 2, completed, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frames := []string{created, bare, delta, tool}
			if tc.overflow {
				large := strings.Replace(delta, "hello", strings.Repeat("a", openAIFirstOutputStageMaxBytes/2), 1)
				frames = append(frames, large, large)
			}
			if tc.terminal != "" {
				frames = append(frames, tc.terminal)
			}
			body := "data: " + strings.Join(frames, "\n\ndata: ") + "\n\n"
			svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: &httpUpstreamRecorder{resp: &http.Response{
				StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)),
			}}}
			account := &Account{ID: 113, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Concurrency: 1}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
			payload := []byte(`{"type":"response.create","model":"gpt-5","input":"hi"}`)
			chain := &openAIWSToolCallChain{}
			chain.startTurn(payload, false)
			var writes []gjson.Result
			result, err := svc.proxyOpenAIWSHTTPBridgeTurn(context.Background(), c, account, "sk-test", payload, len(payload), "gpt-5", "", "", "", "", tc.turn,
				&openAIWSToolCallReplayCollector{issued: chain}, func(message []byte) error {
					writes = append(writes, gjson.ParseBytes(message))
					return nil
				})
			if tc.terminal == "" || tc.overflow {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			require.NotNil(t, result)
			if tc.terminal == "" {
				require.Equal(t, 3, result.Usage.InputTokens)
			} else {
				require.Equal(t, 8, result.Usage.InputTokens)
				require.Equal(t, 4, result.Usage.OutputTokens)
			}
			var types []string
			for _, msg := range writes {
				types = append(types, msg.Get("type").String())
			}
			chain.finishTurn(result.UpstreamTerminalEvent, result.RequestID)
			if tc.terminal == failed || tc.terminal == "" || tc.overflow {
				require.Equal(t, []string{"response.created", "response.failed"}, types)
				require.Equal(t, "response.failed", result.UpstreamTerminalEvent)
				require.Empty(t, result.wsReplayInput)
				require.Empty(t, result.wsAccountFailoverReplayInput)
				require.Empty(t, chain.state.pending)
				if tc.terminal == failed {
					require.Equal(t, "final rejection", writes[1].Get("response.error.message").String())
				}
				return
			}
			terminalType := gjson.Get(tc.terminal, "type").String()
			require.Equal(t, []string{"response.created", "response.output_text.delta", "response.output_item.done", terminalType}, types)
			require.False(t, result.InputRejected)
			require.Equal(t, "hello", writes[1].Get("delta").String())
			require.Equal(t, "call_a", writes[2].Get("item.call_id").String())
			require.Contains(t, chain.state.pending, "call_a")
			require.Len(t, result.wsReplayInput, 1)
			require.Equal(t, "call_a", gjson.GetBytes(result.wsReplayInput[0], "call_id").String())
		})
	}
}

func TestProxyOpenAIWSHTTPBridgeTurnRecoveryWriteTimeout(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name  string
		usage string
	}{
		{"measured", `,"usage":{"input_tokens":8,"output_tokens":4}`},
		{"unmetered", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The terminal has already supplied its usage when the held delta is written.
			body := strings.Join([]string{
				`data: {"type":"response.created","response":{"id":"resp_timeout"}}`,
				`data: {"type":"error","error":{"code":"invalid_prompt","message":"bad prompt"}}`,
				`data: {"type":"response.output_text.delta","delta":"held"}`,
				`data: {"type":"response.completed","response":{"id":"resp_timeout","status":"completed"` + tc.usage + `}}`,
			}, "\n\n") + "\n\n"
			svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: &httpUpstreamRecorder{resp: &http.Response{
				StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)),
			}}}
			account := &Account{ID: 113, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Concurrency: 1}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
			payload := []byte(`{"type":"response.create","model":"gpt-5","input":"hi"}`)
			var attempted []string
			result, err := svc.proxyOpenAIWSHTTPBridgeTurn(context.Background(), c, account, "sk-test", payload, len(payload), "gpt-5", "", "", "", "", 1, nil, func(message []byte) error {
				typ := gjson.GetBytes(message, "type").String()
				attempted = append(attempted, typ)
				if typ == "response.output_text.delta" {
					return context.DeadlineExceeded
				}
				return nil
			})
			require.ErrorIs(t, err, context.DeadlineExceeded)
			require.False(t, isOpenAIWSIngressTurnRetryable(err))
			require.Equal(t, []string{"response.created", "response.output_text.delta"}, attempted)
			if tc.usage == "" {
				require.Nil(t, result)
				return
			}
			require.NotNil(t, result)
			require.Equal(t, "resp_timeout", result.RequestID)
			require.Equal(t, 8, result.Usage.InputTokens)
			require.Equal(t, 4, result.Usage.OutputTokens)
		})
	}
}
