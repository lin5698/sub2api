//go:build unit

package handler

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

	"github.com/Wei-Shaw/sub2api/internal/config"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type passthroughUsageRepo struct {
	service.UsageLogRepository
	mu   sync.Mutex
	logs []service.UsageLog
}

func (r *passthroughUsageRepo) Create(_ context.Context, log *service.UsageLog) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.logs = append(r.logs, *log)
	return true, nil
}

type passthroughUsageUpstream struct {
	service.HTTPUpstream
	sentModel string
	compact   bool
}

func (u *passthroughUsageUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	u.sentModel = gjson.GetBytes(body, "model").String()
	response := `{"id":"r","object":"response","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]}],"usage":{"input_tokens":1000,"output_tokens":300}}`
	contentType, payload := "text/event-stream", "event: response.output_text.delta\n"+
		`data: {"type":"response.output_text.delta","delta":"hi"}`+"\n\n"+
		"event: response.completed\n"+`data: {"type":"response.completed","response":`+response+"}\n\n"
	if u.compact {
		contentType, payload = "application/json", response
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{contentType}}, Body: io.NopCloser(strings.NewReader(payload))}, nil
}

type passthroughUsageRun struct {
	status    int
	body      string
	sentModel string
	rows      []service.UsageLog
}

func runPassthroughUsage(t *testing.T, endpoint, model string, stream, passthrough bool, mapping map[string]any) passthroughUsageRun {
	t.Helper()
	enableGrokMediaValidationTestScheduler(t)
	credentials := map[string]any{"access_token": "test"}
	if mapping != nil {
		credentials["model_mapping"] = mapping
	}
	accounts := []service.Account{{
		ID: 1, Name: "passthrough-usage", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth,
		Status: service.StatusActive, Schedulable: true, Concurrency: 1,
		Credentials: credentials, Extra: map[string]any{"openai_passthrough": passthrough},
	}}
	cfg := &config.Config{RunMode: config.RunModeSimple}
	scheduler := service.NewSchedulerSnapshotService(newResponsesRoutingSchedulerCache(accounts), nil, nil, nil, cfg)
	billingCache := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingCache.Stop)
	usage := &passthroughUsageRepo{}
	upstream := &passthroughUsageUpstream{compact: endpoint == "compact"}
	h := NewOpenAIGatewayHandler(
		service.NewOpenAIGatewayService(
			openAIImagesFailoverAccountRepo{accounts: accounts}, usage, nil, nil, nil, nil, nil, cfg,
			scheduler, nil, service.NewBillingService(cfg, nil), nil, billingCache, upstream,
			&service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil,
		),
		service.NewConcurrencyService(nil), billingCache,
		service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg),
		nil, nil, nil, nil, cfg,
	)

	var path, body string
	var serve func(*gin.Context)
	switch endpoint {
	case "chat":
		path, serve = "/v1/chat/completions", h.ChatCompletions
		body = fmt.Sprintf(`{"model":%q,"stream":%t,"messages":[{"role":"user","content":"hi"}]}`, model, stream)
	case "messages":
		path, serve = "/v1/messages", h.Messages
		body = fmt.Sprintf(`{"model":%q,"max_tokens":100,"stream":%t,"messages":[{"role":"user","content":"hi"}]}`, model, stream)
	case "responses":
		path, serve = "/openai/v1/responses", h.Responses
		body = fmt.Sprintf(`{"model":%q,"stream":%t,"input":"hi"}`, model, stream)
	case "compact":
		path, serve = "/openai/v1/responses/compact", h.Responses
		body = fmt.Sprintf(`{"model":%q,"input":"hi"}`, model)
	default:
		t.Fatalf("unknown endpoint %q", endpoint)
	}
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, path, bytes.NewReader([]byte(body)))
	c.Request.Header.Set("Content-Type", "application/json")
	groupID := int64(3135)
	c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{
		ID: 99, GroupID: &groupID,
		Group: &service.Group{ID: groupID, Platform: service.PlatformOpenAI, RateMultiplier: 1, AllowMessagesDispatch: true,
			ModelPricing: []service.ChannelModelPricing{wsFixtureTokenPricing([]string{model}, 1e-6, 2e-6)}},
		User: &service.User{ID: 100},
	})
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 100})

	serve(c)

	usage.mu.Lock()
	defer usage.mu.Unlock()
	return passthroughUsageRun{status: rec.Code, body: rec.Body.String(), sentModel: upstream.sentModel, rows: usage.logs}
}

// openai_passthrough 只影响 Responses 的原样转发。Chat Completions 要转换协议，实际发出的
// 模型与关闭透传时相同，因此用量行数与费用也必须相同。
func TestOpenAIPassthroughUsageMatchesPassthroughOff(t *testing.T) {
	models := []string{
		"gpt-5", "gpt-5-mini", "gpt-5-nano", "gpt-5-codex", "gpt-5.1", "gpt-5.1-codex", "gpt-5.1-codex-max", "gpt-5.1-codex-mini",
		"gpt-5.2", "gpt-5.2-high", "gpt-5.2-codex", "gpt-5.3", "gpt-5.3-low", "gpt-5.3-codex-high",
		"gpt-5.4", "gpt-5.4-high", "gpt-5.4-chat-latest", "codex-mini-latest",
	}
	for _, endpoint := range []string{"chat", "messages", "responses", "compact"} {
		for _, stream := range []bool{true, false} {
			if endpoint == "compact" && stream {
				continue
			}
			for _, model := range models {
				t.Run(fmt.Sprintf("%s/stream=%t/%s", endpoint, stream, model), func(t *testing.T) {
					off := runPassthroughUsage(t, endpoint, model, stream, false, nil)
					on := runPassthroughUsage(t, endpoint, model, stream, true, nil)
					require.Equal(t, http.StatusOK, off.status, off.body)
					require.Equal(t, http.StatusOK, on.status, on.body)
					require.Len(t, off.rows, 1)
					require.Len(t, on.rows, 1)
					require.Positive(t, off.rows[0].TotalCost)
					require.InDelta(t, off.rows[0].TotalCost, on.rows[0].TotalCost, 1e-12)
					switch endpoint {
					case "chat", "messages":
						require.Equal(t, off.sentModel, on.sentModel)
					case "responses":
						require.Equal(t, model, on.sentModel, "Responses 透传须原样保留模型名")
					}
				})
			}
		}
	}
}

// 切到透传后账号里常残留旧的 model_mapping；Chat 仍会套用它，冻结模型必须同步。
func TestOpenAIPassthroughChatUsageWithLeftoverModelMapping(t *testing.T) {
	mapping := map[string]any{"gpt-5.1": "gpt-5.2"}
	for _, stream := range []bool{true, false} {
		off := runPassthroughUsage(t, "chat", "gpt-5.1", stream, false, mapping)
		on := runPassthroughUsage(t, "chat", "gpt-5.1", stream, true, mapping)
		require.Equal(t, "gpt-5.2", on.sentModel)
		require.Len(t, off.rows, 1)
		require.Len(t, on.rows, 1)
		require.InDelta(t, off.rows[0].TotalCost, on.rows[0].TotalCost, 1e-12)
	}
}
