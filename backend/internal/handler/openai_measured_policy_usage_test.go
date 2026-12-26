//go:build unit

package handler

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Count attempts before request-ID deduplication: the first of two different
// billing payloads winning does not make the second submission correct.
type measuredPolicyLedger struct {
	*lockedHTTPLedger
	attempts atomic.Int32
}

func (l *measuredPolicyLedger) Apply(ctx context.Context, cmd *service.UsageBillingCommand) (*service.UsageBillingApplyResult, error) {
	l.attempts.Add(1)
	return l.lockedHTTPLedger.Apply(ctx, cmd)
}

func TestOpenAIResponsesMeasuredPolicyUsageOnce(t *testing.T) {
	for _, delegated := range []bool{false, true} {
		for _, passthrough := range []bool{false, true} {
			t.Run(fmt.Sprintf("delegated=%t/passthrough=%t", delegated, passthrough), func(t *testing.T) {
				testMeasuredPolicyUsage(t, delegated, passthrough)
			})
		}
	}
}

func testMeasuredPolicyUsage(t *testing.T, delegated, passthrough bool) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	setupOpsErrorLogTestQueue(t, 2)
	t.Cleanup(func() { resetOpsErrorLoggerStateForTest(t) })
	defaults, err := fallbackUsageConfig()
	require.NoError(t, err)
	cfg := *defaults
	const model = "gpt-5.4"
	group := &service.Group{
		ID: fallbackUsagePrimaryGroup, Platform: service.PlatformOpenAI, Status: service.StatusActive,
		Hydrated: true, RateMultiplier: 1, ModelPricing: claudeFallbackPrimaryPricing(model),
	}
	composite := &service.Group{
		ID: fallbackUsageCompositeGroup, Platform: service.PlatformComposite, Status: service.StatusActive,
		Hydrated: true, RateMultiplier: 9, AllowMessagesDispatch: true,
	}
	account := fallbackUsageAccount(10, service.PlatformOpenAI, false, passthrough, nil)
	if delegated {
		group.Platform, group.ClaudeCodeOnly, group.FallbackGroupID = service.PlatformAnthropic, true, &composite.ID
	} else {
		account.AccountGroups[0].GroupID = group.ID
	}
	groups := &groupMapRepo{fakeGroupRepo: &fakeGroupRepo{}, groups: map[int64]*service.Group{group.ID: group, composite.ID: composite}}
	repo := &crossChatAccountRepo{&openAIWSFailoverHandlerAccountRepoStub{accounts: []service.Account{*account}}}
	snapshot := service.NewSchedulerSnapshotService(&fallbackUsageSchedulerCache{&groupScopedSchedulerCache{fakeSchedulerCache: &fakeSchedulerCache{accounts: []*service.Account{account}}}}, nil, nil, nil, &cfg)
	channels := service.NewChannelService(&poolAttemptFakeChannelRepo{
		channels:  []service.Channel{{ID: 1, Status: service.StatusActive, GroupIDs: []int64{group.ID}}},
		platforms: map[int64]string{group.ID: group.Platform, composite.ID: composite.Platform},
	}, nil, nil, nil, nil)
	billing := service.NewBillingService(&cfg, nil)
	resolver := service.NewModelPricingResolver(channels, billing)
	logs := &lockedHTTPLogs{}
	ledger := &measuredPolicyLedger{lockedHTTPLedger: newLockedHTTPLedger(logs)}
	cache := service.NewBillingCacheService(&crossChatFunds{responsesChainFunds: &responsesChainFunds{handlerInflightCache: newHandlerInflightCache(100)}}, nil, nil, nil, nil, nil, &cfg, nil)
	t.Cleanup(cache.Stop)
	concurrency := service.NewConcurrencyService(&fakeConcurrencyCache{})
	deferred := service.NewDeferredService(nil, nil, 0)
	settings := service.NewSettingService(&fallbackUsageSettingRepo{}, &cfg)
	const failed = "event: response.failed\n" +
		`data: {"type":"response.failed","response":{"id":"resp_policy","status":"failed","error":{"code":"cyber_policy","message":"policy rejection"},"usage":{"input_tokens":1000,"input_tokens_details":{"cached_tokens":400},"output_tokens":100}}}` + "\n\n"
	upstream := &openAIPassthroughKeepaliveUpstream{responses: []*http.Response{openAIInputRejectionResponse(failed, nil)}}
	openai := service.NewOpenAIGatewayService(
		repo, logs, ledger, nil, nil, nil, nil, &cfg, snapshot, concurrency, billing, nil, cache,
		upstream, deferred, nil, nil, resolver, channels, nil, settings, nil,
	)
	direct := NewOpenAIGatewayHandler(openai, concurrency, cache, service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, &cfg), nil, nil, nil, nil, &cfg)
	direct.opsService = service.NewOpsService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	path, serve := "/openai/v1/responses", direct.Responses
	if delegated {
		shared := service.NewGatewayService(
			repo, groups, logs, ledger, nil, nil, nil, nil, &cfg, snapshot, concurrency, billing, nil, cache, nil,
			upstream, deferred, nil, nil, nil, nil, settings, nil, channels, resolver,
			service.NewCompositeRouteResolver(&compositeWSRouteRepo{}), nil, nil,
		)
		h := &GatewayHandler{
			gatewayService: shared, openAIGatewayService: openai, billingCacheService: cache, openAIHandler: direct,
			concurrencyHelper: NewConcurrencyHelper(concurrency, SSEPingFormatClaude, 0), maxAccountSwitches: 2, cfg: &cfg,
		}
		path, serve = "/v1/responses", h.Responses
	}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	body := fmt.Sprintf(`{"model":%q,"stream":true,"input":%q}`, model, fallbackUsagePrompt)
	c.Request = httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)).WithContext(context.WithValue(context.Background(), ctxkey.Group, group))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Request.Header.Set("User-Agent", "curl/8.0")
	c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 5, UserID: 6, GroupID: &group.ID, Group: group, Status: service.StatusActive,
		User: &service.User{ID: 6, Status: service.StatusActive, Concurrency: 5, Balance: 100}})
	c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 6, Concurrency: 5})
	serve(c)

	require.Equal(t, []int64{account.ID}, upstream.callIDs(), rec.Body.String())
	require.NotNil(t, service.GetOpsCyberPolicy(c), rec.Body.String())
	// The policy goroutine enqueues this event after its optional billing call.
	// Normal usage runs inline without a worker pool, so both writers are now done.
	select {
	case job := <-opsErrorLogQueue:
		require.Equal(t, "cyber_policy", job.entry.ErrorType)
	case <-time.After(5 * time.Second):
		t.Fatal("policy event was not recorded")
	}
	require.Equal(t, int32(1), ledger.attempts.Load(), "submit measured policy usage once, before ledger deduplication")
	require.Len(t, ledger.commands, 1)
	require.Len(t, logs.rows, 1)
	row := logs.rows[0]
	require.Equal(t, service.RequestTypeCyberBlocked, row.RequestType)
	require.Equal(t, group.ID, *row.GroupID)
	require.Equal(t, 600, row.InputTokens)
	require.Equal(t, 400, row.CacheReadTokens)
	require.Equal(t, 100, row.OutputTokens)
	const expected = 600*1e-6 + 400*1e-7 + 100*2e-6
	require.InDelta(t, expected, ledger.commands[0].BalanceCost, 1e-12)
	require.InDelta(t, expected, row.ActualCost, 1e-12)
}
