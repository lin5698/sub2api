//go:build unit

package service

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const explicitCacheOK = `{"id":"resp_cache","object":"response","status":"completed","output":[],"usage":{"input_tokens":20,"output_tokens":2,"input_tokens_details":{"cached_tokens":3}}}`

func TestOpenAIResponsesExplicitCacheForward(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%t", stream), func(t *testing.T) {
			body := []byte(fmt.Sprintf(`{"model":"gpt-6.3-astra","stream":%t,"max_tokens":32,
    "input":[{"role":"user","content":[{"type":"input_text","text":"cache me","prompt_cache_breakpoint":{}},{"type":"input_text","text":"question"}]}],
    "prompt_cache_options":{"mode":"explicit","ttl":"30m"}}`, stream))
			resp := newOpenAIRejectedFieldTestResponse(http.StatusOK, explicitCacheOK)
			if stream {
				resp = newOpenAIRejectedFieldTestResponse(http.StatusOK, "data: {\"type\":\"response.completed\",\"response\":"+explicitCacheOK+"}\n\ndata: [DONE]\n\n")
				resp.Header.Set("Content-Type", "text/event-stream")
			}
			upstream := &httpUpstreamRecorder{resp: resp}
			c := newOpenAIRejectedFieldTestContext(body)
			SetOpenAIClientTransport(c, OpenAIClientTransportHTTP)
			result, err := newOpenAIRejectedFieldTestService(upstream).Forward(context.Background(), c, newOpenAIRejectedFieldTestAccount(), body)
			require.NoError(t, err)
			require.NotNil(t, result)
			require.Len(t, upstream.bodies, 1)
			require.JSONEq(t, gjson.GetBytes(body, "prompt_cache_options").Raw, gjson.GetBytes(upstream.lastBody, "prompt_cache_options").Raw)
			require.JSONEq(t, gjson.GetBytes(body, "input").Raw, gjson.GetBytes(upstream.lastBody, "input").Raw)
			require.Equal(t, int64(32), gjson.GetBytes(upstream.lastBody, "max_output_tokens").Int())
			require.Equal(t, 20, result.Usage.InputTokens)
			require.Equal(t, 3, result.Usage.CacheReadInputTokens)
			require.Equal(t, 17, result.Usage.billingUsageTokens().InputTokens)
		})
	}
}

func TestOpenAIResponsesExplicitCacheUpstreamRejection(t *testing.T) {
	for _, tc := range []struct {
		name, fields, param string
		passthrough         bool
	}{
		{"top level", `"prompt_cache_breakpoint":true,"input":"hello"`, "prompt_cache_breakpoint", false},
		{"message", `"input":[{"role":"user","content":"hello","prompt_cache_breakpoint":{}}]`, "input[0].prompt_cache_breakpoint", false},
		{"passthrough", `"input":[{"role":"user","content":"hello","prompt_cache_breakpoint":{}}]`, "input[0].prompt_cache_breakpoint", true},
		{"passthrough options", `"input":"hello"`, "prompt_cache_options", true},
		{"passthrough audio", `"input":[{"role":"user","content":[{"type":"input_audio","audio_url":"data:audio/wav;base64,UklGRg==","prompt_cache_breakpoint":{}}]}]`, "input[0].content[0].prompt_cache_breakpoint", true},
		{"audio content", `"input":[{"role":"user","content":[{"type":"input_audio","audio_url":"data:audio/wav;base64,UklGRg==","prompt_cache_breakpoint":{}}]}]`, "input[0].content[0].prompt_cache_breakpoint", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(`{"model":"gpt-6.3-astra","prompt_cache_options":{"mode":"explicit"},` + tc.fields + `}`)
			rejection := fmt.Sprintf(`{"error":{"type":"invalid_request_error","code":"invalid_parameter","message":"%s is not supported on this model","param":"%s"}}`, tc.param, tc.param)
			upstream := &httpUpstreamRecorder{responses: []*http.Response{
				newOpenAIRejectedFieldTestResponse(http.StatusBadRequest, rejection),
				newOpenAIRejectedFieldTestResponse(http.StatusOK, explicitCacheOK),
			}}
			svc := newOpenAIRejectedFieldTestService(upstream)
			ctx, prepared, _, err := svc.PrepareOpenAIMedia(context.Background(), &APIKey{}, body, "")
			require.NoError(t, err)
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/responses", bytes.NewReader(body))
			c.Request.Header.Set("User-Agent", "curl/8.0")
			SetOpenAIClientTransport(c, OpenAIClientTransportHTTP)
			account := mediaTestAccount()
			account.Extra["openai_passthrough"] = tc.passthrough
			result, err := svc.Forward(ctx, c, account, prepared)
			require.Len(t, upstream.bodies, 1)
			require.Error(t, err)
			require.Nil(t, result)
			require.Equal(t, http.StatusBadRequest, recorder.Code)
			require.JSONEq(t, rejection, recorder.Body.String())
			require.Equal(t, "explicit", gjson.GetBytes(upstream.lastBody, "prompt_cache_options.mode").String())
			require.JSONEq(t, gjson.GetBytes(body, "input").Raw, gjson.GetBytes(upstream.lastBody, "input").Raw)
			require.Equal(t, gjson.GetBytes(body, "prompt_cache_breakpoint").Raw, gjson.GetBytes(upstream.lastBody, "prompt_cache_breakpoint").Raw)
		})
	}
}

func TestOpenAIResponsesExplicitCacheCompatibility(t *testing.T) {
	for _, tc := range []struct {
		name, options, param string
		explicit             bool
	}{
		{"legacy hint", `{"enabled":true}`, "prompt_cache_breakpoint", false},
		{"automatic mode", `{"mode":"auto"}`, "prompt_cache_breakpoint", false},
		{"unrelated field", `{"mode":"explicit"}`, "max_output_tokens", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(`{"model":"gpt-6.3-astra","input":"hello","max_output_tokens":16,"prompt_cache_breakpoint":true,"prompt_cache_options":` + tc.options + `}`)
			rejection := `{"error":{"code":"invalid_parameter","param":"prompt_cache_breakpoint","message":"prompt_cache_breakpoint is not supported on this model"}}`
			if tc.explicit {
				rejection = `{"error":{"code":"unsupported_parameter","param":"max_output_tokens","message":"Unsupported parameter: max_output_tokens"}}`
			}
			upstream := &httpUpstreamRecorder{responses: []*http.Response{newOpenAIRejectedFieldTestResponse(http.StatusBadRequest, rejection), newOpenAIRejectedFieldTestResponse(http.StatusOK, explicitCacheOK)}}
			result, err := newOpenAIRejectedFieldTestService(upstream).Forward(context.Background(), newOpenAIRejectedFieldTestContext(body), newOpenAIRejectedFieldTestAccount(), body)
			require.NoError(t, err)
			require.NotNil(t, result)
			require.Len(t, upstream.bodies, 2)
			require.True(t, gjson.GetBytes(upstream.bodies[0], tc.param).Exists())
			require.False(t, gjson.GetBytes(upstream.bodies[1], tc.param).Exists())
			for _, sent := range upstream.bodies {
				require.Equal(t, tc.explicit, gjson.GetBytes(sent, "prompt_cache_options").Exists())
				if tc.explicit {
					require.True(t, gjson.GetBytes(sent, "prompt_cache_breakpoint").Bool())
				}
			}
		})
	}
}

func TestOpenAIResponsesExplicitCacheScope(t *testing.T) {
	cn := newOpenAIRejectedFieldTestAccount()
	cn.Platform = PlatformDeepseek
	cn.Credentials["api_protocol"] = APIProtocolResponses
	require.True(t, cn.UsesNativeCNResponses())
	for _, tc := range []struct {
		name, path string
		account    *Account
	}{
		{"other platform", "/v1/responses", cn},
		{"OAuth", "/v1/responses", newOpenAIOAuthNamespaceTestAccount()},
		{"compact", "/v1/responses/compact", newOpenAIRejectedFieldTestAccount()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(`{"model":"gpt-5.5","input":[{"role":"user","content":"hello"}],"prompt_cache_options":{"mode":"explicit"}}`)
			upstream := &httpUpstreamRecorder{resp: newOpenAIRejectedFieldTestResponse(http.StatusOK, explicitCacheOK)}
			c := newOpenAIRejectedFieldTestContext(body)
			c.Request.URL.Path = tc.path
			_, err := newOpenAIRejectedFieldTestService(upstream).Forward(context.Background(), c, tc.account, body)
			require.NoError(t, err)
			require.Len(t, upstream.bodies, 1)
			require.False(t, gjson.GetBytes(upstream.lastBody, "prompt_cache_options").Exists())
		})
	}
}

func TestOpenAIResponsesExplicitCachePassthroughErrorPrivacy(t *testing.T) {
	for _, tc := range []struct {
		name, mode, param string
		structured        bool
	}{
		{"cache rejection", "explicit", "prompt_cache_options.mode", true},
		{"other parameter", "explicit", "input", false},
		{"unrelated nested parameter", "explicit", "metadata.prompt_cache_breakpoint", false},
		{"legacy", "auto", "prompt_cache_options.mode", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(fmt.Sprintf(`{"model":"gpt-6.3-astra","input":"hello","prompt_cache_options":{"mode":%q}}`, tc.mode))
			rejection := fmt.Sprintf(`{"error":{"code":"invalid_parameter","param":%q,"message":"prompt_cache_breakpoint rejected by media.example.test with fixture","internal":"private-debug"}}`, tc.param)
			resp := newOpenAIRejectedFieldTestResponse(http.StatusBadRequest, rejection)
			resp.Header.Set("Set-Cookie", "private-cookie")
			upstream := &httpUpstreamRecorder{resp: resp}
			recorder, c := newOpenAIPassthroughErrorTestContext()
			account := mediaTestAccount()
			account.Extra["openai_passthrough"] = true
			_, err := newOpenAIRejectedFieldTestService(upstream).Forward(context.Background(), c, account, body)
			require.Error(t, err)
			require.Len(t, upstream.bodies, 1)
			require.Equal(t, http.StatusBadRequest, recorder.Code)
			out := recorder.Body.String()
			require.NotContains(t, out, "media.example.test")
			require.NotContains(t, out, "fixture")
			require.NotContains(t, out, "private-debug")
			require.Empty(t, recorder.Header().Get("Set-Cookie"))
			if tc.structured {
				require.Equal(t, tc.param, gjson.Get(out, "error.param").String())
				require.Equal(t, "invalid_parameter", gjson.Get(out, "error.code").String())
				require.Contains(t, gjson.Get(out, "error.message").String(), "rejected")
			} else {
				require.JSONEq(t, `{"error":{"type":"upstream_error","message":"Upstream request failed"}}`, out)
			}
		})
	}
}
