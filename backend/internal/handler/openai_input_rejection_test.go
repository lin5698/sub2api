//go:build unit

package handler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"

	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func openAIInputRejectionResponse(body string, readErr error) *http.Response {
	var reader io.Reader = strings.NewReader(body)
	if readErr != nil {
		reader = io.MultiReader(reader, iotest.ErrReader(readErr))
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(reader),
	}
}

type openAIInputRejectionRun struct {
	calls []int64
	body  string
	rows  []service.UsageLog
}

func runOpenAIInputRejection(t *testing.T, endpoint string, stream, passthrough, perRequest bool, upstreamBody string, readErr error) openAIInputRejectionRun {
	t.Helper()
	return runOpenAIInputRejectionWith(t, endpoint, stream, passthrough, perRequest, []*http.Response{
		openAIInputRejectionResponse(upstreamBody, readErr),
		openAIInputRejectionResponse(upstreamBody, readErr),
		openAIInputRejectionResponse(upstreamBody, readErr),
	})
}

func runOpenAIInputRejectionWith(t *testing.T, endpoint string, stream, passthrough, perRequest bool, responses []*http.Response) openAIInputRejectionRun {
	t.Helper()
	enableGrokMediaValidationTestScheduler(t)
	upstream := &openAIPassthroughKeepaliveUpstream{responses: responses}
	usage := &openAIPassthroughUsageRepo{}
	h := newOpenAIPassthroughKeepaliveHandler(t, upstream, openAIPassthroughKeepaliveOptions{
		usage:         usage,
		mutateAccount: func(a *service.Account) { a.Extra = map[string]any{"openai_passthrough": passthrough} },
	})

	var path, body string
	var serve func(*gin.Context)
	switch endpoint {
	case "responses":
		path, serve = "/openai/v1/responses", h.Responses
		body = fmt.Sprintf(`{"model":"gpt-5.4","stream":%t,"input":"hello"}`, stream)
	case "chat":
		path, serve = "/v1/chat/completions", h.ChatCompletions
		body = fmt.Sprintf(`{"model":"gpt-5.4","stream":%t,"messages":[{"role":"user","content":"hi"}]}`, stream)
	case "messages":
		path, serve = "/v1/messages", h.Messages
		body = fmt.Sprintf(`{"model":"gpt-5.4","max_tokens":100,"stream":%t,"messages":[{"role":"user","content":"hi"}]}`, stream)
	default:
		t.Fatalf("unknown endpoint %q", endpoint)
	}
	// gpt-5.4 在 OAuth 模型归一后不变；换用会被改名的模型，Chat 的锁价校验会拒绝入账，
	// 使“没有用量行”的断言恒真。
	pricing := wsFixtureTokenPricing([]string{"gpt-5.4"}, 1e-6, 2e-6)
	if perRequest {
		price := 0.05
		pricing = service.ChannelModelPricing{
			Platform: service.PlatformOpenAI, Models: []string{"gpt-5.4"},
			BillingMode: service.BillingModePerRequest, PerRequestPrice: &price,
		}
	}
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, path, bytes.NewReader([]byte(body)))
	c.Request.Header.Set("Content-Type", "application/json")
	groupID := int64(3135)
	c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{
		ID: 99, GroupID: &groupID,
		Group: &service.Group{
			ID: groupID, Platform: service.PlatformOpenAI, RateMultiplier: 1, AllowMessagesDispatch: true,
			ModelPricing: []service.ChannelModelPricing{pricing},
		},
		User: &service.User{ID: 100},
	})
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 100})

	serve(c)
	return openAIInputRejectionRun{calls: upstream.callIDs(), body: rec.Body.String(), rows: usage.rows()}
}

// 首个输出前被确定性输入错误拒绝的请求不换号。流中已实测的用量仍应保留，
// 未计量的拒绝即使按次计费也不应写入用量行。
func TestOpenAIInputRejectionBeforeOutputKeepsFailoverBilling(t *testing.T) {
	const message = "please review your input and try again"
	const usageJSON = `,"usage":{"input_tokens":10,"output_tokens":0}`
	created := "event: response.created\n" +
		`data: {"type":"response.created","response":{"id":"r","status":"in_progress","output":[]}}` + "\n\n"
	shapes := []struct{ name, stream string }{
		{"failed", "event: response.failed\n" + `data: {"type":"response.failed","response":{"id":"r","status":"failed","error":{"code":"invalid_prompt","message":"` + message + `"}}}` + "\n\n"},
		{"failed with usage", "event: response.failed\n" + `data: {"type":"response.failed","response":{"id":"r","status":"failed","error":{"code":"invalid_prompt","message":"` + message + `"}` + usageJSON + `}}` + "\n\n"},
		{"flat error", "event: error\n" + `data: {"type":"error","code":"invalid_prompt","message":"` + message + `","param":null}` + "\n\n"},
		{"flat error with usage", "event: error\n" + `data: {"type":"error","code":"invalid_prompt","message":"` + message + `","param":null` + usageJSON + `}` + "\n\n"},
		{"nested error", "event: error\n" + `data: {"type":"error","error":{"code":"invalid_prompt","message":"` + message + `"}}` + "\n\n"},
		{"created then failed with usage", created + "event: response.failed\n" + `data: {"type":"response.failed","response":{"id":"r","status":"failed","error":{"code":"invalid_prompt","message":"` + message + `"}` + usageJSON + `}}` + "\n\n"},
	}
	for _, endpoint := range []string{"responses", "chat", "messages"} {
		for _, passthrough := range []bool{true, false} {
			if endpoint != "responses" && !passthrough {
				continue // Chat 与 Messages 不区分透传
			}
			for _, stream := range []bool{true, false} {
				for _, perRequest := range []bool{false, true} {
					for _, shape := range shapes {
						billed := stream && strings.Contains(shape.stream, usageJSON)
						t.Run(fmt.Sprintf("%s/passthrough=%t/stream=%t/per_request=%t/%s", endpoint, passthrough, stream, perRequest, shape.name), func(t *testing.T) {
							run := runOpenAIInputRejection(t, endpoint, stream, passthrough, perRequest, shape.stream, nil)
							require.Len(t, run.calls, 1, "输入错误不得换号重放")
							require.Contains(t, run.body, message)
							if billed {
								require.Len(t, run.rows, 1)
								require.Positive(t, run.rows[0].TotalCost)
								return
							}
							require.Empty(t, run.rows, "不得写用量行或扣费")
						})
					}
				}
			}
		}
	}
}

// 对照组：其余失败的计费保持原样。
func TestOpenAIInputRejectionLeavesOtherFailuresBilled(t *testing.T) {
	rejected := func(code string) string {
		return "event: response.failed\n" + `data: {"type":"response.failed","response":{"id":"r","status":"failed","error":{"code":"` + code + `","message":"rejected by policy"},"usage":{"input_tokens":10,"output_tokens":1}}}` + "\n\n"
	}
	for _, tt := range []struct {
		name, endpoint, stream string
		wantRows               int
	}{
		{"responses input error after output", "responses", openAIPassthroughMeasuredPartialSSE + rejected("invalid_prompt"), 1},
		{"messages input error after output", "messages", openAIPassthroughMeasuredPartialSSE + rejected("invalid_prompt"), 1},
		{"chat input error after output", "chat", openAIPassthroughMeasuredPartialSSE + rejected("invalid_prompt"), 1},
		{"responses policy rejection before output", "responses", rejected("content_policy_violation"), 1},
		{"messages policy rejection before output", "messages", rejected("content_policy_violation"), 1},
		{"chat policy rejection before output", "chat", rejected("content_policy_violation"), 1},
		{"responses truncated", "responses", openAIPassthroughMeasuredPartialSSE, 1},
		{"messages truncated", "messages", openAIPassthroughMeasuredPartialSSE, 1},
	} {
		for _, perRequest := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/per_request=%t", tt.name, perRequest), func(t *testing.T) {
				run := runOpenAIInputRejection(t, tt.endpoint, true, true, perRequest, tt.stream, nil)
				require.Len(t, run.calls, 1)
				require.Len(t, run.rows, tt.wantRows)
				require.Positive(t, run.rows[0].TotalCost)
			})
		}
	}
}

type openAITestSSEFrame struct{ event, data string }

func TestOpenAIInputRejectionInterveningFrames(t *testing.T) {
	bare := "event: error\n" + `data: {"type":"error","code":"invalid_prompt","message":"retrying"}` + "\n\n"
	delta := "id: 7\nevent: response.output_text.delta\n" + `data: {"type":"response.output_text.delta","delta":"first"}` + "\n\n"
	second := `data: {"type":"response.output_text.delta","delta":"second"}` + "\n\n"
	for _, passthrough := range []bool{false, true} {
		for _, terminal := range []string{"response.completed", "response.done", "response.failed"} {
			t.Run(fmt.Sprintf("%s/passthrough=%t", terminal, passthrough), func(t *testing.T) {
				final := "event: " + terminal + "\n" + `data: {"type":"` + terminal + `","response":{"id":"r","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"firstsecond"}]}],"usage":{"input_tokens":7,"output_tokens":3}}}` + "\n\n"
				if terminal == "response.failed" {
					final = "event: response.failed\n" + `data: {"type":"response.failed","response":{"id":"r","status":"failed","error":{"code":"invalid_prompt","message":"failed"},"usage":{"input_tokens":7,"output_tokens":3}}}` + "\n\n"
				}
				run := runOpenAIInputRejection(t, "responses", true, passthrough, false, bare+delta+bare+second+final, nil)
				require.Len(t, run.calls, 1)
				frames := parseOpenAITestSSE(run.body)
				if terminal == "response.failed" {
					require.Len(t, frames, 1, run.body)
					require.NotContains(t, run.body, "id: 7")
				} else {
					require.Len(t, frames, 3, run.body)
					require.Contains(t, run.body, "id: 7\n")
					require.Equal(t, "response.output_text.delta", frames[0].event)
					require.Contains(t, frames[0].data, `"first"`)
					require.Contains(t, frames[1].data, `"second"`)
				}
				require.Equal(t, terminal, frames[len(frames)-1].event, run.body)
				require.NotContains(t, run.body, "retrying")
				require.Len(t, run.rows, 1)
				require.Equal(t, 7, run.rows[0].InputTokens)
				require.Equal(t, 3, run.rows[0].OutputTokens)
			})
		}
	}
}

// parseOpenAITestSSE 按 SSE 规范分帧：只有空行才派发事件，结尾未闭合的帧被丢弃。
func parseOpenAITestSSE(body string) []openAITestSSEFrame {
	var frames []openAITestSSEFrame
	var current openAITestSSEFrame
	var data []string
	lines := strings.Split(body, "\n")
	for _, line := range lines[:len(lines)-1] {
		switch {
		case line == "":
			if len(data) > 0 {
				current.data = strings.Join(data, "\n")
				frames = append(frames, current)
			}
			current, data = openAITestSSEFrame{}, nil
		case strings.HasPrefix(line, "event:"):
			current.event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
	}
	return frames
}

// 上游在行中或事件中断开时，残片必须先以空行结束，随后的 response.failed 才能独立解析。
func TestOpenAIResponsesTruncatedEventDoesNotSwallowFailedTerminal(t *testing.T) {
	deltaLine := "event: response.output_text.delta\n" + `data: {"type":"response.output_text.delta","delta":"x"}` + "\n"
	for _, tt := range []struct{ name, tail string }{
		{"inside data line", "event: response.output_text.delta\n" + `data: {"type":"response.output_text.delta","del`},
		{"inside event line", "event: response.output_te"},
		{"after data line", deltaLine},
		{"at event boundary", deltaLine + "\n"},
		{"upstream failed without blank line", "event: response.failed\n" + `data: {"type":"response.failed","response":{"id":"r","status":"failed","error":{"code":"server_error","message":"upstream exploded"}}}`},
		{"bare error without blank line", "event: error\n" + `data: {"type":"error","error":{"code":"server_error","message":"upstream exploded"}}`},
	} {
		for _, passthrough := range []bool{true, false} {
			for _, readErr := range []error{nil, io.ErrUnexpectedEOF} {
				t.Run(fmt.Sprintf("%s/passthrough=%t/read_error=%t", tt.name, passthrough, readErr != nil), func(t *testing.T) {
					run := runOpenAIInputRejection(t, "responses", true, passthrough, false, openAIPassthroughMeasuredPartialSSE+tt.tail, readErr)
					require.Len(t, run.calls, 1)
					frames := parseOpenAITestSSE(run.body)
					terminals := 0
					for _, frame := range frames {
						if frame.event == "response.failed" || frame.event == "error" {
							terminals++
						}
					}
					require.Equal(t, 1, terminals, "必须恰好一个独立的失败终态: %q", run.body)
					last := frames[len(frames)-1]
					var payload struct {
						Type string `json:"type"`
					}
					require.NoError(t, json.Unmarshal([]byte(last.data), &payload), "终态必须可解析: %q", run.body)
					require.Equal(t, last.event, payload.Type)
					require.NotContains(t, run.body, "\n\n\n", "已闭合的事件后不得再补空行")
				})
			}
		}
	}
}

// 降级到 raw Chat 的 Responses 流：客户端先断开、上游后读错误，不是账号的错。
func TestOpenAIResponsesRawChatFallbackClientDisconnectIsNotScheduleFailure(t *testing.T) {
	enableGrokMediaValidationTestScheduler(t)
	chunk := `data: {"id":"c","object":"chat.completion.chunk","model":"gpt-5.1","choices":[{"index":0,"delta":{"content":"partial"}}],"usage":{"prompt_tokens":10,"completion_tokens":1}}` + "\n\n"
	upstream := &openAIPassthroughKeepaliveUpstream{responses: []*http.Response{
		openAIInputRejectionResponse(chunk+chunk, io.ErrUnexpectedEOF),
	}}
	usage := &openAIPassthroughUsageRepo{}
	h := newOpenAIPassthroughKeepaliveHandler(t, upstream, openAIPassthroughKeepaliveOptions{
		usage: usage,
		mutateAccount: func(a *service.Account) {
			a.Type = service.AccountTypeAPIKey
			a.Credentials = map[string]any{"api_key": "test"}
			a.Extra = map[string]any{"openai_responses_mode": "force_chat_completions"}
		},
	})
	c, rec, _ := newOpenAIPassthroughKeepaliveContext(t)
	writer := &openAIPassthroughDisconnectWriter{ResponseWriter: c.Writer}
	c.Writer = writer

	h.Responses(c)

	require.True(t, writer.disconnected)
	require.NotContains(t, rec.Body.String(), "response.failed")
	require.Zero(t, h.gatewayService.SnapshotOpenAIAccountSchedulerMetrics().RuntimeStatsAccountCount, "客户端断开不得计为账号调度失败")
	require.Len(t, usage.rows(), 1)
}
