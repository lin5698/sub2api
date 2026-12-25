package service

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"sort"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
)

// PlazaOfficialPricing 模型广场展示用的官方参考价，按原币种、每 token 表示。
// nil 表示该项缺失，明确声明的零价保留。
type PlazaOfficialPricing struct {
	Currency           string
	InputPrice         *float64
	OutputPrice        *float64
	CacheWritePrice    *float64 // 5m 缓存写入（= LiteLLM cache_creation）
	CacheWrite1hPrice  *float64 // 1h 缓存写入，仅计费会区分 5m/1h 时给出
	CacheWrite12hPrice *float64 // OpenAI 12h cache-write price
	CacheReadPrice     *float64
	// Intervals 官方长上下文阶梯（多档时给出），不受分组开关影响。
	Intervals []PricingInterval
}

// PlazaModel 模型广场中单个模型条目：按实收口径合成的展示定价 + 官方参考价。
type PlazaModel struct {
	MediaCapabilities    *OpenAIMediaCapabilities
	ReferenceOnly        bool
	DeepSeekPricingState *DeepSeekPricingState
	Name                 string
	Platform             string
	Pricing              *ChannelModelPricing
	OfficialPricing      *PlazaOfficialPricing
	// LongContextBasis 多档时的计价基准（整单 / 仅超出部分），单档为空。
	LongContextBasis ContextPricingBasis
	// TimePricing 计费会生效的分时倍率时段；无分时为 nil。
	TimePricing *TimePricingSchedule
}

// PlazaGroup 模型广场中以分组为顶层的条目。
//
// 与 AvailableGroupRef 相比多了 Description 与 Models；Models 来自该分组关联渠道的
// 支持模型（普通分组按分组平台隔离，Composite 分组展开关联渠道已配置的
// 具体平台），与「可用渠道」页口径一致。
type PlazaGroup struct {
	ID                 int64
	Name               string
	Description        string
	I18n               GroupI18n
	Platform           string
	SubscriptionType   string
	RateMultiplier     float64
	PeakRateEnabled    bool
	PeakStart          string
	PeakEnd            string
	PeakRateMultiplier float64
	IsExclusive        bool
	// 图片按次实付倍率：ImageRateIndependent 为 true 时，图片计费模型的实付
	// = 档位价 × ImageRateMultiplier，不乘分组/用户专属倍率（与计费口径一致）。
	ImageRateIndependent bool
	ImageRateMultiplier  float64
	// 视频独立倍率与图片独立倍率分别配置，开启时覆盖分组/用户专属倍率。
	VideoRateIndependent bool
	VideoRateMultiplier  float64
	// LongContextPricingEnabled 分组是否按上下文长度应用阶梯价；关闭时模型展示的是最低档。
	LongContextPricingEnabled bool
	Models                    []PlazaModel
}

// ModelPlazaService 聚合模型广场数据。
//
// 模型枚举来自渠道配置；token 模型的展示单价与阶梯由 BillingService 的阶梯表
// 查询给出（与扣费走同一条解析链与计费函数），图片/按次模型沿用渠道/分组档位价。
type ModelPlazaService struct {
	accountRepo    AccountRepository
	channelRepo    ChannelRepository
	groupRepo      GroupRepository
	pricingService *PricingService
	billingService *BillingService
	resolver       *ModelPricingResolver
	// pricingAt 是展示定价的计费时点来源：生产装配为 timezone.Now，
	// 测试可注入固定时刻以消除峰谷/分时对墙钟的依赖。
	pricingAt func() time.Time
}

// NewModelPlazaService 创建模型广场服务。
func NewModelPlazaService(
	channelRepo ChannelRepository,
	groupRepo GroupRepository,
	pricingService *PricingService,
	billingService *BillingService,
	resolver *ModelPricingResolver,
	accountRepo AccountRepository,
) *ModelPlazaService {
	return &ModelPlazaService{
		accountRepo:    accountRepo,
		channelRepo:    channelRepo,
		groupRepo:      groupRepo,
		pricingService: pricingService,
		billingService: billingService,
		resolver:       resolver,
		pricingAt:      timezone.Now,
	}
}

// now 返回展示定价使用的计费时点：未注入时回退 timezone.Now()，生产行为不变。
func (s *ModelPlazaService) now(ctx context.Context) time.Time {
	if at, frozen := ctx.Value(deepSeekDisplayAtKey{}).(time.Time); frozen {
		return at
	}
	if s == nil || s.pricingAt == nil {
		return timezone.Now()
	}
	return s.pricingAt()
}

// ListGroups 返回模型广场数据：每个活跃分组附带其可用模型与定价。
//
// 模型枚举口径与 ListAvailable 一致（Active 渠道、SupportedModels ∪ 全局定价回落、
// 平台隔离），仅把顶层从渠道换成分组：
//   - 渠道按 lower(name) 排序后遍历，保证同名模型去重结果确定；
//   - 同分组同名模型「先见者胜」，仅当已存条目无定价而新条目有定价时升级替换；
//   - token 模型的单价与阶梯按实收口径合成（见 ResolveContextPricingSchedule），
//     图片计费模型的档位价按实收口径合成（见 groupImagePricing）；
//   - 每个模型附带官方参考价（查不到为 nil）；
//   - 只返回 Models 非空的分组；分组按 RateMultiplier 升序（同倍率按名称），
//     组内模型按名称排序。
//
// 可见性过滤（专属分组）不在此层做，由 handler 按登录态裁剪。
func (s *ModelPlazaService) ListGroups(ctx context.Context) ([]PlazaGroup, error) {
	groups, err := s.groupRepo.ListActive(ctx)
	if err != nil {
		return nil, fmt.Errorf("list active groups: %w", err)
	}
	return s.listGroups(ctx, groups, "", "")
}

// 报价复用广场的模型准入与定价，只解析用户可绑定的目标分组、平台和模型。
func (s *ModelPlazaService) listGroups(ctx context.Context, groups []Group, platform, model string) ([]PlazaGroup, error) {
	channels, err := s.channelRepo.ListAll(ctx)
	if err != nil {
		return nil, fmt.Errorf("list channels: %w", err)
	}

	sort.SliceStable(channels, func(i, j int) bool {
		return strings.ToLower(channels[i].Name) < strings.ToLower(channels[j].Name)
	})

	byGroup := make(map[int64]*PlazaGroup, len(groups))
	groupEnt := make(map[int64]*Group, len(groups))
	order := make([]int64, 0, len(groups))
	for i := range groups {
		g := &groups[i]
		byGroup[g.ID] = &PlazaGroup{
			ID:                        g.ID,
			Name:                      g.Name,
			Description:               g.Description,
			I18n:                      g.I18n,
			Platform:                  g.Platform,
			SubscriptionType:          g.SubscriptionType,
			RateMultiplier:            g.RateMultiplier,
			PeakRateEnabled:           g.PeakRateEnabled,
			PeakStart:                 g.PeakStart,
			PeakEnd:                   g.PeakEnd,
			PeakRateMultiplier:        g.PeakRateMultiplier,
			IsExclusive:               g.IsExclusive,
			ImageRateIndependent:      g.ImageRateIndependent,
			ImageRateMultiplier:       g.ImageRateMultiplier,
			VideoRateIndependent:      g.VideoRateIndependent,
			VideoRateMultiplier:       g.VideoRateMultiplier,
			LongContextPricingEnabled: g.LongContextPricingEnabled,
		}
		groupEnt[g.ID] = g
		order = append(order, g.ID)
	}

	type modelKey struct {
		platform string
		name     string
	}
	// modelIdx[groupID][platform+modelName] = index into byGroup[groupID].Models
	modelIdx := make(map[int64]map[modelKey]int, len(groups))
	pricingAt := s.now(ctx)
	policy := requestDeepSeekPeakPolicy(ctx, s.pricingService)
	for i := range channels {
		ch := &channels[i]
		if ch.Status != StatusActive {
			continue
		}
		ch.normalizeBillingModelSource()
		base, scoped := channelDisplayModels(ctx, s.pricingService, policy, ch, byGroup, pricingAt)

		for _, gid := range ch.GroupIDs {
			pg, ok := byGroup[gid]
			if !ok {
				continue
			}
			supported := base
			if selected, ok := scoped[gid]; ok {
				supported = selected
			}
			idx := modelIdx[gid]
			if idx == nil {
				idx = make(map[modelKey]int, len(supported))
				modelIdx[gid] = idx
			}
			for j := range supported {
				m := supported[j]
				if pg.Platform == PlatformComposite {
					if !isConcreteRequestPlatform(m.Platform) {
						continue
					}
				} else if m.Platform != pg.Platform {
					continue
				}
				if strings.Contains(m.Name, "*") || !groupEnt[gid].ModelAllowlist.Allows(m.Name) {
					continue
				}
				key := modelKey{platform: m.Platform, name: strings.ToLower(m.Name)}
				if at, seen := idx[key]; seen {
					// 先见者胜；仅当已存条目无定价而新条目有定价时升级。
					if pg.Models[at].Pricing == nil && m.Pricing != nil {
						pg.Models[at].Pricing = m.Pricing
					}
					continue
				}
				idx[key] = len(pg.Models)
				pg.Models = append(pg.Models, PlazaModel{
					Name:     m.Name,
					Platform: m.Platform,
					Pricing:  m.Pricing,
				})
			}
		}
	}

	type mediaSource struct {
		account *Account
		models  map[string]UpstreamModelMetadata
	}
	mediaSources := make(map[int64][]mediaSource)
	// Account mappings only add missing names. A scoped estimate needs no media
	// metadata or account query when every requested group already lists the model.
	needAccounts := model == ""
	if !needAccounts {
		key := modelKey{platform, strings.ToLower(model)}
		for _, id := range order {
			if _, found := modelIdx[id][key]; !found {
				needAccounts = true
				break
			}
		}
	}
	if s.accountRepo != nil && needAccounts {
		accounts, err := s.accountRepo.ListSchedulable(ctx)
		if err != nil {
			return nil, fmt.Errorf("list plaza accounts: %w", err)
		}
		candidates := make(map[int64]map[modelKey]string)
		add := func(g *Group, platform, name string) {
			name = strings.TrimSpace(name)
			if name == "" || strings.Contains(name, "*") || !g.ModelAllowlist.Allows(name) {
				return
			}
			if g.Platform == PlatformComposite {
				if !isConcreteRequestPlatform(platform) {
					return
				}
			} else if platform != g.Platform {
				return
			}
			k := modelKey{platform, strings.ToLower(name)}
			if _, found := modelIdx[g.ID][k]; found {
				return
			}
			if candidates[g.ID] == nil {
				candidates[g.ID] = make(map[modelKey]string)
			}
			if prev := candidates[g.ID][k]; prev == "" || name < prev {
				candidates[g.ID][k] = name
			}
		}
		for i := range accounts {
			a := &accounts[i]
			mapping := a.GetModelMapping()
			src := mediaSource{account: a}
			if model == "" && a.IsOpenAI() {
				if snapshot := a.GetUpstreamModelMetadataSnapshot(); snapshot != nil {
					src.models = snapshot.Models
				}
			}
			for _, id := range a.GroupIDs {
				g := groupEnt[id]
				if g == nil {
					continue
				}
				if model == "" && g.Platform == PlatformOpenAI && a.IsOpenAI() {
					mediaSources[id] = append(mediaSources[id], src)
				}
				platform := a.Platform
				boundOpenAI := g.Platform == PlatformDeepseek && a.Platform == PlatformOpenAI
				if boundOpenAI {
					if !isOpenAIAPIKeyBoundToDeepSeekGroup(a, g.ID) {
						continue
					}
					platform = PlatformDeepseek
				}
				for name := range mapping {
					if !boundOpenAI || openAIAPIKeyClaimsDeepSeekModel(a, name) {
						add(g, platform, name)
					}
				}
				if g.ModelAllowlist.Enabled {
					for _, name := range g.ModelAllowlist.Models {
						if (boundOpenAI && openAIAPIKeyClaimsDeepSeekModel(a, name)) || (!boundOpenAI && a.IsModelSupported(name)) {
							add(g, platform, name)
						}
					}
				}
			}
		}
		for id, g := range groupEnt {
			for _, p := range g.ModelPricing {
				platform := p.Platform
				if platform == "" {
					platform = g.Platform
				}
				for _, name := range p.Models {
					add(g, platform, name)
				}
			}
			for k, name := range candidates[id] {
				byGroup[id].Models = append(byGroup[id].Models, PlazaModel{Name: name, Platform: k.platform})
			}
		}
	}
	officialMemo := make(map[string]*PlazaOfficialPricing)
	out := make([]PlazaGroup, 0, len(order))
	for _, gid := range order {
		pg := byGroup[gid]
		if len(pg.Models) == 0 {
			continue
		}
		sort.SliceStable(pg.Models, func(i, j int) bool {
			if pg.Models[i].Name != pg.Models[j].Name {
				return pg.Models[i].Name < pg.Models[j].Name
			}
			return pg.Models[i].Platform < pg.Models[j].Platform
		})
		g := groupEnt[gid]
		var channel *channelLookup
		if len(mediaSources[gid]) > 0 && s.resolver != nil {
			channel, err = lookupOpenAICatalogChannel(ctx, s.resolver.channelService, g)
			if err != nil {
				return nil, err
			}
		}
		listed := pg.Models[:0]
		for _, m := range pg.Models {
			if model != "" && (m.Name != model || m.Platform != platform) {
				continue
			}
			if s.resolver != nil {
				at := pricingAt
				// 复合分组按当前模型的平台校验准入，避免同名价卡按平台优先级串用。
				pricingCtx := ctx
				if g.Platform == PlatformComposite {
					pricingCtx = WithResolvedTargetPlatform(ctx, m.Platform)
				}
				price := s.resolver.Resolve(pricingCtx, PricingInput{Model: m.Name, GroupID: &g.ID, Group: g, PricingAt: at})
				if err := requestResolvedPricingAvailability(s.billingService, m.Name, price); err != nil {
					if m.Pricing == nil {
						continue
					}
					// A published channel rate can still be compared, but is not a billable route.
					m.ReferenceOnly = true
				}
				if price.Mode == BillingModeImage || price.Mode == BillingModePerRequest || price.Mode == BillingModeVideo {
					m.Pricing = price.channelPricing
				} else if price.BasePricing != nil {
					if m.Pricing == nil {
						m.Pricing = &ChannelModelPricing{BillingMode: BillingModeToken, Currency: price.BasePricing.Currency}
					}
					if price.deepseekCalendar != nil {
						state := &DeepSeekPricingState{Timezone: DeepSeekPricingTimezone}
						state.State, state.Label, state.Multiplier = deepseekOfficialStateAt(at, price.deepseekCalendar)
						if next, ok := deepseekOfficialNextSwitchAt(at, price.deepseekCalendar); ok {
							state.NextSwitchAt = &next
						}
						m.DeepSeekPricingState = state
					}
				}
			}
			if !m.ReferenceOnly && len(mediaSources[gid]) > 0 {
				model := m.Name
				if channel != nil {
					model = resolveMapping(channel, gid, model).MappedModel
				}
				ids := g.GetRoutingAccountIDs(m.Name)
				var merged OpenAIMediaCapabilities
				for _, src := range mediaSources[gid] {
					if (len(ids) > 0 && !containsInt64(ids, src.account.ID)) || !src.account.IsModelSupported(model) {
						continue
					}
					actual := resolveOpenAIAccountUpstreamModelForRequest(src.account, model, false)
					flags := src.account.mediaWithModalities(actual, src.models[actual].InputModalities)
					merged.Audio = merged.Audio || flags.Audio
					merged.AudioFile = merged.AudioFile || flags.AudioFile
					merged.ClientVideo = merged.ClientVideo || flags.ClientVideo
					merged.HostedVideo = merged.HostedVideo || flags.HostedVideo
					merged.HostedStream = merged.HostedStream || flags.HostedStream
					merged.LocalAV = merged.LocalAV || flags.LocalAV
					merged.LocalSeek = merged.LocalSeek || flags.LocalSeek
				}
				if merged != (OpenAIMediaCapabilities{}) {
					m.MediaCapabilities = &merged
				}
			}
			s.fillDisplayPricingAt(ctx, &m, g, pricingAt)
			if model == "" {
				m.OfficialPricing = s.lookupOfficialPricing(ctx, m.Name, officialMemo, pricingAt)
			}
			listed = append(listed, m)
		}
		pg.Models = listed
		if len(listed) == 0 {
			continue
		}
		out = append(out, *pg)
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].RateMultiplier != out[j].RateMultiplier {
			return out[i].RateMultiplier < out[j].RateMultiplier
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// ReferenceModels publishes only price catalogue entries and visible channel quotes.
// Never infer an account, route or group from a catalogue entry.
func (s *ModelPlazaService) ReferenceModels(ctx context.Context, visible []PlazaGroup) []PlazaModel {
	seen := map[string]bool{}
	models := map[string]PlazaModel{}
	for _, g := range visible {
		for _, m := range g.Models {
			key := strings.ToLower(m.Name)
			if !m.ReferenceOnly {
				seen[key] = true
			} else if m.Pricing != nil {
				models[key] = m
			}
		}
	}
	p := s.pricingService
	if p != nil {
		// Snapshot exact catalog entries once. A USD reference never authorizes a CNY request.
		nativeEnabled := p.GetControls().NativeCNYEnabled
		p.mu.RLock()
		entries := maps.Clone(p.pricingData)
		var nativeCards map[string]*NativeCNYCard
		if nativeEnabled {
			nativeCards = p.listedNativeCardsLocked()
			for name := range entries {
				if card := p.nativeCNYCards[nativeModelKey(name)]; card != nil && card.Retired {
					delete(entries, name)
				}
			}
		}
		p.mu.RUnlock()
		for name, entry := range entries {
			key := strings.ToLower(name)
			if entry == nil || seen[key] || strings.Contains(name, "*") {
				continue
			}
			price := synthesizePricingFromLiteLLM(entry, nil)
			price.ImageInputPrice = nonZeroPtr(entry.InputCostPerImageToken)
			if price.BillingMode == BillingModeImage && price.PerRequestPrice == nil {
				price.BillingMode = BillingModeToken
			}
			if price.ImageInputPrice == nil && price.CacheWrite1hPrice == nil && price.InputPrice == nil && price.OutputPrice == nil && price.PerRequestPrice == nil && price.ImageOutputPrice == nil && price.CacheWritePrice == nil && price.CacheReadPrice == nil {
				continue
			}
			provider := entry.LiteLLMProvider
			models[key] = PlazaModel{Name: name, Platform: provider, Pricing: price, ReferenceOnly: true}
		}
		if nativeEnabled {
			at := s.now(ctx)
			usePeak := requestDeepSeekPeakPolicy(ctx, p).applies(0, 0, false)
			for _, card := range nativeCards {
				name := card.ModelID
				key := strings.ToLower(name)
				if name == "" || seen[key] || strings.Contains(name, "*") {
					continue
				}
				native, err := p.nativePricingForPeakAt(ctx, name, at, usePeak)
				if err != nil {
					continue
				}
				rates := native.NativeCard.ratesAt(0, at)
				price := &ChannelModelPricing{Currency: "CNY", BillingMode: BillingModeToken, InputPrice: nativePerToken(rates.Input), OutputPrice: nativePerToken(rates.Output), CacheReadPrice: nativePerToken(rates.CacheRead), CacheWritePrice: nativePerToken(rates.CacheWrite), CacheWrite1hPrice: nativePerToken(rates.CacheWrite1h)}
				models[key] = PlazaModel{Name: name, Platform: native.NativeCard.Provider, Pricing: price, ReferenceOnly: true}
			}
		}
	}
	out := make([]PlazaModel, 0, len(models))
	for k, m := range models {
		if !seen[k] {
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// fillDisplayPricing 把模型的展示定价换成实收口径：
// token 模型取计费阶梯表（单价与档位均由真实计费函数得出），
// 图片/按次模型（或阶梯表不可用时）沿用渠道定价与分组图片档位价。
//
//nolint:unused // 调用点只在 //go:build unit 的测试文件里，默认标签构建看不到
func (s *ModelPlazaService) fillDisplayPricing(ctx context.Context, m *PlazaModel, g *Group) {
	s.fillDisplayPricingAt(ctx, m, g, s.now(ctx))
}

func (s *ModelPlazaService) fillDisplayPricingAt(ctx context.Context, m *PlazaModel, g *Group, at time.Time) {
	if groupPricing := matchGroupModelPricing(g, m.Name); groupPricing != nil {
		// 与锁价解析器一致，分组图片档位优先，未配置的尺寸沿用模型价卡。
		m.Pricing = groupImagePricing(groupPricing, g)
		if groupPricing.BillingMode == BillingModeImage || groupPricing.BillingMode == BillingModePerRequest {
			return
		}
		// 分组卡替换了渠道报价，需按解析器已判定的峰谷状态给这张原卡定价。
		if state := m.DeepSeekPricingState; state != nil && hasManualTokenRates(groupPricing) {
			groupPricing.TimePricing = nil
			scaleDisplayPrices(groupPricing, state.Multiplier, tokenPriceOverrides{})
		}
	}
	if s.billingService != nil && s.resolver != nil {
		sched, err := s.billingService.ResolveContextPricingSchedule(ctx, s.resolver, ContextPricingScheduleInput{
			Model:     m.Name,
			Group:     g,
			Platform:  m.Platform,
			PricingAt: at,
		})
		if err == nil && sched != nil && len(sched.Tiers) > 0 {
			m.Pricing = plazaPricingFromSchedule(m.Pricing, sched)
			if len(sched.Tiers) > 1 {
				m.LongContextBasis = sched.Basis
			}
			m.TimePricing = sched.TimePricing
			return
		}
	}
	m.Pricing = groupImagePricing(m.Pricing, g)
}

// plazaPricingFromSchedule 把阶梯表压成展示用的 ChannelModelPricing：
// 平价取首档单价，多档时 Intervals 逐档给出绝对单价；图片/按次字段沿用原始定价。
func plazaPricingFromSchedule(raw *ChannelModelPricing, sched *ContextPricingSchedule) *ChannelModelPricing {
	out := &ChannelModelPricing{BillingMode: BillingModeToken}
	if raw != nil {
		out.Currency = raw.Currency
		out.ImageInputPrice = raw.ImageInputPrice
		out.ImageOutputPrice = raw.ImageOutputPrice
		out.PerRequestPrice = raw.PerRequestPrice
		out.FastMultiplier = raw.FastMultiplier
		out.FlexMultiplier = raw.FlexMultiplier
		out.ReasoningEffortMultipliers = reasoningEffortMultipliersFromPricing(raw)
	}
	if sched.Currency != "" {
		out.Currency = sched.Currency
	}
	first := sched.Tiers[0]
	out.InputPrice = first.Input
	out.OutputPrice = first.Output
	out.CacheWritePrice = first.CacheWrite
	out.CacheWrite1hPrice = first.CacheWrite1h
	out.CacheWrite12hPrice = first.CacheWrite12h
	out.CacheReadPrice = first.CacheRead
	if len(sched.Tiers) > 1 {
		out.Intervals = plazaIntervalsFromTiers(sched.Tiers)
	}
	return out
}

func plazaIntervalsFromTiers(tiers []ContextPricingTier) []PricingInterval {
	intervals := make([]PricingInterval, 0, len(tiers))
	for i, t := range tiers {
		intervals = append(intervals, PricingInterval{
			MinTokens:          t.MinTokens,
			MaxTokens:          t.MaxTokens,
			TierLabel:          t.Label,
			InputPrice:         t.Input,
			OutputPrice:        t.Output,
			CacheWritePrice:    t.CacheWrite,
			CacheWrite1hPrice:  t.CacheWrite1h,
			CacheWrite12hPrice: t.CacheWrite12h,
			CacheReadPrice:     t.CacheRead,
			SortOrder:          i,
		})
	}
	return intervals
}

// lookupOfficialPricing 查询模型的官方参考价（与计费同源：LiteLLM → 内置兜底 → 模型策略），
// 带 memo 避免同名模型重复解析。官方阶梯按无分组、无渠道的口径查阶梯表。
// billingService 为 nil（测试场景）或查不到时返回 nil。
func (s *ModelPlazaService) lookupOfficialPricing(ctx context.Context, modelName string, memo map[string]*PlazaOfficialPricing, at time.Time) *PlazaOfficialPricing {
	if s.billingService == nil {
		return nil
	}
	if cached, ok := memo[modelName]; ok {
		return cached
	}
	var result *PlazaOfficialPricing
	if mp, err := s.billingService.getModelPricingAt(modelName, at); err == nil && mp != nil {
		result = &PlazaOfficialPricing{
			Currency:        mp.Currency,
			InputPrice:      displayTokenRate(mp.InputPricePerToken, mp.TokenPricePresence.Input),
			OutputPrice:     displayTokenRate(mp.OutputPricePerToken, mp.TokenPricePresence.Output),
			CacheWritePrice: displayTokenRate(mp.CacheCreationPricePerToken, mp.TokenPricePresence.CacheWrite),
			CacheReadPrice:  displayTokenRate(mp.CacheReadPricePerToken, mp.TokenPricePresence.CacheRead),
		}
		if mp.NativeCard != nil {
			rates := mp.NativeCard.ratesAt(0, mp.NativePricingAt)
			result.InputPrice = nativePerToken(rates.Input)
			result.OutputPrice = nativePerToken(rates.Output)
			result.CacheReadPrice = nativePerToken(rates.CacheRead)
			result.CacheWritePrice = nativePerToken(rates.CacheWrite)
		}
		// 计费只在支持 5m/1h 分档时使用 1h 价，其余情况 1h 价对用户无意义。
		if mp.SupportsCacheBreakdown {
			result.CacheWrite1hPrice = nonZeroPtr(mp.CacheCreation1hPrice)
		}
		result.CacheWrite12hPrice = mp.CacheCreation12hPricePerToken
		if s.resolver != nil {
			sched, schedErr := s.billingService.ResolveContextPricingSchedule(ctx, s.resolver, ContextPricingScheduleInput{Model: modelName, PricingAt: at})
			if schedErr == nil && sched != nil && len(sched.Tiers) > 0 {
				// 首档已按请求时点计入峰谷。探针可能省略零价，保留价卡明确声明的 0。
				first := sched.Tiers[0]
				result.InputPrice = cmp.Or(first.Input, result.InputPrice)
				result.OutputPrice = cmp.Or(first.Output, result.OutputPrice)
				result.CacheWritePrice = cmp.Or(first.CacheWrite, result.CacheWritePrice)
				result.CacheReadPrice = cmp.Or(first.CacheRead, result.CacheReadPrice)
				if mp.SupportsCacheBreakdown {
					result.CacheWrite1hPrice = cmp.Or(first.CacheWrite1h, result.CacheWrite1hPrice)
				}
				if len(sched.Tiers) > 1 {
					result.Intervals = plazaIntervalsFromTiers(sched.Tiers)
				}
			}
		}
		if result.InputPrice == nil && result.OutputPrice == nil && result.CacheWritePrice == nil &&
			result.CacheWrite1hPrice == nil && result.CacheWrite12hPrice == nil && result.CacheReadPrice == nil && len(result.Intervals) == 0 {
			result = nil
		}
	}
	memo[modelName] = result
	return result
}
