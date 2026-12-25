//go:build unit

package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

// plazaPricingLocation 是广场定价测试使用的时区；加载失败时退回 UTC（时点仍是固定值）。
func plazaPricingLocation() *time.Location {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return time.UTC
	}
	return loc
}

// fixedOffPeakPricingAt 是固定的 DeepSeek 低谷时点：北京时间 2026-08-24（周一）03:00。
// 峰谷规则下倍率为 1，用于让展示价断言不随跑测试的钟点变化。
func fixedOffPeakPricingAt() time.Time {
	return time.Date(2026, 8, 24, 3, 0, 0, 0, plazaPricingLocation())
}

// fixedPeakPricingAt 是固定的 DeepSeek 高峰时点：北京时间 2026-08-24（周一）10:00，
// 落在官方高峰窗口 09:00-12:00 内，倍率为 2。
func fixedPeakPricingAt() time.Time {
	return time.Date(2026, 8, 24, 10, 0, 0, 0, plazaPricingLocation())
}

// newPlazaService 构造 ListGroups 测试用的 ModelPlazaService（不接计费服务：展示定价原样透传）。
func newPlazaService(channels []Channel, groups []Group, pricing *PricingService) *ModelPlazaService {
	repo := &mockChannelRepository{
		listAllFn: func(ctx context.Context) ([]Channel, error) { return channels, nil },
	}
	return NewModelPlazaService(repo, &stubGroupRepoForAvailable{activeGroups: groups}, pricing, nil, nil, nil)
}

func plazaPricedChannel(id int64, name string, groupIDs []int64, platform string, models ...string) Channel {
	return Channel{
		ID:       id,
		Name:     name,
		Status:   StatusActive,
		GroupIDs: groupIDs,
		ModelPricing: []ChannelModelPricing{{
			Platform:    platform,
			Models:      models,
			BillingMode: BillingModeToken,
			InputPrice:  testPtrFloat64(3e-6),
			OutputPrice: testPtrFloat64(1.5e-5),
		}},
	}
}

func TestListPlazaGroups_GroupCentricAggregation(t *testing.T) {
	// 两个渠道挂同一分组:模型并入同一 PlazaGroup;无模型的分组不返回。
	channels := []Channel{
		plazaPricedChannel(1, "chA", []int64{10}, "anthropic", "claude-sonnet"),
		plazaPricedChannel(2, "chB", []int64{10}, "anthropic", "claude-opus"),
	}
	groups := []Group{
		{ID: 10, Name: "g-main", Description: "desc", Platform: "anthropic", RateMultiplier: 1},
		{ID: 20, Name: "g-empty", Platform: "anthropic", RateMultiplier: 0.5},
	}
	svc := newPlazaService(channels, groups, nil)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1, "无模型的分组不应返回")
	require.Equal(t, int64(10), out[0].ID)
	require.Equal(t, "desc", out[0].Description)
	require.Len(t, out[0].Models, 2)
	// 组内模型按名称排序
	require.Equal(t, "claude-opus", out[0].Models[0].Name)
	require.Equal(t, "claude-sonnet", out[0].Models[1].Name)
}

func TestListPlazaGroups_Fable51HasNoImplicitReasoningMultiplier(t *testing.T) {
	ch := plazaPricedChannel(1, "ch", []int64{10}, "anthropic", "claude-fable-5-1")
	svc := newPlazaService([]Channel{ch}, []Group{{ID: 10, Platform: "anthropic"}}, nil)
	groups, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, groups, 1)
	require.Len(t, groups[0].Models, 1)
	require.Empty(t, groups[0].Models[0].Pricing.ReasoningEffortMultipliers)
}

func TestListPlazaGroups_DedupFirstWinsWithPricingUpgrade(t *testing.T) {
	// 同名模型:先见者胜;仅当已存条目无定价而新条目有定价时升级替换。
	unpriced := Channel{
		ID: 1, Name: "alpha", Status: StatusActive, GroupIDs: []int64{10},
		// mapping-only → SupportedModels 产出无定价条目
		ModelMapping: map[string]map[string]string{
			"anthropic": {"claude-sonnet": "claude-sonnet"},
		},
	}
	priced := plazaPricedChannel(2, "beta", []int64{10}, "anthropic", "claude-sonnet")
	groups := []Group{{ID: 10, Name: "g", Platform: "anthropic", RateMultiplier: 1}}

	// alpha(无价)按名称序先于 beta(有价):先见者无价,应被有价条目升级。
	svc := newPlazaService([]Channel{priced, unpriced}, groups, nil)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Len(t, out[0].Models, 1)
	require.NotNil(t, out[0].Models[0].Pricing, "无价条目应被有价条目升级")
	require.NotNil(t, out[0].Models[0].Pricing.InputPrice)
}

func TestListPlazaGroups_PlatformIsolation(t *testing.T) {
	// 渠道同时有 anthropic/openai 定价,anthropic 分组只应看到 anthropic 模型。
	ch := Channel{
		ID: 1, Name: "multi", Status: StatusActive, GroupIDs: []int64{10, 20},
		ModelPricing: []ChannelModelPricing{
			{Platform: "anthropic", Models: []string{"claude-sonnet"}, InputPrice: testPtrFloat64(3e-6)},
			{Platform: "openai", Models: []string{"gpt-5"}, InputPrice: testPtrFloat64(2e-6)},
		},
	}
	groups := []Group{
		{ID: 10, Name: "g-claude", Platform: "anthropic", RateMultiplier: 1},
		{ID: 20, Name: "g-gpt", Platform: "openai", RateMultiplier: 1},
	}
	svc := newPlazaService([]Channel{ch}, groups, nil)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 2)
	byName := map[string][]PlazaModel{}
	for _, g := range out {
		byName[g.Name] = g.Models
	}
	require.Len(t, byName["g-claude"], 1)
	require.Equal(t, "claude-sonnet", byName["g-claude"][0].Name)
	require.Len(t, byName["g-gpt"], 1)
	require.Equal(t, "gpt-5", byName["g-gpt"][0].Name)
}

func TestListPlazaGroups_CompositeIncludesConfiguredConcretePlatforms(t *testing.T) {
	anthropicPrice := 3e-6
	openAIPrice := 2e-6
	ch := Channel{
		ID: 1, Name: "multi", Status: StatusActive, GroupIDs: []int64{10},
		ModelPricing: []ChannelModelPricing{
			{Platform: PlatformAnthropic, Models: []string{"shared-model"}, InputPrice: &anthropicPrice},
			{Platform: PlatformOpenAI, Models: []string{"shared-model"}, InputPrice: &openAIPrice},
			{Platform: "", Models: []string{"empty-platform"}},
			{Platform: PlatformComposite, Models: []string{"nested-composite"}},
			{Platform: "unknown-platform", Models: []string{"unknown-platform"}},
		},
	}
	groups := []Group{{ID: 10, Name: "composite", Platform: PlatformComposite, RateMultiplier: 1}}

	out, err := newPlazaService([]Channel{ch}, groups, nil).ListGroups(context.Background())

	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Len(t, out[0].Models, 2, "only concrete platforms are included and same-named models remain distinct")
	require.Equal(t, PlatformAnthropic, out[0].Models[0].Platform)
	require.Equal(t, PlatformOpenAI, out[0].Models[1].Platform)
	require.InDelta(t, anthropicPrice, *out[0].Models[0].Pricing.InputPrice, 1e-12)
	require.InDelta(t, openAIPrice, *out[0].Models[1].Pricing.InputPrice, 1e-12)
}

func TestListPlazaGroups_CompositeResolverUsesModelPlatform(t *testing.T) {
	ctx := context.Background()
	ch := Channel{
		ID: 1, Name: "multi", Status: StatusActive, GroupIDs: []int64{10},
		ModelPricing: []ChannelModelPricing{
			{Platform: PlatformAnthropic, Models: []string{"shared-request"}, BillingMode: BillingModePerRequest, PerRequestPrice: testPtrFloat64(7)},
			{Platform: PlatformOpenAI, Models: []string{"shared-request"}, BillingMode: BillingModePerRequest, PerRequestPrice: testPtrFloat64(2)},
			{Platform: PlatformAnthropic, Models: []string{"shared-token"}, BillingMode: BillingModePerRequest},
			{Platform: PlatformOpenAI, Models: []string{"shared-token"}, BillingMode: BillingModeToken, InputPrice: testPtrFloat64(2e-6), OutputPrice: testPtrFloat64(4e-6), CacheWritePrice: testPtrFloat64(0), CacheReadPrice: testPtrFloat64(0)},
		},
	}
	groups := []Group{{ID: 10, Platform: PlatformComposite, RateMultiplier: 1}}
	svc := newPlazaServiceWithBilling([]Channel{ch}, groups, map[int64]string{10: PlatformComposite}, nil)
	t.Run("catalogue", func(t *testing.T) {
		out, err := svc.ListGroups(ctx)
		require.NoError(t, err)
		require.Len(t, out, 1)
		prices := map[string]float64{}
		for _, m := range out[0].Models {
			if m.Name == "shared-request" && !m.ReferenceOnly {
				require.NotNil(t, m.Pricing.PerRequestPrice)
				prices[m.Platform] = *m.Pricing.PerRequestPrice
			}
		}
		require.Equal(t, map[string]float64{PlatformAnthropic: 7, PlatformOpenAI: 2}, prices)
	})
	t.Run("estimate eligibility", func(t *testing.T) {
		out, err := svc.listGroups(ctx, groups, PlatformOpenAI, "shared-token")
		require.NoError(t, err)
		require.Len(t, out, 1)
		require.Len(t, out[0].Models, 1)
		m := out[0].Models[0]
		require.False(t, m.ReferenceOnly, "another platform's missing price must not block this model")
		require.Equal(t, BillingModeToken, m.Pricing.BillingMode)
		require.InDelta(t, 2e-6, *m.Pricing.InputPrice, 1e-12)
	})
}

func TestListPlazaGroups_CompositeAndOrdinaryGroupsDoNotLeakPlatforms(t *testing.T) {
	ch := Channel{
		ID: 1, Name: "multi", Status: StatusActive, GroupIDs: []int64{10, 20},
		ModelPricing: []ChannelModelPricing{
			{Platform: PlatformAnthropic, Models: []string{"claude-sonnet"}, InputPrice: testPtrFloat64(3e-6)},
			{Platform: PlatformOpenAI, Models: []string{"gpt-5"}, InputPrice: testPtrFloat64(2e-6)},
		},
	}
	groups := []Group{
		{ID: 10, Name: "anthropic-only", Platform: PlatformAnthropic, RateMultiplier: 1},
		{ID: 20, Name: "composite", Platform: PlatformComposite, RateMultiplier: 1},
	}

	out, err := newPlazaService([]Channel{ch}, groups, nil).ListGroups(context.Background())

	require.NoError(t, err)
	require.Len(t, out, 2)
	byName := map[string]PlazaGroup{}
	for _, group := range out {
		byName[group.Name] = group
	}
	require.Len(t, byName["anthropic-only"].Models, 1)
	require.Equal(t, []PlazaModel{{
		Name: "claude-sonnet", Platform: PlatformAnthropic, Pricing: byName["anthropic-only"].Models[0].Pricing,
	}}, byName["anthropic-only"].Models)
	require.Len(t, byName["composite"].Models, 2)
	require.Equal(t, []string{"claude-sonnet", "gpt-5"}, []string{
		byName["composite"].Models[0].Name,
		byName["composite"].Models[1].Name,
	})
	require.Equal(t, []string{PlatformAnthropic, PlatformOpenAI}, []string{
		byName["composite"].Models[0].Platform,
		byName["composite"].Models[1].Platform,
	})
}

func TestListPlazaGroups_InactiveChannelSkipped(t *testing.T) {
	inactive := plazaPricedChannel(1, "off", []int64{10}, "anthropic", "claude-sonnet")
	inactive.Status = "inactive"
	groups := []Group{{ID: 10, Name: "g", Platform: "anthropic", RateMultiplier: 1}}
	svc := newPlazaService([]Channel{inactive}, groups, nil)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Empty(t, out)
}

func TestListPlazaGroups_SortedByRateMultiplierAsc(t *testing.T) {
	channels := []Channel{
		plazaPricedChannel(1, "ch", []int64{10, 20, 30}, "anthropic", "claude-sonnet"),
	}
	groups := []Group{
		{ID: 10, Name: "b-standard", Platform: "anthropic", RateMultiplier: 1},
		{ID: 20, Name: "a-standard", Platform: "anthropic", RateMultiplier: 1},
		{ID: 30, Name: "cheap", Platform: "anthropic", RateMultiplier: 0.5},
	}
	svc := newPlazaService(channels, groups, nil)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 3)
	require.Equal(t, "cheap", out[0].Name, "倍率低者在前")
	require.Equal(t, "a-standard", out[1].Name, "同倍率按名称")
	require.Equal(t, "b-standard", out[2].Name)
}

func TestListPlazaGroups_OfficialPricingFill(t *testing.T) {
	pricingSvc := newStubPricingServiceFromMap(map[string]*LiteLLMModelPricing{
		"claude-sonnet": {
			Mode:                                "chat",
			InputCostPerToken:                   3e-6,
			OutputCostPerToken:                  1.5e-5,
			CacheCreationInputTokenCost:         3.75e-6,
			CacheCreationInputTokenCostAbove1hr: 6e-6,
			CacheReadInputTokenCost:             3e-7,
		},
		"token-absent": {Mode: "image_generation", TokenPricingAbsent: true, OutputCostPerImage: 0.04},
	})
	channels := []Channel{
		plazaPricedChannel(1, "ch", []int64{10}, "anthropic", "claude-sonnet", "unknown-model", "token-absent"),
	}
	groups := []Group{{ID: 10, Name: "g", Platform: "anthropic", RateMultiplier: 1}}
	svc := newPlazaService(channels, groups, pricingSvc)
	// 官方价与计费同源：需要计费服务与解析器（官方参考不查渠道，解析器无需渠道服务）。
	svc.billingService = NewBillingService(&config.Config{}, pricingSvc)
	svc.resolver = NewModelPricingResolver(nil, svc.billingService)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Len(t, out[0].Models, 3)

	byName := map[string]PlazaModel{}
	for _, m := range out[0].Models {
		byName[m.Name] = m
	}
	// 命中:填充完整官方价(含 1h 缓存写入)
	official := byName["claude-sonnet"].OfficialPricing
	require.NotNil(t, official)
	require.InDelta(t, 3e-6, *official.InputPrice, 1e-12)
	require.InDelta(t, 6e-6, *official.CacheWrite1hPrice, 1e-12)
	require.InDelta(t, 3e-7, *official.CacheReadPrice, 1e-12)
	// 未命中:nil(GetModelPricing 的 claude 系列模糊匹配对非 claude 名不生效)
	require.Nil(t, byName["unknown-model"].OfficialPricing)
	// TokenPricingAbsent 条目不作为官方 token 价展示
	require.Nil(t, byName["token-absent"].OfficialPricing)
}

func TestListPlazaGroups_GroupImagePriceOverridesChannelPricing(t *testing.T) {
	// 图片计费模型:档位价按实收口径合成(分组图片价 > 渠道档位价 > 渠道默认按次价),
	// 分组独立倍率字段透传;未配图片价的分组保持渠道定价原样。
	perReq := 0.2
	tier4K := 0.3
	imgPrice := 0.02
	channels := []Channel{{
		ID: 1, Name: "img-ch", Status: StatusActive, GroupIDs: []int64{10, 20},
		ModelPricing: []ChannelModelPricing{{
			Platform:        "openai",
			Models:          []string{"gpt-image-2"},
			BillingMode:     BillingModeImage,
			PerRequestPrice: &perReq,
			Intervals:       []PricingInterval{{TierLabel: "4K", PerRequestPrice: &tier4K}},
		}},
	}}
	groups := []Group{
		{ID: 10, Name: "g-media", Platform: "openai", RateMultiplier: 1,
			ImagePrice1K: &imgPrice, ImageRateIndependent: true, ImageRateMultiplier: 1,
			VideoRateIndependent: true, VideoRateMultiplier: 0.7},
		{ID: 20, Name: "g-plain", Platform: "openai", RateMultiplier: 0.1},
	}
	svc := newPlazaService(channels, groups, nil)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 2)
	byName := map[string]PlazaGroup{}
	for _, g := range out {
		byName[g.Name] = g
	}

	media := byName["g-media"]
	require.True(t, media.ImageRateIndependent)
	require.True(t, media.VideoRateIndependent)
	require.InDelta(t, 0.7, media.VideoRateMultiplier, 1e-9)
	require.InDelta(t, 1.0, media.ImageRateMultiplier, 1e-9)
	require.Len(t, media.Models, 1)
	p := media.Models[0].Pricing
	require.NotNil(t, p)
	require.Len(t, p.Intervals, 3)
	tierPrices := map[string]float64{}
	for _, iv := range p.Intervals {
		require.NotNil(t, iv.PerRequestPrice)
		tierPrices[iv.TierLabel] = *iv.PerRequestPrice
	}
	require.InDelta(t, 0.02, tierPrices["1K"], 1e-9, "1K 用分组图片价")
	require.InDelta(t, 0.2, tierPrices["2K"], 1e-9, "2K 分组未配,回落渠道默认按次价")
	require.InDelta(t, 0.3, tierPrices["4K"], 1e-9, "4K 分组未配,回落渠道档位价")

	plain := byName["g-plain"]
	require.False(t, plain.ImageRateIndependent)
	require.False(t, plain.VideoRateIndependent)
	require.Len(t, plain.Models, 1)
	pp := plain.Models[0].Pricing
	require.NotNil(t, pp)
	require.Len(t, pp.Intervals, 1, "未配分组图片价:渠道定价原样")
	require.InDelta(t, 0.2, *pp.PerRequestPrice, 1e-9)

	// 合成为克隆,渠道原始定价不被修改
	require.Len(t, channels[0].ModelPricing[0].Intervals, 1)
}

func TestListPlazaGroups_GroupImageTiersOverrideModelTiers(t *testing.T) {
	groupImage1K, groupImage2K, groupImage4K := 0.05, 0.055, 0.06
	model1K, model2K, model4K := 0.05, 0.075, 0.1
	channels := []Channel{{
		ID: 1, Name: "img-ch", Status: StatusActive, GroupIDs: []int64{10},
		ModelPricing: []ChannelModelPricing{{
			Platform:        "openai",
			Models:          []string{"yeahzi-image"},
			BillingMode:     BillingModeImage,
			PerRequestPrice: testPtrFloat64(0.2),
		}},
	}}
	groups := []Group{{
		ID: 10, Name: "g", Platform: "openai", RateMultiplier: 1,
		ImagePrice1K: &groupImage1K, ImagePrice2K: &groupImage2K, ImagePrice4K: &groupImage4K,
		ModelPricing: []ChannelModelPricing{{
			Platform:        "openai",
			Models:          []string{"yeahzi-image"},
			BillingMode:     BillingModeImage,
			PerRequestPrice: testPtrFloat64(0.1),
			Intervals: []PricingInterval{
				{TierLabel: "1K", PerRequestPrice: &model1K},
				{TierLabel: "2K", PerRequestPrice: &model2K},
				{TierLabel: "4K", PerRequestPrice: &model4K},
			},
		}},
	}}

	s := newPlazaServiceWithBilling(channels, groups, map[int64]string{10: PlatformOpenAI}, nil)
	out, err := s.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Len(t, out[0].Models, 1)
	p := out[0].Models[0].Pricing
	require.Equal(t, BillingModeImage, p.BillingMode)
	require.Len(t, p.Intervals, 3)
	tierPrices := map[string]float64{}
	for _, iv := range p.Intervals {
		require.NotNil(t, iv.PerRequestPrice)
		tierPrices[iv.TierLabel] = *iv.PerRequestPrice
	}
	require.InDelta(t, 0.05, tierPrices["1K"], 1e-9)
	require.InDelta(t, groupImage2K, tierPrices["2K"], 1e-9)
	require.InDelta(t, groupImage4K, tierPrices["4K"], 1e-9)
}

func TestListPlazaGroups_GroupImageTiersMatchLockedCharge(t *testing.T) {
	f := newSharedLockedFixture(t, false, false)
	g := f.group
	g.ImagePrice1K = testPtrFloat64(0.2)
	g.ModelPricing = []ChannelModelPricing{{
		Platform: g.Platform, Models: []string{"client-model"},
		BillingMode: BillingModeImage, PerRequestPrice: testPtrFloat64(0.1),
	}}
	ctx := f.lockedContext(t, "claude-sonnet-4")
	result := sharedLockedResult("claude-sonnet-4")
	result.ImageCount, result.ImageSize = 1, "1K"
	require.NoError(t, f.svc.RecordUsage(ctx, f.input(result)))
	require.NotNil(t, f.ledger.lastCmd)
	require.InDelta(t, 0.2, f.ledger.lastCmd.BalanceCost, 1e-12)

	ch := plazaPricedChannel(1, "img-ch", []int64{g.ID}, g.Platform, "client-model")
	s := newPlazaServiceWithBilling([]Channel{ch}, []Group{*g}, map[int64]string{g.ID: g.Platform}, nil)
	out, err := s.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Len(t, out[0].Models, 1)
	p := out[0].Models[0].Pricing
	require.Equal(t, BillingModeImage, p.BillingMode)
	require.NotNil(t, p.PerRequestPrice)
	require.InDelta(t, 0.1, *p.PerRequestPrice, 1e-9)
	require.Len(t, p.Intervals, 3)
	require.Equal(t, "1K", p.Intervals[0].TierLabel)
	require.InDelta(t, f.ledger.lastCmd.BalanceCost, *p.Intervals[0].PerRequestPrice, 1e-12)
	require.InDelta(t, 0.1, *p.Intervals[1].PerRequestPrice, 1e-12)
	require.InDelta(t, 0.1, *p.Intervals[2].PerRequestPrice, 1e-12)
}

func TestListPlazaGroups_GroupImagePriceIgnoredForNonImageModes(t *testing.T) {
	// token 模式定价不受分组图片价影响。
	imgPrice := 0.02
	channels := []Channel{plazaPricedChannel(1, "ch", []int64{10}, "openai", "gpt-5")}
	groups := []Group{{ID: 10, Name: "g", Platform: "openai", RateMultiplier: 1, ImagePrice1K: &imgPrice}}
	svc := newPlazaService(channels, groups, nil)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	p := out[0].Models[0].Pricing
	require.NotNil(t, p)
	require.Empty(t, p.Intervals)
	require.NotNil(t, p.InputPrice)
	require.Nil(t, p.PerRequestPrice)
}

func TestListPlazaGroups_RepoErrorsPropagate(t *testing.T) {
	sentinel := errors.New("boom")
	repo := &mockChannelRepository{
		listAllFn: func(ctx context.Context) ([]Channel, error) { return nil, sentinel },
	}
	svc := NewModelPlazaService(repo, &stubGroupRepoForAvailable{}, nil, nil, nil, nil)
	out, err := svc.ListGroups(context.Background())
	require.Nil(t, out)
	require.ErrorIs(t, err, sentinel)

	svc2 := NewModelPlazaService(
		&mockChannelRepository{listAllFn: func(ctx context.Context) ([]Channel, error) { return nil, nil }},
		&stubGroupRepoForAvailable{listActiveErr: sentinel},
		nil, nil, nil, nil,
	)
	out2, err2 := svc2.ListGroups(context.Background())
	require.Nil(t, out2)
	require.ErrorIs(t, err2, sentinel)
}

// newPlazaServiceWithBilling 构造接入计费服务与解析器的广场服务：解析器的渠道服务与广场共用同一份渠道数据。
// 计费时点固定为 DeepSeek 低谷，避免展示价随跑测试的钟点（峰谷窗口）变化。
func newPlazaServiceWithBilling(channels []Channel, groups []Group, groupPlatforms map[int64]string, catalog *PricingService) *ModelPlazaService {
	return newPlazaServiceWithBillingAt(channels, groups, groupPlatforms, catalog, fixedOffPeakPricingAt())
}

// newPlazaServiceWithBillingAt 同上，但由调用方指定计费时点（用于峰谷两个方向的确定性断言）。
func newPlazaServiceWithBillingAt(channels []Channel, groups []Group, groupPlatforms map[int64]string, catalog *PricingService, at time.Time) *ModelPlazaService {
	repo := &mockChannelRepository{
		listAllFn: func(ctx context.Context) ([]Channel, error) { return channels, nil },
		getGroupPlatformsFn: func(ctx context.Context, _ []int64) (map[int64]string, error) {
			return groupPlatforms, nil
		},
	}
	cs := NewChannelService(repo, nil, nil, nil, nil)
	bs := NewBillingService(&config.Config{}, catalog)
	svc := NewModelPlazaService(repo, &stubGroupRepoForAvailable{activeGroups: groups}, catalog, bs, NewModelPricingResolver(cs, bs), nil)
	svc.pricingAt = func() time.Time { return at }
	return svc
}

func plazaModelsByName(models []PlazaModel) map[string]PlazaModel {
	out := make(map[string]PlazaModel, len(models))
	for _, m := range models {
		out[m.Name] = m
	}
	return out
}

func TestListGroups_TokenLadderFollowsGroupToggle(t *testing.T) {
	// 同一渠道挂开启/关闭阶梯的两个分组：实付档位随分组开关，官方阶梯不受影响。
	channels := []Channel{{
		ID: 1, Name: "ch", Status: StatusActive, GroupIDs: []int64{10, 20},
		ModelPricing: []ChannelModelPricing{{Platform: PlatformOpenAI, Models: []string{"gpt-5.4"}, BillingMode: BillingModeToken}},
	}}
	groups := []Group{
		{ID: 10, Name: "on", Platform: PlatformOpenAI, RateMultiplier: 1, LongContextPricingEnabled: true},
		{ID: 20, Name: "off", Platform: PlatformOpenAI, RateMultiplier: 2, LongContextPricingEnabled: false},
	}
	svc := newPlazaServiceWithBilling(channels, groups, map[int64]string{10: PlatformOpenAI, 20: PlatformOpenAI},
		newStubPricingServiceFromJSON(t, openAILadderCatalogJSON))
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 2)

	on, off := out[0], out[1]
	require.True(t, on.LongContextPricingEnabled)
	require.False(t, off.LongContextPricingEnabled)

	onModel := on.Models[0]
	require.Equal(t, ContextPricingBasisWholeRequest, onModel.LongContextBasis)
	require.Len(t, onModel.Pricing.Intervals, 2)
	require.Equal(t, "≤272K", onModel.Pricing.Intervals[0].TierLabel)
	require.Equal(t, ">272K", onModel.Pricing.Intervals[1].TierLabel)
	require.InDelta(t, 2.5e-6, *onModel.Pricing.InputPrice, 1e-15)
	require.InDelta(t, 5e-6, *onModel.Pricing.Intervals[1].InputPrice, 1e-15)
	require.InDelta(t, 22.5e-6, *onModel.Pricing.Intervals[1].OutputPrice, 1e-15)
	require.InDelta(t, 5e-6, *onModel.Pricing.Intervals[1].CacheWritePrice, 1e-15)
	require.InDelta(t, 0.5e-6, *onModel.Pricing.Intervals[1].CacheReadPrice, 1e-15)

	offModel := off.Models[0]
	require.Empty(t, offModel.LongContextBasis)
	require.Empty(t, offModel.Pricing.Intervals)
	require.InDelta(t, 2.5e-6, *offModel.Pricing.InputPrice, 1e-15)

	for _, m := range []PlazaModel{onModel, offModel} {
		require.NotNil(t, m.OfficialPricing)
		require.Len(t, m.OfficialPricing.Intervals, 2, "官方阶梯不受分组开关影响")
		require.InDelta(t, 5e-6, *m.OfficialPricing.Intervals[1].InputPrice, 1e-15)
		require.InDelta(t, 2.5e-6, *m.OfficialPricing.InputPrice, 1e-15)
	}
}

func TestListGroups_GeminiCatalogLadderShownWholeRequest(t *testing.T) {
	channels := []Channel{{
		ID: 1, Name: "ch", Status: StatusActive, GroupIDs: []int64{10},
		ModelMapping: map[string]map[string]string{PlatformGemini: {"gemini-2.5-pro": "gemini-2.5-pro"}},
	}}
	groups := []Group{{ID: 10, Name: "g", Platform: PlatformGemini, RateMultiplier: 1, LongContextPricingEnabled: true}}
	svc := newPlazaServiceWithBilling(channels, groups, map[int64]string{10: PlatformGemini},
		newStubPricingServiceFromJSON(t, geminiLadderCatalogJSON))
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	m := out[0].Models[0]
	require.Equal(t, ContextPricingBasisWholeRequest, m.LongContextBasis)
	require.Len(t, m.Pricing.Intervals, 2)
	require.Equal(t, "≤200K", m.Pricing.Intervals[0].TierLabel)
	require.Equal(t, ">200K", m.Pricing.Intervals[1].TierLabel)
	require.InDelta(t, 2.5e-6, *m.Pricing.Intervals[1].InputPrice, 1e-15)
	require.InDelta(t, 15e-6, *m.Pricing.Intervals[1].OutputPrice, 1e-15)
	// 官方参考价与实付同源：都来自目录数据的阶梯字段
	require.NotNil(t, m.OfficialPricing)
	require.Len(t, m.OfficialPricing.Intervals, 2)
}

func TestListGroups_GroupTokenCardOverridesChannelPricing(t *testing.T) {
	channels := []Channel{plazaPricedChannel(1, "ch", []int64{10}, PlatformAnthropic, "claude-sonnet-4")}
	groups := []Group{{
		ID: 10, Name: "g", Platform: PlatformAnthropic, RateMultiplier: 1, LongContextPricingEnabled: true,
		ModelPricing: []ChannelModelPricing{{Models: []string{"claude-sonnet-*"}, BillingMode: BillingModeToken, InputPrice: testPtrFloat64(1e-6)}},
	}}
	svc := newPlazaServiceWithBilling(channels, groups, map[int64]string{10: PlatformAnthropic}, nil)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	m := out[0].Models[0]
	require.InDelta(t, 1e-6, *m.Pricing.InputPrice, 1e-15, "分组价卡优先于渠道平价")
	require.InDelta(t, 15e-6, *m.Pricing.OutputPrice, 1e-15, "卡未配置的项回落目录价")
	require.Empty(t, m.Pricing.Intervals)
}

func TestListGroups_ImageModelKeepsTierSynthesisWithBilling(t *testing.T) {
	channels := []Channel{{
		ID: 1, Name: "ch", Status: StatusActive, GroupIDs: []int64{10},
		ModelPricing: []ChannelModelPricing{{
			Platform: PlatformOpenAI, Models: []string{"gpt-image-2"}, BillingMode: BillingModeImage,
			PerRequestPrice: testPtrFloat64(0.04),
		}},
	}}
	groups := []Group{{
		ID: 10, Name: "g", Platform: PlatformOpenAI, RateMultiplier: 1, LongContextPricingEnabled: true,
		ImagePrice1K: testPtrFloat64(0.02),
	}}
	svc := newPlazaServiceWithBilling(channels, groups, map[int64]string{10: PlatformOpenAI}, nil)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	m := out[0].Models[0]
	require.Equal(t, BillingModeImage, m.Pricing.BillingMode)
	require.Empty(t, m.LongContextBasis)
	require.Len(t, m.Pricing.Intervals, 3)
	require.InDelta(t, 0.02, *m.Pricing.Intervals[0].PerRequestPrice, 1e-12)
	require.InDelta(t, 0.04, *m.Pricing.Intervals[1].PerRequestPrice, 1e-12)
}

func TestListGroups_CatalogMissingStillShowsChannelFlatPricing(t *testing.T) {
	// 目录查不到的模型：计费按渠道平价（未配置项 $0），广场单档展示渠道平价，官方价为空。
	channels := []Channel{plazaPricedChannel(1, "ch", []int64{10}, PlatformAnthropic, "unknown-model-xyz")}
	groups := []Group{{ID: 10, Name: "g", Platform: PlatformAnthropic, RateMultiplier: 1, LongContextPricingEnabled: true}}
	svc := newPlazaServiceWithBilling(channels, groups, map[int64]string{10: PlatformAnthropic}, nil)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	m := out[0].Models[0]
	require.NotNil(t, m.Pricing)
	require.InDelta(t, 3e-6, *m.Pricing.InputPrice, 1e-15)
	require.Empty(t, m.Pricing.Intervals)
	require.Nil(t, m.Pricing.CacheWritePrice, "目录无价且渠道未配置 → 无价")
	require.Nil(t, m.OfficialPricing)
}

func TestListGroups_TimePricingPassthrough(t *testing.T) {
	channels := []Channel{{
		ID: 1, Name: "ch", Status: StatusActive, GroupIDs: []int64{10},
		ModelPricing: []ChannelModelPricing{{
			Platform: PlatformDeepseek, Models: []string{"deepseek-chat"}, BillingMode: BillingModeToken,
			InputPrice: testPtrFloat64(0.28e-6), OutputPrice: testPtrFloat64(0.42e-6),
			TimePricing: &ChannelTimePricing{Timezone: "Asia/Shanghai", Periods: []ChannelTimePricingPeriod{
				{StartTime: "00:30", EndTime: "08:30", Multiplier: 0.5},
			}},
		}},
	}}
	groups := []Group{{ID: 10, Name: "cn", Platform: PlatformDeepseek, RateMultiplier: 1, LongContextPricingEnabled: true}}
	svc := newPlazaServiceWithBilling(channels, groups, map[int64]string{10: PlatformDeepseek}, nil)
	ctx := context.WithValue(context.Background(), gatewayTokenRequestPricingAtCtxKey{}, time.Date(2026, 10, 12, 18, 0, 0, 0, time.UTC))
	out, err := svc.ListGroups(ctx)
	require.NoError(t, err)
	m := out[0].Models[0]
	require.NotNil(t, m.TimePricing)
	require.Equal(t, "Asia/Shanghai", m.TimePricing.Timezone)
	require.Len(t, m.TimePricing.Periods, 1)
	require.InDelta(t, 0.5, m.TimePricing.Periods[0].Multiplier, 1e-12)
	// 展示单价为标准时段价：注入的固定时点（北京周一 03:00，DeepSeek 低谷）倍率为 1，
	// 且渠道分时倍率由展示层按时段行单独相乘，不烘进单价（否则此处会是 0.14e-6）。
	require.InDelta(t, 0.28e-6, *m.Pricing.InputPrice, 1e-15)
}

func TestListGroups_TimePricingDeepseekManualPriceRemainsOperatorDefined(t *testing.T) {
	// PRD-05 §2.11：即使在固定官方高峰时点，渠道手工卡仍展示运营者售价。
	// 渠道显式 time_pricing 另行返回，不混入标准价。
	channels := []Channel{{
		ID: 1, Name: "ch", Status: StatusActive, GroupIDs: []int64{10},
		ModelPricing: []ChannelModelPricing{{
			Platform: PlatformDeepseek, Models: []string{"deepseek-chat"}, BillingMode: BillingModeToken,
			InputPrice: testPtrFloat64(0.28e-6), OutputPrice: testPtrFloat64(0.42e-6),
		}},
	}}
	groups := []Group{{ID: 10, Name: "cn", Platform: PlatformDeepseek, RateMultiplier: 1, LongContextPricingEnabled: true}}
	svc := newPlazaServiceWithBillingAt(channels, groups, map[int64]string{10: PlatformDeepseek}, nil, fixedPeakPricingAt())
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	m := out[0].Models[0]
	require.NotNil(t, m.Pricing)
	require.InDelta(t, 0.28e-6, *m.Pricing.InputPrice, 1e-15, "手工标准价不叠加官方峰谷倍率")
	require.InDelta(t, 0.42e-6, *m.Pricing.OutputPrice, 1e-15)
}

type plazaAccounts struct {
	AccountRepository
	accounts []Account
}

func (r plazaAccounts) ListSchedulable(context.Context) ([]Account, error) { return r.accounts, nil }

func TestPlazaWithoutChannelsUsesPublicAccountKeysAndGroupPrice(t *testing.T) {
	amount := 0.085
	g := Group{ID: 13, Platform: PlatformGemini, AllowImageGeneration: true, ImagePrice1K: &amount, ImagePrice2K: &amount, ImagePrice4K: &amount, ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{"nano-banana-pro", "text-unpriced"}}}
	catalog := newStubPricingServiceFromMap(map[string]*LiteLLMModelPricing{"reference-only": {InputCostPerToken: 0.000001, OutputCostPerToken: 0.000003}})
	s := newPlazaServiceWithBilling(nil, []Group{g}, nil, catalog)
	a := Account{Platform: PlatformGemini, GroupIDs: []int64{13}, Credentials: map[string]any{"model_mapping": map[string]any{"nano-banana-pro": "private-upstream", "nano-banana-3": "hidden", "text-unpriced": "private", "*": "internal"}}}
	s.accountRepo = plazaAccounts{accounts: []Account{a, a}}
	groups, err := s.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, groups, 1)
	require.Len(t, groups[0].Models, 1)
	m := groups[0].Models[0]
	require.Equal(t, "nano-banana-pro", m.Name)
	require.False(t, m.ReferenceOnly)
	require.Equal(t, BillingModeImage, m.Pricing.BillingMode)
	require.Len(t, m.Pricing.Intervals, 3)
	for _, tier := range m.Pricing.Intervals {
		require.Equal(t, amount, *tier.PerRequestPrice)
	}
	refs := s.ReferenceModels(context.Background(), groups)
	require.Len(t, refs, 1)
	require.Equal(t, "reference-only", refs[0].Name)
}
func TestPlazaDeepSeekSameVersionAndExactPrice(t *testing.T) {
	base := &NativeCNYCard{Provider: "deepseek"}
	exact := &NativeCNYCard{Provider: "snapshot"}
	catalog := &PricingService{nativeCNYCards: map[string]*NativeCNYCard{"deepseekv41flash": base, "deepseekv41flash1017": exact}}
	for _, name := range []string{"DeepSeek-4.1-flash-1214", "deepseek-v4-1-flash-1214", "vendor/deepseek-v4.1-flash-20261214"} {
		c, _ := catalog.nativeCardForModel(name)
		require.Same(t, base, c)
	}
	c, _ := catalog.nativeCardForModel("DeepSeek-4.1-flash-1017")
	require.Same(t, exact, c)
	for _, name := range []string{"deepseek-v4.1-flash-1399", "deepseek-v4.1-pro-1214", "deepseek-v4.1-flash-vision", "deepseek-v4.2-flash-1214"} {
		c, _ := catalog.nativeCardForModel(name)
		require.Nil(t, c)
	}
}

func TestPlazaListsDeepSeekModelsFromBoundOpenAIKey(t *testing.T) {
	ctx := context.Background()
	ps := newNativeBillingTest(t).pricingService
	require.NoError(t, ps.UpdateControls(ctx, PricingControls{NativeCNYEnabled: true, DeepSeekPeak: &DeepSeekPeakPolicy{Mode: "selected", GroupIDs: []int64{10}}}))
	groups := []Group{
		{ID: 10, Name: "selected", Platform: PlatformDeepseek, RateMultiplier: 1},
		{ID: 20, Name: "standard", Platform: PlatformDeepseek, RateMultiplier: 1},
		{ID: 30, Name: "other", Platform: PlatformDeepseek, RateMultiplier: 1},
	}
	const model = "deepseek-flash"
	s := newPlazaServiceWithBillingAt(nil, groups, nil, ps, fixedPeakPricingAt())
	s.accountRepo = plazaAccounts{accounts: []Account{
		{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, GroupIDs: []int64{10, 20}, Credentials: map[string]any{
			"base_url": "https://deepseek.example/v1", "model_mapping": map[string]any{model: model, "deepseek-v4-pro": "gpt-5.4"},
		}},
		{Platform: PlatformOpenAI, Type: AccountTypeOAuth, GroupIDs: []int64{30}, Credentials: map[string]any{
			"base_url": "https://deepseek.example/v1", "model_mapping": map[string]any{model: model},
		}},
	}}
	got, err := s.ListGroups(ctx)
	require.NoError(t, err)
	require.Len(t, got, 2)
	for _, group := range got {
		require.Len(t, group.Models, 1)
		m := group.Models[0]
		require.Equal(t, model, m.Name)
		require.Equal(t, PlatformDeepseek, m.Platform)
		require.False(t, m.ReferenceOnly)
		require.NotNil(t, m.Pricing)
		if group.ID == 10 {
			require.NotNil(t, m.DeepSeekPricingState)
			require.Equal(t, DeepSeekPricingStatePeak, m.DeepSeekPricingState.State)
			require.InDelta(t, 2e-6, *m.Pricing.InputPrice, 1e-12)
		} else {
			require.Equal(t, int64(20), group.ID)
			require.Nil(t, m.DeepSeekPricingState)
			require.InDelta(t, 1e-6, *m.Pricing.InputPrice, 1e-12)
		}
	}
}
func TestPlazaChannelSnapshotPriority(t *testing.T) {
	const snapshot = "DeepSeek-4.1-flash-1214"
	channel := plazaPricedChannel(1, "shared", []int64{10}, PlatformOpenAI, "deepseek-*")
	channel.ModelPricing = append(channel.ModelPricing,
		ChannelModelPricing{Platform: PlatformOpenAI, Models: []string{"deepseek-v4.1-flash"}, InputPrice: testPtrFloat64(2e-6)},
		ChannelModelPricing{Platform: PlatformOpenAI, Models: []string{"deepseek-v4-1-flash-1214"}, InputPrice: testPtrFloat64(1e-6)})
	s := newPlazaServiceWithBilling([]Channel{channel}, nil, map[int64]string{10: PlatformOpenAI}, nil)
	for name, want := range map[string]float64{snapshot: 1e-6, "deepseek-v4-1-flash-1017": 2e-6, "deepseek-v4.1-pro-1214": 3e-6} {
		p := s.resolver.lookupChannelPricingNormalized(context.Background(), 10, name)
		require.NotNil(t, p)
		require.Equal(t, want, *p.InputPrice)
	}
}

func TestNanoBananaGroupImageQuote(t *testing.T) {
	for _, name := range []string{"gemini-3-pro-image", "gemini-nano-banana-2.1", "nano-banana-2.1", "nano-banana-pro", "nano-banana-3"} {
		t.Run(name, func(t *testing.T) {
			f := newSharedLockedFixture(t, true, false)
			f.group.ModelPricing = nil
			f.group.AllowImageGeneration = true
			f.group.ImageRateIndependent = true
			f.group.ImageRateMultiplier = 1
			f.group.RateMultiplier = 5
			amount := 0.085
			f.group.ImagePrice2K = &amount
			f.account.Credentials["model_mapping"] = map[string]any{name: name}
			attachInflightSnapshot(f.svc, &inflightSnapshotCacheStub{byBucket: map[string][]Account{inflightBucketKey(f.group.ID, PlatformAnthropic): {*f.account}}})
			_, bundle, err := f.svc.PrepareRequestBilling(context.Background(), f.key, InflightEstimateRequest{Model: name})
			require.NoError(t, err)
			scope, err := bundle.ScopeFor(f.group.ID, name, "")
			require.NoError(t, err)
			amount = 99
			f.group.ImageRateMultiplier = 99
			require.NoError(t, bundle.ValidateSharedImagePricing(scope, "2K"))
			require.ErrorIs(t, bundle.ValidateSharedImagePricing(scope, "4K"), ErrModelPricingUnavailable)
			quote, err := bundle.PricingFor(scope)
			require.NoError(t, err)
			require.Equal(t, BillingModeImage, quote.Mode())
			for _, count := range []int{1, 2} {
				cost, err := calculateLockedSharedQuoteCost(quote, &ForwardResult{ImageCount: count, ImageSize: "2K"}, CostInput{})
				require.NoError(t, err)
				require.InDelta(t, 0.085*float64(count), cost.ActualCost, 1e-12)
			}
		})
	}
}

func TestPlazaMixedGroupPeakAndOffPeak(t *testing.T) {
	ctx := context.Background()
	b := newNativeBillingTest(t)
	require.NoError(t, b.pricingService.UpdateControls(ctx, PricingControls{NativeCNYEnabled: true, DeepSeekPeak: &DeepSeekPeakPolicy{Mode: "selected", GroupIDs: []int64{100}}}))
	unit, zero := 3e-6, 0.0
	g := Group{ID: 100, Platform: PlatformComposite, RateMultiplier: 1, ModelPricing: []ChannelModelPricing{
		{Models: []string{"deepseek-v4.1-flash"}, Platform: PlatformOpenAI, Currency: "USD", BillingMode: BillingModeToken, InputPrice: &unit, OutputPrice: &unit, CacheWritePrice: &zero, CacheReadPrice: &zero},
		{Models: []string{"other-model"}, Platform: PlatformOpenAI, Currency: "USD", BillingMode: BillingModeToken, InputPrice: &unit, OutputPrice: &unit, CacheWritePrice: &zero, CacheReadPrice: &zero},
	}}
	const snapshot = "DeepSeek-4.1-flash-1214"
	for _, moment := range []struct {
		at   time.Time
		want float64
	}{{fixedPeakPricingAt(), 6}, {fixedOffPeakPricingAt(), 3}} {
		s := newPlazaServiceWithBillingAt(nil, []Group{g}, nil, b.pricingService, moment.at)
		s.accountRepo = plazaAccounts{accounts: []Account{{Platform: PlatformOpenAI, GroupIDs: []int64{100}, Credentials: map[string]any{"model_mapping": map[string]any{snapshot: "private"}}}}}
		groups, err := s.ListGroups(ctx)
		require.NoError(t, err)
		require.Len(t, groups, 1)
		models := plazaModelsByName(groups[0].Models)
		require.Contains(t, models, "other-model")
		require.Contains(t, models, snapshot)
		require.NotNil(t, models[snapshot].DeepSeekPricingState)
		require.Nil(t, models["other-model"].DeepSeekPricingState)
		for name, want := range map[string]float64{snapshot: moment.want, "other-model": 3} {
			require.NotNil(t, models[name].Pricing)
			require.InDelta(t, want, *models[name].Pricing.InputPrice*1e6, 1e-9)
			cost, err := s.billingService.CalculateCostUnified(CostInput{Ctx: ctx, Model: name, Group: &g, GroupID: &g.ID, Resolver: s.resolver, Tokens: UsageTokens{InputTokens: 1000000}, RateMultiplier: 1, PricingAt: moment.at})
			require.NoError(t, err)
			require.InDelta(t, want, cost.ActualCost, 1e-9)
		}
	}
}

func TestPlazaDeepSeekManualImageTokenPricing(t *testing.T) {
	const model = "deepseek-v4-flash"
	peak := fixedPeakPricingAt()
	for _, tc := range []struct {
		name   string
		policy DeepSeekPeakPolicy
		at     time.Time
		want   float64
	}{
		{"official", DeepSeekPeakPolicy{Mode: "official"}, peak, 1},
		{"all", DeepSeekPeakPolicy{Mode: "all"}, peak, 2},
		{"channel", DeepSeekPeakPolicy{Mode: "selected", ChannelIDs: []int64{9}}, peak, 2},
		{"group", DeepSeekPeakPolicy{Mode: "selected", GroupIDs: []int64{17}}, peak, 2},
		{"both", DeepSeekPeakPolicy{Mode: "selected", ChannelIDs: []int64{9}, GroupIDs: []int64{17}}, peak, 2},
		{"offpeak", DeepSeekPeakPolicy{Mode: "all"}, fixedOffPeakPricingAt(), 1},
	} {
		for _, currency := range []string{"USD", "CNY"} {
			for _, source := range []string{PricingSourceChannel, PricingSourceGroup} {
				t.Run(tc.name+"/"+currency+"/"+source, func(t *testing.T) {
					b := newNativeBillingTest(t)
					ctx := context.WithValue(context.Background(), deepSeekDisplayAtKey{}, tc.at)
					require.NoError(t, b.pricingService.UpdateControls(ctx, PricingControls{NativeCNYEnabled: true, DeepSeekPeak: &tc.policy}))
					ctx = captureRequestPricingSnapshot(ctx, b)
					ch := plazaPricedChannel(9, "ch", []int64{17}, PlatformDeepseek, model)
					card := &ch.ModelPricing[0]
					card.Currency = currency
					card.CacheWritePrice, card.CacheReadPrice = testPtrFloat64(0), testPtrFloat64(0)
					card.CacheWrite12hPrice = testPtrFloat64(9e-6)
					card.ImageInputPrice, card.ImageOutputPrice = testPtrFloat64(5e-6), testPtrFloat64(7e-6)
					g := Group{ID: 17, Platform: PlatformDeepseek, RateMultiplier: 1}
					if source == PricingSourceGroup {
						g.ModelPricing = []ChannelModelPricing{card.Clone()}
					}
					s := newPlazaServiceWithBillingAt([]Channel{ch}, []Group{g}, map[int64]string{17: PlatformDeepseek}, b.pricingService, tc.at)
					groups, err := s.ListGroups(ctx)
					require.NoError(t, err)
					require.Len(t, groups, 1)
					require.Len(t, groups[0].Models, 1)
					require.False(t, groups[0].Models[0].ReferenceOnly)

					channels, err := NewChannelService(s.channelRepo, s.groupRepo, nil, b.pricingService, nil).ListAvailable(ctx)
					require.NoError(t, err)
					models := channels[0].SupportedModels
					if scoped, ok := channels[0].GroupScopeModels[g.ID]; ok {
						models = scoped
					}
					cost, err := s.billingService.CalculateCostUnified(CostInput{
						Ctx: ctx, Model: model, Group: &g, GroupID: &g.ID, Resolver: s.resolver, RateMultiplier: 1, PricingAt: tc.at,
						Tokens: UsageTokens{InputTokens: 2, ImageInputTokens: 1, OutputTokens: 2, ImageOutputTokens: 1, CacheCreationTokens: 1, CacheCreation12hTokens: 1},
					})
					require.NoError(t, err)
					require.InDelta(t, 3e-6*tc.want, cost.InputCost, 1e-15)
					require.InDelta(t, 5e-6*tc.want, cost.ImageInputCost, 1e-15)
					require.InDelta(t, 7e-6*tc.want, cost.ImageOutputCost, 1e-15)
					for _, price := range []*ChannelModelPricing{models[0].Pricing, groups[0].Models[0].Pricing} {
						require.Equal(t, currency, price.Currency)
						require.InDelta(t, cost.InputCost, *price.InputPrice, 1e-15)
						require.InDelta(t, cost.OutputCost, *price.OutputPrice, 1e-15)
						require.InDelta(t, cost.ImageInputCost, *price.ImageInputPrice, 1e-15)
						require.InDelta(t, cost.ImageOutputCost, *price.ImageOutputPrice, 1e-15)
						require.NotNil(t, price.CacheWrite12hPrice)
						require.InDelta(t, cost.CacheCreationCost, *price.CacheWrite12hPrice, 1e-15)
					}
				})
			}
		}
	}
}
