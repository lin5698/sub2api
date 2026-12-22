//go:build unit

package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestNativeCNYMiniMaxInheritance(t *testing.T) {
	const m4 = "MiniMax-M4"
	const estimate = `{"input":0.7491,"output":2.9963,"cache_read":0.0449}`
	const fresh = `{"currency":"CNY","input":6,"output":24,"cache_read":0.4}`
	ctx := context.Background()
	for _, tc := range []struct {
		name, model, remote      string
		manual, disabled, reject bool
		currency, source         string
		input, output, read      float64
	}{
		{name: "model only inherits native rates", model: m4, remote: estimate, currency: "CNY", input: 5, output: 20, read: 0.30},
		{name: "explicit USD override remains manual", model: m4, remote: estimate, manual: true, currency: "USD", source: "manual", input: 1, output: 4, read: 0.1},
		{name: "fresh native quote wins", model: m4, remote: fresh, currency: "CNY", source: "remote", input: 6, output: 24, read: 0.4},
		{name: "native disabled", model: m4, remote: estimate, disabled: true, currency: "USD", source: "fallback", input: 0.8, output: 3.1, read: 0.05},
		{name: "unpriced sibling fails preflight", model: "MiniMax-M4-unknown", remote: estimate, reject: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			billing := newNativeBillingTest(t)
			svc := billing.pricingService
			cards, err := parseNativeCNYCatalog([]byte(`{"minimax-cn":{"currency":"CNY","models":{"MiniMax-M3":{"cost":{"currency":"CNY","input":3,"output":6}},"MiniMax-M4":{"cost":`+tc.remote+`}}}}`), "remote", time.Now())
			require.NoError(t, err)
			require.Contains(t, cards, "minimaxm3")
			svc.nativeCNYCards = cards
			if tc.disabled {
				require.NoError(t, svc.UpdateControls(ctx, PricingControls{}))
			}
			group := &Group{ID: 108, Platform: PlatformOpenAI, RateMultiplier: 1.5, Status: StatusActive}
			row := &ChannelModelPricing{ChannelID: 7, Platform: group.Platform, Models: []string{tc.model}, BillingMode: BillingModeToken, Currency: "USD"}
			if tc.manual {
				in, out, read := 1e-6, 4e-6, 0.1e-6
				row.InputPrice, row.OutputPrice, row.CacheReadPrice = &in, &out, &read
			}
			cache := newEmptyChannelCache()
			cache.channelByGroupID[group.ID] = &Channel{ID: 7, Status: StatusActive, RestrictModels: true, BillingModelSource: BillingModelSourceRequested}
			cache.groupPlatform[group.ID] = group.Platform
			cache.pricingByGroupModel[channelModelKey{groupID: group.ID, platform: group.Platform, model: strings.ToLower(tc.model)}] = row
			channels := newTestChannelServiceWithCache(t, cache)
			require.False(t, channels.IsModelRestricted(ctx, group.ID, tc.model))
			require.True(t, channels.IsModelRestricted(ctx, group.ID, "MiniMax-M3"))
			deps := inflightEstimateDeps{billing: billing, resolver: NewModelPricingResolver(channels, billing)}
			req := InflightEstimateRequest{Kind: InflightEstimateToken, Model: tc.model}
			_, request, err := deps.prepareRequestBilling(ctx, &APIKey{GroupID: &group.ID, Group: group}, req)
			require.NoError(t, err)
			err = request.validateRequestPricing(req)
			if tc.reject {
				require.ErrorIs(t, err, ErrModelPricingUnavailable)
				return
			}
			require.NoError(t, err)
			mapping, err := request.MappingFor(group.ID)
			require.NoError(t, err)
			require.Equal(t, int64(7), mapping.ChannelID)
			scope, err := request.ScopeFor(group.ID, mapping.MappedModel, "")
			require.NoError(t, err)
			quote, err := request.PricingFor(scope)
			require.NoError(t, err)
			require.Equal(t, 1.5, quote.EffectiveMultiplier())
			usage := OpenAIUsage{InputTokens: 12000, CacheReadInputTokens: 2000, OutputTokens: 1000}
			cost, err := quote.Calculate(CostInput{Tokens: usage.billingUsageTokens()})
			require.NoError(t, err)
			require.Equal(t, tc.currency, cost.PricingCurrency)
			if tc.source != "" {
				require.Equal(t, tc.source, cost.PricingSource)
			} else {
				require.NotEmpty(t, cost.PricingSource)
				require.NotEqual(t, "remote", cost.PricingSource)
				require.NotNil(t, cost.PricingSnapshot.NativeCard)
			}
			require.InDelta(t, tc.input*0.01, cost.InputCost, 1e-12)
			require.InDelta(t, tc.output*0.001, cost.OutputCost, 1e-12)
			require.InDelta(t, tc.read*0.002, cost.CacheReadCost, 1e-12)
			require.InDelta(t, (tc.input*0.01+tc.output*0.001+tc.read*0.002)*1.5, cost.ActualCost, 1e-12)
			if tc.currency == "CNY" {
				usage.CacheCreationInputTokens = 100
				for _, tokens := range []UsageTokens{
					usage.billingUsageTokens(),
					ClaudeUsage{InputTokens: 9900, CacheReadInputTokens: 2000, CacheCreationInputTokens: 100, OutputTokens: 1000}.billingUsageTokens(),
				} {
					withWrites, err := quote.Calculate(CostInput{Tokens: tokens})
					require.NoError(t, err)
					require.InDelta(t, tc.input*100/1e6, withWrites.CacheCreationCost, 1e-12)
					require.InDelta(t, cost.ActualCost, withWrites.ActualCost, 1e-12)
				}
			}
		})
	}
}
