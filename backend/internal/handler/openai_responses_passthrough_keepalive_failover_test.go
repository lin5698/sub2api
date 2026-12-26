//go:build unit

package handler

// /v1/responses 透传账号的下游心跳换号回归。
//
// 透传流式路径（handleStreamingResponsePassthrough）在每次尝试进入流式循环时
// 都会新建一个 SSE 心跳器。第一次尝试真实写出心跳后遇到可换号的 event: error，
// 第二个账号立即以同样的错误失败，第三个账号成功：前一次尝试写出的心跳字节
// 不能被当成语义输出，否则第二次尝试会放弃换号，把错误直接写给客户端。

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const openAIPassthroughKeepaliveSuccessSSE = "event: response.created\n" +
	`data: {"type":"response.created","response":{"id":"resp_passthrough_ok","status":"in_progress","output":[]}}` + "\n\n" +
	"event: response.completed\n" +
	`data: {"type":"response.completed","response":{"id":"resp_passthrough_ok","object":"response","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}` + "\n\n"

const openAIPassthroughKeepaliveOverloadedSSE = "event: error\n" +
	`data: {"type":"error","error":{"type":"overloaded_error","message":"Overloaded","status":529}}` + "\n\n"

type openAIPassthroughKeepaliveUpstream struct {
	service.HTTPUpstream
	mu        sync.Mutex
	calls     []int64
	responses []*http.Response
}

func (u *openAIPassthroughKeepaliveUpstream) Do(_ *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.calls = append(u.calls, accountID)
	if len(u.responses) == 0 {
		return nil, io.ErrUnexpectedEOF
	}
	resp := u.responses[0]
	u.responses = u.responses[1:]
	return resp, nil
}

func (u *openAIPassthroughKeepaliveUpstream) callIDs() []int64 {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]int64(nil), u.calls...)
}

// openAIPassthroughKeepaliveWriter 在第一拍心跳写出时通知测试，测试据此
// 推进上游，不依赖 sleep 时序。
type openAIPassthroughKeepaliveWriter struct {
	gin.ResponseWriter
	once   sync.Once
	notify chan struct{}
}

func (w *openAIPassthroughKeepaliveWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	if bytes.Contains(p, []byte(": keepalive\n\n")) {
		w.once.Do(func() { close(w.notify) })
	}
	return n, err
}

// openAIPassthroughUsageRepo 记录落库的用量行，用于核对“写了几条、按什么计费”。
type openAIPassthroughUsageRepo struct {
	service.UsageLogRepository
	mu   sync.Mutex
	logs []service.UsageLog
}

func (r *openAIPassthroughUsageRepo) Create(_ context.Context, log *service.UsageLog) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.logs = append(r.logs, *log)
	return true, nil
}

func (r *openAIPassthroughUsageRepo) rows() []service.UsageLog {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]service.UsageLog(nil), r.logs...)
}

type openAIPassthroughKeepaliveOptions struct {
	usage         *openAIPassthroughUsageRepo
	mutateAccount func(*service.Account)
}

func newOpenAIPassthroughKeepaliveHandler(t *testing.T, upstream service.HTTPUpstream, options ...openAIPassthroughKeepaliveOptions) *OpenAIGatewayHandler {
	t.Helper()
	var opts openAIPassthroughKeepaliveOptions
	if len(options) > 0 {
		opts = options[0]
	}
	var usageRepo service.UsageLogRepository
	if opts.usage != nil {
		usageRepo = opts.usage
	}
	newAccount := func(id int64, priority int) service.Account {
		return service.Account{
			ID: id, Name: "passthrough-keepalive", Platform: service.PlatformOpenAI,
			Type: service.AccountTypeOAuth, Status: service.StatusActive, Schedulable: true,
			Concurrency: 1, Priority: priority,
			Credentials: map[string]any{"access_token": "test-token"},
			Extra:       map[string]any{"openai_passthrough": true},
		}
	}
	accounts := []service.Account{newAccount(1, 0), newAccount(2, 1), newAccount(3, 2)}
	if opts.mutateAccount != nil {
		for i := range accounts {
			opts.mutateAccount(&accounts[i])
		}
	}
	cfg := &config.Config{RunMode: config.RunModeSimple}
	cfg.Gateway.StreamKeepaliveInterval = 1
	scheduler := service.NewSchedulerSnapshotService(newResponsesRoutingSchedulerCache(accounts), nil, nil, nil, cfg)
	billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billing.Stop)
	gatewayService := service.NewOpenAIGatewayService(
		openAIImagesFailoverAccountRepo{accounts: accounts}, usageRepo, nil, nil, nil, nil, nil, cfg,
		scheduler, nil, service.NewBillingService(cfg, nil), nil, billing, upstream,
		&service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil,
	)
	h := NewOpenAIGatewayHandler(
		gatewayService,
		service.NewConcurrencyService(nil),
		billing,
		service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg),
		nil, nil, nil, nil, cfg,
	)
	h.maxAccountSwitches = 2
	return h
}

// requireOpenAIAccountOneScheduleReport 核对账号 1 收到的调度结果。只看统计条数分不清
// 成功与失败，因此让错误率成为唯一评分项再选一次号：失败会让出首位，成功则仍选账号 1。
func requireOpenAIAccountOneScheduleReport(t *testing.T, h *OpenAIGatewayHandler, wantFailure bool) {
	t.Helper()
	require.Equal(t, 1, h.gatewayService.SnapshotOpenAIAccountSchedulerMetrics().RuntimeStatsAccountCount, "必须恰好上报一个账号的调度结果")
	h.cfg.Gateway.OpenAIWS.LBTopK = 1
	h.cfg.Gateway.OpenAIWS.SchedulerScoreWeights = config.GatewayOpenAIWSSchedulerScoreWeights{ErrorRate: 1}
	groupID := int64(3135)
	selection, _, err := h.gatewayService.SelectAccountWithScheduler(context.Background(), &groupID, "", "", "gpt-5.1", nil, service.OpenAIUpstreamTransportHTTPSSE, false)
	require.NoError(t, err)
	require.NotNil(t, selection)
	require.NotNil(t, selection.Account)
	if selection.ReleaseFunc != nil {
		selection.ReleaseFunc()
	}
	if wantFailure {
		require.NotEqual(t, int64(1), selection.Account.ID, "账号 1 必须被记为调度失败，而不是成功")
	} else {
		require.Equal(t, int64(1), selection.Account.ID, "账号 1 不得被记为调度失败")
	}
}

func newOpenAIPassthroughKeepaliveContext(t *testing.T) (*gin.Context, *httptest.ResponseRecorder, *openAIPassthroughKeepaliveWriter) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	body := []byte(`{"model":"gpt-5.1","stream":true,"input":"hello"}`)
	c.Request = httptest.NewRequest(http.MethodPost, "/openai/v1/responses", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	groupID := int64(3135)
	c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{
		ID: 99, GroupID: &groupID,
		Group: &service.Group{
			ID: groupID, Platform: service.PlatformOpenAI, RateMultiplier: 1,
			ModelPricing: []service.ChannelModelPricing{wsFixtureTokenPricing([]string{"gpt-5.1"}, 1e-6, 2e-6)},
		},
		User: &service.User{ID: 100},
	})
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 100})
	writer := &openAIPassthroughKeepaliveWriter{ResponseWriter: c.Writer, notify: make(chan struct{})}
	c.Writer = writer
	return c, rec, writer
}

func TestOpenAIGatewayHandlerResponsesPassthroughKeepaliveFailoverAcrossAttempts(t *testing.T) {
	firstBody, firstWriter := io.Pipe()
	sseHeader := func() http.Header { return http.Header{"Content-Type": []string{"text/event-stream"}} }
	upstream := &openAIPassthroughKeepaliveUpstream{responses: []*http.Response{
		{StatusCode: http.StatusOK, Header: sseHeader(), Body: firstBody},
		{StatusCode: http.StatusOK, Header: sseHeader(), Body: io.NopCloser(strings.NewReader(openAIPassthroughKeepaliveOverloadedSSE))},
		{StatusCode: http.StatusOK, Header: sseHeader(), Body: io.NopCloser(strings.NewReader(openAIPassthroughKeepaliveSuccessSSE))},
	}}
	h := newOpenAIPassthroughKeepaliveHandler(t, upstream)
	c, rec, writer := newOpenAIPassthroughKeepaliveContext(t)

	done := make(chan struct{})
	go func() { h.Responses(c); close(done) }()
	select {
	case <-writer.notify:
	case <-done:
		t.Fatalf("handler 在第一拍心跳前返回: calls=%v body=%q", upstream.callIDs(), rec.Body.String())
	case <-time.After(15 * time.Second):
		t.Fatal("等待透传流第一拍心跳超时")
	}
	_, err := io.WriteString(firstWriter, openAIPassthroughKeepaliveOverloadedSSE)
	require.NoError(t, err)
	require.NoError(t, firstWriter.Close())
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("handler 未在后续尝试完成后返回")
	}

	body := rec.Body.String()
	require.Equal(t, []int64{1, 2, 3}, upstream.callIDs(), "前一次尝试的心跳字节不得阻止第二次尝试换号: body=%q", body)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, body, ": keepalive\n\n", "第一次尝试必须真实写出心跳")
	require.Equal(t, 1, strings.Count(body, "event: response.completed"), "成功流只允许一个 completed")
	require.NotContains(t, body, "response.failed", "可换号的首输出前错误不得写给客户端")
	require.NotContains(t, body, "Overloaded", "可换号的首输出前错误不得写给客户端")
}

const openAIPassthroughMeasuredPartialSSE = "event: response.in_progress\n" +
	`data: {"type":"response.in_progress","response":{"id":"resp_partial","status":"in_progress","usage":{"input_tokens":10,"output_tokens":1}}}` + "\n\n" +
	"event: response.output_text.delta\n" +
	`data: {"type":"response.output_text.delta","delta":"partial"}` + "\n\n"

// 透传流已带出 usage 后失败时 Forward 同时返回部分 result 与 error。客户端必须
// 恰好收到一个终止事件：上游没给就由网关补，上游已给就不得再追加。
func TestOpenAIGatewayHandlerResponsesPassthroughMeasuredPartialEmitsSingleTerminal(t *testing.T) {
	failed := "event: response.failed\n" +
		`data: {"type":"response.failed","response":{"id":"resp_partial","status":"failed","error":{"code":"server_error","message":"upstream exploded"},"usage":{"input_tokens":10,"output_tokens":1}}}` + "\n\n"
	bareError := "event: error\n" +
		`data: {"type":"error","error":{"code":"server_error","message":"upstream exploded"}}` + "\n\n"
	tests := []struct {
		name         string
		stream       string
		readErr      error
		wantMessage  string
		wantFallback bool
	}{
		{name: "truncated", stream: openAIPassthroughMeasuredPartialSSE, wantMessage: "Upstream request failed", wantFallback: true},
		{name: "read error", stream: openAIPassthroughMeasuredPartialSSE, readErr: io.ErrUnexpectedEOF, wantMessage: "Upstream request failed", wantFallback: true},
		{name: "upstream failed already sent", stream: openAIPassthroughMeasuredPartialSSE + failed, wantMessage: "upstream exploded"},
		{name: "upstream failed then read error", stream: openAIPassthroughMeasuredPartialSSE + failed, readErr: io.ErrUnexpectedEOF, wantMessage: "upstream exploded"},
		{name: "bare error already converted", stream: openAIPassthroughMeasuredPartialSSE + bareError, wantMessage: "upstream exploded"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			enableGrokMediaValidationTestScheduler(t)
			var body io.Reader = strings.NewReader(tt.stream)
			if tt.readErr != nil {
				body = io.MultiReader(body, iotest.ErrReader(tt.readErr))
			}
			upstream := &openAIPassthroughKeepaliveUpstream{responses: []*http.Response{{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(body),
			}}}
			usage := &openAIPassthroughUsageRepo{}
			h := newOpenAIPassthroughKeepaliveHandler(t, upstream, openAIPassthroughKeepaliveOptions{usage: usage})
			c, rec, _ := newOpenAIPassthroughKeepaliveContext(t)

			h.Responses(c)

			got := rec.Body.String()
			require.Equal(t, []int64{1}, upstream.callIDs(), "已有语义输出，不得重放")
			require.Equal(t, 1, strings.Count(got, `"delta":"partial"`))
			require.Equal(t, 1, strings.Count(got, "event: response.failed\n"), "必须恰好一个终止事件: %q", got)
			require.Equal(t, 1, strings.Count(got, `"type":"response.failed"`))
			require.NotContains(t, got, "event: error")
			require.True(t, strings.HasSuffix(got, "\n\n"))
			require.Contains(t, got, tt.wantMessage)
			if tt.wantFallback {
				require.Len(t, service.GetOpsStreamErrors(c), 1, "网关补发的失败必须在 ops 可见")
			} else {
				require.NotContains(t, got, "Upstream request failed")
				require.Empty(t, service.GetOpsStreamErrors(c))
			}
			requireOpenAIAccountOneScheduleReport(t, h, true)
			rows := usage.rows()
			require.Len(t, rows, 1, "已计量的部分用量必须恰好入账一次")
			require.Equal(t, 10, rows[0].InputTokens)
			require.Equal(t, 1, rows[0].OutputTokens)
		})
	}
}

type openAIPassthroughDisconnectWriter struct {
	gin.ResponseWriter
	disconnected bool
	onDisconnect func()
}

func (w *openAIPassthroughDisconnectWriter) Write(p []byte) (int, error) {
	if w.disconnected {
		return 0, io.ErrClosedPipe
	}
	n, err := w.ResponseWriter.Write(p)
	if bytes.Contains(p, []byte(`"delta":"partial"`)) {
		w.disconnected = true
		if w.onDisconnect != nil {
			w.onDisconnect()
		}
	}
	return n, err
}

// 客户端断开后上游再失败不是账号的错：写失败可能早于请求 ctx 取消被观察到，
// 两种次序都不得上报调度失败，也不得再写任何内容。
func TestOpenAIGatewayHandlerResponsesPassthroughClientDisconnectIsNotScheduleFailure(t *testing.T) {
	failed := "event: response.failed\n" +
		`data: {"type":"response.failed","response":{"id":"resp_partial","status":"failed","error":{"code":"server_error","message":"upstream exploded"},"usage":{"input_tokens":10,"output_tokens":1}}}` + "\n\n"
	for _, stream := range []struct {
		name, body string
		readErr    error
	}{
		{name: "read error", body: openAIPassthroughMeasuredPartialSSE, readErr: io.ErrUnexpectedEOF},
		{name: "failed", body: openAIPassthroughMeasuredPartialSSE + failed},
	} {
		for _, cancelRequest := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/ctx_canceled=%t", stream.name, cancelRequest), func(t *testing.T) {
				enableGrokMediaValidationTestScheduler(t)
				var body io.Reader = strings.NewReader(stream.body)
				if stream.readErr != nil {
					body = io.MultiReader(body, iotest.ErrReader(stream.readErr))
				}
				upstream := &openAIPassthroughKeepaliveUpstream{responses: []*http.Response{{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
					Body:       io.NopCloser(body),
				}}}
				usage := &openAIPassthroughUsageRepo{}
				h := newOpenAIPassthroughKeepaliveHandler(t, upstream, openAIPassthroughKeepaliveOptions{usage: usage})
				c, rec, _ := newOpenAIPassthroughKeepaliveContext(t)
				ctx, cancel := context.WithCancel(c.Request.Context())
				defer cancel()
				c.Request = c.Request.WithContext(ctx)
				writer := &openAIPassthroughDisconnectWriter{ResponseWriter: c.Writer}
				if cancelRequest {
					writer.onDisconnect = cancel
				}
				c.Writer = writer

				h.Responses(c)

				require.True(t, writer.disconnected)
				require.Equal(t, []int64{1}, upstream.callIDs())
				require.NotContains(t, rec.Body.String(), "response.failed")
				require.Empty(t, service.GetOpsStreamErrors(c))
				require.Zero(t, h.gatewayService.SnapshotOpenAIAccountSchedulerMetrics().RuntimeStatsAccountCount,
					"客户端断开不得计为账号调度失败")
				require.Len(t, usage.rows(), 1, "断开前后已计量的用量必须恰好入账一次")
			})
		}
	}
}

func TestOpenAIGatewayHandlerResponsesDeterministicInputErrorDoesNotSwitchAccounts(t *testing.T) {
	const message = "The request could not be processed. Please review your input and try again."
	for _, tt := range []struct{ name, event string }{
		{"response.failed", "event: response.failed\n" +
			`data: {"type":"response.failed","response":{"id":"resp_input","status":"failed","error":{"code":"invalid_base64_image","message":"` + message + `"}}}` + "\n\n"},
		{"flat error", "event: error\n" +
			`data: {"type":"error","code":"invalid_base64_image","message":"` + message + `","param":null}` + "\n\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			enableGrokMediaValidationTestScheduler(t)
			response := func(body string) *http.Response {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
					Body:       io.NopCloser(strings.NewReader(body)),
				}
			}
			upstream := &openAIPassthroughKeepaliveUpstream{responses: []*http.Response{
				response(tt.event), response(tt.event), response(tt.event),
			}}
			usage := &openAIPassthroughUsageRepo{}
			h := newOpenAIPassthroughKeepaliveHandler(t, upstream, openAIPassthroughKeepaliveOptions{usage: usage})
			c, rec, _ := newOpenAIPassthroughKeepaliveContext(t)

			h.Responses(c)

			body := rec.Body.String()
			require.Empty(t, usage.rows(), "首输出前被拒的输入不得写用量行")
			requireOpenAIAccountOneScheduleReport(t, h, true)
			require.Equal(t, []int64{1}, upstream.callIDs(), "同一份非法输入不得重放到其他账号")
			require.Equal(t, http.StatusOK, rec.Code)
			require.Equal(t, 1, strings.Count(body, "event: response.failed\n"))
			require.Contains(t, body, `"code":"invalid_base64_image"`)
			require.Contains(t, body, `"message":"`+message+`"`)
			require.NotContains(t, body, "Upstream service temporarily unavailable")
		})
	}
}

// 错误被后到的 completed 推翻时，该账号必须记为成功，用量按 completed 入账一次。
func TestOpenAIGatewayHandlerResponsesPassthroughOverruledErrorReportsSuccess(t *testing.T) {
	enableGrokMediaValidationTestScheduler(t)
	stream := openAIPassthroughMeasuredPartialSSE +
		"event: error\n" + `data: {"type":"error","error":{"code":"transient","message":"retrying"}}` + "\n\n" +
		"event: response.output_text.delta\n" + `data: {"type":"response.output_text.delta","delta":"LATE"}` + "\n\n" +
		"event: response.completed\n" + `data: {"type":"response.completed","response":{"id":"resp_partial","status":"completed","output":[],"usage":{"input_tokens":7,"output_tokens":3}}}` + "\n\n"
	upstream := &openAIPassthroughKeepaliveUpstream{responses: []*http.Response{openAIInputRejectionResponse(stream, nil)}}
	usage := &openAIPassthroughUsageRepo{}
	h := newOpenAIPassthroughKeepaliveHandler(t, upstream, openAIPassthroughKeepaliveOptions{usage: usage})
	c, rec, _ := newOpenAIPassthroughKeepaliveContext(t)

	h.Responses(c)

	require.Contains(t, rec.Body.String(), `"delta":"LATE"`)
	require.NotContains(t, rec.Body.String(), "response.failed")
	requireOpenAIAccountOneScheduleReport(t, h, false)
	rows := usage.rows()
	require.Len(t, rows, 1)
	require.Equal(t, 7, rows[0].InputTokens)
	require.Equal(t, 3, rows[0].OutputTokens)
}
