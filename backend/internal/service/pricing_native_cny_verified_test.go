package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestVerifiedNativeCNYQuotesAndUsage(t *testing.T) {
	b := newNativeBillingTest(t)
	now := time.Now()
	for _, tc := range []struct {
		model                            string
		input, output, read, short, long float64
	}{
		{"qwen4-max", 10, 30, .50, 12.5, 20},
		{"MiniMax-M4", 5, 20, .30, 0, 0},
		{"minimax-m4-highspeed", 10, 40, .60, 0, 0},
		{"MiniMax-M3.1-Flash", 1, 4, .10, 0, 0},
		{"sensenova-6.9-flash", 1, 4, .10, 0, 0},
		{"kimi-k3.1-pro", 13, 68, 1.30, 13, 26},
		{"kimi-k3.1-pro-highspeed", 26, 136, 1.30, 26, 52},
	} {
		t.Run(tc.model, func(t *testing.T) {
			quote := b.ModelDefaultPricingAt(tc.model, now)
			require.True(t, quote.Found)
			require.True(t, quote.NativeCNY)
			require.Equal(t, "CNY", quote.Currency)
			require.InDelta(t, tc.input, quote.InputPrice*1e6, 1e-10)
			require.InDelta(t, tc.output, quote.OutputPrice*1e6, 1e-10)
			require.NotNil(t, quote.CacheReadPrice)
			require.InDelta(t, tc.read, *quote.CacheReadPrice*1e6, 1e-10)
			body, err := json.Marshal(quote)
			require.NoError(t, err)
			require.Contains(t, string(body), `"native_source_kind":"verified"`)
			require.True(t, b.HasIdentifiedPositiveTokenPricing(tc.model))
			if strings.HasPrefix(strings.ToLower(tc.model), "minimax-") {
				require.Contains(t, string(body), `"cache_write_as_input":true`)
				require.NotNil(t, quote.CacheWritePrice)
				require.InDelta(t, tc.input/1e6, *quote.CacheWritePrice, 1e-12)
				require.Nil(t, quote.CacheWrite1hPrice)
				cost, err := b.CalculateCost(tc.model, UsageTokens{InputTokens: 900, CacheCreationTokens: 100}, 1)
				require.NoError(t, err)
				require.InDelta(t, tc.input/1000, cost.ActualCost, 1e-12)
				return
			}
			if tc.long == 0 {
				require.Nil(t, quote.CacheWritePrice)
				_, err = b.CalculateCost(tc.model, UsageTokens{CacheCreationTokens: 1}, 1)
				require.ErrorIs(t, err, ErrModelPricingUnavailable)
				return
			}
			require.NotNil(t, quote.CacheWritePrice)
			require.NotNil(t, quote.CacheWrite1hPrice)
			require.InDelta(t, tc.short, *quote.CacheWritePrice*1e6, 1e-10)
			require.InDelta(t, tc.long, *quote.CacheWrite1hPrice*1e6, 1e-10)
			frozen := cloneRequestBillingService(b)
			resolver := NewModelPricingResolver(nil, frozen)
			sched, err := frozen.ResolveContextPricingSchedule(context.Background(), resolver, ContextPricingScheduleInput{Model: tc.model})
			require.NoError(t, err)
			require.NotNil(t, sched)
			require.Len(t, sched.Tiers, 1)
			require.NotNil(t, sched.Tiers[0].CacheWrite1h)
			require.InDelta(t, tc.long, *sched.Tiers[0].CacheWrite1h*1e6, 1e-10)
			for _, usage := range []UsageTokens{{CacheCreationTokens: 1000, CacheCreation5mTokens: 400, CacheCreation1hTokens: 600}, {CacheCreationTokens: 1000, CacheCreation1hTokens: 600}, {CacheCreation5mTokens: 400, CacheCreation1hTokens: 600}} {
				cost, err := frozen.CalculateCostUnified(CostInput{Ctx: context.Background(), Model: tc.model, Tokens: usage, RateMultiplier: 1, Resolver: resolver})
				require.NoError(t, err)
				require.InDelta(t, (tc.short*400+tc.long*600)/1e6, cost.ActualCost, 1e-12)
				require.Len(t, cost.PricingItems, 2)
				require.Equal(t, 400.0, cost.PricingItems[0].Usage)
				require.Equal(t, 600.0, cost.PricingItems[1].Usage)
				require.InDelta(t, cost.CacheCreationCost, cost.PricingItems[0].Subtotal+cost.PricingItems[1].Subtotal, 1e-12)
			}
		})
	}
}

func TestVerifiedNativeCNYMiniMaxWritePolicy(t *testing.T) {
	b := newNativeBillingTest(t)
	card := &NativeCNYCard{Provider: "minimax-cn", ModelID: "MiniMax-M4", Source: "remote",
		NativeRates: NativeRates{Input: float64Ptr(6), Output: float64Ptr(24), CacheRead: float64Ptr(.4), CacheWrite: float64Ptr(0)}}
	b.pricingService.nativeCNYCards[nativeModelKey(card.ModelID)] = card
	q := b.ModelDefaultPricingAt(card.ModelID, time.Now())
	require.NotNil(t, q.CacheWritePrice)
	require.Zero(t, *q.CacheWritePrice)
	require.False(t, q.CacheWriteAsInput)
	other := &NativeCNYCard{ModelID: "MiniMax-M4-unknown", NativeRates: NativeRates{Input: float64Ptr(6)}}
	require.Nil(t, other.ratesAt(0, time.Now()).CacheWrite)
}

func TestVerifiedNativeCNYReferenceAndRetirement(t *testing.T) {
	b := newNativeBillingTest(t)
	p := b.pricingService
	p.pricingData = map[string]*LiteLLMModelPricing{"kimi-k3.1-pro": {InputCostPerToken: 2e-6}, "minimax-m4": {InputCostPerToken: 1e-6}}
	p.nativeCNYCards["minimaxm4"] = &NativeCNYCard{ModelID: "MiniMax-M4", Retired: true}
	s := &ModelPlazaService{pricingService: p}
	refs := s.ReferenceModels(context.Background(), nil)
	var kimi *ChannelModelPricing
	for _, m := range refs {
		require.NotEqual(t, "minimax-m4", strings.ToLower(m.Name))
		if m.Name == "kimi-k3.1-pro" {
			kimi = m.Pricing
		}
	}
	require.NotNil(t, kimi)
	require.Equal(t, "CNY", kimi.Currency)
	require.NotNil(t, kimi.CacheWrite1hPrice)
	require.InDelta(t, 26e-6, *kimi.CacheWrite1hPrice, 1e-12)
	require.Equal(t, len(refs), p.GetPricingControlStatus()["cny_model_count"])
}

func TestVerifiedNativeCNYMissingRemoteTTL(t *testing.T) {
	b := newNativeBillingTest(t)
	p := b.pricingService
	incomplete := &NativeCNYCard{ModelID: "kimi-k3.1-pro", Source: "remote", NativeRates: NativeRates{Input: float64Ptr(14), Output: float64Ptr(69), CacheWrite: float64Ptr(14), CacheRead: float64Ptr(1.4)}}
	p.nativeCNYCards["kimik31pro"] = incomplete
	q := b.ModelDefaultPricingAt(incomplete.ModelID, time.Now())
	require.Equal(t, "verified", q.NativeSourceKind)
	require.InDelta(t, 13e-6, q.InputPrice, 1e-12)
	require.NotNil(t, q.CacheWrite1hPrice)
	require.InDelta(t, 26e-6, *q.CacheWrite1hPrice, 1e-12)
	incomplete.CacheWrite1h = float64Ptr(28)
	q = b.ModelDefaultPricingAt(incomplete.ModelID, time.Now())
	require.Equal(t, "primary", q.NativeSourceKind)
	require.InDelta(t, 28e-6, *q.CacheWrite1hPrice, 1e-12)
}

func TestVerifiedNativeCNYTierTTL(t *testing.T) {
	b := newNativeBillingTest(t)
	card := b.pricingService.nativeCNYCards["glmtest"]
	card.CacheWrite = float64Ptr(5)
	card.Tiers[0].CacheWrite1h = float64Ptr(12)
	r := NewModelPricingResolver(nil, b)
	resolved := r.Resolve(context.Background(), PricingInput{Model: "glm-test"})
	resolved.Intervals = []PricingInterval{{MinTokens: 100, CacheWriteMultiplier: float64Ptr(2)}}
	usage := UsageTokens{InputTokens: 110, CacheCreationTokens: 20, CacheCreation1hTokens: 20}
	priced, err := r.tokenPricingForUsage(resolved, 130, usage, time.Now())
	require.NoError(t, err)
	require.InDelta(t, 20*24e-6, b.computeCacheCreationCost(priced, usage, priced.CacheCreationPricePerToken, 1), 1e-12)
}
