package service

// 本文件由 openai_gateway_service.go 纯移动拆分而来：用量记录、计费成本计算与
// Codex 用量快照。仅做代码搬迁，无任何行为变更。

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

// OpenAIRecordUsageInput input for recording usage
type OpenAIRecordUsageInput struct {
	Result             *OpenAIForwardResult
	APIKey             *APIKey
	User               *User
	Account            *Account
	Subscription       *UserSubscription
	InboundEndpoint    string
	UpstreamEndpoint   string
	UserAgent          string // 请求的 User-Agent
	IPAddress          string // 请求的客户端 IP 地址
	SessionID          string // 客户端显式会话标识（session_id / X-Session-Id 等请求头），仅用于用量行会话关联
	RequestPayloadHash string
	APIKeyService      APIKeyQuotaUpdater
	QuotaPlatform      string // user×platform quota platform resolved by the handler before async billing.
	// PricingAt 是请求级定价时刻（请求开始捕获，与利润门的 D 同源）：高峰因子
	// 按该时刻计算，保证同一请求从准入到扣费不中途变价。零值回退记录时刻
	//（既有行为），供未装配的路径（图片/异步/cyber 等）沿用。
	PricingAt time.Time
	// CyberBlocked 为 true 时把该用量行标记为 cyber（request_type=cyber），计费逻辑不变。
	CyberBlocked bool
	// NativeCompactionV2 is an orthogonal semantic flag captured by the
	// Responses handler from stream=true + compaction_trigger. It never stores
	// the request payload and does not replace the transport request type.
	NativeCompactionV2 bool
	// RoutingUsage 是可选不可变 C6 路由事实；nil 保持历史 NULL，非 nil 时在
	// RecordUsage 任何副作用之前校验并与冻结/认证分组事实核对。
	RoutingUsage *RoutingUsageMetadata
	ChannelUsageFields
}

// CyberPolicyUsageInput 是 cyber 拒绝、未走正常 RecordUsage 的请求记录用量的入参。
// 用量按上游真实 token 计费，与 WS cyber 及正常请求口径一致（InputTokens/OutputTokens
// 取自上游 response.failed 报告的 usage，即 mark.UpstreamInTok/OutTok）。
type CyberPolicyUsageInput struct {
	APIKey        *APIKey
	Account       *Account
	Subscription  *UserSubscription
	RequestID     string
	Model         string
	UpstreamModel string
	PricingAt     time.Time
	Stream        bool
	InputTokens   int
	OutputTokens  int
	// 渠道归因与请求级 meta，使 cyber 计费行与正常 RecordUsage 行口径一致
	// （否则 cyber 行 channel_id 等为空，渠道维度统计会遗漏 cyber 命中）。
	InboundEndpoint    string
	UpstreamEndpoint   string
	UserAgent          string
	IPAddress          string
	SessionID          string
	RequestPayloadHash string
	APIKeyService      APIKeyQuotaUpdater
	NativeCompactionV2 bool
	ChannelUsageFields
}

// RecordCyberPolicyUsageLog 为被上游 cyber_policy 拒绝、未走正常 RecordUsage 的请求
// （HTTP forward 返回错误路径）记录用量并按上游真实 token 计费，使其与 WS cyber 路径、
// 与正常请求的计费口径统一（不再是 tokens=0 免费行）。token 取自上游 response.failed
// 报告的 usage（非流式直接拒通常为 0，cost 随之为 0）。复用 RecordUsage 完成成本计算、
// 扣费与用量行写入（request_type=cyber 由 CyberBlocked 置位）。仅 forward 返回错误的
// 路径由 handler 调用，避免与成功路径的正常 RecordUsage 重复。
func (s *OpenAIGatewayService) RecordCyberPolicyUsageLog(ctx context.Context, in CyberPolicyUsageInput) {
	if s == nil || in.APIKey == nil || in.APIKey.User == nil || in.Account == nil || strings.TrimSpace(in.Model) == "" {
		return
	}
	forwardInputModel := strings.TrimSpace(in.Model)
	if mapped := strings.TrimSpace(in.ChannelMappedModel); mapped != "" {
		forwardInputModel = mapped
	}
	billingModel := resolveOpenAIForwardModel(in.Account, forwardInputModel, "")
	upstreamModel := strings.TrimSpace(in.UpstreamModel)
	if upstreamModel == "" {
		upstreamModel = normalizeOpenAIModelForUpstream(in.Account, billingModel)
	}
	result := &OpenAIForwardResult{
		RequestID:     in.RequestID,
		Model:         in.Model,
		BillingModel:  billingModel,
		UpstreamModel: upstreamModel,
		Stream:        in.Stream,
		Usage: OpenAIUsage{
			InputTokens:  in.InputTokens,
			OutputTokens: in.OutputTokens,
		},
	}
	if err := s.RecordUsage(ctx, &OpenAIRecordUsageInput{
		Result:             result,
		APIKey:             in.APIKey,
		User:               in.APIKey.User,
		Account:            in.Account,
		Subscription:       in.Subscription,
		InboundEndpoint:    in.InboundEndpoint,
		UpstreamEndpoint:   in.UpstreamEndpoint,
		UserAgent:          in.UserAgent,
		IPAddress:          in.IPAddress,
		SessionID:          in.SessionID,
		RequestPayloadHash: in.RequestPayloadHash,
		APIKeyService:      in.APIKeyService,
		ChannelUsageFields: in.ChannelUsageFields,
		CyberBlocked:       true,
		NativeCompactionV2: in.NativeCompactionV2,
		PricingAt:          requestPricingAt(ctx, in.PricingAt),
	}); err != nil {
		logger.LegacyPrintf("service.openai_gateway", "cyber usage record failed: request_id=%s err=%v", in.RequestID, err)
	}
}

// ResolveUserGroupRateMultiplier resolves the same cached multiplier used by OpenAI usage billing.
func (s *OpenAIGatewayService) ResolveUserGroupRateMultiplier(ctx context.Context, userID, groupID int64, groupDefaultMultiplier float64) float64 {
	if s == nil {
		return groupDefaultMultiplier
	}
	resolver := s.userGroupRateResolver
	if resolver == nil {
		resolver = newUserGroupRateResolver(nil, nil, resolveUserGroupRateCacheTTL(s.cfg), nil, "service.openai_gateway")
	}
	return resolver.Resolve(ctx, userID, groupID, groupDefaultMultiplier)
}

func groupBillsOpenAIFastAtStandard(apiKey *APIKey, account *Account, serviceTier string) bool {
	if apiKey == nil || apiKey.Group == nil || !apiKey.Group.FreeOpenAIFast {
		return false
	}
	if account == nil || !account.IsOpenAI() {
		return false
	}
	if !groupSupportsOpenAIFast(apiKey.Group.Platform) {
		return false
	}
	switch normalizeBillingServiceTier(serviceTier) {
	case "priority", "fast":
		return true
	default:
		return false
	}
}

// 运营 preflight SQL（B2-④，上线/放量前人工执行；是一次性运营检查，不是迁移，
// 不要放进 migrations/）。用于在放量前扫出「保存期门禁（B2-③）生效前就已存在、
// 或绕过门禁写入」的无价 ollama_cloud 账号；三条都期望 0 行，均为可直接执行的
// 完整语句，在【业务主库】accounts 表跑；命中处置与存量盘点（第 0 条）见完整
// 迁移手册（运营文档）。已定价模型集合（22 名）取自 billing_service.go
// fallbackPrices 的 ollama 条目：18 条字面名 + 家族兜底可计费的
// kimi-k2.7-code / deepseek-v4.1-flash；查询里 regexp_replace 剥 :tag 的二级
// 比对与两级查价同源。
//
//	-- 1) model_mapping 目标值必须全部有价；期望 0 行（命中先甄别家族兜底
//	--    误报，再补价或改 mapping）
//	WITH priced(model) AS (VALUES
//	  ('nemotron-3-super'),('glm-5.3'),('gpt-oss:120b'),('glm-5.3-flash'),
//	  ('kimi-k2.6'),('kimi-k3'),('deepseek-v4.1-flash'),('minimax-m2.7'),
//	  ('mistral-large-3:675b'),('glm-5.1'),('glm-5.2'),('gpt-oss:20b'),
//	  ('qwen3.5:397b'),('kimi-k2.7-code'),('nemotron-3-nano:30b'),('minimax-m3'),
//	  ('gemma4:31b'),('nemotron-3-ultra'),('deepseek-v4-flash:0731'),
//	  ('deepseek-v4-pro:0813'),('deepseek-v4-flash'),('deepseek-v4-pro'))
//	SELECT a.id, a.name, kv.key AS source_model, kv.value AS target_model
//	FROM accounts a,
//	  jsonb_each_text(COALESCE(a.credentials->'model_mapping','{}'::jsonb)) AS kv
//	WHERE a.deleted_at IS NULL AND a.platform = 'ollama_cloud'
//	  AND btrim(kv.value) <> ''
//	  AND lower(btrim(kv.value)) NOT IN (SELECT model FROM priced)
//	  AND lower(regexp_replace(btrim(kv.value), ':.*$', '')) NOT IN (SELECT model FROM priced);
//
//	-- 1b) extra.allowed_models 清单值必须全部有价（清单存 accounts.extra，不在
//	--    credentials；与 model_mapping 是同地位的两条可出站来源）；期望 0 行
//	WITH priced(model) AS (VALUES
//	  ('nemotron-3-super'),('glm-5.3'),('gpt-oss:120b'),('glm-5.3-flash'),
//	  ('kimi-k2.6'),('kimi-k3'),('deepseek-v4.1-flash'),('minimax-m2.7'),
//	  ('mistral-large-3:675b'),('glm-5.1'),('glm-5.2'),('gpt-oss:20b'),
//	  ('qwen3.5:397b'),('kimi-k2.7-code'),('nemotron-3-nano:30b'),('minimax-m3'),
//	  ('gemma4:31b'),('nemotron-3-ultra'),('deepseek-v4-flash:0731'),
//	  ('deepseek-v4-pro:0813'),('deepseek-v4-flash'),('deepseek-v4-pro'))
//	SELECT a.id, a.name, btrim(m.value) AS allowed_model
//	FROM accounts a, jsonb_array_elements_text(a.extra->'allowed_models') AS m
//	WHERE a.deleted_at IS NULL AND a.platform = 'ollama_cloud'
//	  AND jsonb_typeof(a.extra->'allowed_models') = 'array'
//	  AND btrim(m.value) <> ''
//	  AND lower(btrim(m.value)) NOT IN (SELECT model FROM priced)
//	  AND lower(regexp_replace(btrim(m.value), ':.*$', '')) NOT IN (SELECT model FROM priced);
//
//	-- 2) 空 mapping 账号必须有「有效清单」（非空字符串数组）；期望 0 行
//	--    （空 mapping + 合法清单是合规形态，不算命中；此处命中的是既无 mapping
//	--    又无有效清单的账号——运行时 deny-all，需补 allowed_models/mapping 或下线）
//	SELECT a.id, a.name, a.status, a.schedulable,
//	  CASE WHEN NOT (a.extra ? 'allowed_models') THEN 'no_allowed_models_key'
//	    WHEN jsonb_typeof(a.extra->'allowed_models') <> 'array' THEN 'allowed_models_not_array'
//	    WHEN NOT EXISTS (SELECT 1 FROM jsonb_array_elements_text(a.extra->'allowed_models')
//	                     WHERE btrim(value) <> '') THEN 'allowed_models_empty'
//	  END AS reason
//	FROM accounts a
//	WHERE a.deleted_at IS NULL AND a.platform = 'ollama_cloud'
//	  AND COALESCE(a.credentials->'model_mapping','{}'::jsonb) = '{}'::jsonb
//	  AND (NOT (a.extra ? 'allowed_models')
//	    OR jsonb_typeof(a.extra->'allowed_models') <> 'array'
//	    OR NOT EXISTS (SELECT 1 FROM jsonb_array_elements_text(a.extra->'allowed_models')
//	                   WHERE btrim(value) <> ''));
//
// 上线后观察断言：日志中 `openai_usage.pricing_missing_record_zero_cost` 出现
// 次数必须为 0（出现即回滚放量）。定价门禁已前移到上游 I/O 之前的请求期预检
// （openai_gateway_ollama_cloud_pricing_preflight.go，未定价直接 400，不发上游）；
// 记账阶段不再拒绝——这里只保留零成本落账 + 本告警作为「预检漏放」的兜底观测，
// 两者不互相遮蔽：告警出现即说明有请求绕过了预检，需要排查而不是靠记账阶段补拒。
//

func (usage OpenAIUsage) billingUsageTokens() UsageTokens {
	creationTokens := usage.CacheCreationInputTokens
	if creationTokens <= 0 {
		creationTokens = max(usage.CacheCreation5mTokens, 0) + max(usage.CacheCreation1hTokens, 0)
	}
	tokens := UsageTokens{
		InputTokens:            max(usage.InputTokens-usage.CacheReadInputTokens-creationTokens, 0),
		ImageInputTokens:       max(usage.ImageInputTokens-usage.ImageCacheReadTokens, 0),
		ImageCacheReadTokens:   usage.ImageCacheReadTokens,
		OutputTokens:           usage.OutputTokens,
		CacheCreationTokens:    creationTokens,
		CacheCreation5mTokens:  usage.CacheCreation5mTokens,
		CacheCreation1hTokens:  usage.CacheCreation1hTokens,
		CacheCreation30mTokens: usage.CacheCreation30mInputTokens,
		CacheCreation12hTokens: usage.CacheCreation12hInputTokens,
		CacheReadTokens:        usage.CacheReadInputTokens,
		ImageOutputTokens:      usage.ImageOutputTokens,
	}
	return tokens
}

func (u OpenAIUsage) hasMeasuredTokens() bool {
	return openAIUsageHasTokens(&u) || u.ImageCacheReadTokens > 0 ||
		u.CacheCreation5mTokens > 0 || u.CacheCreation1hTokens > 0 ||
		u.CacheCreation30mInputTokens > 0 || u.CacheCreation12hInputTokens > 0
}

// HasMeasuredUsage distinguishes a partially executed turn from an unmetered
// rejection. A request price on its own is not evidence that execution began.
func (r *OpenAIForwardResult) HasMeasuredUsage() bool {
	return r != nil && (r.Usage.hasMeasuredTokens() || r.ImageCount > 0 || r.VideoCount > 0 ||
		r.SearchCount > 0 || r.WebSearchCalls > 0 || r.AudioUsage != nil)
}

// RecordUsage records usage and deducts balance
func (s *OpenAIGatewayService) RecordUsage(ctx context.Context, input *OpenAIRecordUsageInput) error {
	if input == nil {
		return errors.New("openai usage input is nil")
	}
	routingUsage := cloneRoutingUsageMetadata(input.RoutingUsage)
	if err := validateRoutingUsageFacts(ctx, input.APIKey, routingUsage); err != nil {
		return err
	}
	result := input.Result
	if result == nil {
		return errors.New("openai usage result is nil")
	}
	if result.InputRejected && !result.HasMeasuredUsage() {
		return nil
	}
	apiKey := input.APIKey
	user := input.User
	account := input.Account
	subscription := input.Subscription
	// 配额平台在入口即回退到选中账号平台（含 RecordCyberPolicyUsageLog 等缺省调用方），
	// 使 usagePricingContext 的渠道定价作用域与下方 user×platform 配额扣减严格同源。
	quotaPlatform := input.QuotaPlatform
	if quotaPlatform == "" {
		quotaPlatform = PlatformFromAPIKey(apiKey)
		if quotaPlatform == PlatformComposite && account != nil {
			quotaPlatform = account.Platform
		}
	}
	ctx = usagePricingContext(ctx, apiKey, quotaPlatform)
	if s.rateLimitService != nil && account != nil && account.Platform == PlatformOpenAI {
		s.rateLimitService.ResetOpenAI403Counter(ctx, account.ID)
	}
	billingAccount, err := resolveCredentialAccount(ctx, s.accountRepo, account)
	if err != nil {
		return err
	}
	if result.VideoHasInputVideo != nil {
		ctx = WithVideoPlanInputVideoFact(ctx, *result.VideoHasInputVideo)
	}
	if !isGrokVideoUsageResult(result, nil) {
		ApplyOpenAIImageBillingResolution(result)
	} else if canonicalSeedanceVideoPriceFamily(result.Model) != "" || canonicalSeedanceVideoPriceFamily(result.BillingModel) != "" {
		// PRD-06/K-4: carry the create-time "request included a video input" fact
		// from the deferred pending snapshot into the per-token price tier. The
		// status response cannot reveal it and the create-time context does not
		// survive to this async billing task, so the snapshot is the only source.
		// A miss stays false (higher-priced cell) rather than granting a discount.
		if result.VideoHasInputVideo == nil && user != nil && apiKey != nil {
			taskID := strings.TrimPrefix(strings.TrimSpace(result.ResponseID), "seedance:")
			if s.GrokVideoPendingHasInputVideo(ctx, taskID, user.ID, apiKey.ID) {
				ctx = WithVideoPlanInputVideoFact(ctx, true)
			}
		}
	}
	logServiceTierBillingDowngrade("service.openai_gateway", account, result.RequestID, ApplyOpenAIServiceTierBillingResolution(billingAccount, result))

	// OpenAI input_tokens 是总输入，包含缓存读取和缓存写入明细。
	// 将三类 token 拆成互斥桶，避免缓存写入同时按普通输入和 cache_write 重复计费。
	tokens := result.Usage.billingUsageTokens()
	actualInputTokens := tokens.InputTokens

	requestPricing := GatewayRequestBillingFromContext(ctx)
	var multiplier, imageMultiplier, videoMultiplier, baseMultiplier float64
	var pricingAt time.Time
	var cost *CostBreakdown
	var billingModels []string
	serviceTier := ""
	if result.ServiceTier != nil {
		serviceTier = strings.TrimSpace(*result.ServiceTier)
	}
	longContextBillingGate := openAILongContextBillingGate(billingAccount)
	// 订阅模型豁免与实际发送模型一致，锁价、实时价及账号统计共用。
	modelLongContextExempt := openAISubscriptionLongContextExempt(billingAccount, result)
	if requestPricing != nil {
		facts, known := gatewayRequestBillingAccountFromContext(ctx)
		if !known || facts.accountID != account.ID {
			return fmt.Errorf("%w: missing actual account execution facts", ErrModelPricingUnavailable)
		}
		expected, _, modelErr := frozenGatewayRequestAccountModel(ctx, account.ID)
		if modelErr != nil {
			return modelErr
		}
		if result.emulatedWebSearch {
			// 模拟搜索没有模型出站或响应声明。仅在按上游计费时使用冻结目标，
			// 响应计费由 ScopeFor 回退到认证组基准，不把调度改名写进上游事实。
			if result.UpstreamModel != "" || result.UpstreamResponseModel != "" || result.UpstreamResponseModelConflict {
				return fmt.Errorf("%w: emulated web search contains upstream model facts", ErrModelPricingUnavailable)
			}
		} else if strings.TrimSpace(result.UpstreamModel) != expected {
			return fmt.Errorf("%w: actual upstream model differs from the frozen account model", ErrModelPricingUnavailable)
		}
		mapping, mapErr := requestPricing.MappingFor(facts.groupID)
		if mapErr != nil {
			return mapErr
		}
		if mapping.BillingModelSource == BillingModelSourceResponse && result.UpstreamResponseModelConflict {
			return fmt.Errorf("%w: conflicting upstream response model", ErrModelPricingUnavailable)
		}
		scope, scopeErr := requestPricing.ScopeFor(facts.groupID, expected, result.UpstreamResponseModel)
		if scopeErr != nil {
			return scopeErr
		}
		quote, quoteErr := requestPricing.PricingFor(scope)
		if quoteErr != nil {
			return quoteErr
		}
		// 按次计数类（image/video/audio/web_search/search）不再整笔拒绝：由锁价消费者
		// 按冻结快照分派计价。价格、层级与倍率全部取自冻结 bundle（冻结分组快照 +
		// 冻结解析结果 + 冻结计费服务快照），严禁 apiKeyWithFreshGroupMediaPricing
		// 之类的记账时刻回源取价。按次卡缺价 fail-closed；分组标量维度（web search /
		// search / 音频）未配置时沿用 legacy 默认价并记 WARN（口径详见
		// calculateLockedRequestUsageCost 的注释）。
		group := requestPricing.candidates[facts.groupID].group
		baseMultiplier = quote.BaseMultiplier()
		// 按次媒体倍率与 legacy 同口径：分组开启 ImageRateIndependent /
		// VideoRateIndependent 时用分组独立的 Image/VideoRateMultiplier，否则为基础
		// 倍率（均不含高峰因子）。取值来自冻结分组克隆，冻结后的实时改动不影响本请求。
		imageMultiplier = resolveImageRateMultiplier(&APIKey{Group: group}, baseMultiplier)
		videoMultiplier = resolveVideoRateMultiplier(&APIKey{Group: group}, baseMultiplier)
		costInput := CostInput{
			SelectedAccountID: account.ID, Tokens: tokens, ServiceTier: serviceTier,
			ReasoningEffort:                optionalStringValue(result.ReasoningEffort),
			DisableModelLongContextPricing: modelLongContextExempt,
		}
		cost, err = calculateLockedRequestUsageCost(quote, group, result, costInput, baseMultiplier, imageMultiplier, videoMultiplier)
		if err != nil {
			return err
		} // no live fallback or missing-price zero-cost log
		multiplier = quote.EffectiveMultiplier()
		pricingAt = requestPricing.StartedAt()
		billingModels = []string{scope.BillingModel}
		if group != nil && group.FreeOpenAIFast && billingAccount.IsOpenAI() && groupSupportsOpenAIFast(group.Platform) && (normalizeBillingServiceTier(serviceTier) == "priority" || normalizeBillingServiceTier(serviceTier) == "fast") {
			costInput.ServiceTier = ""
			standard, standardErr := calculateLockedRequestUsageCost(quote, group, result, costInput, baseMultiplier, imageMultiplier, videoMultiplier)
			if standardErr != nil {
				return standardErr
			}
			cost.ActualCost = standard.ActualCost
		}
	} else {
		// Get rate multiplier
		multiplier = 1.0
		if s.cfg != nil {
			multiplier = s.cfg.Default.RateMultiplier
		}
		if apiKey.GroupID != nil && apiKey.Group != nil {
			multiplier = s.ResolveUserGroupRateMultiplier(ctx, user.ID, *apiKey.GroupID, apiKey.Group.RateMultiplier)
		}
		// token 倍率叠加高峰因子（token 计费含图片 token，图片按次倍率不受影响）。
		// 高峰因子按请求级 PricingAt 现算（与利润门 D 同源同刻，跨峰谷请求不中途
		// 变价）；未装配 PricingAt 的路径回退记录时刻，保持既有行为。不并入上面的
		// Resolve，以免污染 user:group 倍率缓存。
		baseMultiplier = multiplier
		pricingAt = requestPricingAt(ctx, input.PricingAt)
		ctx = context.WithValue(ctx, gatewayTokenRequestPricingAtCtxKey{}, pricingAt)
		multiplier, imageMultiplier = computePeakAwareMultipliers(apiKey, baseMultiplier, pricingAt)
		videoMultiplier = resolveVideoRateMultiplier(apiKey, baseMultiplier)
		// 异步视频：倍率按**受理时**冻结值结算，管理员在任务执行期间改倍率不得
		// 改变已提交任务的扣费（PRD-06 AC-B4）。缺失时保持实时解析。
		if result.FrozenVideoMultiplier != nil {
			videoMultiplier = *result.FrozenVideoMultiplier
			if result.FrozenVideoPricing != nil && result.FrozenVideoPricing.Mode == BillingModeToken {
				multiplier = videoMultiplier
			}
		}

		concreteBillingModel := forwardResultBillingModel(result.Model, result.UpstreamModel)
		if result.BillingModel != "" {
			concreteBillingModel = strings.TrimSpace(result.BillingModel)
		}
		if apiKey != nil && apiKey.Group != nil && apiKey.Group.Platform == PlatformComposite &&
			strings.TrimSpace(result.UpstreamModel) != "" &&
			strings.EqualFold(concreteBillingModel, strings.TrimSpace(result.Model)) &&
			!strings.EqualFold(strings.TrimSpace(result.Model), strings.TrimSpace(result.UpstreamModel)) &&
			(s.billingService == nil || !s.billingService.HasIdentifiedPositiveTokenPricing(result.Model)) {
			concreteBillingModel = strings.TrimSpace(result.UpstreamModel)
		}
		billingModel := concreteBillingModel
		if input.BillingModelSource == BillingModelSourceChannelMapped && input.ChannelMappedModel != "" && input.ChannelMappedModel != input.OriginalModel {
			billingModel = input.ChannelMappedModel
		}
		if input.BillingModelSource == BillingModelSourceRequested && input.OriginalModel != "" {
			billingModel = input.OriginalModel
		}
		if apiKey != nil && apiKey.Group != nil && apiKey.Group.Platform == PlatformComposite &&
			concreteBillingModel != "" && billingModel != concreteBillingModel &&
			!compositeAliasHasExplicitChannelPrice(s.resolveOpenAIChannelPricing(ctx, billingModel, apiKey), billingModel) {
			billingModel = concreteBillingModel
		}
		billingModels = usageBillingModelCandidates(
			billingModel,
			concreteBillingModel,
			result.BillingModel,
			input.ChannelMappedModel,
			input.OriginalModel,
			result.UpstreamModel,
			result.Model,
		)
		billingModels = s.filterCNProviderBillingModelCandidates(ctx, account, apiKey, billingModels)
		cost, err = s.calculateOpenAIRecordUsageCost(
			ctx,
			result,
			apiKey,
			billingModels,
			multiplier,
			imageMultiplier,
			videoMultiplier,
			baseMultiplier,
			tokens,
			serviceTier,
			longContextBillingGate,
			modelLongContextExempt,
			pricingAt,
		)
		if err != nil {
			if result.hasFrozenVideoQuote() {
				return err
			} // Accepted quote failures cannot become zero-cost success.
			for _, model := range billingModels {
				if s.billingService.pricingService.RequiresNativeCNY(model) {
					return err
				}
			}
			if !isUsagePricingUnavailableError(err) {
				return err
			}
			logger.L().With(
				zap.String("component", "service.openai_gateway"),
				zap.Strings("billing_models", billingModels),
				zap.String("requested_model", input.OriginalModel),
				zap.String("mapped_model", input.ChannelMappedModel),
				zap.String("upstream_model", result.UpstreamModel),
				zap.Int64("api_key_id", apiKey.ID),
				zap.Int64("account_id", account.ID),
			).Warn("openai_usage.pricing_missing_record_zero_cost", zap.Error(err))
			cost = &CostBreakdown{BillingMode: string(BillingModeToken)}
		}
		// response_model：按上游成功响应自报的模型计费（渠道显式开启才生效）。
		// 采纳条件见 responseModelBillingDeclaration + hasIdentifiedOpenAIResponsePricing
		// + responseModelBillingAdoptable。任一条件不满足都静默回落基线，即开启本模式前的
		// 既有行为。响应模型与基线同名时直接跳过：重算必然同价，白跑一次定价解析。
		baselineBillingModel := firstUsageBillingModel(billingModels)
		if responseModel := responseModelBillingDeclaration(
			input.BillingModelSource,
			result.UpstreamResponseModel,
			result.UpstreamResponseModelConflict,
			result.ImageCount > 0 || result.VideoCount > 0 || result.WebSearchCalls > 0 ||
				result.AudioUsage != nil || result.SearchCount > 0,
		); responseModel != "" && !strings.EqualFold(responseModel, baselineBillingModel) {
			if identified, responseChannelPriced := s.hasIdentifiedOpenAIResponsePricing(ctx, responseModel, apiKey); identified {
				responseModels := s.filterCNProviderBillingModelCandidates(ctx, account, apiKey, usageBillingModelCandidates(responseModel))
				responseCost, responseErr := s.calculateOpenAIRecordUsageCost(
					ctx, result, apiKey, responseModels, multiplier, imageMultiplier,
					videoMultiplier, baseMultiplier, tokens, serviceTier, longContextBillingGate, modelLongContextExempt, pricingAt,
				)
				// 基线定价源以 baselineBillingModel 为准：它正是 calculateOpenAIRecordUsageCost
				// 内部做渠道定价判断时使用的模型，且"首候选有渠道价"必然意味着首候选就是实际
				// 定价基准（有渠道价就一定能算出价，循环不会落到后续候选）。
				baselineChannelPriced := s.resolveOpenAIChannelPricing(ctx, baselineBillingModel, apiKey) != nil
				if responseErr == nil && responseModelBillingAdoptable(cost, responseCost, baselineChannelPriced, responseChannelPriced) {
					logResponseModelBillingApplied("service.openai_gateway", account, result.RequestID,
						baselineBillingModel, responseModel, cost, responseCost)
					billingModels = responseModels
					cost = responseCost
				}
			}
		}

		// Free Fast changes only the customer charge. Keep priority TotalCost and
		// service_tier for upstream accounting, but evaluate ActualCost once more at
		// the Standard tier using the same channel, peak, and long-context policy.
		if groupBillsOpenAIFastAtStandard(apiKey, billingAccount, serviceTier) {
			standardCost, standardErr := s.calculateOpenAIRecordUsageCost(
				ctx,
				result,
				apiKey,
				billingModels,
				multiplier,
				imageMultiplier,
				videoMultiplier,
				baseMultiplier,
				tokens,
				"",
				longContextBillingGate,
				modelLongContextExempt,
				pricingAt,
			)
			if standardErr != nil && !isUsagePricingUnavailableError(standardErr) {
				return standardErr
			}
			// Missing pricing already fell back to a zero-cost log above; keep that
			// usage row instead of dropping it on the Standard re-evaluation.
			if standardErr == nil && cost != nil && standardCost != nil {
				cost.ActualCost = standardCost.ActualCost
			}
		}

	}

	// Determine billing type
	isSubscriptionBilling := subscription != nil && apiKey.Group != nil && apiKey.Group.IsSubscriptionType()
	billingType := BillingTypeBalance
	if isSubscriptionBilling {
		billingType = BillingTypeSubscription
	}

	// Create usage log
	durationMs := int(result.Duration.Milliseconds())
	requestID := resolveUsageBillingRequestID(ctx, result.RequestID)
	if requestPricing != nil {
		requestID = requestPricing.RequestID()
	}
	if result.OpenAIWSMode {
		if upstreamRequestID := strings.TrimSpace(result.RequestID); upstreamRequestID != "" {
			requestID = upstreamRequestID
		}
	}
	// Async Grok video: always use the stable task id for dedup (status + content polls
	// share one bill). Context-local client/local IDs would otherwise create a new row
	// per poll if Redis claim is lost.
	if result.VideoCount > 0 {
		if stable := StableGrokVideoBillingRequestID(firstNonEmpty(
			strings.TrimPrefix(strings.TrimSpace(result.RequestID), "grok-video:"),
			strings.TrimSpace(result.ResponseID),
			strings.TrimPrefix(strings.TrimSpace(requestID), "grok-video:"),
		)); stable != "" {
			requestID = stable
		}
	}

	// 确定 RequestedModel（渠道映射前的原始模型）
	requestedModel := result.Model
	if input.OriginalModel != "" {
		requestedModel = input.OriginalModel
	}
	sentModel := upstreamSentModel(result.Model, result.UpstreamModel)
	if result.UpstreamResponseModelConflict {
		logger.L().Warn("upstream_response_model_conflict",
			zap.String("platform", account.Platform),
			zap.Int64("account_id", account.ID),
			zap.String("request_id", requestID),
			zap.String("sent_model", sentModel),
			zap.String("selected_response_model", strings.TrimSpace(result.UpstreamResponseModel)),
		)
	}

	imageSizeBreakdown := cloneImageSizeBreakdown(result.ImageSizeBreakdown)
	if result.Usage.ImageCacheReadTokens > 0 {
		if imageSizeBreakdown == nil {
			imageSizeBreakdown = make(map[string]int)
		}
		// Keep the image cache split in the existing usage_logs JSONB payload.
		imageSizeBreakdown["image_cache_read_tokens"] = result.Usage.ImageCacheReadTokens
	}
	usageLog := &UsageLog{
		IsProbe:                  apiKey.IsProbe,
		UserID:                   user.ID,
		APIKeyID:                 apiKey.ID,
		AccountID:                account.ID,
		RequestID:                requestID,
		UpstreamRequestID:        usageUpstreamRequestIDPtr(account, result.UpstreamHeaders, result.OpenAIWSMode),
		Model:                    result.Model,
		RequestedModel:           requestedModel,
		UpstreamModel:            optionalTrimmedStringPtr(result.UpstreamModel),
		UpstreamResponseModel:    optionalTrimmedStringPtr(result.UpstreamResponseModel),
		UpstreamModelMismatch:    upstreamModelMismatch(sentModel, result.UpstreamResponseModel),
		ServiceTier:              result.ServiceTier,
		ReasoningEffort:          result.ReasoningEffort,
		RequestedReasoningEffort: coalesceRequestedReasoningEffort(result.RequestedReasoningEffort, result.ReasoningEffort),
		InboundEndpoint:          optionalTrimmedStringPtr(input.InboundEndpoint),
		UpstreamEndpoint:         optionalTrimmedStringPtr(input.UpstreamEndpoint),
		InputTokens:              actualInputTokens,
		OutputTokens:             result.Usage.OutputTokens,
		CacheCreationTokens:      result.Usage.CacheCreationInputTokens,
		CacheCreation5mTokens:    result.Usage.CacheCreation5mTokens,
		CacheCreation1hTokens:    result.Usage.CacheCreation1hTokens,
		CacheCreation30mTokens:   result.Usage.CacheCreation30mInputTokens,
		CacheCreation12hTokens:   result.Usage.CacheCreation12hInputTokens,
		CacheReadTokens:          result.Usage.CacheReadInputTokens,
		ImageInputTokens:         result.Usage.ImageInputTokens,
		ImageOutputTokens:        result.Usage.ImageOutputTokens,
		ImageCount:               result.ImageCount,
		ImageSize:                optionalTrimmedStringPtr(result.ImageSize),
		ImageInputSize:           optionalTrimmedStringPtr(result.ImageInputSize),
		ImageOutputSize:          optionalTrimmedStringPtr(result.ImageOutputSize),
		ImageSizeSource:          optionalTrimmedStringPtr(result.ImageSizeSource),
		ImageSizeBreakdown:       imageSizeBreakdown,
		NativeCompactionV2:       input.NativeCompactionV2,
	}
	routingUsage.apply(usageLog)
	isVideoUsage := isGrokVideoUsageResult(result, billingModels)
	videoDurationSeconds := 0
	if isVideoUsage {
		usageLog.VideoCount = result.VideoCount
		usageLog.VideoResolution = optionalTrimmedStringPtr(NormalizeVideoBillingResolutionOrDefault(result.VideoResolution))
		videoDurationSeconds = NormalizeVideoBillingDurationSecondsOrDefault(result.VideoDurationSeconds)
		usageLog.VideoDurationSeconds = &videoDurationSeconds
	}
	if cost != nil {
		// C-1: 补齐锁价快照的路由与媒体事实，使账单可脱离当前状态复算。
		// served_group_id 优先取本次实际服务组，退回请求的组。
		if usageLog.ServedGroupID != nil {
			cost.ServedGroupID = usageLog.ServedGroupID
		} else if usageLog.GroupID != nil {
			cost.ServedGroupID = usageLog.GroupID
		}
		if cost.RequestStartedAt.IsZero() {
			cost.RequestStartedAt = usageLog.CreatedAt
		}
		if cost.PriceVersion == "" && cost.PricingSnapshot != nil && !cost.PricingSnapshot.NativePricingAt.IsZero() {
			cost.PriceVersion = nativeCNYPriceVersion(cost.PricingSnapshot)
		}
		if isVideoUsage {
			cost.Media = &PricingSnapshotMedia{
				Mode:            mediaBillingModeForSnapshot(cost),
				BillableCount:   usageLog.VideoCount,
				BillableSeconds: float64(videoDurationSeconds),
				SecondsSource:   videoSecondsSource(result),
			}
		}
		usageLog.InputCost = cost.InputCost
		usageLog.PricingSnapshot = costPricingSnapshot(cost)
		usageLog.ImageInputCost = cost.ImageInputCost
		usageLog.OutputCost = cost.OutputCost
		usageLog.ImageOutputCost = cost.ImageOutputCost
		usageLog.CacheCreationCost = cost.CacheCreationCost
		usageLog.CacheReadCost = cost.CacheReadCost
		usageLog.TotalCost = cost.TotalCost
		usageLog.ActualCost = cost.ActualCost
		if s.cfg != nil && s.cfg.RunMode == config.RunModeSimple {
			usageLog.ActualCost = 0
		}
		usageLog.LongContextBillingApplied = cost.LongContextBillingApplied
	}
	if result.hasFrozenVideoQuote() && result.FrozenVideoMultiplier != nil {
		usageLog.RateMultiplier = *result.FrozenVideoMultiplier
	} else if isVideoUsage && (cost == nil || cost.BillingMode != string(BillingModeToken)) {
		usageLog.RateMultiplier = videoMultiplier
	} else if result.ImageCount > 0 && (cost == nil || cost.BillingMode != string(BillingModeToken)) {
		usageLog.RateMultiplier = imageMultiplier
	} else {
		usageLog.RateMultiplier = multiplier
	}
	usageLog.BillingType = billingType
	usageLog.Stream = result.Stream
	if input.CyberBlocked {
		usageLog.RequestType = RequestTypeCyberBlocked
	}
	usageLog.OpenAIWSMode = result.OpenAIWSMode
	usageLog.DurationMs = &durationMs
	usageLog.FirstTokenMs = result.FirstTokenMs
	usageLog.CreatedAt = time.Now()
	// 设置渠道信息
	usageLog.ChannelID = optionalInt64Ptr(input.ChannelID)
	usageLog.ModelMappingChain = optionalTrimmedStringPtr(input.ModelMappingChain)
	// 设置计费模式
	if cost != nil && cost.BillingMode != "" {
		billingMode := cost.BillingMode
		usageLog.BillingMode = &billingMode
	} else if isVideoUsage {
		billingMode := string(BillingModeVideo)
		usageLog.BillingMode = &billingMode
	} else if result.ImageCount > 0 {
		billingMode := string(BillingModeImage)
		usageLog.BillingMode = &billingMode
	} else {
		billingMode := string(BillingModeToken)
		usageLog.BillingMode = &billingMode
	}
	accountRateMultiplier := account.purchaseRateAt(*usageLog.BillingMode, pricingAt)
	usageLog.AccountRateMultiplier = &accountRateMultiplier
	// 添加 UserAgent / IPAddress。取副本地址：指向 input 字段会让整个 input（含 Result
	// 及其引用的请求体）随异步写入的 usageLog 一直存活。
	if userAgent := input.UserAgent; userAgent != "" {
		usageLog.UserAgent = &userAgent
	}
	if ipAddress := input.IPAddress; ipAddress != "" {
		usageLog.IPAddress = &ipAddress
	}

	// 添加 SessionID（客户端显式会话标识；缺失/无效时保持 nil）
	usageLog.SessionID = optionalTrimmedStringPtr(input.SessionID)

	if requestPricing != nil {
		facts, _ := gatewayRequestBillingAccountFromContext(ctx)
		if facts.groupID != 0 {
			groupID := facts.groupID
			usageLog.GroupID = &groupID
		}
	} else if apiKey.GroupID != nil {
		usageLog.GroupID = apiKey.GroupID
	}
	if subscription != nil {
		usageLog.SubscriptionID = &subscription.ID
	}

	// 计算账号统计定价费用（使用最终上游模型匹配自定义规则）
	if apiKey.GroupID != nil {
		applyAccountStatsCost(ctx, usageLog, s.channelService, s.billingService,
			account.ID, *apiKey.GroupID, result.UpstreamModel, result.Model,
			tokens, cost.TotalCost, pricingAt,
			accountStatsLongContextPricingEnabled(longContextBillingGate) && !modelLongContextExempt, 1,
		)
	}

	simpleModeKeyRateLimitOnly := simpleModeKeyRateLimitBillingEnabled(s.cfg, apiKey)
	if s.cfg != nil && s.cfg.RunMode == config.RunModeSimple && !simpleModeKeyRateLimitOnly {
		writeUsageLogBestEffort(ctx, s.usageLogRepo, usageLog, "service.openai_gateway")
		logger.LegacyPrintf("service.openai_gateway", "[SIMPLE MODE] Usage recorded (not billed): user=%d, tokens=%d", usageLog.UserID, usageLog.TotalTokens())
		s.deferredService.ScheduleLastUsedUpdate(account.ID)
		return nil
	}

	_, billingErr := applyUsageBilling(ctx, requestID, usageLog, &postUsageBillingParams{
		Cost:                       cost,
		User:                       user,
		APIKey:                     apiKey,
		Account:                    account,
		Subscription:               subscription,
		RequestPayloadHash:         resolveUsageBillingPayloadFingerprint(ctx, input.RequestPayloadHash),
		IsSubscriptionBill:         isSubscriptionBilling && !simpleModeKeyRateLimitOnly,
		AccountRateMultiplier:      accountRateMultiplier,
		APIKeyService:              input.APIKeyService,
		Platform:                   quotaPlatform,
		SimpleModeKeyRateLimitOnly: simpleModeKeyRateLimitOnly,
	}, s.billingDeps(), s.usageBillingRepo)

	// 只有未接入统一计费仓储的旧路径需要独立写明细。结算失败不能用零价行占用重试键。
	if billingErr == nil && s.usageBillingRepo == nil {
		writeUsageLogBestEffort(ctx, s.usageLogRepo, usageLog, "service.openai_gateway")
	}
	return billingErr
}

// calculateLockedRequestUsageCost 是请求锁价消费者的用量计价分派：token 维度走
// 冻结 quote（LockedRequestPricing.Calculate），按次计数维度按 legacy
// calculateOpenAIRecordUsageCost 的口径映射到冻结按次卡或冻结分组标量价。
//
// 冻结边界：只读冻结 bundle——frozenGroup 是请求建立时克隆的分组快照，quote 内的
// 解析结果/倍率/计费服务同为冻结快照。此处不得调用 apiKeyWithFreshGroupMediaPricing
// 之类的记账时刻回源取价。
//
// 价格缺失时的行为（与 legacy 的默认语义一致，不是一律 fail-closed）：
//   - 按次卡维度（图片/视频，以及音频的 per_request 卡）：冻结卡拿不出所需价格时
//     返回 ErrModelPricingUnavailable，不落零价账。准入契约
//     （requestResolvedPricingAvailability）只保证 per_request/image/video 模式有卡，
//     卡本身缺层级价时在这里 fail-closed。
//   - 分组标量维度（WebSearch / SearchCount / 音频 realtime-tts-stt）：未配置时沿用
//     legacy 的内置默认价（0.01 / 5.0 per 1k / 0.05-15-0.10），显式 0 仍按免费。
//     冻结快照看起来缺这些字段（groupMediaPricingLooksIncomplete）时额外记一条 WARN：
//     legacy 会经由 apiKeyWithFreshGroupMediaPricing 回源补价，锁价路径禁止回源，只能
//     按默认价结算。未知音频模式无价可循，仍然 fail-closed。
//
// 分派顺序与 legacy 一致：WebSearchCalls（独占）→ 视频 → 音频 → 图片 → token
// （SearchCount 为叠加附加费，不替代 token 费）。专用图片端点按分组开关
// 决定是否强制按张，混合请求保留 token 计费。
//
// 与 legacy 显式不同的两点（有意取舍，不随 live 回源/默认价回落）：
//  1. 视频：legacy 在“分组按次卡模式不是 video”时会先用分组标量视频价
//     （video_price_*），再退到内置默认视频价；锁价路径只用冻结按次卡
//     （CalculateWithRate），绝不回落到默认视频价。用例
//     TestLockedMediaVideoPrefersFrozenCardOverGroupScalar 固定该差异。
//  2. 图片/视频倍率不做回源，但保留分组的独立倍率口径（见下方 image/videoRate）。
func calculateLockedRequestUsageCost(
	quote *LockedRequestPricing,
	frozenGroup *Group,
	result *OpenAIForwardResult,
	input CostInput,
	baseMultiplier float64,
	imageRate float64,
	videoRate float64,
) (*CostBreakdown, error) {
	if quote == nil {
		return nil, fmt.Errorf("%w: frozen request pricing quote is missing", ErrModelPricingUnavailable)
	}
	frozenBilling := quote.FrozenBilling()
	if frozenBilling == nil {
		return nil, fmt.Errorf("%w: frozen billing snapshot is missing", ErrModelPricingUnavailable)
	}
	mode := quote.Mode()

	// Codex alpha/search 网页搜索：legacy 为独占按次口径（上游不返回 token 字段），
	// 单价取冻结分组覆盖价，未配置时沿用 0.01 默认价。
	if result != nil && result.WebSearchCalls > 0 {
		var price *float64
		if frozenGroup != nil {
			price = frozenGroup.WebSearchPricePerCall
		}
		if price == nil {
			lockedMediaWarnIncompleteSnapshot(frozenGroup, "web_search")
		}
		searchCost := frozenBilling.CalculateWebSearchCost(result.WebSearchCalls, price, baseMultiplier)
		// C-1: a search-only bill still needs a v2 item, otherwise the whole snapshot
		// falls back to v1 and the frontend reports the lock price as missing.
		if searchCost != nil && searchCost.TotalCost != 0 {
			searchCost.Unit = "per_call"
			searchCost.PricingItems = append(searchCost.PricingItems, CostBreakdownItem{
				Kind:            "search",
				BaseCreditPrice: searchCost.TotalCost / float64(result.WebSearchCalls),
				Usage:           float64(result.WebSearchCalls),
				NormalizedUsage: float64(result.WebSearchCalls),
				Subtotal:        searchCost.TotalCost,
			})
		}
		return searchCost, nil
	}

	// 视频：VideoCount 即权威（isGrokVideoUsageResult）。冻结卡非 token 模式时按
	// legacy 的 Grok/视频口径映射为「次数 × 时长」与分辨率层级，倍率用视频倍率
	// （分组 VideoRateIndependent 时取 VideoRateMultiplier）；token 模式保持
	// token 计费（legacy 同口径）。分组标量视频价/默认价回落按上文声明不参与。
	if isGrokVideoUsageResult(result, nil) && mode != BillingModeToken {
		videoCount := result.VideoCount
		if videoCount <= 0 {
			videoCount = 1
		}
		durationSeconds := NormalizeVideoBillingDurationSecondsOrDefault(result.VideoDurationSeconds)
		units := float64(videoCount)
		if mode == BillingModeVideo {
			// 视频卡按秒计价：UsageUnits = 条数 × 秒数。
			units = float64(videoCount * durationSeconds)
		}
		input.RequestCount = videoCount
		input.UsageUnits = units
		input.SizeTier = NormalizeVideoBillingResolutionOrDefault(result.VideoResolution)
		cost, err := quote.CalculateWithRate(input, videoRate)
		if err != nil {
			return nil, err
		}
		cost.BillingMode = string(BillingModeVideo)
		return cost, nil
	}

	// 音频：冻结卡为 per_request 时按 UsageUnits + 模式层级计费（倍率同 legacy =
	// 基础倍率）；否则沿用 legacy 的冻结分组标量价（realtime/tts/stt，未配置时用内置
	// 默认价）。未知模式无价可循，fail-closed 而不是零价落账。
	if result != nil && result.AudioUsage != nil {
		if mode == BillingModePerRequest {
			input.UsageUnits = result.AudioUsage.DurationOrUnits
			input.SizeTier = result.AudioUsage.Mode
			return quote.Calculate(input)
		}
		switch strings.ToLower(strings.TrimSpace(result.AudioUsage.Mode)) {
		case "realtime", "tts", "stt":
		default:
			return nil, fmt.Errorf("%w: unknown audio billing mode %q", ErrModelPricingUnavailable, result.AudioUsage.Mode)
		}
		audioConfig := lockedGroupAudioPriceConfig(frozenGroup)
		if !lockedGroupAudioPriceConfigured(audioConfig, result.AudioUsage.Mode) {
			lockedMediaWarnIncompleteSnapshot(frozenGroup, "audio")
		}
		return frozenBilling.CalculateAudioCost(
			result.AudioUsage.Mode,
			result.AudioUsage.DurationOrUnits,
			audioConfig,
			baseMultiplier,
		), nil
	}

	// 专用图片端点开启按张计费时，token 卡改用请求冻结的分组尺寸价。
	// 混合请求仍计图文 token，非 token 卡使用自身的尺寸阶梯。
	if result != nil && result.ImageCount > 0 {
		if mode != BillingModeToken {
			input.RequestCount = result.ImageCount
			input.SizeTier = NormalizeImageBillingTierOrDefault(result.ImageSize)
			return quote.CalculateWithRate(input, imageRate)
		}
		if imageCountBillingApplies(&APIKey{Group: frozenGroup}, result.ImageEndpoint) {
			return calculateLockedGroupImageCost(quote, result.ImageCount, result.ImageSize)
		}
	}

	// token 计费；SearchCount 与其相加（legacy 的叠加口径，不替换 token 费）。
	cost, err := quote.Calculate(input)
	if err != nil {
		return nil, err
	}
	if result != nil && result.SearchCount > 0 {
		var price *float64
		if frozenGroup != nil {
			price = frozenGroup.GetSearchPricePer1k()
		}
		if price == nil {
			lockedMediaWarnIncompleteSnapshot(frozenGroup, "search")
		}
		mergeSearchSurcharge(cost, frozenBilling.CalculateSearchCost(result.SearchCount, price, baseMultiplier), result.SearchCount)
	}
	return cost, nil
}

// mergeSearchSurcharge folds a per-call search surcharge into a token breakdown.
//
// C-1 requires the stored snapshot to satisfy
// total_credit == group_multiplier x sum(items[].subtotal) (11-共享契约.md:47), and
// group_multiplier is derived as ActualCost/TotalCost. Adding the surcharge to
// TotalCost/ActualCost alone therefore dilutes the multiplier and breaks the check the
// frontend uses to validate a snapshot. The surcharge is a real billable item, so it
// gets its own item; subtotals stay pre-multiplier like every other item.
//
// unit becomes "per_call": the mixed bill is dominated by neither token nor call
// pricing, and the per-item facts are what the snapshot is read for.
func mergeSearchSurcharge(cost *CostBreakdown, searchCost *CostBreakdown, callCount int) {
	if cost == nil || searchCost == nil || callCount <= 0 {
		return
	}
	if searchCost.TotalCost == 0 && searchCost.ActualCost == 0 {
		return
	}
	if cost.Unit == "" {
		cost.Unit = "per_call"
	}
	cost.PricingItems = append(cost.PricingItems, CostBreakdownItem{
		Kind:            "search",
		BaseCreditPrice: searchCost.TotalCost / float64(callCount),
		Usage:           float64(callCount),
		NormalizedUsage: float64(callCount),
		Subtotal:        searchCost.TotalCost,
	})
	cost.TotalCost += searchCost.TotalCost
	cost.ActualCost += searchCost.ActualCost
}

// lockedMediaWarnIncompleteSnapshot 在冻结分组快照看起来缺少媒体/搜索/语音标量价、
// 该维度只能按内置默认价结算时记一条 WARN。legacy 在这条路径上会通过
// apiKeyWithFreshGroupMediaPricing 回源查库补价，锁价路径禁止回源，只告警不改价。
func lockedMediaWarnIncompleteSnapshot(frozenGroup *Group, dimension string) {
	if frozenGroup == nil || !groupMediaPricingLooksIncomplete(frozenGroup) {
		return
	}
	logger.L().With(
		zap.String("component", "service.openai_gateway"),
		zap.String("dimension", dimension),
		zap.Int64("group_id", frozenGroup.ID),
	).Warn("openai_usage.locked_media_frozen_snapshot_incomplete_default_price")
}

// lockedGroupAudioPriceConfigured 判断冻结分组是否显式配置了该音频模式的标量价。
// 未配置时 CalculateAudioCost 会用内置默认价（legacy 同语义）。
func lockedGroupAudioPriceConfigured(config *audioPriceConfig, mode string) bool {
	if config == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "realtime":
		return config.RealtimePerMin != nil
	case "tts":
		return config.TTSPerMChars != nil
	case "stt":
		return config.STTPerHour != nil
	default:
		return false
	}
}

// lockedGroupAudioPriceConfig 从冻结分组快照取音频标量价（realtime/tts/stt）。
// 与 legacy 的 groupAudioPriceConfigFromAPIKey 同字段，但只读冻结快照，不回源。
func lockedGroupAudioPriceConfig(frozenGroup *Group) *audioPriceConfig {
	if frozenGroup == nil {
		return nil
	}
	return &audioPriceConfig{
		RealtimePerMin: frozenGroup.AudioRealtimePricePerMin,
		TTSPerMChars:   frozenGroup.AudioTTSPricePerMillionChars,
		STTPerHour:     frozenGroup.AudioSTTPricePerHour,
	}
}

// hasIdentifiedOpenAIResponsePricing 判断上游自报的响应模型是否可以作为计费基准，
// 并回传它是否解析到了渠道级定价（供 responseModelBillingAdoptable 的跨定价源守卫使用，
// 避免为此再解析一次）。
// 只接受管理员为该模型显式配置的渠道定价，或价格表中能被确定性识别的条目；
// 刻意不接受按子串猜出来的系列兜底价，否则上游随便编一个含 "haiku" 的名字就能把
// 计费拉到最便宜的系列价上。详见 responseModelBillingDeclaration。
func (s *OpenAIGatewayService) hasIdentifiedOpenAIResponsePricing(ctx context.Context, model string, apiKey *APIKey) (identified bool, channelPriced bool) {
	model = strings.TrimSpace(model)
	if model == "" {
		return false, false
	}
	if s.resolveOpenAIChannelPricing(ctx, model, apiKey) != nil {
		return true, true
	}
	return s.billingService.HasIdentifiedTokenPricing(model), false
}

// openAILongContextBillingGate returns the per-account long-context opt-in.
// The flag is an OpenAI-only account setting, so other platforms (Grok) return
// nil — "no per-account gate" — and are governed by the group toggle alone.
// Returning a hardcoded false for them would veto the official model ladders
// (e.g. the Grok >=200k 2x card) that no account setting can ever re-enable.
func openAILongContextBillingGate(account *Account) *bool {
	if account == nil || !account.IsOpenAI() {
		return nil
	}
	enabled := account.IsOpenAILongContextBillingEnabled()
	return &enabled
}

// openAISubscriptionLongContextExempt 按实际凭据和最终发送模型判断订阅豁免。
// GPT-6.1 / GPT-6.2 / GPT-6.3 的订阅请求不再收取模型长上下文附加费；API Key 仍使用 API 价卡。
// 使用发送模型，避免客户别名、渠道计费模型或响应模型计费切换改变上游订阅规则。
func openAISubscriptionLongContextExempt(account *Account, result *OpenAIForwardResult) bool {
	if !account.IsOpenAIOAuthLike() || result == nil {
		return false
	}
	model := strings.TrimSpace(result.UpstreamModel)
	if model == "" {
		model = result.Model
	}
	return openai.GPT63ModelID(model) != "" || openai.GPT62ModelID(model) != "" || openai.IsGPT61SolModelSpelling(model) || openai.IsGPT61TerraModelSpelling(model)
}

func (s *OpenAIGatewayService) calculateOpenAIRecordUsageCost(
	ctx context.Context,
	result *OpenAIForwardResult,
	apiKey *APIKey,
	billingModels []string,
	multiplier float64,
	imageMultiplier float64,
	videoMultiplier float64,
	webSearchMultiplier float64,
	tokens UsageTokens,
	serviceTier string,
	longContextBillingGate *bool,
	modelLongContextExempt bool,
	pricingAt time.Time,
) (*CostBreakdown, error) {
	pricingAt = requestPricingAt(ctx, pricingAt)
	ctx = context.WithValue(ctx, gatewayTokenRequestPricingAtCtxKey{}, pricingAt)
	billingModel := firstUsageBillingModel(billingModels)
	if result.hasFrozenVideoQuote() {
		return s.calculateFrozenVideoCost(ctx, result, tokens, serviceTier, longContextBillingGate)
	}
	if result != nil && result.WebSearchCalls > 0 {
		// Codex alpha/search 网页搜索按次计费：上游不返回 usage/token 字段，单价只取
		// 分组覆盖价（nil 时默认 0.01 = 官方 $10/1000 次），不参与渠道级模型定价。
		// 倍率与 image/video 按次口径一致：使用不含高峰因子的基础倍率
		//（用户专属 > 分组 rate_multiplier > 系统默认），与分组表单的价格预览承诺一致。
		return s.billingService.CalculateWebSearchCost(result.WebSearchCalls, webSearchPricePerCallFromAPIKey(apiKey), webSearchMultiplier), nil
	}
	// PRD-06/K-4: Ark Seedance bills per token (or per request/second) through the
	// operator's video price plan, not through the LLM token table. Seedance results
	// carry token usage but no VideoCount, so they would otherwise never reach the
	// video cost path. A configured plan therefore takes precedence here; without a
	// plan the legacy token settlement is preserved unchanged.
	if seedanceVideoPricingAvailable(apiKey, billingModel) {
		planCost, hasPlan := s.calculateOpenAIVideoPlanCost(ctx, apiKey, billingModel, result, videoMultiplier)
		if hasPlan {
			if planCost == nil {
				return nil, fmt.Errorf("%w: video price plan is missing a usable tier for model %q", ErrModelPricingUnavailable, billingModel)
			}
			return planCost, nil
		}
	}
	if isGrokVideoUsageResult(result, billingModels) {
		if resolved := s.resolveOpenAIChannelPricing(ctx, billingModel, apiKey); resolved == nil || resolved.Mode != BillingModeToken {
			// PRD-06/K-4: a missing video tariff is an error, not a zero price. The
			// caller's missing-pricing branch records the zero-cost row with a
			// warning, which is the existing fail-closed contract; it never reaches
			// getDefaultVideoPrice's image-price fallback.
			return s.calculateOpenAIVideoCost(ctx, billingModel, apiKey, result, videoMultiplier)
		}
	}
	if result != nil && result.AudioUsage != nil {
		if resolved := s.resolveOpenAIChannelPricing(ctx, billingModel, apiKey); resolved != nil &&
			(resolved.Mode == BillingModePerRequest) {
			gid := apiKey.Group.ID
			return s.billingService.CalculateCostUnified(CostInput{
				Ctx: ctx, Model: billingModel, GroupID: &gid, Group: apiKey.Group,
				UsageUnits: result.AudioUsage.DurationOrUnits, SizeTier: result.AudioUsage.Mode,
				RateMultiplier: webSearchMultiplier, Resolver: s.resolver, Resolved: resolved,
				ReasoningEffort: optionalStringValue(result.ReasoningEffort),
			})
		}
		cfg := groupAudioPriceConfigFromAPIKey(apiKey)
		return s.billingService.CalculateAudioCost(result.AudioUsage.Mode, result.AudioUsage.DurationOrUnits, cfg, webSearchMultiplier), nil
	}

	if result != nil && result.ImageCount > 0 {
		// 分组显式开启按张计费且来自图片端点时强制走图片计费；否则渠道 token 定价优先。
		// 混合的 Responses/Chat/WS 请求即使产出了图片，也不能因开关丢失文本 token 费用。
		if imageCountBillingApplies(apiKey, result.ImageEndpoint) {
			return s.calculateOpenAIImageCost(ctx, billingModel, apiKey, result, imageMultiplier), nil
		}
		if resolved := s.resolveOpenAIChannelPricing(ctx, billingModel, apiKey); resolved == nil || resolved.Mode != BillingModeToken {
			return s.calculateOpenAIImageCost(ctx, billingModel, apiKey, result, imageMultiplier), nil
		}
	}

	// Token path (optional search surcharge is additive — never replaces token cost).
	var tokenCost *CostBreakdown
	var lastErr error
	if len(billingModels) > 0 && billingModel != "" {
		for _, candidate := range billingModels {
			candidate = strings.TrimSpace(candidate)
			if candidate == "" {
				continue
			}
			cost, err := s.calculateOpenAIRecordUsageTokenCost(
				ctx,
				apiKey,
				candidate,
				multiplier,
				pricingAt,
				tokens,
				serviceTier,
				optionalStringValue(result.ReasoningEffort),
				longContextBillingGate,
				modelLongContextExempt,
			)
			if err == nil {
				tokenCost = cost
				break
			}
			lastErr = err
		}
	}
	// Search surcharge is additive. Never let a zero/default search cost mask a
	// real token-pricing failure for requests that attempted token billing.
	searchCost := (*CostBreakdown)(nil)
	if result != nil && result.SearchCount > 0 {
		price := groupSearchPricePer1kFromAPIKey(apiKey)
		if price != nil && *price == 0 {
			logger.L().Info("openai_usage.search_price_per_1k_explicit_free",
				zap.Int("search_count", result.SearchCount),
				zap.String("model", billingModel),
				zap.Int64("api_key_id", apiKey.ID),
				zap.Any("group_id", apiKey.GroupID),
			)
		}
		searchCost = s.billingService.CalculateSearchCost(result.SearchCount, price, webSearchMultiplier)
	}

	tokenBillingAttempted := len(billingModels) > 0 && billingModel != ""
	if tokenCost == nil {
		if tokenBillingAttempted {
			if lastErr == nil {
				lastErr = fmt.Errorf("%w: no non-empty billing model candidates", ErrModelPricingUnavailable)
			}
			return nil, fmt.Errorf("calculate OpenAI usage cost failed for billing models %s: %w", strings.Join(billingModels, ","), lastErr)
		}
		// Search-only (no model / pure tool path): allow search billing alone.
		if searchCost != nil {
			return searchCost, nil
		}
		// 空候选按「无价可循」处理并携带 ErrModelPricingUnavailable：上层据此走
		// 零成本+告警落账，而不是丢弃整条 usage 记录。CN 账号的 claude-* 候选被
		// filterCNProviderBillingModelCandidates 全数过滤后即落到这里。
		if lastErr == nil {
			lastErr = fmt.Errorf("%w: openai usage billing model is empty", ErrModelPricingUnavailable)
		}
		return nil, fmt.Errorf("calculate OpenAI usage cost failed for billing models %s: %w", strings.Join(billingModels, ","), lastErr)
	}
	if searchCost == nil || (searchCost.TotalCost == 0 && searchCost.ActualCost == 0) {
		return tokenCost, nil
	}
	// Additive: tokens + search surcharge.
	tokenCost.TotalCost += searchCost.TotalCost
	tokenCost.ActualCost += searchCost.ActualCost
	return tokenCost, nil
}

// seedanceVideoPricingAvailable reports whether a Seedance result can be priced for
// this group, which is exactly the set the create-time gate accepts
// (GroupHasSeedanceVideoPrice: a metering plan OR the legacy per-model slots).
//
// The routing gate must use this rather than the Seedance plan check alone. Otherwise a
// group configured with only the legacy per-model slots passes the create gate,
// generates upstream, and then never enters the video cost path — it falls through to
// LLM token billing and is recorded at zero cost with a warning. Keeping the two sets
// equal is the point of SeedanceLegacyPerSecondPlan.
func seedanceVideoPricingAvailable(apiKey *APIKey, billingModel string) bool {
	if apiKey == nil || apiKey.Group == nil {
		return false
	}
	if canonicalSeedanceVideoPriceFamily(billingModel) == "" {
		return false
	}
	if GroupHasVideoPricePlan(apiKey.Group, billingModel) {
		return true
	}
	return SeedanceLegacyPerSecondPlan(apiKey.Group, billingModel) != nil
}

func isGrokVideoBillingModel(model string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(model)), "grok-imagine-video")
}

func isGrokVideoUsageResult(result *OpenAIForwardResult, billingModels []string) bool {
	if result == nil || result.VideoCount <= 0 {
		return false
	}
	// VideoCount alone is authoritative for async video completion billing.
	// Prefer model-family match when present; never drop video mode on rename/mapping.
	candidates := append([]string{}, billingModels...)
	candidates = append(candidates, result.BillingModel, result.Model, result.UpstreamModel)
	for _, candidate := range candidates {
		if isGrokVideoBillingModel(candidate) {
			return true
		}
	}
	return true
}

func isUsagePricingUnavailableError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrModelPricingUnavailable) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "no pricing available") || strings.Contains(msg, "pricing not found")
}

func (s *OpenAIGatewayService) calculateOpenAIRecordUsageTokenCost(
	ctx context.Context,
	apiKey *APIKey,
	billingModel string,
	multiplier float64,
	pricingAt time.Time,
	tokens UsageTokens,
	serviceTier string,
	reasoningEffort string,
	longContextBillingGate *bool,
	modelLongContextExempt bool,
) (*CostBreakdown, error) {
	input := CostInput{
		Ctx: ctx, Model: billingModel, Tokens: tokens, RequestCount: 1, RateMultiplier: multiplier,
		PricingAt: pricingAt, ServiceTier: serviceTier, LongContextBillingEnabled: longContextBillingGate,
		DisableModelLongContextPricing: modelLongContextExempt,
	}
	input.ReasoningEffort = reasoningEffort
	input.Group = apiKey.Group
	if s.resolver != nil && apiKey.Group != nil {
		input.GroupID = &apiKey.Group.ID
		input.Resolver = s.resolver
	}
	return s.billingService.CalculateCostUnified(input)
}

func (s *OpenAIGatewayService) calculateOpenAIImageCost(
	ctx context.Context,
	billingModel string,
	apiKey *APIKey,
	result *OpenAIForwardResult,
	multiplier float64,
) *CostBreakdown {
	sizeTier := NormalizeImageBillingTierOrDefault(result.ImageSize)
	resolved := s.resolveOpenAIChannelPricing(ctx, billingModel, apiKey)
	if resolved != nil && resolved.Source == PricingSourceGroup &&
		(resolved.Mode == BillingModePerRequest || resolved.Mode == BillingModeImage) {
		gid := apiKey.Group.ID
		cost, err := s.billingService.CalculateCostUnified(CostInput{
			Ctx: ctx, Model: billingModel, GroupID: &gid, Group: apiKey.Group,
			RequestCount: result.ImageCount, SizeTier: sizeTier,
			RateMultiplier: multiplier, Resolver: s.resolver, Resolved: resolved,
			ReasoningEffort: optionalStringValue(result.ReasoningEffort),
		})
		if err == nil {
			return cost
		}
	}
	groupConfig := imagePriceConfigFromAPIKey(apiKey)
	if apiKeyHasConfiguredImagePrice(apiKey, sizeTier) {
		return s.billingService.CalculateImageCost(billingModel, sizeTier, result.ImageCount, groupConfig, multiplier)
	}
	if refreshed := s.apiKeyWithFreshGroupMediaPricing(ctx, apiKey); refreshed != apiKey {
		apiKey = refreshed
		groupConfig = imagePriceConfigFromAPIKey(apiKey)
		if apiKeyHasConfiguredImagePrice(apiKey, sizeTier) {
			return s.billingService.CalculateImageCost(billingModel, sizeTier, result.ImageCount, groupConfig, multiplier)
		}
	}
	if resolved != nil && resolved.Source == PricingSourceChannel &&
		(resolved.Mode == BillingModePerRequest || resolved.Mode == BillingModeImage) {
		gid := apiKey.Group.ID
		cost, err := s.billingService.CalculateCostUnified(CostInput{
			Ctx:             ctx,
			Model:           billingModel,
			GroupID:         &gid,
			Group:           apiKey.Group,
			RequestCount:    result.ImageCount,
			SizeTier:        sizeTier,
			ReasoningEffort: optionalStringValue(result.ReasoningEffort),
			RateMultiplier:  multiplier,
			Resolver:        s.resolver,
			Resolved:        resolved,
		})
		if err == nil {
			return cost
		}
		logger.LegacyPrintf("service.openai_gateway", "Calculate image channel cost failed: %v", err)
	}

	return s.billingService.CalculateImageCost(billingModel, sizeTier, result.ImageCount, groupConfig, multiplier)
}

// ---- PRD-06/K-4 video price plans on the real billing path ----

// videoBillingPlanTokenUsage reports the completion-token usage that Ark bills
// for one video task. Ark reconciles on usage.completion_tokens (the whole
// generation), so the value must reach the plan path. A legacy per-second caller
// that carries no token usage must not be silently priced as zero.
func videoBillingPlanTokenUsage(result *OpenAIForwardResult) int {
	if result == nil {
		return 0
	}
	if result.Usage.OutputTokens > 0 {
		return result.Usage.OutputTokens
	}
	return 0
}

// videoPlanInputVideoCtxKey carries "the request included a video input" — the
// second dimension of Ark's per-token price table — from the usage-record input
// down to the plan cost calculation.
//
// It travels on the context because the flag is known at the media handler (from
// the create body / pending snapshot) while the cost is computed later inside
// RecordUsage, and OpenAIForwardResult deliberately stays outside this change.
type videoPlanInputVideoCtxKey struct{}

// WithVideoPlanInputVideoFact records whether the request carried a video input.
// The default (absent value) is false: without proof we bill the higher
// without-input-video cell instead of granting a discount on a guess.
func WithVideoPlanInputVideoFact(ctx context.Context, hasInputVideo bool) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, videoPlanInputVideoCtxKey{}, hasInputVideo)
}

func videoPlanInputVideoFromContext(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	hasInputVideo, _ := ctx.Value(videoPlanInputVideoCtxKey{}).(bool)
	return hasInputVideo
}

// calculateOpenAIVideoPlanCost prices a video result with the group's
// video_price_plans entry when one is configured.
//
// Contract (TS-06):
//   - A configured plan always wins over the legacy per-second tariff and over the
//     bundled defaults, so an operator who moved a family to per_token/per_request
//     is never billed by the old per-second path.
//   - A plan whose mode is valid but whose tier/token usage is missing fails closed
//     with ErrModelPricingUnavailable. It must NOT fall back to the per-second rate
//     or to getDefaultVideoPrice (which ends in the image price).
//   - No plan at all returns (nil, false): the caller keeps the existing path, which
//     is what keeps Grok's per_second behavior unchanged.
func (s *OpenAIGatewayService) calculateOpenAIVideoPlanCost(
	ctx context.Context,
	apiKey *APIKey,
	billingModel string,
	result *OpenAIForwardResult,
	multiplier float64,
) (*CostBreakdown, bool) {
	// 异步视频优先用**受理时**冻结的报价（PRD-06 AC-B4）；缺失才实时解析。
	plan := result.FrozenVideoPlan
	if plan == nil {
		plan = videoPlanFromAPIKey(apiKey, billingModel)
	}
	if plan == nil {
		// B-4: the create-time gate (GroupHasSeedanceVideoPrice) also accepts the legacy
		// per-model / flat video price columns for Seedance. Settlement must cover the
		// same set, otherwise a group that passes the gate with only those slots would be
		// accepted, generate upstream, and then record zero cost. Synthesize the
		// equivalent per_second plan so "passes the gate" and "can settle" stay equal.
		// Still fail closed: a group with no usable slot yields nil and keeps the
		// existing (nil, false) behaviour.
		if apiKey != nil {
			plan = SeedanceLegacyPerSecondPlan(apiKey.Group, billingModel)
		}
		if plan == nil {
			return nil, false
		}
	}
	cost, err := s.billingService.CalculateVideoCostFromPlan(VideoCostInput{
		Model:            billingModel,
		Resolution:       result.VideoResolution,
		VideoCount:       result.VideoCount,
		DurationSeconds:  result.VideoDurationSeconds,
		CompletionTokens: videoBillingPlanTokenUsage(result),
		HasInputVideo:    videoPlanInputVideoFromContext(ctx),
		Plan:             plan,
		RateMultiplier:   multiplier,
	})
	if err != nil {
		// Fail closed: return a nil-cost signal so the caller records an
		// unavailable-pricing outcome instead of inventing a tariff.
		logger.L().With(
			zap.String("component", "service.openai_gateway"),
			zap.String("model", billingModel),
			zap.String("video_billing_mode", string(plan.Mode)),
			zap.Int("video_count", result.VideoCount),
			zap.Int("completion_tokens", result.Usage.OutputTokens),
		).Warn("openai_usage.video_price_plan_failed_closed", zap.Error(err))
		return nil, true
	}
	return cost, true
}

// seedanceHasVideoInput reports whether a Seedance create request carried a video
// input (content[].video_url or a draft_task). It is deliberately conservative:
// anything it cannot prove counts as "no video input", which bills the higher
// without-input-video cell instead of granting a discount we cannot justify.
func seedanceHasVideoInput(body []byte) bool {
	if len(body) == 0 || !gjson.ValidBytes(body) {
		return false
	}
	content := gjson.GetBytes(body, "content")
	if !content.IsArray() {
		return false
	}
	for _, item := range content.Array() {
		switch strings.TrimSpace(item.Get("type").String()) {
		case "video_url", "draft_task":
			return true
		}
	}
	return false
}

// SeedanceRequestHasVideoInput reports whether an Ark Seedance create body carried
// a video input, for the create-time pending snapshot. Conservative: only an
// explicit content[].video_url / draft_task counts; anything unprovable is false,
// which bills the higher without-input-video token cell.
func SeedanceRequestHasVideoInput(body []byte) bool {
	return seedanceHasVideoInput(body)
}

// GetDefaultVideoPriceForModel exposes the bundled video default for diagnostics
// and tests. It exists so callers can assert that a model without any configured
// plan is NOT silently priced through the image fallback.
func (s *BillingService) GetDefaultVideoPriceForModel(model, resolution string) float64 {
	return s.getDefaultVideoPrice(model, resolution)
}

// calculateOpenAIVideoCost prices one async video result.
//
// It returns ErrModelPricingUnavailable (wrapped) when the result must not be
// priced: the caller's existing missing-pricing handling records a zero-cost row
// with a warning rather than inventing a tariff. Returning an error — instead of a
// nil breakdown or a guessed price — is what keeps a plan-less or
// partially-priced video out of the image-price fallback (TS-06).
func (s *OpenAIGatewayService) calculateOpenAIVideoCost(
	ctx context.Context,
	billingModel string,
	apiKey *APIKey,
	result *OpenAIForwardResult,
	multiplier float64,
) (*CostBreakdown, error) {
	if result.hasFrozenVideoQuote() {
		return s.calculateFrozenVideoCost(ctx, result, UsageTokens{OutputTokens: result.Usage.OutputTokens}, "", nil)
	}
	plan, pricing, source, err := s.resolveVideoTariff(ctx, apiKey, billingModel, result.VideoResolution)
	if err != nil {
		return nil, err
	}
	copy := *result
	copy.BillingModel = billingModel
	copy.FrozenVideoPlan = plan
	copy.FrozenVideoPricing = pricing
	copy.FrozenVideoMultiplier = &multiplier
	copy.FrozenVideoPriceSource = source
	if isGrokVideoBillingModel(billingModel) {
		copy.VideoDurationSeconds = NormalizeVideoBillingDurationSecondsOrDefault(copy.VideoDurationSeconds)
	}
	return s.calculateFrozenVideoCost(ctx, &copy, UsageTokens{OutputTokens: result.Usage.OutputTokens}, "", nil)
}

func (s *OpenAIGatewayService) apiKeyWithFreshGroupMediaPricing(ctx context.Context, apiKey *APIKey) *APIKey {
	if apiKey == nil || apiKey.GroupID == nil || *apiKey.GroupID <= 0 {
		return apiKey
	}
	if !groupMediaPricingLooksIncomplete(apiKey.Group) {
		return apiKey
	}
	if s == nil || s.channelService == nil || s.channelService.groupRepo == nil {
		return apiKey
	}
	group, err := s.channelService.groupRepo.GetByIDLite(ctx, *apiKey.GroupID)
	if err != nil || group == nil {
		return apiKey
	}
	clone := *apiKey
	clone.Group = group
	return &clone
}

// groupMediaPricingLooksIncomplete 判断分组对象是否可能缺失媒体/搜索/语音计费字段
// （例如由不含这些字段的旧快照或手工构造的上下文对象生成）。image/video 独立倍率在
// 数据库中的默认值均为 1.0；正常加载的分组不可能两个倍率同时为 0 且未开启独立倍率、
// 全部媒体/搜索/语音价为 nil——只有这种情况才回源查库，避免对未配置覆盖价的分组每条
// 用量都多打一次 DB 查询。
//
// 注意：apiKeyAuthSnapshotVersion 升级会强制刷新存量快照；本函数是热路径上的二次兜底，
// 不能仅凭 legacy video_price_* 判定完整而跳过 VideoModelPrices/search/audio 的回源。
func groupMediaPricingLooksIncomplete(group *Group) bool {
	if group == nil {
		return true
	}
	if group.ImageRateIndependent || group.VideoRateIndependent {
		return false
	}
	if group.ImageRateMultiplier != 0 || group.VideoRateMultiplier != 0 {
		return false
	}
	// Any first-class pricing field present means the projection is not a blank shell.
	if len(group.VideoModelPrices) > 0 {
		return false
	}
	// VideoPricePlans is a first-class pricing source too (the metering plans for
	// per_request / per_second / per_token). Omitting it made a group configured only
	// with plans look like a blank shell, so the fresh-group reload was skipped and the
	// second-chance pricing guard lost its input.
	if len(group.VideoPricePlans) > 0 {
		return false
	}
	if len(group.ModelPricing) > 0 || group.LongContextPricingEnabled {
		return false
	}
	if group.SearchPricePer1k != nil ||
		group.AudioRealtimePricePerMin != nil ||
		group.AudioTTSPricePerMillionChars != nil ||
		group.AudioSTTPricePerHour != nil ||
		group.WebSearchPricePerCall != nil {
		return false
	}
	return group.ImagePrice1K == nil && group.ImagePrice2K == nil && group.ImagePrice4K == nil &&
		group.VideoPrice480P == nil && group.VideoPrice720P == nil && group.VideoPrice1080P == nil
}

// filterCNProviderBillingModelCandidates 过滤 CN/类 CN 平台（kimi/zhipu/deepseek/
// opencode_go/ollama_cloud）账号的计费候选模型名：claude-* 候选仅在运营者显式
// 配置了分组/渠道定价时保留。
//
// 背景：候选链的兜底候选含客户端请求的原始模型名。CN 上游的 Anthropic 兼容端点
// 接受 claude-* 模型名但从不真正服务 Claude 模型；若放行，目录里的 Claude 价卡
// 与 getFallbackPricing 的 "claude"→Sonnet 统一兜底会把 CN 流量按 Claude 原价
// （数倍～数十倍）静默误计，且 usage 日志显示的正是 claude-* 名，无从察觉。
// ollama_cloud 同理：它服务的是自家托管模型（qwen3.5/gpt-oss/nemotron 等），
// 请求里的 claude-* 名不会真的被 Claude 服务，放行即按 Anthropic 价误计。
// 候选全部落空时走既有的零成本+告警路径（openai_usage.pricing_missing_record_
// zero_cost；ollama_cloud 已由 B2-④ 收窄为显式拒绝），与定价层「未知型号不回退
// 以避免误计价」的既有设计意图一致；运营者的修复手段是配置账号级 model_mapping
// （映射到已定价的 CN/ollama 模型）或分组/渠道显式定价。
func (s *OpenAIGatewayService) filterCNProviderBillingModelCandidates(ctx context.Context, account *Account, apiKey *APIKey, candidates []string) []string {
	if !accountServesHostedModels(account) {
		return candidates
	}
	return dropUnpricedClaudeBillingCandidates(candidates, func(model string) bool {
		return hasExplicitChannelOrGroupRate(s.resolveOpenAIChannelPricing(ctx, model, apiKey))
	})
}

// accountServesHostedModels 报告账号上游是否只服务自家托管模型（CN 供应商 /
// OpenCode Go / Ollama Cloud）：请求里的 claude-* 等名字只是入站别名，计费须按
// 实际转发的模型，不能按请求名。
func accountServesHostedModels(account *Account) bool {
	return account != nil && (account.IsCNProvider() || account.IsOpenCodeGo() || account.IsOllamaCloud())
}

// dropUnpricedClaudeBillingCandidates 剔除未显式配置分组/渠道定价的 claude-* 候选。
func dropUnpricedClaudeBillingCandidates(candidates []string, channelPriced func(model string) bool) []string {
	out := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		trimmed := strings.TrimSpace(candidate)
		if trimmed == "" {
			continue
		}
		if strings.Contains(strings.ToLower(trimmed), "claude") && !channelPriced(trimmed) {
			continue
		}
		out = append(out, candidate)
	}
	return out
}

func (s *OpenAIGatewayService) resolveOpenAIChannelPricing(ctx context.Context, billingModel string, apiKey *APIKey) *ResolvedPricing {
	if s.resolver == nil || apiKey == nil || apiKey.Group == nil {
		return nil
	}
	gid := apiKey.Group.ID
	resolved := s.resolver.Resolve(ctx, PricingInput{Model: billingModel, GroupID: &gid, Group: apiKey.Group, PricingAt: requestPricingAt(ctx, time.Time{})})
	if resolved.Source == PricingSourceGroup || resolved.Source == PricingSourceChannel {
		return resolved
	}
	return nil
}

// ParseCodexRateLimitHeaders extracts Codex usage limits from response headers.
// Exported for use in ratelimit_service when handling OpenAI 429 responses.
func ParseCodexRateLimitHeaders(headers http.Header) *OpenAICodexUsageSnapshot {
	snapshot := &OpenAICodexUsageSnapshot{}
	hasData := false

	// Helper to parse float64 from header
	parseFloat := func(key string) *float64 {
		if v := headers.Get(key); v != "" {
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				return &f
			}
		}
		return nil
	}

	// Helper to parse int from header
	parseInt := func(key string) *int {
		if v := headers.Get(key); v != "" {
			if i, err := strconv.Atoi(v); err == nil {
				return &i
			}
		}
		return nil
	}

	// Primary (weekly) limits
	if v := parseFloat("x-codex-primary-used-percent"); v != nil {
		snapshot.PrimaryUsedPercent = v
		hasData = true
	}
	if v := parseInt("x-codex-primary-reset-after-seconds"); v != nil {
		snapshot.PrimaryResetAfterSeconds = v
		hasData = true
	}
	if v := parseInt("x-codex-primary-window-minutes"); v != nil {
		snapshot.PrimaryWindowMinutes = v
		hasData = true
	}

	// Secondary (5h) limits
	if v := parseFloat("x-codex-secondary-used-percent"); v != nil {
		snapshot.SecondaryUsedPercent = v
		hasData = true
	}
	if v := parseInt("x-codex-secondary-reset-after-seconds"); v != nil {
		snapshot.SecondaryResetAfterSeconds = v
		hasData = true
	}
	if v := parseInt("x-codex-secondary-window-minutes"); v != nil {
		snapshot.SecondaryWindowMinutes = v
		hasData = true
	}

	// Overflow ratio
	if v := parseFloat("x-codex-primary-over-secondary-limit-percent"); v != nil {
		snapshot.PrimaryOverSecondaryPercent = v
		hasData = true
	}

	if !hasData {
		return nil
	}

	snapshot.UpdatedAt = time.Now().Format(time.RFC3339)
	return snapshot
}

func codexSnapshotBaseTime(snapshot *OpenAICodexUsageSnapshot, fallback time.Time) time.Time {
	if snapshot == nil {
		return fallback
	}
	if snapshot.UpdatedAt == "" {
		return fallback
	}
	base, err := time.Parse(time.RFC3339, snapshot.UpdatedAt)
	if err != nil {
		return fallback
	}
	return base
}

func codexResetAtRFC3339(base time.Time, resetAfterSeconds *int) *string {
	if resetAfterSeconds == nil {
		return nil
	}
	sec := *resetAfterSeconds
	if sec < 0 {
		sec = 0
	}
	resetAt := base.Add(time.Duration(sec) * time.Second).Format(time.RFC3339)
	return &resetAt
}

func buildCodexUsageExtraUpdates(snapshot *OpenAICodexUsageSnapshot, fallbackNow time.Time) map[string]any {
	if snapshot == nil {
		return nil
	}

	baseTime := codexSnapshotBaseTime(snapshot, fallbackNow)
	updates := make(map[string]any)

	// 保存原始 primary/secondary 字段，便于排查问题
	if snapshot.PrimaryUsedPercent != nil {
		updates["codex_primary_used_percent"] = *snapshot.PrimaryUsedPercent
	}
	if snapshot.PrimaryResetAfterSeconds != nil {
		updates["codex_primary_reset_after_seconds"] = *snapshot.PrimaryResetAfterSeconds
	}
	if snapshot.PrimaryWindowMinutes != nil {
		updates["codex_primary_window_minutes"] = *snapshot.PrimaryWindowMinutes
	}
	if snapshot.SecondaryUsedPercent != nil {
		updates["codex_secondary_used_percent"] = *snapshot.SecondaryUsedPercent
	}
	if snapshot.SecondaryResetAfterSeconds != nil {
		updates["codex_secondary_reset_after_seconds"] = *snapshot.SecondaryResetAfterSeconds
	}
	if snapshot.SecondaryWindowMinutes != nil {
		updates["codex_secondary_window_minutes"] = *snapshot.SecondaryWindowMinutes
	}
	if snapshot.PrimaryOverSecondaryPercent != nil {
		updates["codex_primary_over_secondary_percent"] = *snapshot.PrimaryOverSecondaryPercent
	}
	updates["codex_usage_updated_at"] = baseTime.Format(time.RFC3339)

	// 归一化到 5h/7d 规范字段
	if normalized := snapshot.Normalize(); normalized != nil {
		if normalized.Used5hPercent != nil {
			updates["codex_5h_used_percent"] = *normalized.Used5hPercent
		}
		if normalized.Reset5hSeconds != nil {
			updates["codex_5h_reset_after_seconds"] = *normalized.Reset5hSeconds
		}
		if normalized.Window5hMinutes != nil {
			updates["codex_5h_window_minutes"] = *normalized.Window5hMinutes
		}
		if normalized.Used7dPercent != nil {
			updates["codex_7d_used_percent"] = *normalized.Used7dPercent
		}
		if normalized.Reset7dSeconds != nil {
			updates["codex_7d_reset_after_seconds"] = *normalized.Reset7dSeconds
		}
		if normalized.Window7dMinutes != nil {
			updates["codex_7d_window_minutes"] = *normalized.Window7dMinutes
		}
		if reset5hAt := codexResetAtRFC3339(baseTime, normalized.Reset5hSeconds); reset5hAt != nil {
			updates["codex_5h_reset_at"] = *reset5hAt
		}
		if reset7dAt := codexResetAtRFC3339(baseTime, normalized.Reset7dSeconds); reset7dAt != nil {
			updates["codex_7d_reset_at"] = *reset7dAt
		}
	}

	return updates
}

// updateCodexUsageSnapshot saves the Codex usage snapshot to account's Extra field
// updateCodexUsageSnapshot 把 /responses 的 x-codex-* 全局头快照写入账号 codex_* Extra。
// ⚠️ 调用方必须排除 spark 影子账号(account.IsShadow()):影子的 codex_* 仅由 QueryUsage
// (/wham/usage bengalfox 道)更新,不能被全局头口径污染(外审第7轮 P1)。本函数仅持 accountID,
// 无法在此自检影子,故守卫前置到各调用点。
func (s *OpenAIGatewayService) updateCodexUsageSnapshot(ctx context.Context, accountID int64, snapshot *OpenAICodexUsageSnapshot) {
	if snapshot == nil {
		return
	}
	if s == nil || s.accountRepo == nil {
		return
	}

	now := time.Now()
	updates := buildCodexUsageExtraUpdates(snapshot, now)
	if len(updates) == 0 {
		return
	}
	if !s.getCodexSnapshotThrottle().Allow(accountID, now) {
		return
	}

	go func() {
		updateCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.accountRepo.UpdateExtra(updateCtx, accountID, updates); err == nil {
			notifyOpenAIAutoReset(accountID)
		}
	}()
}

func (s *OpenAIGatewayService) UpdateCodexUsageSnapshotFromHeaders(ctx context.Context, accountID int64, headers http.Header) {
	if accountID <= 0 || headers == nil {
		return
	}
	if snapshot := ParseCodexRateLimitHeaders(headers); snapshot != nil {
		s.updateCodexUsageSnapshot(ctx, accountID, snapshot)
	}
}

func cloneImageSizeBreakdown(input map[string]int) map[string]int {
	if len(input) == 0 {
		return nil
	}
	output := make(map[string]int, len(input))
	for key, value := range input {
		output[key] = value
	}
	return output
}
