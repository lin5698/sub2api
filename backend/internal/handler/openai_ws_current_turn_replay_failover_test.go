//go:build unit

package handler

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type wsReplayFailoverUpstream struct {
	mu     sync.Mutex
	calls  map[int64]int
	bodies map[int64][][]byte
}

func (u *wsReplayFailoverUpstream) Do(req *http.Request, proxyURL string, accountID int64, accountConcurrency int) (*http.Response, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	body, _ := io.ReadAll(req.Body)
	u.calls[accountID]++
	u.bodies[accountID] = append(u.bodies[accountID], body)
	n := u.calls[accountID]
	sse := func(id string) *http.Response {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			Body: io.NopCloser(strings.NewReader(
				"data: {\"type\":\"response.completed\",\"response\":{\"id\":\"" + id + "\",\"output\":[{\"id\":\"msg_" + id + "\",\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"ok-" + id + "\"}]}],\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}}\n\n",
			)),
		}
	}
	if accountID == 9921 {
		switch n {
		case 1:
			return sse("resp_f1_seed"), nil
		case 2:
			return sse("resp_f1_turn1"), nil
		default:
			return &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Header:     http.Header{"Content-Type": []string{"application/json"}, "Retry-After": []string{"600"}},
				Body:       io.NopCloser(strings.NewReader(`{"error":{"type":"usage_limit_reached","message":"The usage limit has been reached"}}`)),
			}, nil
		}
	}
	return sse("resp_f1_replayed"), nil
}

func (u *wsReplayFailoverUpstream) DoWithTLS(req *http.Request, proxyURL string, accountID int64, accountConcurrency int, profile *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxyURL, accountID, accountConcurrency)
}

func TestOpenAIResponsesWebSocket_CurrentTurnReplayAfterContinuationIsNotRejected(t *testing.T) {
	runOpenAIWSContinuationReplay(t, false)
}

func TestOpenAIResponsesWebSocket_CurrentTurnReplayRoutesHistoricalAudio(t *testing.T) {
	runOpenAIWSContinuationReplay(t, true)
}

func runOpenAIWSContinuationReplay(t *testing.T, historicalAudio bool) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	upstream := &wsReplayFailoverUpstream{calls: map[int64]int{}, bodies: map[int64][][]byte{}}

	groupID := int64(4291)
	accounts := []service.Account{
		{
			ID: 9921, Name: "f1-apikey", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
			Status: service.StatusActive, Schedulable: true, Concurrency: 2, Priority: 0,
			Credentials: map[string]any{"api_key": "sk-a", "base_url": "http://127.0.0.1:1"},
			Extra: map[string]any{
				"openai_apikey_responses_websockets_v2_enabled": true,
				"openai_apikey_responses_websockets_v2_mode":    service.OpenAIWSIngressModeHTTPBridge,
			},
		},
		{
			ID: 9922, Name: "f1-oauth", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth,
			Status: service.StatusActive, Schedulable: true, Concurrency: 2, Priority: 5,
			Credentials: map[string]any{"access_token": "tok", "chatgpt_account_id": "acct"},
			Extra: map[string]any{
				"openai_oauth_responses_websockets_v2_enabled": true,
				"openai_oauth_responses_websockets_v2_mode":    service.OpenAIWSIngressModeHTTPBridge,
			},
		},
	}

	var channelSvc *service.ChannelService
	if historicalAudio {
		// Only 9921 and 9923 support the mapped model's audio input. The
		// higher priority 9922 is available for text but cannot replay audio.
		accounts[0].Extra[service.OpenAIMediaCapabilitiesKey] = map[string]any{"mapped-audio": map[string]any{"audio": true}}
		replacement := accounts[0]
		replacement.ID, replacement.Priority = 9923, 10
		accounts = append(accounts, replacement)
		channelSvc = service.NewChannelService(&openAIWSUsageHandlerChannelRepoStub{
			channels: []service.Channel{{
				ID: 7701, Name: "ws-media-replay", Status: service.StatusActive, GroupIDs: []int64{groupID},
				ModelMapping: map[string]map[string]string{service.PlatformOpenAI: {"gpt-5.1": "mapped-audio"}},
				ModelPricing: []service.ChannelModelPricing{wsFixtureTokenPricing([]string{"mapped-audio"}, 1e-6, 2e-6)},
			}},
			groupPlatforms: map[int64]string{groupID: service.PlatformOpenAI},
		}, nil, nil, nil, nil)
	}

	cfg := &config.Config{}
	cfg.RunMode = config.RunModeSimple
	cfg.Default.RateMultiplier = 1
	cfg.Security.URLAllowlist.Enabled = false
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	cfg.Gateway.OpenAIWS.Enabled = true
	cfg.Gateway.OpenAIWS.OAuthEnabled = true
	cfg.Gateway.OpenAIWS.APIKeyEnabled = true
	cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
	cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
	cfg.Gateway.OpenAIWS.DialTimeoutSeconds = 3
	cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 3
	cfg.Gateway.OpenAIWS.WriteTimeoutSeconds = 3
	cfg.Gateway.MaxAccountSwitches = 2

	accountRepo := &openAIWSFailoverHandlerAccountRepoStub{accounts: accounts}
	rateLimitSvc := service.NewRateLimitService(accountRepo, nil, cfg, nil, nil)
	billingCacheSvc := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingCacheSvc.Stop)
	scheduler := service.NewSchedulerSnapshotService(newResponsesRoutingSchedulerCache(accounts), nil, nil, nil, cfg)
	billingSvc := service.NewBillingService(cfg, nil)
	gatewaySvc := service.NewOpenAIGatewayService(
		accountRepo, nil, nil, nil, nil, nil, nil, cfg, scheduler, nil,
		billingSvc, rateLimitSvc, billingCacheSvc,
		upstream, &service.DeferredService{},
		nil, nil, service.NewModelPricingResolver(channelSvc, billingSvc), channelSvc, nil, nil, nil,
	)
	cache := &concurrencyCacheMock{
		acquireUserSlotFn: func(ctx context.Context, userID int64, maxConcurrency int, requestID string) (bool, error) {
			return true, nil
		},
		acquireAccountSlotFn: func(ctx context.Context, accountID int64, maxConcurrency int, requestID string) (bool, error) {
			return true, nil
		},
	}
	h := &OpenAIGatewayHandler{
		gatewayService:      gatewaySvc,
		billingCacheService: billingCacheSvc,
		apiKeyService:       &service.APIKeyService{},
		concurrencyHelper:   NewConcurrencyHelper(service.NewConcurrencyService(cache), SSEPingFormatNone, time.Second),
		maxAccountSwitches:  2,
	}
	apiKey := &service.APIKey{
		ID: 1891, GroupID: &groupID,
		User: &service.User{ID: 1791, Status: service.StatusActive},
		Group: &service.Group{
			ID: groupID, Platform: service.PlatformOpenAI, Status: service.StatusActive,
			ModelPricing: []service.ChannelModelPricing{wsFixtureTokenPricing([]string{"gpt-5.1"}, 1e-6, 2e-6)},
		},
	}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyAPIKey), apiKey)
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: apiKey.User.ID, Concurrency: 1})
		c.Next()
	})
	router.GET("/openai/v1/responses", h.ResponsesWebSocket)
	srv := httptest.NewServer(router)
	defer srv.Close()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/openai/v1/responses"

	dial := func() *coderws.Conn {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		c, _, err := coderws.Dial(ctx, wsURL, nil)
		require.NoError(t, err)
		return c
	}
	write := func(c *coderws.Conn, s string) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		require.NoError(t, c.Write(ctx, coderws.MessageText, []byte(s)))
	}
	readUntilTerminal := func(c *coderws.Conn) ([]byte, error) {
		for {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			_, msg, err := c.Read(ctx)
			cancel()
			if err != nil {
				return nil, err
			}
			switch gjson.GetBytes(msg, "type").String() {
			case "response.completed", "error", "response.failed":
				return msg, nil
			}
		}
	}

	// Seed connection binds resp_f1_seed to the API-key account 9921.
	c1 := dial()
	write(c1, `{"type":"response.create","model":"gpt-5.1","input":[{"type":"message","role":"user","content":"seed"}]}`)
	msg, err := readUntilTerminal(c1)
	require.NoError(t, err)
	require.Equal(t, "resp_f1_seed", gjson.GetBytes(msg, "response.id").String(), string(msg))
	require.NoError(t, c1.Close(coderws.StatusNormalClosure, "done"))

	// Continuation connection: first frame continues resp_f1_seed (sticky hit 9921).
	c2 := dial()
	defer func() { _ = c2.CloseNow() }()
	continuation := `{"type":"response.create","model":"gpt-5.1","previous_response_id":"resp_f1_seed","input":[{"type":"message","role":"user","content":"turn1"}]}`
	if historicalAudio {
		continuation = strings.Replace(continuation, `"turn1"`, `[{"type":"input_audio","audio_url":"data:audio/wav;base64,UklGRg=="}]`, 1)
	}
	write(c2, continuation)
	msg, err = readUntilTerminal(c2)
	require.NoError(t, err)
	require.Equal(t, "resp_f1_turn1", gjson.GetBytes(msg, "response.id").String(), string(msg))

	// This turn has only text. Its replay includes the previous turn's input.
	write(c2, `{"type":"response.create","model":"gpt-5.1","previous_response_id":"resp_f1_turn1","input":[{"type":"message","role":"user","content":"turn2"}]}`)
	msg, err = readUntilTerminal(c2)
	require.NoError(t, err, "connection closed instead of replaying on replacement account")
	require.Equal(t, "response.completed", gjson.GetBytes(msg, "type").String(), string(msg))
	require.Equal(t, "resp_f1_replayed", gjson.GetBytes(msg, "response.id").String())

	upstream.mu.Lock()
	defer upstream.mu.Unlock()
	replacementID := int64(9922)
	if historicalAudio {
		replacementID = 9923
		require.Empty(t, upstream.bodies[9922])
	}
	require.Len(t, upstream.bodies[replacementID], 1)
	replay := upstream.bodies[replacementID][0]
	require.False(t, gjson.GetBytes(replay, "previous_response_id").Exists())
	if historicalAudio {
		require.Equal(t, "mapped-audio", gjson.GetBytes(replay, "model").String())
		require.Equal(t, "data:audio/wav;base64,UklGRg==", gjson.GetBytes(replay, "input.0.content.0.audio_url").String())
		require.Contains(t, string(replay), "turn2")
	}
}
