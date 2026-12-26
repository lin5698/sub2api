//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/json"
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

func codexInputMessage(role string, texts ...string) map[string]any {
	parts := make([]any, 0, len(texts))
	for _, text := range texts {
		parts = append(parts, map[string]any{"type": "input_text", "text": text})
	}
	return map[string]any{"type": "message", "role": role, "content": parts}
}

func codexRequestBody(t *testing.T, model string, extra map[string]any, input ...any) string {
	t.Helper()
	req := map[string]any{"model": model, "stream": true, "input": input}
	for key, value := range extra {
		req[key] = value
	}
	body, err := json.Marshal(req)
	require.NoError(t, err)
	return string(body)
}

// countPromptCopies 统计上游请求体所有字符串值里 prompt 出现的次数。
func countPromptCopies(t *testing.T, body []byte, prompt string) int {
	t.Helper()
	var decoded any
	require.NoError(t, json.Unmarshal(body, &decoded))
	var walk func(any) int
	walk = func(value any) int {
		total := 0
		switch v := value.(type) {
		case string:
			total = strings.Count(v, prompt)
		case []any:
			for _, item := range v {
				total += walk(item)
			}
		case map[string]any:
			for _, item := range v {
				total += walk(item)
			}
		}
		return total
	}
	return walk(decoded)
}

func requireSingleCodexPrompt(t *testing.T, body []byte, prompt string) {
	t.Helper()
	require.Equal(t, 1, countPromptCopies(t, body, prompt))
	instructions := gjson.GetBytes(body, "instructions")
	require.True(t, instructions.Exists())
	require.Equal(t, `""`, instructions.Raw)
}

func TestOpenAIOAuthResponses_InputPromptNotDuplicated(t *testing.T) {
	for _, tt := range []struct {
		name, model string
		passthrough bool
	}{
		{"transform gpt-6.3-astra", "gpt-6.3-astra", false},
		{"transform gpt-5.6", "gpt-5.6", false},
		{"transform gpt-6.1-sol", "gpt-6.1-sol", false},
		{"transform gpt-6-luna", "gpt-6-luna", false},
		{"transform codex", "gpt-5.3-codex", false},
		{"passthrough codex", "gpt-5.3-codex", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			prompt := defaultCodexSynthInstructions(tt.model)
			upstream := instructionsEchoUpstream(`""`)
			_, rec, err := instructionsEchoForward(t, instructionsEchoOAuthAccount(tt.passthrough), upstream,
				codexRequestBody(t, tt.model, nil,
					codexInputMessage("developer", "<permissions>", "\n"+prompt+"\n\nextra rules"),
					codexInputMessage("user", "Hi")))
			require.NoError(t, err)
			requireSingleCodexPrompt(t, upstream.lastBody, prompt)
			require.Equal(t, "developer", gjson.GetBytes(upstream.lastBody, "input.0.role").String())
			// 客户端没有发送 instructions，回显仍还原为 null。
			require.Equal(t, gjson.Null, sseResponseInstructions(t, rec.Body.String(), "response.completed").Type)
		})
	}
}

func TestOpenAIOAuthCompact_InputPromptNotDuplicated(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, passthrough := range []bool{false, true} {
		const model = "gpt-5.3-codex"
		prompt := defaultCodexSynthInstructions(model)
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses/compact", bytes.NewReader(nil))
		upstream := &httpUpstreamRecorder{resp: &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"id":"r","object":"response","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":1,"output_tokens":1}}`)),
		}}
		svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
		_, err := svc.Forward(context.Background(), c, instructionsEchoOAuthAccount(passthrough), []byte(
			codexRequestBody(t, model, map[string]any{"stream": false}, codexInputMessage("developer", prompt), codexInputMessage("user", "Hi"))))
		require.NoError(t, err)
		requireSingleCodexPrompt(t, upstream.lastBody, prompt)
	}
}

func TestOpenAIOAuthChatResponsesShape_InputPromptNotDuplicated(t *testing.T) {
	prompt := defaultCodexSynthInstructions("gpt-5.4")
	body := codexRequestBody(t, "gpt-5.4", nil, codexInputMessage("developer", prompt), codexInputMessage("user", "Hi"))
	requireSingleCodexPrompt(t, forwardOAuthChatCompletionsForUpstreamBody(t, []byte(body)), prompt)
}

func TestOpenAIOAuthWSv2_InputPromptNotDuplicated(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const model = "gpt-6.1-sol"
	prompt := defaultCodexSynthInstructions(model)
	captureConn := &openAIWSCaptureConn{events: [][]byte{
		[]byte(`{"type":"response.completed","response":{"id":"r","model":"gpt-6.1-sol","usage":{"input_tokens":1,"output_tokens":1}}}`),
	}}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/openai/v1/responses", nil)
	cfg := &config.Config{}
	cfg.Gateway.OpenAIWS.Enabled = true
	cfg.Gateway.OpenAIWS.OAuthEnabled = true
	cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
	cfg.Gateway.OpenAIWS.MaxConnsPerAccount = 1
	cfg.Gateway.OpenAIWS.MaxIdlePerAccount = 1
	svc := &OpenAIGatewayService{
		cfg:              cfg,
		httpUpstream:     &httpUpstreamRecorder{},
		cache:            &stubGatewayCache{},
		openaiWSResolver: NewOpenAIWSProtocolResolver(cfg),
		toolCorrector:    NewCodexToolCorrector(),
		openaiWSPool:     newOpenAIWSConnPool(cfg),
	}
	svc.openaiWSPool.setClientDialerForTest(&openAIWSCaptureDialer{conn: captureConn})
	account := instructionsEchoOAuthAccount(false)
	account.Extra = map[string]any{"responses_websockets_v2_enabled": true}
	_, err := svc.Forward(context.Background(), c, account, []byte(
		codexRequestBody(t, model, map[string]any{"stream": false}, codexInputMessage("developer", prompt), codexInputMessage("user", "Hi"))))
	require.NoError(t, err)
	requireSingleCodexPrompt(t, []byte(requestToJSONString(captureConn.lastWrite)), prompt)
}

func TestOpenAIOAuthResponses_DefaultPromptStillAddedWithoutExactInputCopy(t *testing.T) {
	const model = "gpt-5.3-codex"
	prompt := defaultCodexSynthInstructions(model)
	half := len(prompt) / 2
	for name, item := range map[string]any{
		"user role":       codexInputMessage("user", prompt),
		"assistant role":  codexInputMessage("assistant", prompt),
		"truncated":       codexInputMessage("developer", prompt[:len(prompt)-1]),
		"edited":          codexInputMessage("developer", strings.Replace(prompt, "Codex", "Codey", 1)),
		"split parts":     codexInputMessage("developer", prompt[:half], prompt[half:]),
		"not text":        map[string]any{"type": "message", "role": "developer", "content": []any{map[string]any{"type": "input_file", "text": prompt}}},
		"embedded prefix": codexInputMessage("developer", "literal: "+prompt),
		"embedded suffix": codexInputMessage("developer", prompt+" (example)"),
		"other field":     map[string]any{"type": "message", "role": "developer", "content": "short", "note": prompt},
	} {
		for _, passthrough := range []bool{false, true} {
			t.Run(name, func(t *testing.T) {
				upstream := instructionsEchoUpstream(`""`)
				_, _, err := instructionsEchoForward(t, instructionsEchoOAuthAccount(passthrough), upstream,
					codexRequestBody(t, model, nil, item, codexInputMessage("user", "Hi")))
				require.NoError(t, err)
				require.Equal(t, prompt, gjson.GetBytes(upstream.lastBody, "instructions").String())
			})
		}
	}
}

func TestOpenAIOAuthResponses_ClientInstructionsKeptWithInputPrompt(t *testing.T) {
	const model = "gpt-5.3-codex"
	for _, passthrough := range []bool{false, true} {
		upstream := instructionsEchoUpstream(`""`)
		_, _, err := instructionsEchoForward(t, instructionsEchoOAuthAccount(passthrough), upstream,
			codexRequestBody(t, model, map[string]any{"instructions": "client rule"},
				codexInputMessage("developer", defaultCodexSynthInstructions(model)), codexInputMessage("user", "Hi")))
		require.NoError(t, err)
		require.Equal(t, "client rule", gjson.GetBytes(upstream.lastBody, "instructions").String())
	}
}

// system 消息会被搬进 instructions，搬运后也只能剩一份。
func TestOpenAIOAuthResponses_SystemPromptPromotedOnce(t *testing.T) {
	const model = "gpt-6.1-sol"
	prompt := defaultCodexSynthInstructions(model)
	upstream := instructionsEchoUpstream(`""`)
	_, _, err := instructionsEchoForward(t, instructionsEchoOAuthAccount(false), upstream,
		codexRequestBody(t, model, nil, map[string]any{"role": "system", "content": prompt}, codexInputMessage("user", "Hi")))
	require.NoError(t, err)
	require.Equal(t, prompt, gjson.GetBytes(upstream.lastBody, "instructions").String())
	require.Equal(t, 1, countPromptCopies(t, upstream.lastBody, prompt))
}

func TestOpenAIOAuthResponses_AstraPassthroughDoesNotSynthesizeInstructions(t *testing.T) {
	const model = "gpt-6.3-astra"
	prompt := defaultCodexSynthInstructions(model)
	for _, text := range []string{prompt, "Other rules"} {
		upstream := instructionsEchoUpstream("null")
		_, _, err := instructionsEchoForward(t, instructionsEchoOAuthAccount(true), upstream,
			codexRequestBody(t, model, nil, codexInputMessage("developer", text), codexInputMessage("user", "Hi")))
		require.NoError(t, err)
		require.False(t, gjson.GetBytes(upstream.lastBody, "instructions").Exists())
		require.Equal(t, text, gjson.GetBytes(upstream.lastBody, "input.0.content.0.text").String())
	}
}

func TestOpenAIOAuthResponses_MappedAstraPromptNotDuplicated(t *testing.T) {
	const model = "gpt-6.3-astra"
	prompt := defaultCodexSynthInstructions(model)
	account := instructionsEchoOAuthAccount(false)
	account.Credentials["model_mapping"] = map[string]any{"astra-alias": model}
	upstream := instructionsEchoUpstream("\"\"")
	_, _, err := instructionsEchoForward(t, account, upstream, codexRequestBody(t, "astra-alias", nil,
		map[string]any{"role": "developer", "content": prompt}, codexInputMessage("user", "Hi")))
	require.NoError(t, err)
	require.Equal(t, model, gjson.GetBytes(upstream.lastBody, "model").String())
	requireSingleCodexPrompt(t, upstream.lastBody, prompt)
}
