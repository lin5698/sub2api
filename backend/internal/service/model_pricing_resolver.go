package service

import (
	"context"
	"log/slog"
	"maps"
	"strings"
	"time"
)

// PricingSource 定价来源标识
const (
	PricingSourceGroup    = "group"
	PricingSourceChannel  = "channel"
	PricingSourceLiteLLM  = "litellm"
	PricingSourceFallback = "fallback"
)

// ResolvedPricing 统一定价解析结果
type ResolvedPricing struct {
	// Mode 计费模式
	Mode BillingMode

	// Token 模式：基础定价（来自 LiteLLM 或 fallback）
	BasePricing *ModelPricing

	// Token 模式：区间定价列表（如有，覆盖 BasePricing 中的对应字段）
	Intervals []PricingInterval

	// 按次/图片模式：分层定价
	RequestTiers []PricingInterval

	// 按次/图片模式：默认价格（未命中层级时使用）
	DefaultPerRequestPrice float64

	// 来源标识
	Source string // "channel", "litellm", "fallback"

	// 是否支持缓存细分
	SupportsCacheBreakdown bool

	// 渠道定价原始配置（用于区间模式下获取 ImageOutputPrice）
	channelPricing *ChannelModelPricing

	longContextPricingEnabled bool
	pricingAt                 time.Time
	pricingError              error
	deepseekCalendar          *deepseekHolidayCalendar
	deepSeek                  bool
}

// ModelPricingResolver 统一模型定价解析器。
// 解析链：Group → Channel → LiteLLM → Fallback。
type ModelPricingResolver struct {
	channelService *ChannelService
	billingService *BillingService
	pricingAt      time.Time // fixed only on request-owned immutable resolvers
}

// NewModelPricingResolver 创建定价解析器实例
func NewModelPricingResolver(channelService *ChannelService, billingService *BillingService) *ModelPricingResolver {
	return &ModelPricingResolver{
		channelService: channelService,
		billingService: billingService,
	}
}

func (r *ModelPricingResolver) pricingInstant() time.Time {
	if !r.pricingAt.IsZero() {
		return r.pricingAt
	}
	return time.Now()
}

// PricingInput 定价解析输入
type PricingInput struct {
	Model     string
	GroupID   *int64 // nil 表示不检查渠道
	Group     *Group
	PricingAt time.Time
}

// Resolve 解析模型定价。
// 1. 获取基础定价（LiteLLM → Fallback）
// 2. 如果指定了 GroupID，查找渠道定价并覆盖
func (r *ModelPricingResolver) Resolve(ctx context.Context, input PricingInput) *ResolvedPricing {
	if input.PricingAt.IsZero() {
		input.PricingAt = r.pricingAt
	}
	input.PricingAt = requestPricingAt(ctx, input.PricingAt)
	longContextPricingEnabled := input.Group == nil || input.Group.LongContextPricingEnabled
	if groupPricing := matchGroupModelPricing(input.Group, input.Model); groupPricing != nil {
		// Group token cards only override the first-tier / flat rates.
		// Long-context ladders come from official presets, gated by the checkbox.
		if groupPricing.BillingMode == "" || groupPricing.BillingMode == BillingModeToken {
			stripped := groupPricing.Clone()
			stripped.Intervals = nil
			groupPricing = &stripped
		}
		resolved := r.resolveConfiguredPricing(groupImagePricing(groupPricing, input.Group), input.Model, PricingSourceGroup, input.PricingAt)
		resolved.longContextPricingEnabled = longContextPricingEnabled
		r.applyDeepSeekPeak(ctx, input, resolved)
		return resolved
	}

	var chPricing *ChannelModelPricing
	if input.GroupID != nil && r.channelService != nil {
		chPricing = r.lookupChannelPricingNormalized(ctx, *input.GroupID, input.Model)
		if chPricing != nil {
			mode := chPricing.BillingMode
			if mode == "" {
				mode = BillingModeToken
			}
			if mode == BillingModePerRequest || mode == BillingModeImage || mode == BillingModeVideo {
				chPricing = groupImagePricing(chPricing, input.Group)
				resolved := &ResolvedPricing{
					Mode:           mode,
					Source:         PricingSourceChannel,
					channelPricing: chPricing,
				}
				resolved.longContextPricingEnabled = longContextPricingEnabled
				r.applyRequestTierOverrides(chPricing, resolved)
				return resolved
			}
		}
	}

	// 1. 获取基础定价
	if g := input.Group; g != nil && g.AllowImageGeneration && (g.ImagePrice1K != nil || g.ImagePrice2K != nil || g.ImagePrice4K != nil) && !hasChannelTokenOverrides(chPricing) {
		image := isImageGenerationModel(input.Model) || isGeminiCompatibleImageModel(input.Model)
		if !image && r.billingService.pricingService != nil {
			p := r.billingService.pricingService.GetIdentifiedModelPricing(input.Model)
			image = p != nil && p.Mode == "image_generation"
		}
		if image {
			p := groupImagePricing(&ChannelModelPricing{BillingMode: BillingModeImage}, g)
			return r.resolveConfiguredPricing(p, input.Model, PricingSourceGroup, input.PricingAt)
		}
	}
	basePricing, source := r.resolveBasePricing(input.Model, input.PricingAt)
	resolved := &ResolvedPricing{
		Mode:                   BillingModeToken,
		pricingAt:              input.PricingAt,
		BasePricing:            basePricing,
		Source:                 source,
		SupportsCacheBreakdown: basePricing != nil && basePricing.SupportsCacheBreakdown,
	}
	resolved.longContextPricingEnabled = longContextPricingEnabled

	// 2. 如果有 GroupID，尝试渠道覆盖
	if chPricing != nil && (hasChannelTokenOverrides(chPricing) || chPricing.Currency == "CNY") {
		resolved.Source = PricingSourceChannel
		resolved.channelPricing = chPricing
		r.applyTokenOverrides(chPricing, resolved, input.Model)
	}
	r.applyDeepSeekPeak(ctx, input, resolved)
	return resolved
}

// Resolve the scope only after choosing the customer card. Explicit
// aliases select the provider policy but never change the public billing model.
func (r *ModelPricingResolver) applyDeepSeekPeak(ctx context.Context, in PricingInput, resolved *ResolvedPricing) {
	base := resolved.BasePricing
	if base == nil || resolved.Mode != BillingModeToken || resolved.pricingError != nil {
		return
	}
	pricing := r.billingService.pricingService
	resolved.deepSeek = isDeepSeekModel(pricing.canonicalPricingModel(in.Model)) || (base.NativeCard != nil && base.NativeCard.deepSeek)
	if !resolved.deepSeek {
		return
	}
	customTime := resolved.channelPricing != nil && resolved.channelPricing.TimePricing != nil
	resolved.deepseekCalendar, resolved.pricingError = r.deepSeekCalendarForGroup(ctx, in, hasManualTokenRates(resolved.channelPricing) || customTime)
	if resolved.pricingError != nil {
		return
	}
	if resolved.deepseekCalendar != nil && customTime {
		card := *resolved.channelPricing
		card.TimePricing = nil
		resolved.channelPricing = &card
	}
	resolved.BasePricing = freezeNativeDeepseekCalendar(base, resolved.deepseekCalendar)
}

// nil means the official schedule does not apply. A channel lookup error is not an off-peak quote.
func (r *ModelPricingResolver) deepSeekCalendarForGroup(ctx context.Context, in PricingInput, manual bool) (*deepseekHolidayCalendar, error) {
	pricing := r.billingService.pricingService
	policy := requestDeepSeekPeakPolicy(ctx, pricing)
	var gid int64
	if in.GroupID != nil {
		gid = *in.GroupID
	} else if in.Group != nil {
		gid = in.Group.ID
	}
	var channelID int64
	if policy.Mode == "selected" && len(policy.ChannelIDs) != 0 && !policy.applies(0, gid, manual) && r.channelService != nil && gid != 0 {
		lookup, err := r.channelService.lookupGroupChannel(ctx, gid)
		if err != nil {
			return nil, err
		}
		if lookup != nil {
			channelID = lookup.channel.ID
		}
	}
	if !policy.applies(channelID, gid, manual) {
		return nil, nil
	}
	return requestDeepseekCalendar(ctx, pricing, in.PricingAt), nil
}

func (r *ModelPricingResolver) resolveConfiguredPricing(config *ChannelModelPricing, model, source string, times ...time.Time) *ResolvedPricing {
	at := r.pricingInstant()
	if len(times) > 0 && !times[0].IsZero() {
		at = times[0]
	}
	mode := config.BillingMode
	if mode == "" {
		mode = BillingModeToken
	}
	resolved := &ResolvedPricing{Mode: mode, Source: source, channelPricing: config, pricingAt: at}
	if mode == BillingModePerRequest || mode == BillingModeImage || mode == BillingModeVideo {
		r.applyRequestTierOverrides(config, resolved)
		return resolved
	}
	if hasManualTokenRates(config) {
		if config.Currency != "CNY" {
			base, err := r.billingService.getUSDModelPricingAt(model, at)
			// 直接渠道查价只覆盖已有美元报价。分组独立价卡则由请求预检校验完整性。
			if err != nil && source == PricingSourceChannel {
				resolved.pricingError = err
				return resolved
			}
			resolved.BasePricing = base
		}
	} else {
		resolved.BasePricing, _ = r.resolveBasePricing(model, at)
	}
	resolved.SupportsCacheBreakdown = resolved.BasePricing != nil && resolved.BasePricing.SupportsCacheBreakdown
	r.applyTokenOverrides(config, resolved, model)
	return resolved
}

// normalizePricingModelNameForLookup 返回模型名的第二级查价备选：剥掉最后一个
// ":tag" 后缀（如 "deepseek-v4-flash:0731" → "deepseek-v4-flash"）。ok=false 表示
// 没有可用备选（不含 ":"、":" 在首/末位或剥后为空）。
//
// 只作字面名 miss 后的第二级 fallback，调用方必须先完成字面查找；严禁把本函数
// 接入 normalizeChannelPricingModelName 之类的 cache key 归一化——bedrock 的
// canonical key（如 us.anthropic.claude-sonnet-4-5-20250929-v1:0）本身含 ":0"，
// 字面名与剥 tag 名塌缩成同一 cache key 会静默互覆渠道定价。
func normalizePricingModelNameForLookup(model string) (string, bool) {
	trimmed := strings.TrimSpace(model)
	idx := strings.LastIndex(trimmed, ":")
	if idx <= 0 || idx == len(trimmed)-1 {
		return "", false
	}
	return trimmed[:idx], true
}

func matchGroupModelPricing(group *Group, model string) *ChannelModelPricing {
	if group == nil {
		return nil
	}
	if cp := matchGroupModelPricingOnce(group, model); cp != nil {
		return cp
	}
	// 字面名（含 ":tag"）未命中时按剥 tag 名再跑一轮。通配 "prefix*" 本就能
	// 前缀命中带 tag 名，仅 exact 需要补；字面优先，配置名本身带 tag（如
	// bedrock 的 "-v1:0"）时字面即命中，不会走到这里。
	if stripped, ok := normalizePricingModelNameForLookup(model); ok {
		return matchGroupModelPricingOnce(group, stripped)
	}
	return nil
}

func matchGroupModelPricingOnce(group *Group, model string) *ChannelModelPricing {
	model = normalizeChannelPricingModelName(model)
	var wildcard *ChannelModelPricing
	for i := range group.ModelPricing {
		entry := &group.ModelPricing[i]
		for _, pattern := range entry.Models {
			normalized := normalizeChannelPricingModelName(pattern)
			if normalized == model {
				cp := entry.Clone()
				return &cp
			}
			if strings.HasSuffix(normalized, "*") && strings.HasPrefix(model, strings.TrimSuffix(normalized, "*")) && wildcard == nil {
				cp := entry.Clone()
				wildcard = &cp
			}
		}
	}
	for _, base := range deepSeekPriceKeys(model) {
		for i := range group.ModelPricing {
			for _, pattern := range group.ModelPricing[i].Models {
				if normalizeChannelPricingModelName(pattern) == base {
					cp := group.ModelPricing[i].Clone()
					return &cp
				}
			}
		}
	}
	return wildcard
}

// groupImagePricing 为请求锁价与广场展示合成相同的图片档位价：
// 每档（1K/2K/4K）单价 = 分组图片价 > 渠道同档位价 > 渠道默认按次价，无价的档不展示。
// 分组未配任何图片价、或定价非图片模式时原样返回。返回克隆，不修改入参
// （渠道定价指针指向缓存共享数据）。
func groupImagePricing(p *ChannelModelPricing, g *Group) *ChannelModelPricing {
	if p == nil || g == nil || p.BillingMode != BillingModeImage {
		return p
	}
	if g.ImagePrice1K == nil && g.ImagePrice2K == nil && g.ImagePrice4K == nil {
		return p
	}
	channelTierPrice := func(label string) *float64 {
		for i := range p.Intervals {
			if p.Intervals[i].TierLabel == label && p.Intervals[i].PerRequestPrice != nil {
				return p.Intervals[i].PerRequestPrice
			}
		}
		return p.PerRequestPrice
	}
	tiers := []struct {
		label      string
		groupPrice *float64
	}{
		{"1K", g.ImagePrice1K},
		{"2K", g.ImagePrice2K},
		{"4K", g.ImagePrice4K},
	}
	clone := *p
	clone.Intervals = make([]PricingInterval, 0, len(tiers))
	for i, t := range tiers {
		price := t.groupPrice
		if price == nil {
			price = channelTierPrice(t.label)
		}
		if price == nil {
			continue
		}
		v := *price
		clone.Intervals = append(clone.Intervals, PricingInterval{
			TierLabel:       t.label,
			PerRequestPrice: &v,
			SortOrder:       i,
		})
	}
	for _, tier := range p.Intervals {
		if tier.TierLabel != "1K" && tier.TierLabel != "2K" && tier.TierLabel != "4K" {
			clone.Intervals = append(clone.Intervals, tier)
		}
	}
	return &clone
}

// resolveBasePricing 从 LiteLLM 或 Fallback 获取基础定价
func (r *ModelPricingResolver) resolveBasePricing(model string, times ...time.Time) (*ModelPricing, string) {
	at := r.pricingInstant()
	if len(times) > 0 && !times[0].IsZero() {
		at = times[0]
	}
	pricing, err := r.billingService.getModelPricingAt(model, at)
	if err != nil {
		slog.Debug("failed to get model pricing from LiteLLM, using fallback",
			"model", model, "error", err)
		return nil, PricingSourceFallback
	}
	return pricing, PricingSourceLiteLLM
}

// lookupChannelPricingNormalized 查找渠道定价：先用字面模型名做精确/通配匹配，
// 未命中时用与官方兜底价一致的归一化模型名再查一次。
//
// 官方兜底价对 OpenAI/Codex 族会把 gpt-5.6-luna-high 这类变体名归一化到基名
// （billing_service.go 的 normalizeKnownOpenAICodexModel 分支），而渠道定价此前
// 只认字面名。两者不对称导致：管理员只配基名、请求模型带 effort 后缀时，渠道定价
// 未命中而官方兜底命中，计费候选循环首个成功即返回，渠道定价永远轮不到（issue #5256）。
//
// 字面名优先，保证管理员对具体变体的显式配价不被基名覆盖；非 OpenAI 模型
// normalizeKnownOpenAICodexModel 返回空串，此处天然 no-op。
//
// 重试顺序钉死为：字面 → Codex 归一 → 剥 ":tag"。Codex 归一是官方兜底价已
// 承认的变体名形状，优先级高于剥 tag；剥 tag 只作最后一级（ollama 的
// /v1/models 返回名可带 tag，如 deepseek-v4-flash:0731）。字面命中时绝不剥：
// bedrock canonical key（us.anthropic.…-v1:0）本身含 ":0"，字面第一步即返回。
func (r *ModelPricingResolver) lookupChannelPricingNormalized(ctx context.Context, groupID int64, model string) *ChannelModelPricing {
	if r.channelService == nil {
		return nil
	}
	if pricing := r.channelService.GetChannelModelPricing(ctx, groupID, model); pricing != nil {
		return pricing
	}
	// 第二级：OpenAI/Codex 归一重试（issue #5256，行为不变）。
	normalized := normalizeKnownOpenAICodexModel(model)
	if normalized != "" && !strings.EqualFold(normalized, strings.TrimSpace(model)) {
		if pricing := r.channelService.GetChannelModelPricing(ctx, groupID, normalized); pricing != nil {
			return pricing
		}
	}
	// 第三级：剥 ":tag" 重试（剥后名必与字面名不同，无需再去重）。
	if stripped, ok := normalizePricingModelNameForLookup(model); ok {
		return r.channelService.GetChannelModelPricing(ctx, groupID, stripped)
	}
	return nil
}

// applyTokenOverrides 应用 token 模式的渠道覆盖
func (r *ModelPricingResolver) applyTokenOverrides(chPricing *ChannelModelPricing, resolved *ResolvedPricing, models ...string) {
	if err := manualTokenPricingError(chPricing); err != nil {
		resolved.BasePricing = &ModelPricing{Currency: "CNY", tokenPricingError: err}
		resolved.Intervals = nil
		resolved.pricingError = err
		return
	}
	if !hasChannelTokenOverrides(chPricing) {
		return
	}
	// A multiplier or schedule does not select a currency or replace a price.
	if !hasManualTokenRates(chPricing) {
		if resolved.BasePricing != nil {
			base := *resolved.BasePricing
			applyTokenMultipliers(&base, chPricing)
			resolved.BasePricing = &base
			resolved.Intervals = filterValidIntervals(chPricing.Intervals)
		}
		return
	}
	model := ""
	if len(models) > 0 {
		model = models[0]
	}
	// Never inherit USD cache fields into a manual CNY card or vice versa.
	if chPricing.Currency == "CNY" {
		resolved.BasePricing = &ModelPricing{Currency: "CNY", CacheCreationPriceExplicit: true}
	} else if resolved.BasePricing != nil && resolved.BasePricing.Currency == "CNY" {
		resolved.BasePricing, _ = r.billingService.getUSDModelPricingAt(model, resolved.pricingAt)
	}
	if chPricing.CacheWrite1hPrice != nil {
		resolved.SupportsCacheBreakdown = true
	}
	for i := range chPricing.Intervals {
		if chPricing.Intervals[i].CacheWrite1hPrice != nil {
			resolved.SupportsCacheBreakdown = true
			break
		}
	}
	resolved.Intervals = filterValidIntervals(chPricing.Intervals)

	if resolved.BasePricing == nil {
		// 基础目录无价且渠道/分组卡片未显式填写任何顶层单价（例如仅配置 "*" 峰谷或推理倍率）时，
		// 保持 BasePricing 为 nil，避免把未定价模型伪装成 $0 已定价条目绕过预检与缺价告警。
		if !channelModelPricingHasTopLevelTokenRate(chPricing) {
			return
		}
		resolved.BasePricing = &ModelPricing{}
	} else {
		// 防止修改 fallbackPrices 中的共享指针
		cloned := *resolved.BasePricing
		resolved.BasePricing = &cloned
	}

	applyChannelTokenPriceOverrides(resolved.BasePricing, chPricing)
	if resolved.SupportsCacheBreakdown {
		resolved.BasePricing.SupportsCacheBreakdown = true
	}
	applyTokenMultipliers(resolved.BasePricing, chPricing)
	applyChannelImagePriceOverrides(chPricing, resolved.BasePricing)
}

func channelModelPricingHasTopLevelTokenRate(chPricing *ChannelModelPricing) bool {
	if chPricing == nil {
		return false
	}
	return chPricing.InputPrice != nil ||
		chPricing.OutputPrice != nil ||
		chPricing.CacheWritePrice != nil ||
		chPricing.CacheWrite1hPrice != nil ||
		chPricing.CacheWrite12hPrice != nil ||
		chPricing.CacheReadPrice != nil ||
		chPricing.ImageInputPrice != nil ||
		chPricing.ImageOutputPrice != nil
}

func intervalHasConcreteTokenRate(iv *PricingInterval) bool {
	if iv == nil {
		return false
	}
	return iv.InputPrice != nil ||
		iv.OutputPrice != nil ||
		iv.CacheWritePrice != nil ||
		iv.CacheWrite1hPrice != nil ||
		iv.CacheWrite12hPrice != nil ||
		iv.CacheReadPrice != nil
}

func applyTokenMultipliers(p *ModelPricing, chPricing *ChannelModelPricing) {
	p.FastMultiplier = chPricing.FastMultiplier
	p.FlexMultiplier = chPricing.FlexMultiplier
	p.UltrafastMultiplierOverride = chPricing.UltrafastMultiplier
	p.ReasoningEffortMultipliers = maps.Clone(chPricing.ReasoningEffortMultipliers)
}

func hasManualTokenRates(p *ChannelModelPricing) bool {
	if p == nil {
		return false
	}
	if p.Currency == "CNY" || channelModelPricingHasTopLevelTokenRate(p) {
		return true
	}
	for i := range p.Intervals {
		if intervalHasConcreteTokenRate(&p.Intervals[i]) {
			return true
		}
	}
	return false
}

func hasChannelTokenOverrides(p *ChannelModelPricing) bool {
	return p != nil && (channelModelPricingHasTopLevelTokenRate(p) || p.FastMultiplier != nil ||
		p.FlexMultiplier != nil || p.UltrafastMultiplier != nil || len(p.ReasoningEffortMultipliers) > 0 ||
		len(filterValidIntervals(p.Intervals)) > 0 || p.TimePricing != nil)
}

// applyChannelImagePriceOverrides 应用渠道图片输入/输出价，规则与其他 token 字段一致：
//   - 渠道填写了（含 0）：覆盖目录价。图片输出价同时标记 ImageOutputPriceExplicit，
//     显式 0 表示图片输出免费，computeTokenBreakdown 不再回退文本输出价。
//   - 渠道留空（nil）：沿用目录价（LiteLLM 价格表或内置兜底价）。目录也没有图片价时，
//     computeTokenBreakdown 分别回退文本输入/输出价。
//
// 此前留空会被归零，图片输出还被标成显式 0：只建了空价卡的图片模型，图片输出
// 一律按 0 计费，图片输入按文本价计费。
func applyChannelImagePriceOverrides(chPricing *ChannelModelPricing, pricing *ModelPricing) {
	if chPricing == nil || pricing == nil {
		return
	}
	if chPricing.ImageOutputPrice != nil {
		pricing.ImageOutputPricePerToken = *chPricing.ImageOutputPrice
		pricing.ImageOutputPriceExplicit = true
	}
	if chPricing.ImageInputPrice != nil {
		pricing.ImageInputPricePerToken = *chPricing.ImageInputPrice
	}
}

// applyRequestTierOverrides 应用按次/图片模式的渠道覆盖
func (r *ModelPricingResolver) applyRequestTierOverrides(chPricing *ChannelModelPricing, resolved *ResolvedPricing) {
	resolved.RequestTiers = filterValidIntervals(chPricing.Intervals)
	if chPricing.PerRequestPrice != nil {
		resolved.DefaultPerRequestPrice = *chPricing.PerRequestPrice
	}
}

// filterValidIntervals 过滤掉所有价格字段都为空的无效 interval。
// 前端可能创建了只有 min/max 但无价格的空 interval。
func filterValidIntervals(intervals []PricingInterval) []PricingInterval {
	var valid []PricingInterval
	for _, iv := range intervals {
		if iv.InputPrice != nil || iv.OutputPrice != nil ||
			iv.CacheWritePrice != nil || iv.CacheWrite1hPrice != nil || iv.CacheWrite12hPrice != nil || iv.CacheReadPrice != nil ||
			iv.PerRequestPrice != nil || iv.InputMultiplier != nil ||
			iv.OutputMultiplier != nil || iv.CacheWriteMultiplier != nil ||
			iv.CacheReadMultiplier != nil {
			valid = append(valid, iv)
		}
	}
	return valid
}

// tokenPricingForUsage selects the native window and tier before applying the
// channel interval. Re-reading the native card afterwards would erase its multipliers.
func (r *ModelPricingResolver) tokenPricingForUsage(resolved *ResolvedPricing, tierTokens int, tokens UsageTokens, at time.Time) (*ModelPricing, error) {
	if base := resolved.BasePricing; base != nil && base.NativeCard != nil && !base.manualTokenPricing {
		priced, err := resolveNativeTokenPricing(base, tokens, at)
		if err != nil {
			return nil, err
		}
		copy := *resolved
		copy.BasePricing = priced
		return r.GetIntervalPricing(&copy, tierTokens), nil
	}
	return resolveNativeTokenPricing(r.GetIntervalPricing(resolved, tierTokens), tokens, at)
}

// GetIntervalPricing 根据 context token 数获取区间定价。
// 如果有区间列表，找到匹配区间并构造 ModelPricing；否则直接返回 BasePricing。
func (r *ModelPricingResolver) GetIntervalPricing(resolved *ResolvedPricing, totalContextTokens int) *ModelPricing {
	if resolved.pricingError != nil {
		return nil
	}
	if len(resolved.Intervals) == 0 {
		return resolved.BasePricing
	}

	iv := FindMatchingInterval(resolved.Intervals, totalContextTokens)
	if iv == nil {
		return resolved.BasePricing
	}
	if resolved.BasePricing == nil && !intervalHasConcreteTokenRate(iv) {
		return nil
	}

	pricing := intervalToModelPricing(iv, resolved.BasePricing, resolved.channelPricing)
	if resolved.BasePricing == nil && resolved.channelPricing != nil {
		applyTokenMultipliers(pricing, resolved.channelPricing)
	}
	// BasePricing 为 nil（仅配置区间）时拷贝不到该标志，从 resolved 回填，
	// 保证 computeCacheCreationCost 的 5m/1h 分档判断不被区间路径吞掉。
	pricing.SupportsCacheBreakdown = pricing.SupportsCacheBreakdown || resolved.SupportsCacheBreakdown
	return pricing
}

// intervalToModelPricing 将区间定价转换为 ModelPricing
func intervalToModelPricing(iv *PricingInterval, base *ModelPricing, chPricing *ChannelModelPricing) *ModelPricing {
	pricing := &ModelPricing{}
	if base != nil {
		*pricing = *base
	}
	applyMultiplier := func(value float64, multiplier *float64) float64 {
		if multiplier == nil {
			return value
		}
		return value * *multiplier
	}
	if iv.InputPrice != nil {
		pricing.InputPricePerTokenPriority = channelTierOverridePrice(pricing.InputPricePerToken, pricing.InputPricePerTokenPriority, *iv.InputPrice)
		pricing.InputPricePerToken = *iv.InputPrice
	} else if iv.InputMultiplier != nil {
		pricing.InputPricePerToken = applyMultiplier(pricing.InputPricePerToken, iv.InputMultiplier)
		pricing.InputPricePerTokenPriority = applyMultiplier(pricing.InputPricePerTokenPriority, iv.InputMultiplier)
	}
	if iv.OutputPrice != nil {
		pricing.OutputPricePerTokenPriority = channelTierOverridePrice(pricing.OutputPricePerToken, pricing.OutputPricePerTokenPriority, *iv.OutputPrice)
		pricing.OutputPricePerToken = *iv.OutputPrice
	} else if iv.OutputMultiplier != nil {
		pricing.OutputPricePerToken = applyMultiplier(pricing.OutputPricePerToken, iv.OutputMultiplier)
		pricing.OutputPricePerTokenPriority = applyMultiplier(pricing.OutputPricePerTokenPriority, iv.OutputMultiplier)
	}
	if iv.CacheWritePrice != nil {
		pricing.CacheCreationPricePerTokenPriority = channelTierOverridePrice(pricing.CacheCreationPricePerToken, pricing.CacheCreationPricePerTokenPriority, *iv.CacheWritePrice)
		pricing.CacheCreationPricePerToken = *iv.CacheWritePrice
		pricing.CacheCreationPriceExplicit = true
		pricing.CacheCreation5mPrice = *iv.CacheWritePrice
		if iv.CacheWrite1hPrice == nil {
			pricing.CacheCreation1hPrice = *iv.CacheWritePrice
		}
	} else if iv.CacheWriteMultiplier != nil {
		pricing.CacheCreationPricePerToken = applyMultiplier(pricing.CacheCreationPricePerToken, iv.CacheWriteMultiplier)
		pricing.CacheCreationPricePerTokenPriority = applyMultiplier(pricing.CacheCreationPricePerTokenPriority, iv.CacheWriteMultiplier)
		pricing.CacheCreation5mPrice = applyMultiplier(pricing.CacheCreation5mPrice, iv.CacheWriteMultiplier)
		pricing.CacheCreation1hPrice = applyMultiplier(pricing.CacheCreation1hPrice, iv.CacheWriteMultiplier)
		if pricing.CacheCreation12hPricePerToken != nil {
			price := applyMultiplier(*pricing.CacheCreation12hPricePerToken, iv.CacheWriteMultiplier)
			pricing.CacheCreation12hPricePerToken = &price
		}
	}
	if iv.CacheWrite12hPrice != nil {
		pricing.CacheCreation12hPricePerToken = iv.CacheWrite12hPrice
	} else if iv.CacheWritePrice != nil {
		pricing.CacheCreation12hPricePerToken = nil
	}
	if iv.CacheWrite1hPrice != nil {
		pricing.CacheCreation1hPrice = *iv.CacheWrite1hPrice
		pricing.SupportsCacheBreakdown = true
	}
	if iv.CacheReadPrice != nil {
		pricing.CacheReadPricePerTokenPriority = channelTierOverridePrice(pricing.CacheReadPricePerToken, pricing.CacheReadPricePerTokenPriority, *iv.CacheReadPrice)
		pricing.CacheReadPricePerToken = *iv.CacheReadPrice
	} else if iv.CacheReadMultiplier != nil {
		pricing.CacheReadPricePerToken = applyMultiplier(pricing.CacheReadPricePerToken, iv.CacheReadMultiplier)
		pricing.CacheReadPricePerTokenPriority = applyMultiplier(pricing.CacheReadPricePerTokenPriority, iv.CacheReadMultiplier)
	}
	// 区间不携带图片价，沿用渠道级配置；渠道留空时保留基础价里的目录图片价。
	applyChannelImagePriceOverrides(chPricing, pricing)
	return pricing
}

// GetRequestTierPrice 根据层级标签获取按次价格
func (r *ModelPricingResolver) GetRequestTierPrice(resolved *ResolvedPricing, tierLabel string) float64 {
	for _, tier := range resolved.RequestTiers {
		if tier.TierLabel == tierLabel && tier.PerRequestPrice != nil {
			return *tier.PerRequestPrice
		}
	}
	return 0
}

// GetRequestTierPriceByContext 根据 context token 数获取按次价格
func (r *ModelPricingResolver) GetRequestTierPriceByContext(resolved *ResolvedPricing, totalContextTokens int) float64 {
	iv := FindMatchingInterval(resolved.RequestTiers, totalContextTokens)
	if iv != nil && iv.PerRequestPrice != nil {
		return *iv.PerRequestPrice
	}
	return 0
}
