//go:build unit

package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// 从真实调度快照冻结账号和上游价，再用同一 ID 的新账号配置调用真实协议入口。
// 即使映射已改变，也不能把未通过预检的目标发给上游，等写用量时才报错。
func TestConvertedProtocolRejectsModelDriftBeforeSend(t *testing.T) {
	const body = `{"model":"public-model","max_tokens":40,"messages":[{"role":"user","content":"hello"}]}`
	for _, inbound := range []string{APIProtocolChatCompletions, APIProtocolAnthropic} {
		for _, target := range []string{APIProtocolResponses, APIProtocolChatCompletions, APIProtocolAnthropic} {
			t.Run(inbound+"/"+target, func(t *testing.T) {
				svc := crossFamilyOpenAIService(t)
				groupID := int64(21)
				account := Account{ID: 17, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1,
					Credentials: map[string]any{"api_key": "fixture", "model_mapping": map[string]any{"public-model": "priced-target"}},
					Extra:       map[string]any{"openai_responses_supported": target == APIProtocolResponses}}
				if target == APIProtocolAnthropic {
					account.Platform = PlatformCommandCode
					account.Credentials["api_protocol"] = APIProtocolAnthropic
				}
				cache := newEmptyChannelCache()
				cache.groupPlatform[groupID] = account.Platform
				cache.channelByGroupID[groupID] = &Channel{ID: 11, Status: StatusActive, BillingModelSource: BillingModelSourceUpstream}
				svc.channelService = newTestChannelServiceWithCache(t, cache)
				svc.resolver = NewModelPricingResolver(svc.channelService, svc.billingService)
				crossFamilyOpenAISnapshot(svc, &groupID, account.Platform, []Account{account})
				card := lockedMediaTokenCard()
				card.Models = []string{"priced-target"}
				key := &APIKey{GroupID: &groupID, Group: &Group{ID: groupID, Platform: account.Platform, RateMultiplier: 1, ModelPricing: []ChannelModelPricing{card}}}
				req := InflightEstimateRequest{Model: "public-model", Kind: InflightEstimateToken, InboundProtocol: inbound}
				ctx, bundle, err := svc.PrepareRequestBilling(context.Background(), key, req)
				require.NoError(t, err)
				require.NoError(t, svc.ValidateRequestPricing(ctx, key, req))
				frozen, err := bundle.UpstreamModelFor(groupID, account.ID)
				require.NoError(t, err)
				require.Equal(t, "priced-target", frozen)
				ctx, err = WithGatewayRequestBillingAccount(ctx, groupID, account.ID)
				require.NoError(t, err)

				account.Credentials["model_mapping"] = map[string]any{"public-model": "unpriced-target", "priced-target": "remapped-twice"}
				upstream := &httpUpstreamRecorder{err: errors.New("unexpected model request")}
				svc.httpUpstream = upstream
				recorder := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(recorder)
				if inbound == APIProtocolAnthropic {
					c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(body)).WithContext(ctx)
					_, err = svc.ForwardAsAnthropic(ctx, c, &account, []byte(body), "", "")
				} else {
					c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body)).WithContext(ctx)
					_, err = svc.ForwardAsChatCompletions(ctx, c, &account, []byte(body), "", "")
				}
				require.Empty(t, upstream.requests, "unexpected upstream model: %s", gjson.GetBytes(upstream.lastBody, "model").String())
				require.ErrorIs(t, err, ErrModelPricingUnavailable)
				require.Equal(t, http.StatusServiceUnavailable, recorder.Code)
				require.True(t, IsResponseCommitted(c))
				require.True(t, gjson.ValidBytes(recorder.Body.Bytes()))
				require.Equal(t, "pricing_unavailable", gjson.GetBytes(recorder.Body.Bytes(), "error.type").String())
				if inbound == APIProtocolAnthropic {
					require.Equal(t, "error", gjson.GetBytes(recorder.Body.Bytes(), "type").String())
				} else {
					require.False(t, gjson.GetBytes(recorder.Body.Bytes(), "type").Exists())
				}
			})
		}
	}
}

// 透传账号经 Chat/Messages 入口锁价时，冻结模型必须是转换链实际发出的模型，且与关闭透传
// 完全一致；同时，原先能通过价格预检的请求不得因此被拒绝。逐个覆盖改名表与两个网关。
func TestConvertedProtocolFreezeMatchesPassthroughOffForEveryRenamedModel(t *testing.T) {
	const accountID, groupID = int64(11), int64(1)
	account := &Account{ID: accountID, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	models := []string{"openai/gpt-5.1", "gpt5.1", "gpt-5.4-2026-03-05"}
	renamed := 0
	for alias, target := range codexModelMap {
		models = append(models, alias)
		if alias != target {
			renamed++
		}
	}
	require.Positive(t, renamed)

	type outcome struct {
		frozen string
		err    error
	}
	var pricing *PricingService
	freeze := func(t *testing.T, gateway, source, model string, priced []string, passthrough bool, inbound string) outcome {
		t.Helper()
		cache := newEmptyChannelCache()
		cache.groupPlatform[groupID] = PlatformOpenAI
		cache.channelByGroupID[groupID] = &Channel{ID: 9, Status: StatusActive, BillingModelSource: source}
		channels := newTestChannelServiceWithCache(t, cache)
		cfg := &config.Config{}
		billing := NewBillingService(cfg, pricing)
		accounts := []Account{{ID: accountID, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: map[string]any{"openai_passthrough": passthrough}}}
		id, input, output, zero := groupID, 1e-6, 2e-6, 0.0
		key := &APIKey{User: &User{ID: 1}, GroupID: &id, Group: &Group{ID: groupID, Platform: PlatformOpenAI, RateMultiplier: 1,
			ModelPricing: []ChannelModelPricing{{
				Platform: PlatformOpenAI, Models: priced, BillingMode: BillingModeToken,
				InputPrice: &input, OutputPrice: &output, CacheReadPrice: &zero, CacheWritePrice: &zero,
			}}}}
		req := InflightEstimateRequest{Model: model, Kind: InflightEstimateToken, InboundProtocol: inbound}

		var bundle *RequestBillingContext
		var err error
		if gateway == "shared" {
			svc := &GatewayService{cfg: cfg, billingService: billing, resolver: NewModelPricingResolver(channels, billing), channelService: channels}
			crossFamilyGatewaySnapshot(svc, map[int64]string{groupID: PlatformOpenAI}, accounts)
			_, bundle, err = svc.PrepareRequestBilling(context.Background(), key, req)
		} else {
			svc := &OpenAIGatewayService{cfg: cfg, billingService: billing, resolver: NewModelPricingResolver(channels, billing), channelService: channels}
			crossFamilyOpenAISnapshot(svc, &id, PlatformOpenAI, accounts)
			_, bundle, err = svc.PrepareRequestBilling(context.Background(), key, req)
		}
		require.NoError(t, err)
		frozen, err := bundle.UpstreamModelFor(groupID, accountID)
		require.NoError(t, err)
		return outcome{frozen: frozen, err: bundle.validateRequestPricing(req)}
	}

	t.Run("nondelegated-shared-messages-keeps-passthrough-model", func(t *testing.T) {
		got := freeze(t, "shared", BillingModelSourceUpstream, "gpt-5.1", []string{"gpt-5.1"}, true, APIProtocolAnthropic)
		require.Equal(t, "gpt-5.1", got.frozen)
		require.NoError(t, got.err)
	})

	for _, gateway := range []string{"openai", "shared"} {
		for _, source := range []string{BillingModelSourceChannelMapped, BillingModelSourceRequested, BillingModelSourceUpstream} {
			for _, model := range models {
				t.Run(gateway+"/"+source+"/"+model, func(t *testing.T) {
					target := normalizeOpenAIModelForUpstream(account, model)
					priced := []string{model}
					if target != model {
						priced = append(priced, target)
					}
					responses := freeze(t, gateway, source, model, priced, true, APIProtocolResponses)
					off := freeze(t, gateway, source, model, priced, false, APIProtocolChatCompletions)
					on := freeze(t, gateway, source, model, priced, true, APIProtocolChatCompletions)
					require.Equal(t, model, responses.frozen, "Responses 原样转发的冻结口径不变")
					require.Equal(t, target, on.frozen)
					require.Equal(t, off, on)
					require.NoError(t, on.err)
				})
			}
		}
	}

	// 只给原名定价时：默认按请求名计费的渠道不受影响；按上游模型计费的渠道缺少目标模型价，
	// 与关闭透传时一样在转发前拒绝（缺价不得放行）。
	// 内置价目里 gpt-5.4 没有缓存写入价，不算完整定价。
	raw, err := os.ReadFile("../../resources/model-pricing/model_prices_and_context_window.json")
	require.NoError(t, err)
	pricing = &PricingService{}
	pricing.pricingData, err = pricing.parsePricingData(raw)
	require.NoError(t, err)
	for source, wantRefused := range map[string]bool{BillingModelSourceChannelMapped: false, BillingModelSourceRequested: false, BillingModelSourceUpstream: true} {
		for _, passthrough := range []bool{false, true} {
			got := freeze(t, "openai", source, "gpt-5.1", []string{"gpt-5.1"}, passthrough, APIProtocolChatCompletions)
			if wantRefused {
				require.ErrorIs(t, got.err, ErrModelPricingUnavailable)
			} else {
				require.NoError(t, got.err)
			}
		}
	}
}
