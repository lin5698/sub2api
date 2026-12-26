//go:build unit

package service

import (
	"context"
	"os"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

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
