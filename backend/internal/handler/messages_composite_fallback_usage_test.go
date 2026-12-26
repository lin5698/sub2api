//go:build unit

package handler

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/websearch"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const (
	fallbackUsagePrimaryGroup   = int64(4301)
	fallbackUsageCompositeGroup = int64(4302)
	fallbackUsageEntryGroup     = int64(4303)

	// 过短的问候会被默认的测活探针规则拦截。
	fallbackUsagePrompt = "Explain how a binary search tree keeps its keys ordered."
)

// fallbackUsageConfig 是没有配置文件时的生产默认值。
var fallbackUsageConfig = sync.OnceValues(config.LoadForBootstrap)

// fallbackUsageSchedulerCache 按分组返回成员账号；composite 分组再按平台分桶，与生产快照一致。
type fallbackUsageSchedulerCache struct{ *groupScopedSchedulerCache }

func (c *fallbackUsageSchedulerCache) GetSnapshot(ctx context.Context, bucket service.SchedulerBucket) ([]*service.Account, bool, error) {
	members, ok, err := c.groupScopedSchedulerCache.GetSnapshot(ctx, bucket)
	if bucket.GroupID != fallbackUsageCompositeGroup {
		return members, ok, err
	}
	var out []*service.Account
	for _, account := range members {
		if account.Platform == bucket.Platform {
			out = append(out, account)
		}
	}
	return out, ok, err
}

type fallbackUsageUpstream struct {
	service.HTTPUpstream
	catalog string
	sent    []string
}

func (u *fallbackUsageUpstream) Do(req *http.Request, _ string, id int64, _ int) (*http.Response, error) {
	reply := func(status int, contentType, payload string) (*http.Response, error) {
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{contentType}}, Body: io.NopCloser(strings.NewReader(payload))}, nil
	}
	if req.Method == http.MethodGet { // 供应商模型目录查询
		if u.catalog == "" {
			return reply(http.StatusNotFound, "application/json", `{}`)
		}
		return reply(http.StatusOK, "application/json", u.catalog)
	}
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	if id == 1 { // 入口分组的 Antigravity 账号：触发 invalid-request 兜底与重新冻结。
		return reply(http.StatusBadRequest, "application/json", `{"error":{"message":"Prompt is too long"}}`)
	}
	u.sent = append(u.sent, fmt.Sprintf("%d:%s", id, gjson.GetBytes(body, "model").String()))
	switch {
	case strings.HasSuffix(req.URL.Path, "/responses"):
		response := `{"id":"r","object":"response","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]}],"usage":{"input_tokens":1000,"output_tokens":500}}`
		if !gjson.GetBytes(body, "stream").Bool() {
			return reply(http.StatusOK, "application/json", response)
		}
		return reply(http.StatusOK, "text/event-stream", "event: response.output_text.delta\n"+
			`data: {"type":"response.output_text.delta","delta":"hi"}`+"\n\n"+
			"event: response.completed\n"+`data: {"type":"response.completed","response":`+response+"}\n\n")
	case strings.HasSuffix(req.URL.Path, "/chat/completions"):
		if gjson.GetBytes(body, "stream").Bool() {
			return reply(http.StatusOK, "text/event-stream", `data: {"id":"c","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1000,"completion_tokens":500}}`+"\n\ndata: [DONE]\n\n")
		}
		return reply(http.StatusOK, "application/json", `{"id":"c","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1000,"completion_tokens":500}}`)
	default:
		return reply(http.StatusOK, "application/json", `{"id":"m","type":"message","role":"assistant","content":[{"type":"text","text":"hi"}],"stop_reason":"end_turn","usage":{"input_tokens":1000,"output_tokens":500}}`)
	}
}

type fallbackUsageSettingRepo struct{ messagesChainSettingRepo }

func (*fallbackUsageSettingRepo) Set(context.Context, string, string) error { return nil }

type fallbackUsageRoundTripper func(*http.Request) (*http.Response, error)

func (f fallbackUsageRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

// enableFallbackUsageWebSearch 打开全局搜索模拟。搜索服务地址是固定的 https 地址，
// 因此把管理器缓存的直连 HTTP client 换成替身，不访问外网。
func enableFallbackUsageWebSearch(t *testing.T, settings *service.SettingService) {
	t.Helper()
	providers := []service.WebSearchProviderConfig{{Type: "brave", APIKey: "test"}}
	require.NoError(t, settings.SaveWebSearchEmulationConfig(context.Background(), &service.WebSearchEmulationConfig{Enabled: true, Providers: providers}))
	manager := websearch.NewManager([]websearch.ProviderConfig{{Type: "brave", APIKey: "test"}}, nil)
	clients := reflect.ValueOf(manager).Elem().FieldByName("clientCache")
	(*(*map[string]*http.Client)(unsafe.Pointer(clients.UnsafeAddr())))[""] = &http.Client{Transport: fallbackUsageRoundTripper(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"web":{"results":[{"url":"https://example.com","title":"t","description":"d"}]}}`))}, nil
	})}
	service.SetWebSearchManager(manager)
	t.Cleanup(func() {
		service.SetWebSearchManager(nil)
		require.NoError(t, settings.SaveWebSearchEmulationConfig(context.Background(), &service.WebSearchEmulationConfig{}))
	})
}

type fallbackUsageCase struct {
	endpoint     string // messages / responses / chat
	model        string
	stream       bool
	refreeze     bool // 先经 invalid-request 兜底进入 ClaudeCodeOnly 分组
	noDispatch   bool // composite 分组关闭 AllowMessagesDispatch
	source       string
	priced       []string
	routes       []service.CompositeModelRoute
	accounts     []*service.Account
	compositeMap map[string]string // composite 分组渠道映射（openai 平台）
	catalog      string            // 供应商 /models 响应，空则 404
	webSearch    bool              // 请求只带 web_search 工具，并开启全局搜索模拟
	perRequest   float64           // 非 0 时 priced 里的模型改为按次计费
	openAIEntry  bool              // 直接请求 OpenAI 分组，走 OpenAI 网关自己的入口
}

type fallbackUsageRun struct {
	status int
	body   string
	sent   []string
	rows   []*service.UsageLog
	costs  []float64
}

func fallbackUsageAccount(id int64, platform string, rawChat, passthrough bool, mapping map[string]any) *service.Account {
	credentials := map[string]any{"api_key": "test", "base_url": "https://upstream.example/v1"}
	if mapping != nil {
		credentials["model_mapping"] = mapping
	}
	extra := map[string]any{"openai_passthrough": passthrough, "openai_responses_supported": !rawChat}
	return &service.Account{
		ID: id, Name: fmt.Sprintf("account-%d", id), Platform: platform, Type: service.AccountTypeAPIKey,
		Status: service.StatusActive, Schedulable: true, Concurrency: 1, Priority: int(id),
		Credentials: credentials, Extra: extra,
		AccountGroups: []service.AccountGroup{{AccountID: id, GroupID: fallbackUsageCompositeGroup}},
	}
}

// runFallbackUsage 走生产的锁价、composite 归属、选号、转发与入账代码：非 Claude Code 客户端请求
// ClaudeCodeOnly 分组，降级到 composite 分组。只有上游 HTTP 与仓储是替身。
func runFallbackUsage(t *testing.T, tc fallbackUsageCase) fallbackUsageRun {
	t.Helper()
	gin.SetMode(gin.TestMode)
	compositeID, primaryID := fallbackUsageCompositeGroup, fallbackUsagePrimaryGroup
	zero := 0.0
	var pricing []service.ChannelModelPricing
	for i, model := range tc.priced { // 单价逐个递增：第 i 个模型的费用为 (i+1)*0.002。
		input, output := float64(i+1)*1e-6, float64(i+1)*2e-6
		pricing = append(pricing, service.ChannelModelPricing{Models: []string{model}, BillingMode: service.BillingModeToken,
			InputPrice: &input, OutputPrice: &output, CacheReadPrice: &zero, CacheWritePrice: &zero})
	}
	if tc.perRequest > 0 {
		pricing = nil
		for i, model := range tc.priced { // 与上面相同，按次价逐个递增。
			price := float64(i+1) * tc.perRequest
			pricing = append(pricing, service.ChannelModelPricing{Models: []string{model}, BillingMode: service.BillingModePerRequest, PerRequestPrice: &price})
		}
	}
	primary := &service.Group{ID: primaryID, Platform: service.PlatformAnthropic, Status: service.StatusActive, Hydrated: true,
		ClaudeCodeOnly: true, FallbackGroupID: &compositeID, RateMultiplier: 1, ModelPricing: pricing}
	composite := &service.Group{ID: compositeID, Platform: service.PlatformComposite, Status: service.StatusActive, Hydrated: true,
		AllowMessagesDispatch: !tc.noDispatch, RateMultiplier: 9}
	entry := &service.Group{ID: fallbackUsageEntryGroup, Platform: service.PlatformAnthropic, Status: service.StatusActive, Hydrated: true,
		FallbackGroupIDOnInvalidRequest: &primaryID, RateMultiplier: 1, ModelPricing: pricing}
	group, accounts := primary, tc.accounts
	if tc.refreeze {
		group = entry
		accounts = append(accounts, &service.Account{ID: 1, Name: "entry", Platform: service.PlatformAntigravity, Type: service.AccountTypeOAuth,
			Status: service.StatusActive, Schedulable: true, Concurrency: 1,
			Credentials:   map[string]any{"access_token": "test", "project_id": "p", "model_mapping": map[string]any{tc.model: tc.model}},
			Extra:         map[string]any{"mixed_scheduling": true},
			AccountGroups: []service.AccountGroup{{AccountID: 1, GroupID: entry.ID}}})
	}
	if tc.openAIEntry {
		primary.Platform, primary.ClaudeCodeOnly, primary.FallbackGroupID, primary.AllowMessagesDispatch = service.PlatformOpenAI, false, nil, true
		for _, account := range accounts {
			account.AccountGroups = []service.AccountGroup{{AccountID: account.ID, GroupID: primaryID}}
		}
	}
	var values []service.Account
	for _, account := range accounts {
		if account.ID != 1 {
			values = append(values, *account)
		}
	}

	defaults, err := fallbackUsageConfig()
	require.NoError(t, err)
	cfgCopy := *defaults
	cfg := &cfgCopy
	groups := &groupMapRepo{fakeGroupRepo: &fakeGroupRepo{}, groups: map[int64]*service.Group{primary.ID: primary, composite.ID: composite, entry.ID: entry}}
	repo := &crossChatAccountRepo{&openAIWSFailoverHandlerAccountRepoStub{accounts: values}}
	snapshot := service.NewSchedulerSnapshotService(&fallbackUsageSchedulerCache{&groupScopedSchedulerCache{fakeSchedulerCache: &fakeSchedulerCache{accounts: accounts}}}, nil, nil, nil, cfg)
	channels := service.NewChannelService(&poolAttemptFakeChannelRepo{
		channels: []service.Channel{
			{ID: 1, Status: service.StatusActive, GroupIDs: []int64{primary.ID, entry.ID}, BillingModelSource: tc.source},
			{ID: 2, Status: service.StatusActive, GroupIDs: []int64{composite.ID}, ModelMapping: map[string]map[string]string{service.PlatformOpenAI: tc.compositeMap}},
		},
		platforms: map[int64]string{primary.ID: primary.Platform, composite.ID: composite.Platform, entry.ID: entry.Platform},
	}, nil, nil, nil, nil)
	billing := service.NewBillingService(cfg, nil)
	resolver := service.NewModelPricingResolver(channels, billing)
	upstream, logs := &fallbackUsageUpstream{catalog: tc.catalog}, &lockedHTTPLogs{}
	ledger := newLockedHTTPLedger(logs)
	billingCache := service.NewBillingCacheService(&crossChatFunds{responsesChainFunds: &responsesChainFunds{handlerInflightCache: newHandlerInflightCache(100)}}, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingCache.Stop)
	concurrency := service.NewConcurrencyService(&fakeConcurrencyCache{})
	deferred := service.NewDeferredService(nil, nil, 0)
	settings := service.NewSettingService(&fallbackUsageSettingRepo{}, cfg)
	if tc.webSearch {
		enableFallbackUsageWebSearch(t, settings)
	}
	shared := service.NewGatewayService(
		repo, groups, logs, ledger, nil, nil, nil, nil, cfg, snapshot, concurrency, billing, nil, billingCache, nil,
		upstream, deferred, nil, nil, nil, nil, settings, nil, channels, resolver,
		service.NewCompositeRouteResolver(&compositeWSRouteRepo{routes: tc.routes}), nil, nil,
	)
	openai := service.NewOpenAIGatewayService(
		repo, logs, ledger, nil, nil, nil, nil, cfg, snapshot, concurrency, billing, nil, billingCache,
		upstream, deferred, nil, nil, resolver, channels, nil, settings, nil,
	)
	h := &GatewayHandler{
		gatewayService: shared, openAIGatewayService: openai, billingCacheService: billingCache,
		antigravityGatewayService: service.NewAntigravityGatewayService(nil, nil, nil, service.NewAntigravityTokenProvider(nil, nil, nil), nil, upstream, nil, nil),
		concurrencyHelper:         NewConcurrencyHelper(concurrency, SSEPingFormatClaude, 0),
		maxAccountSwitches:        2, cfg: cfg,
		openAIHandler: NewOpenAIGatewayHandler(openai, concurrency, billingCache,
			service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg), nil, nil, nil, nil, cfg),
	}

	tools := ""
	if tc.webSearch {
		tools = `"tools":[{"type":"web_search_20250305","name":"web_search"}],`
	}
	path, serve := "/v1/messages", h.Messages
	if tc.openAIEntry {
		serve = h.openAIHandler.Messages
	}
	body := fmt.Sprintf(`{"model":%q,"max_tokens":100,"stream":%t,%s"messages":[{"role":"user","content":%q}]}`, tc.model, tc.stream, tools, fallbackUsagePrompt)
	switch tc.endpoint {
	case "chat":
		path, serve = "/v1/chat/completions", h.ChatCompletions
	case "responses":
		path, serve = "/v1/responses", h.Responses
		body = fmt.Sprintf(`{"model":%q,"stream":%t,"input":%q}`, tc.model, tc.stream, fallbackUsagePrompt)
	}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)).WithContext(context.WithValue(context.Background(), ctxkey.Group, group))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Request.Header.Set("User-Agent", "curl/8.0")
	groupID := group.ID
	c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 5, UserID: 6, GroupID: &groupID, Group: group, Status: service.StatusActive,
		User: &service.User{ID: 6, Status: service.StatusActive, Concurrency: 5, Balance: 100}})
	c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 6, Concurrency: 5})
	serve(c)

	run := fallbackUsageRun{status: rec.Code, body: rec.Body.String(), sent: upstream.sent, rows: logs.rows}
	for _, command := range ledger.commands {
		run.costs = append(run.costs, command.BalanceCost)
	}
	return run
}

func (r fallbackUsageRun) requireBilled(t *testing.T, sent, upstreamModel string, cost float64) {
	t.Helper()
	require.Equal(t, http.StatusOK, r.status, r.body)
	require.Equal(t, []string{sent}, r.sent)
	require.Len(t, r.rows, 1, "成功的请求必须入账")
	require.Len(t, r.costs, 1)
	require.InDelta(t, cost, r.costs[0], 1e-12)
	require.InDelta(t, cost, r.rows[0].ActualCost, 1e-12)
	require.Equal(t, fallbackUsagePrimaryGroup, *r.rows[0].GroupID, "计费归属认证分组，而不是 composite 分组")
	if upstreamModel != r.rows[0].RequestedModel {
		require.NotNil(t, r.rows[0].UpstreamModel)
		require.Equal(t, upstreamModel, *r.rows[0].UpstreamModel)
	}
}

func fallbackUsageRoute(upstreamModel string) []service.CompositeModelRoute {
	return []service.CompositeModelRoute{{
		ID: 1, GroupID: fallbackUsageCompositeGroup, PublicModel: "claude-sonnet-4-5", MatchType: service.CompositeRouteMatchExact,
		TargetPlatform: service.PlatformOpenAI, UpstreamModel: upstreamModel, Endpoint: service.CompositeRouteEndpointAny, Enabled: true,
	}}
}

// fallbackUsagePool 是 anthropic + openai 账号池；10 号 OpenAI 账号没有映射，优先级最高，只有开启
// 透传时才能越过声明门槛被选中。
func fallbackUsagePool(rawChat, passthrough bool) []*service.Account {
	return []*service.Account{
		fallbackUsageAccount(10, service.PlatformOpenAI, rawChat, passthrough, nil),
		fallbackUsageAccount(30, service.PlatformOpenAI, rawChat, false, map[string]any{"claude-sonnet-4-5": "gpt-5.4"}),
		fallbackUsageAccount(40, service.PlatformAnthropic, false, false, map[string]any{"claude-sonnet-4-5": "claude-sonnet-4-5"}),
	}
}

// ClaudeCodeOnly 降级到 composite 后，Messages 转 OpenAI 协议时会去掉推理强度后缀，或套用分组
// 调度映射；冻结模型必须与实发模型一致，否则请求已服务却没有用量行。refreeze 覆盖
// invalid-request 兜底后的重新冻结。
func TestMessagesCompositeFallbackIsBilled(t *testing.T) {
	const claude = "claude-sonnet-4-5"
	for _, refreeze := range []bool{false, true} {
		for _, rawChat := range []bool{false, true} {
			for _, passthrough := range []bool{false, true} {
				openai := func(mapping map[string]any) []*service.Account {
					return []*service.Account{fallbackUsageAccount(10, service.PlatformOpenAI, rawChat, passthrough, mapping)}
				}
				poolSent, poolModel := "30:gpt-5.4", "gpt-5.4"
				if passthrough {
					poolSent, poolModel = "10:gpt-5.3-codex", "gpt-5.3-codex"
				}
				for _, tc := range []struct {
					name, sent, upstreamModel string
					fallbackUsageCase
				}{
					{"suffix", "10:gpt-5.2", "gpt-5.2", fallbackUsageCase{model: "gpt-5.2-high", accounts: openai(nil)}},
					{"suffix and rename", "10:gpt-5.4", "gpt-5.4", fallbackUsageCase{model: "gpt-5.1-high", accounts: openai(nil)}},
					{"suffix from channel mapping", "10:gpt-5.2", "gpt-5.2", fallbackUsageCase{model: "gpt-5.4", accounts: openai(nil),
						compositeMap: map[string]string{"gpt-5.4": "gpt-5.2-high"}}},
					{"leftover mapping", "10:gpt-5.3-codex", "gpt-5.3-codex", fallbackUsageCase{model: "gpt-5.2", accounts: openai(map[string]any{"gpt-5.2": "gpt-5.3-codex"})}},
					{"dispatch by route", "10:gpt-5.3-codex", "gpt-5.3-codex", fallbackUsageCase{model: claude, accounts: openai(nil), routes: fallbackUsageRoute("")}},
					{"dispatch over route model", "10:gpt-5.3-codex", "gpt-5.3-codex", fallbackUsageCase{model: claude, accounts: openai(nil), routes: fallbackUsageRoute("gpt-5.4")}},
					{"dispatch in pool", poolSent, poolModel, fallbackUsageCase{model: claude, accounts: fallbackUsagePool(rawChat, passthrough)}},
				} {
					for _, stream := range []bool{false, true} {
						t.Run(fmt.Sprintf("refreeze=%t/raw=%t/passthrough=%t/stream=%t/%s", refreeze, rawChat, passthrough, stream, tc.name), func(t *testing.T) {
							// 默认计费来源：按请求模型的价格计费，上游模型不需要定价。
							tc.endpoint, tc.stream, tc.refreeze = "messages", stream, refreeze
							tc.source, tc.priced = "", []string{tc.model}
							runFallbackUsage(t, tc.fallbackUsageCase).requireBilled(t, tc.sent, tc.upstreamModel, 0.002)

							// 按上游模型计费：用实发模型的价格。
							tc.source = service.BillingModelSourceUpstream
							tc.priced = []string{tc.model, tc.upstreamModel}
							runFallbackUsage(t, tc.fallbackUsageCase).requireBilled(t, tc.sent, tc.upstreamModel, 0.004)
						})
					}
				}
			}
		}
	}
}

// 按上游模型计费而实发模型没有价格时，必须在请求上游前拒绝，即使请求的带后缀模型名有价。
func TestMessagesCompositeFallbackUnpricedTargetIsRefusedBeforeUpstream(t *testing.T) {
	const requested, target = "gpt-5.3-codex-spark-high", "gpt-5.3-codex-spark" // target 没有内置价
	for _, refreeze := range []bool{false, true} {
		t.Run(fmt.Sprintf("refreeze=%t", refreeze), func(t *testing.T) {
			tc := fallbackUsageCase{
				endpoint: "messages", model: requested, refreeze: refreeze, priced: []string{requested},
				accounts: []*service.Account{fallbackUsageAccount(10, service.PlatformOpenAI, false, false, nil)},
			}
			runFallbackUsage(t, tc).requireBilled(t, "10:"+target, target, 0.002)

			tc.source = service.BillingModelSourceUpstream
			refused := runFallbackUsage(t, tc)
			require.Equal(t, http.StatusServiceUnavailable, refused.status, refused.body)
			require.Contains(t, refused.body, "pricing_unavailable")
			require.Empty(t, refused.sent)
			require.Empty(t, refused.rows)
			require.Empty(t, refused.costs)
		})
	}
}

// 其他供应商账号走同一条委派链；直通原生 Anthropic 端点的账号保留后缀，入账不变。
func TestMessagesCompositeFallbackProviderSuffixIsBilled(t *testing.T) {
	const requested = "gpt-5.2-high"
	for _, tc := range []struct{ platform, protocol, mapped, upstreamModel string }{
		{service.PlatformGrok, "", requested, "gpt-5.2"},
		{service.PlatformDeepseek, service.APIProtocolChatCompletions, requested, "gpt-5.2"},
		{service.PlatformKimi, service.APIProtocolResponses, requested, "gpt-5.2"},
		{service.PlatformCline, service.APIProtocolAdaptive, requested, "gpt-5.2"},
		{service.PlatformOpenCodeGo, service.APIProtocolAdaptive, requested, "gpt-5.2"},
		{service.PlatformCommandCode, service.APIProtocolResponses, requested, "gpt-5.2"},
		{service.PlatformCommandCode, service.APIProtocolAnthropic, requested, requested},
		{service.PlatformCommandCode, service.APIProtocolAdaptive, "claude-sonnet-4-5", "claude-sonnet-4-5"},
		{service.PlatformKimi, service.APIProtocolAdaptive, requested, requested},
	} {
		t.Run(tc.platform+"/"+tc.protocol+"/"+tc.mapped, func(t *testing.T) {
			account := fallbackUsageAccount(10, tc.platform, false, false, map[string]any{requested: tc.mapped})
			account.Credentials["api_protocol"] = tc.protocol
			delete(account.Credentials, "base_url")
			run := runFallbackUsage(t, fallbackUsageCase{endpoint: "messages", model: requested, priced: []string{requested}, accounts: []*service.Account{account}})
			run.requireBilled(t, "10:"+tc.upstreamModel, tc.upstreamModel, 0.002)
		})
	}
}

// Command Code 的上游协议以模型目录为准，锁价必须按同一份目录判断：目录声明支持 /messages 时原样
// 直通（按带后缀的名字套用映射），不支持时先去后缀，映射随之落空。
func TestMessagesCompositeFallbackFollowsProviderCatalog(t *testing.T) {
	const requested = "gpt-5.2-high"
	for _, tc := range []struct{ mapped, endpoint, upstreamModel string }{
		{"glm-5", "/messages", "glm-5"},
		{"glm-5", "/chat/completions", "gpt-5.2"},
		{"claude-sonnet-4-5", "/responses", "gpt-5.2"}, // 与内置规则相反
	} {
		for _, refreeze := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s%s/refreeze=%t", tc.mapped, tc.endpoint, refreeze), func(t *testing.T) {
				account := fallbackUsageAccount(10, service.PlatformCommandCode, false, false, map[string]any{requested: tc.mapped})
				// 目录按账号和地址缓存在进程内，每个用例用独立地址。
				base := fmt.Sprintf("https://catalog-%d.example/v1", time.Now().UnixNano())
				account.Credentials["api_protocol"] = service.APIProtocolAdaptive
				account.Credentials["api_base_urls"] = map[string]any{
					service.APIProtocolChatCompletions: base, service.APIProtocolResponses: base, service.APIProtocolAnthropic: base,
				}
				run := runFallbackUsage(t, fallbackUsageCase{
					endpoint: "messages", model: requested, refreeze: refreeze, priced: []string{requested}, accounts: []*service.Account{account},
					catalog: fmt.Sprintf(`{"data":[{"id":%q,"supported_endpoints":[%q]}]}`, tc.mapped, tc.endpoint),
				})
				run.requireBilled(t, "10:"+tc.upstreamModel, tc.upstreamModel, 0.002)
			})
		}
	}
}

// 委派链的搜索模拟由本机合成响应，没有上游模型可核对，也必须留下用量行；按次计费照价扣费。
// OpenAI 网关自己的入口走同一个函数，结果应当一致。
func TestMessagesDelegatedWebSearchEmulationIsBilled(t *testing.T) {
	for _, openAIEntry := range []bool{false, true} {
		for _, stream := range []bool{false, true} {
			for _, perRequest := range []float64{0, 0.03} {
				t.Run(fmt.Sprintf("openAIEntry=%t/stream=%t/perRequest=%v", openAIEntry, stream, perRequest), func(t *testing.T) {
					account := fallbackUsageAccount(10, service.PlatformOpenAI, false, false, nil)
					account.Extra["web_search_emulation"] = service.WebSearchModeEnabled
					run := runFallbackUsage(t, fallbackUsageCase{
						endpoint: "messages", model: "gpt-5.2", stream: stream, priced: []string{"gpt-5.2"}, perRequest: perRequest,
						webSearch: true, openAIEntry: openAIEntry, accounts: []*service.Account{account},
					})
					require.Equal(t, http.StatusOK, run.status, run.body)
					require.Contains(t, run.body, "web_search_tool_result")
					require.Empty(t, run.sent, "搜索模拟不请求模型上游")
					require.Len(t, run.rows, 1)
					require.Equal(t, fallbackUsagePrimaryGroup, *run.rows[0].GroupID)
					require.InDelta(t, perRequest, run.rows[0].ActualCost, 1e-12)
				})
			}
		}
	}
}

// 降级分组把模型改名后，按次价仍取认证分组里请求模型的价格，不得因改名后的模型没有按次价而记 0。
// 按响应模型计费时，模拟搜索没有模型响应，应回落到认证分组冻结的渠道基准；
// 按上游计费则用该账号冻结的目标，不能把调度分组改名误当成响应声明。
func TestMessagesDelegatedWebSearchEmulationKeepsPrimaryPriceAfterRename(t *testing.T) {
	for _, source := range []string{"", service.BillingModelSourceChannelMapped, service.BillingModelSourceRequested, service.BillingModelSourceResponse, service.BillingModelSourceUpstream} {
		for name, tc := range map[string]fallbackUsageCase{
			"route":           {model: "claude-sonnet-4-5", routes: fallbackUsageRoute("gpt-5.4")},
			"channel mapping": {model: "gpt-5.2", compositeMap: map[string]string{"gpt-5.2": "gpt-5.4"}},
			"stream mapping":  {model: "gpt-5.2", compositeMap: map[string]string{"gpt-5.2": "gpt-5.4"}, stream: true},
		} {
			t.Run(source+"/"+name, func(t *testing.T) {
				account := fallbackUsageAccount(10, service.PlatformOpenAI, false, false, nil)
				account.Extra["web_search_emulation"] = service.WebSearchModeEnabled
				tc.endpoint, tc.source, tc.webSearch, tc.perRequest = "messages", source, true, 0.03
				tc.priced, tc.accounts = []string{tc.model}, []*service.Account{account}
				want := 0.03
				if source == service.BillingModelSourceResponse {
					tc.priced = []string{tc.model, "gpt-5.4"}
				}
				if source == service.BillingModelSourceUpstream {
					tc.priced, want = []string{tc.model, "gpt-5.4"}, 0.06
					if len(tc.routes) > 0 {
						// Claude 的默认调度会覆盖路由改名，冻结目标与普通 Messages 实发一致。
						tc.priced, want = append(tc.priced, "gpt-5.3-codex"), 0.09
					}
				}
				run := runFallbackUsage(t, tc)
				require.Equal(t, http.StatusOK, run.status, run.body)
				require.Empty(t, run.sent)
				require.Len(t, run.rows, 1)
				require.Len(t, run.costs, 1)
				require.InDelta(t, want, run.costs[0], 1e-12)
				require.Nil(t, run.rows[0].UpstreamModel, "搜索模拟不得捏造模型上游")
				require.Nil(t, run.rows[0].UpstreamResponseModel)
				require.Nil(t, run.rows[0].UpstreamRequestID)
				require.Equal(t, fallbackUsagePrimaryGroup, *run.rows[0].GroupID)
				require.InDelta(t, want, run.rows[0].ActualCost, 1e-12)
			})
		}
	}
}

// 账号池候选含 grok 或国产供应商时不套用 OpenAI 的默认调度模型，原样转发并入账。
func TestMessagesCompositeFallbackPoolWithForeignProviderSkipsDispatch(t *testing.T) {
	const requested = "claude-sonnet-4-5"
	for _, platform := range []string{service.PlatformGrok, service.PlatformDeepseek} {
		t.Run(platform, func(t *testing.T) {
			accounts := append(fallbackUsagePool(false, true),
				fallbackUsageAccount(50, platform, false, false, map[string]any{requested: "foreign-model"}))
			run := runFallbackUsage(t, fallbackUsageCase{endpoint: "messages", model: requested, priced: []string{requested}, accounts: accounts})
			run.requireBilled(t, "10:"+requested, requested, 0.002)
		})
	}
}

// 分组关闭 Messages 调度时 OpenAI 账号不会被使用，不得因其上游模型缺价而拒绝原本正常的请求。
func TestMessagesCompositeFallbackWithoutDispatchIgnoresOpenAITargetPrice(t *testing.T) {
	const requested = "gpt-5.3-codex-spark-high"
	run := runFallbackUsage(t, fallbackUsageCase{
		endpoint: "messages", model: requested, noDispatch: true, source: service.BillingModelSourceUpstream,
		priced: []string{requested, "claude-sonnet-4-5"},
		accounts: []*service.Account{
			fallbackUsageAccount(10, service.PlatformOpenAI, false, false, nil),
			fallbackUsageAccount(40, service.PlatformAnthropic, false, false, map[string]any{requested: "claude-sonnet-4-5"}),
		},
	})
	run.requireBilled(t, "40:claude-sonnet-4-5", "claude-sonnet-4-5", 0.004)
}

func TestMessagesDisabledDispatchSkipsUnusedOpenAIMapping(t *testing.T) {
	const requested = "claude-sonnet-4-5"
	for _, passthrough := range []bool{true, false} {
		t.Run(fmt.Sprintf("passthrough=%t", passthrough), func(t *testing.T) {
			run := runFallbackUsage(t, fallbackUsageCase{
				endpoint: "messages", model: requested, noDispatch: true, source: service.BillingModelSourceUpstream,
				priced: []string{requested},
				accounts: []*service.Account{
					fallbackUsageAccount(10, service.PlatformOpenAI, false, passthrough, map[string]any{requested: "unused-unpriced-target"}),
					fallbackUsageAccount(40, service.PlatformAnthropic, false, false, map[string]any{requested: requested}),
				},
			})
			run.requireBilled(t, "40:"+requested, requested, 0.002)
		})
	}
}

// 共享网关 Responses 对透传账号原样转发，残留映射不生效；Chat 要转换协议，会套用映射。
func TestSharedPassthroughResponsesKeepsModelWhileChatConverts(t *testing.T) {
	for endpoint, upstreamModel := range map[string]string{"responses": "gpt-5.2", "chat": "gpt-5.4"} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stream=%t", endpoint, stream), func(t *testing.T) {
				run := runFallbackUsage(t, fallbackUsageCase{
					endpoint: endpoint, stream: stream, model: "gpt-5.2", priced: []string{"gpt-5.2"},
					accounts: []*service.Account{fallbackUsageAccount(10, service.PlatformOpenAI, false, true, map[string]any{"gpt-5.2": "gpt-5.4"})},
				})
				run.requireBilled(t, "10:"+upstreamModel, upstreamModel, 0.002)
			})
		}
	}
}
