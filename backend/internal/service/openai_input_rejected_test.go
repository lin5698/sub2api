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
	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestBuildOpenAIWSHTTPBridgeFailedEventKeepsFlatInputErrorCode(t *testing.T) {
	for _, tt := range []struct{ name, source, want string }{
		{"flat input error", `{"type":"error","code":"invalid_prompt","message":"bad","param":null}`, "invalid_prompt"},
		{"flat other error", `{"type":"error","code":"something_else","message":"bad","param":null}`, "upstream_error"},
		{"nested error", `{"type":"error","error":{"code":"something_else","message":"bad"}}`, "something_else"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			event := buildOpenAIWSHTTPBridgeFailedEvent("r", "m", 1, []byte(tt.source), "")
			require.Equal(t, tt.want, gjson.GetBytes(event, "response.error.code").String())
		})
	}
}

func TestOpenAICompatTerminalResponseKeepsErrorCode(t *testing.T) {
	for _, tt := range []struct{ name, payload string }{
		{"flat", `{"type":"error","code":"invalid_prompt","message":"bad"}`},
		{"nested", `{"type":"error","error":{"code":"invalid_prompt","message":"bad"}}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			event := &apicompat.ResponsesStreamEvent{Type: "error", Code: gjson.Get(tt.payload, "code").String()}
			response := openAICompatTerminalResponse(event, []byte(tt.payload))
			require.Equal(t, "invalid_prompt", response.Error.Code)
		})
	}
}

// WS HTTP 桥接的首轮在首个输出前被输入错误拒绝时，原先换号后不入账；
// 已有输出、后续轮次与其他错误码的计费口径不变。
func TestProxyOpenAIWSHTTPBridgeTurnMarksInputRejection(t *testing.T) {
	gin.SetMode(gin.TestMode)
	delta := `data: {"type":"response.output_text.delta","delta":"hi"}` + "\n\n"
	failed := func(code, message string) string {
		return `data: {"type":"response.failed","response":{"id":"r","status":"failed","error":{"code":"` + code + `","message":"` + message + `"},"usage":{"input_tokens":10,"output_tokens":0}}}` + "\n\n"
	}
	for _, tt := range []struct {
		name, body string
		turn       int
		want       bool
	}{
		{"first turn before output", failed("invalid_prompt", "bad input"), 1, true},
		{"first turn after output", delta + failed("invalid_prompt", "bad input"), 1, false},
		{"later turn", failed("invalid_prompt", "bad input"), 2, false},
		{"other code", failed("content_policy_violation", "bad input"), 1, false},
		{"input error that never failed over", failed("invalid_prompt", "not allowed"), 1, false},
		{"input code that never failed over", failed("image_content_policy_violation", "bad input"), 1, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(tt.body))}}
			svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
			account := &Account{ID: 113, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
			payload := []byte(`{"type":"response.create","model":"gpt-5","input":"hi"}`)

			result, err := svc.proxyOpenAIWSHTTPBridgeTurn(context.Background(), c, account, "sk-test", payload, len(payload), "gpt-5", "", "", "", "", tt.turn, nil, func([]byte) error { return nil })

			require.NoError(t, err)
			require.NotNil(t, result)
			require.Equal(t, 10, result.Usage.InputTokens)
			require.Equal(t, tt.want, result.InputRejected)
		})
	}
}
