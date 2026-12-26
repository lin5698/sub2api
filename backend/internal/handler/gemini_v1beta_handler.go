package handler

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
	"github.com/Wei-Shaw/sub2api/internal/pkg/gemini"
	"github.com/Wei-Shaw/sub2api/internal/pkg/googleapi"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// geminiCLITmpDirRegex 用于从 Gemini CLI 请求体中提取 tmp 目录的哈希值
// 匹配格式: /Users/xxx/.gemini/tmp/[64位十六进制哈希]
var geminiCLITmpDirRegex = regexp.MustCompile(`/\.gemini/tmp/([A-Fa-f0-9]{64})`)

// GeminiV1BetaListModels proxies:
// GET /v1beta/models
func (h *GatewayHandler) GeminiV1BetaListModels(c *gin.Context) {
	apiKey, ok := middleware.GetAPIKeyFromContext(c)
	if !ok || apiKey == nil {
		googleError(c, http.StatusUnauthorized, "Invalid API key")
		return
	}
	// 检查平台：优先使用强制平台（/antigravity 路由），否则要求 gemini 分组（composite 分组允许路由到 antigravity）
	forcePlatform, hasForcePlatform := middleware.GetForcePlatformFromContext(c)
	effectivePlatform := effectiveAPIKeyPlatform(c, apiKey)
	if !hasForcePlatform && effectivePlatform != service.PlatformGemini &&
		!servesCompositeAntigravityGemini(apiKey, effectivePlatform) {
		googleError(c, http.StatusBadRequest, "API key group platform is not gemini")
		return
	}

	listQuery, err := service.ParseGeminiListModelsQuery(c.Query("pageSize"), c.Query("pageToken"))
	if err != nil {
		googleError(c, http.StatusBadRequest, err.Error())
		return
	}

	// 分组级模型白名单开启时过滤 models[].name（名字形如 models/xxx）。
	filterGeminiModels := func(models []gemini.Model) []gemini.Model {
		if apiKey.Group == nil || !apiKey.Group.ModelAllowlistEnabled() {
			return models
		}
		filtered := make([]gemini.Model, 0, len(models))
		for _, model := range models {
			if apiKey.Group.ModelAllowlist.Allows(model.Name) {
				filtered = append(filtered, model)
			}
		}
		return filtered
	}

	agModelIDs, err := h.geminiCompatService.AntigravityGeminiModelIDs(c.Request.Context(), apiKey.GroupID, forcePlatform != service.PlatformAntigravity)
	if err != nil {
		googleError(c, http.StatusServiceUnavailable, "Unable to list Antigravity models")
		return
	}
	agModels := make([]gemini.Model, 0, len(agModelIDs))
	for _, id := range agModelIDs {
		agModels = append(agModels, gemini.FallbackModel(id))
	}
	if forcePlatform == service.PlatformAntigravity {
		c.JSON(http.StatusOK, gemini.ModelsListResponse{Models: filterGeminiModels(agModels)})
		return
	}

	// 分组内 Gemini 账号都声明了 model_mapping 时，列表与 /v1/models 同源（含白名单口径），不透传单个账号的上游列表。
	if declared, err := h.geminiCompatService.DeclaredModelIDs(c.Request.Context(), apiKey.GroupID); err == nil && len(declared) > 0 {
		ids := append([]string{}, declared...)
		for _, id := range agModelIDs {
			if !slices.Contains(declared, id) {
				ids = append(ids, id)
			}
		}
		if apiKey.Group != nil && apiKey.Group.ModelAllowlistEnabled() {
			ids = apiKey.Group.ModelAllowlist.FilterForListing(ids)
		}
		declaredModels := make([]gemini.Model, 0, len(ids))
		for _, id := range ids {
			declaredModels = append(declaredModels, gemini.FallbackModel(id))
		}
		c.JSON(http.StatusOK, gemini.ModelsListResponse{Models: declaredModels})
		return
	}

	account, err := h.geminiCompatService.SelectAccountForModelsEndpoints(c.Request.Context(), apiKey.GroupID)
	if err != nil {
		if len(agModels) > 0 {
			c.JSON(http.StatusOK, gemini.ModelsListResponse{Models: filterGeminiModels(agModels)})
			return
		}
		markOpsRoutingCapacityLimitedIfNoAvailable(c, err)
		googleError(c, http.StatusServiceUnavailable, "No available Gemini accounts: "+err.Error())
		return
	}

	res, err := h.geminiCompatService.ForwardListModelsWithQuery(c.Request.Context(), account, listQuery)
	if err != nil {
		googleError(c, http.StatusBadGateway, err.Error())
		return
	}
	if shouldFallbackGeminiModels(res) {
		c.JSON(http.StatusOK, gemini.ModelsListResponse{Models: filterGeminiModels(mergeGeminiModelLists(gemini.DefaultModels(), agModels))})
		return
	}
	// 仅在首页附加混合分组内的 Antigravity 模型，避免后续分页重复追加。
	if res.StatusCode == http.StatusOK && len(agModels) > 0 && listQuery.PageToken == "" {
		if merged, ok := appendUpstreamGeminiModels(res.Body, agModels); ok {
			res.Body = merged
		}
	}

	if res.StatusCode == http.StatusOK && apiKey.Group != nil && apiKey.Group.ModelAllowlistEnabled() {
		if filtered, dropped, ok := filterUpstreamGeminiModelsBody(res.Body, apiKey.Group.ModelAllowlist); ok && dropped {
			// 只在确有条目被过滤时替换响应体；全命中或解析失败时保持原始响应，
			// 统一经 writeUpstreamResponse 写出（保留全部上游响应头）。
			res.Body = filtered
		}
	}
	writeUpstreamResponse(c, res)
}

// mergeGeminiModelLists keeps native metadata when both sources advertise a model.
func mergeGeminiModelLists(native, extra []gemini.Model) []gemini.Model {
	result := append([]gemini.Model{}, native...)
	seen := make(map[string]bool, len(native))
	for _, model := range native {
		seen[model.Name] = true
	}
	for _, model := range extra {
		if !seen[model.Name] {
			result = append(result, model)
			seen[model.Name] = true
		}
	}
	return result
}

// appendUpstreamGeminiModels preserves unknown model metadata and envelope fields.
func appendUpstreamGeminiModels(body []byte, extra []gemini.Model) ([]byte, bool) {
	var envelope map[string]json.RawMessage
	if json.Unmarshal(body, &envelope) != nil || envelope == nil {
		return body, false
	}
	var models []json.RawMessage
	raw, exists := envelope["models"]
	if !exists || json.Unmarshal(raw, &models) != nil {
		return body, false
	}
	seen := make(map[string]bool, len(models))
	for _, raw := range models {
		var model struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(raw, &model) != nil {
			return body, false
		}
		seen[model.Name] = true
	}
	changed := false
	for _, model := range extra {
		if seen[model.Name] {
			continue
		}
		raw, err := json.Marshal(model)
		if err != nil {
			return body, false
		}
		models = append(models, raw)
		seen[model.Name] = true
		changed = true
	}
	if !changed {
		return body, true
	}
	envelope["models"], _ = json.Marshal(models)
	merged, err := json.Marshal(envelope)
	return merged, err == nil
}

// filterUpstreamGeminiModelsBody 按白名单过滤上游 /v1beta/models 响应中的
// models[].name，其余信封字段（如 nextPageToken）原样保留。
// 返回值：filtered 为过滤后的响应体；dropped 表示是否有条目被移除（全命中时
// 为 false，调用方应保持原始响应以完整透传上游头）；ok=false 表示解析失败，
// 调用方同样应透传原始响应。
func filterUpstreamGeminiModelsBody(body []byte, allowlist service.GroupModelAllowlist) (filtered []byte, dropped bool, ok bool) {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, false, false
	}
	rawModels, hasModels := envelope["models"]
	if !hasModels {
		return body, false, true
	}
	type geminiModelName struct {
		Name string `json:"name"`
	}
	var models []json.RawMessage
	if err := json.Unmarshal(rawModels, &models); err != nil {
		return nil, false, false
	}
	kept := make([]json.RawMessage, 0, len(models))
	for _, raw := range models {
		var model geminiModelName
		if err := json.Unmarshal(raw, &model); err != nil {
			return nil, false, false
		}
		if allowlist.Allows(model.Name) {
			kept = append(kept, raw)
		}
	}
	if len(kept) == len(models) {
		// 全部命中时直接透传原始响应体。
		return body, false, true
	}
	mergedModels, err := json.Marshal(kept)
	if err != nil {
		return nil, false, false
	}
	envelope["models"] = mergedModels
	merged, err := json.Marshal(envelope)
	if err != nil {
		return nil, false, false
	}
	return merged, true, true
}

// GeminiV1BetaGetModel proxies:
// GET /v1beta/models/{model}
func (h *GatewayHandler) GeminiV1BetaGetModel(c *gin.Context) {
	apiKey, ok := middleware.GetAPIKeyFromContext(c)
	if !ok || apiKey == nil {
		googleError(c, http.StatusUnauthorized, "Invalid API key")
		return
	}
	// 检查平台：优先使用强制平台（/antigravity 路由），否则要求 gemini 分组（composite 分组允许路由到 antigravity）
	forcePlatform, hasForcePlatform := middleware.GetForcePlatformFromContext(c)
	effectivePlatform := effectiveAPIKeyPlatform(c, apiKey)
	if !hasForcePlatform && effectivePlatform != service.PlatformGemini &&
		!servesCompositeAntigravityGemini(apiKey, effectivePlatform) {
		googleError(c, http.StatusBadRequest, "API key group platform is not gemini")
		return
	}

	modelName := strings.TrimSpace(c.Param("model"))
	if modelName == "" {
		googleError(c, http.StatusBadRequest, "Missing model in URL")
		return
	}
	// 模型名会被拼进上游 URL 的 path，先在入口校验片段合规性，
	// 见 service/upstream_path_guard.go。
	if !service.IsSafeGeminiModelPathSegment(modelName) {
		googleError(c, http.StatusBadRequest, "Invalid model in URL")
		return
	}
	if resolvedModel, ok := service.ResolvedUpstreamModelFromContext(c.Request.Context()); ok && strings.TrimSpace(resolvedModel) != "" {
		modelName = strings.TrimSpace(resolvedModel)
	}
	if !hasForcePlatform && servesCompositeAntigravityGemini(apiKey, effectivePlatform) && !isAntigravityGeminiModel(modelName) {
		googleError(c, http.StatusBadRequest, "API key group platform is not gemini")
		return
	}

	// 强制 antigravity 模式或 composite 路由到 antigravity：返回 antigravity 模型信息
	if forcePlatform == service.PlatformAntigravity || effectivePlatform == service.PlatformAntigravity {
		c.JSON(http.StatusOK, antigravity.FallbackGeminiModel(modelName))
		return
	}

	// 分组内 Gemini 账号都声明了 model_mapping 时，按列表接口的同一来源判断模型是否存在。
	if declared, err := h.geminiCompatService.DeclaredModelIDs(c.Request.Context(), apiKey.GroupID); err == nil && len(declared) > 0 {
		if agModelIDs, agErr := h.geminiCompatService.AntigravityGeminiModelIDs(c.Request.Context(), apiKey.GroupID, true); agErr == nil {
			if service.DeclaredModelsCover(declared, modelName) || service.DeclaredModelsCover(agModelIDs, modelName) {
				c.JSON(http.StatusOK, gemini.FallbackModel(modelName))
				return
			}
			googleError(c, http.StatusNotFound, "models/"+modelName+" is not found")
			return
		}
	}

	account, err := h.geminiCompatService.SelectAccountForModelsEndpoints(c.Request.Context(), apiKey.GroupID)
	if err != nil {
		// 没有 gemini 账户，检查是否有 antigravity 账户可用
		hasAntigravity, _ := h.geminiCompatService.HasAntigravityAccounts(c.Request.Context(), apiKey.GroupID)
		if hasAntigravity {
			// antigravity 账户使用静态模型信息
			c.JSON(http.StatusOK, gemini.FallbackModel(modelName))
			return
		}
		markOpsRoutingCapacityLimitedIfNoAvailable(c, err)
		googleError(c, http.StatusServiceUnavailable, "No available Gemini accounts: "+err.Error())
		return
	}

	res, err := h.geminiCompatService.ForwardGetModel(c.Request.Context(), account, modelName)
	if err != nil {
		googleError(c, http.StatusBadGateway, err.Error())
		return
	}
	if shouldFallbackGeminiModel(modelName, res) {
		c.JSON(http.StatusOK, gemini.FallbackModel(modelName))
		return
	}
	writeUpstreamResponse(c, res)
}

// GeminiV1BetaModels proxies Gemini native REST endpoints like:
// POST /v1beta/models/{model}:generateContent
// POST /v1beta/models/{model}:streamGenerateContent?alt=sse
func (h *GatewayHandler) GeminiV1BetaModels(c *gin.Context) {
	apiKey, ok := middleware.GetAPIKeyFromContext(c)
	if !ok || apiKey == nil {
		googleError(c, http.StatusUnauthorized, "Invalid API key")
		return
	}
	authSubject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		googleError(c, http.StatusInternalServerError, "User context not found")
		return
	}
	reqLog := requestLogger(
		c,
		"handler.gemini_v1beta.models",
		zap.Int64("user_id", authSubject.UserID),
		zap.Int64("api_key_id", apiKey.ID),
		zap.Any("group_id", apiKey.GroupID),
	)

	// 检查平台：优先使用强制平台（/antigravity 路由，中间件已设置 request.Context），否则要求 gemini 分组（composite 分组允许路由到 antigravity）
	effectivePlatform := effectiveAPIKeyPlatform(c, apiKey)
	if !middleware.HasForcePlatform(c) {
		if effectivePlatform != service.PlatformGemini &&
			!servesCompositeAntigravityGemini(apiKey, effectivePlatform) {
			googleError(c, http.StatusBadRequest, "API key group platform is not gemini")
			return
		}
	}

	modelName, action, err := parseGeminiModelAction(strings.TrimPrefix(c.Param("modelAction"), "/"))
	if err != nil {
		googleError(c, http.StatusNotFound, err.Error())
		return
	}
	// URL 里的模型名最终会被拼进上游 /v1beta/models/{model}:{action}，
	// 先在入口校验片段合规性，见 service/upstream_path_guard.go。
	if !service.IsSafeGeminiModelPathSegment(modelName) {
		googleError(c, http.StatusBadRequest, "Invalid model in URL")
		return
	}
	urlModel := modelName
	if resolvedModel, ok := service.ResolvedUpstreamModelFromContext(c.Request.Context()); ok && strings.TrimSpace(resolvedModel) != "" {
		modelName = strings.TrimSpace(resolvedModel)
	}
	if !middleware.HasForcePlatform(c) && servesCompositeAntigravityGemini(apiKey, effectivePlatform) && !isAntigravityGeminiModel(modelName) {
		googleError(c, http.StatusBadRequest, "API key group platform is not gemini")
		return
	}

	stream := action == "streamGenerateContent"
	reqLog = reqLog.With(zap.String("model", modelName), zap.String("action", action), zap.Bool("stream", stream))

	body, err := pkghttputil.ReadRequestBodyWithPrealloc(c.Request)
	if err != nil {
		if handleRequestBodyReadError(c, reqLog, err) {
			return
		}
		status, message := requestBodyReadFailure(reqLog, c.Request, err)
		googleErrorWithType(c, status, "invalid_request_error", "", message)
		return
	}
	if len(body) == 0 {
		googleError(c, http.StatusBadRequest, "Request body is empty")
		return
	}

	setOpsRequestContext(c, modelName, stream)
	setOpsEndpointContext(c, "", int16(service.RequestTypeFromLegacy(stream, false)))
	if action == "generateContent" || action == "streamGenerateContent" {
		var probeBlocked bool
		apiKey, probeBlocked = applyGatewayProbePolicy(c, h.cfg, apiKey, service.ContentModerationProtocolGemini, body, stream)
		if probeBlocked {
			return
		}
	}
	pricingCtx, pricingAt := h.gatewayService.WithGatewayTokenRequestPricing(c.Request.Context())
	c.Request = c.Request.WithContext(pricingCtx)

	// 解析渠道级模型映射
	channelMapping, _ := h.gatewayService.ResolveChannelMappingAndRestrict(c.Request.Context(), apiKey.GroupID, modelName)
	reqModel := modelName // 保存映射前的原始模型名
	if action != "countTokens" && geminiImageGenerationRejected(c, apiKey, body, urlModel, reqModel, channelMapping.MappedModel) {
		googleError(c, http.StatusBadRequest, service.ImageGenerationPermissionMessage())
		return
	}

	if decision := h.checkSecurityAudit(c, reqLog, apiKey, authSubject, service.ContentModerationProtocolGemini, reqModel, body); decision != nil && !decision.AllowNextStage {
		googleSecurityAuditError(c, decision)
		return
	}

	// C-1 请求锁价（共享入口切片 / Gemini 原生入口）。位置在 URL/action/body 与协议
	// 校验之后、选号之前：
	//   - 冻结用映射前的客户端模型（reqModel），成功后其 MappingFor 结果覆盖 live mapping；
	//   - 仅非 composite 分组启用（composite/HA 的成员分组绑定属 S5 边界）；
	//   - 本入口没有 warmup/intercept/mock 本机分支，因此只排除 composite；
	//   - 缺价模型在上游请求前即 503 pricing_unavailable（Gemini 错误形状）。
	// F6 修复：Gemini 原生出站按 generationConfig.thinkingConfig 选档位变体
	// （antigravity_gateway_gemini.go:91 的 getMappedModelForThinkingLevel +
	// geminiThinkingLevelFromBody），冻结侧必须拿到同一档位，否则 thinkingLevel=low 时
	// 冻结值会停在默认 high、实际出站是 low → 等值核对失败 → 用户 200 但整笔零计费。
	// 偏好必须在下面冻结调用之前写入 ctx。
	{
		thinkingEnabled, thinkingLevel := service.GeminiThinkingPreferenceFromBody(body)
		c.Request = c.Request.WithContext(service.WithGatewayRequestThinkingPreference(
			c.Request.Context(), thinkingEnabled, thinkingLevel))
	}

	lockedGeminiEligible := apiKey.Group == nil || apiKey.Group.Platform != service.PlatformComposite
	lockedGemini, lockedGeminiOK := prepareSharedGatewayLockedBillingWithErrorWriter(
		c, h.gatewayService, apiKey, reqModel, body, "", reqLog, lockedGeminiEligible, false, writeGoogleGatewayLockedBillingError,
	)
	if !lockedGeminiOK {
		return
	}
	channelMapping = lockedGemini.apply(channelMapping)
	if channelMapping.Mapped {
		modelName = channelMapping.MappedModel
	}

	// 引用显式缓存的请求只能发往持有该缓存的账号，且不参与会话粘性与换号。
	cachedContentBinding, body, ok := h.resolveGeminiCachedContentBinding(c, reqLog, apiKey, modelName, body)
	if !ok {
		return
	}

	// Get subscription (may be nil)
	subscription, _ := middleware.GetSubscriptionFromContext(c)
	requestBilling := service.GatewayRequestBillingFromContext(c.Request.Context())
	var normalIDs []int64
	var haIDs []int64
	if lockedGemini.active {
		normalIDs = requestBilling.NormalGroupIDs()
		// PRD-04: HA candidates come from the same frozen bundle and are only
		// reachable after every normal candidate is exhausted on a retryable error.
		haIDs = requestBilling.HAGroupIDs()
	}
	// The plan owns normal-then-HA ordering; both lists are frozen and never
	// reordered here.
	groupPlan := newNormalGroupPlan(normalIDs, haIDs)
	groupChainActive := groupPlan.active()
	originalAPIKey := apiKey
	groupIndex := 0
	forcePlatform, forced := middleware.GetForcePlatformFromContext(c)
	googleWriter := func(c *gin.Context, status int, _ string, message string) { googleError(c, status, message) }
	// authorizeGroupCandidate picks the normal or HA gate for the candidate's phase.
	// Both phases share the platform, allowlist, Claude-Code and subscription policy,
	// so a fallback cannot bypass the Gemini-native platform requirement.
	authorizeGroupCandidate := func(id int64, isHA bool) (*service.APIKey, *service.UserSubscription, bool) {
		return h.authorizeSharedTextGroupPolicyWith(c, originalAPIKey, id, normalIDs, haIDs, isHA, body, false, false, googleWriter, reqModel)
	}
	if groupChainActive {
		var admitted bool
		// Start from the plan's first candidate rather than normalIDs[0]: a chain may
		// hold only HA links, and the phase must match what the plan serves.
		startID, startIsHA, hasStart := groupPlan.first()
		if !hasStart {
			googleError(c, http.StatusServiceUnavailable, "No group candidate available for this request")
			return
		}
		apiKey, subscription, admitted = authorizeGroupCandidate(startID, startIsHA)
		if !admitted {
			return
		}
		c.Request = c.Request.WithContext(sharedResponsesExecutionContext(c.Request.Context(), apiKey))
	}
	// Captured before this group's sticky/single-account flags and reservation.
	reservationBase := c.Request.Context()
	if forced {
		reservationBase = context.WithValue(reservationBase, ctxkey.ForcePlatform, forcePlatform)
		c.Request = c.Request.WithContext(reservationBase)
	}
	originalBody := append([]byte(nil), body...)

	// For Gemini native API, do not send Claude-style ping frames.
	geminiConcurrency := NewConcurrencyHelper(h.concurrencyHelper.concurrencyService, SSEPingFormatNone, 0)

	// 1) user concurrency slot
	streamStarted := false
	if h.errorPassthroughService != nil {
		service.BindErrorPassthroughService(c, h.errorPassthroughService)
	}
	userReleaseFunc, err := geminiConcurrency.AcquireUserSlotWithWait(c, authSubject.UserID, authSubject.Concurrency, stream, &streamStarted)
	if err != nil {
		reqLog.Warn("gemini.user_slot_acquire_failed", zap.Error(err))
		googleConcurrencyError(c, err, "user")
		return
	}
	// 确保请求取消时也会释放槽位，避免长连接被动中断造成泄漏
	userReleaseFunc = wrapReleaseOnDone(c.Request.Context(), userReleaseFunc)
	if userReleaseFunc != nil {
		defer userReleaseFunc()
	}

	// 2) billing eligibility check (after wait)
	if err := h.billingCacheService.CheckBillingEligibility(c.Request.Context(), apiKey.User, apiKey, apiKey.Group, subscription, service.QuotaPlatform(c.Request.Context(), apiKey)); err != nil {
		reqLog.Info("gemini.billing_eligibility_check_failed", zap.Error(err))
		status, code, message, retryAfter := billingErrorDetails(err)
		if retryAfter > 0 {
			c.Header("Retry-After", strconv.Itoa(retryAfter))
		}
		googleErrorWithType(c, status, code, "", message)
		return
	}

	// 余额模式在途预留：防止并发请求在预检时看到同一份余额而集体透支。
	inflightRelease, err := reserveInflightBalance(c, h.billingCacheService, h.gatewayService, apiKey, subscription, tokenInflightEstimate(reqModel, body))
	if err != nil {
		reqLog.Info("gemini.inflight_reservation_rejected", zap.Error(err))
		status, code, message, retryAfter := billingErrorDetails(err)
		if retryAfter > 0 {
			c.Header("Retry-After", strconv.Itoa(retryAfter))
		}
		googleErrorWithType(c, status, code, "", message)
		return
	}
	defer func() { inflightRelease() }()

	// 3) select account (sticky session based on request body)
	// 优先使用 Gemini CLI 的会话标识（privileged-user-id + tmp 目录哈希）
	sessionHash := ""
	if cachedContentBinding == nil {
		sessionHash = extractGeminiCLISessionHash(c, body)
	}
	if sessionHash == "" && cachedContentBinding == nil {
		// 其他客户端：按 API Key + 模型 + tools + systemInstruction + 第一条 user contents 的 parts 生成内容哈希
		sessionHash = service.GenerateGeminiContentSessionHash(apiKey.ID, reqModel, body)
	}
	sessionKey := sessionHash
	if sessionHash != "" {
		sessionKey = "gemini:" + sessionHash
	}

	var sessionBoundAccountID int64
	var geminiDigestChain, geminiPrefixHash, geminiSessionUUID, matchedDigestChain string
	var useDigestFallback, hasBoundSession, cleanedForUnknownBinding bool
	refreshNativeAffinity := func() {
		sessionKey = sessionHash
		if sessionHash != "" {
			sessionKey = "gemini:" + sessionHash
		}
		c.Request = c.Request.WithContext(service.WithPrefetchedStickySession(c.Request.Context(), 0, derefGroupID(apiKey.GroupID), h.metadataBridgeEnabled()))
		// 查询粘性会话绑定的账号 ID（用于检测账号切换）
		sessionBoundAccountID = 0
		if cachedContentBinding != nil {
			// 引用显式缓存的请求只发往持有该缓存的账号：不参与会话粘性，也不走摘要链兜底。
			sessionBoundAccountID = cachedContentBinding.AccountID
		} else if sessionKey != "" {
			sessionBoundAccountID, _ = h.gatewayService.GetCachedSessionAccountID(c.Request.Context(), apiKey.GroupID, sessionKey)
			if sessionBoundAccountID > 0 {
				prefetchedGroupID := int64(0)
				if apiKey.GroupID != nil {
					prefetchedGroupID = *apiKey.GroupID
				}
				ctx := service.WithPrefetchedStickySession(c.Request.Context(), sessionBoundAccountID, prefetchedGroupID, h.metadataBridgeEnabled())
				c.Request = c.Request.WithContext(ctx)
			}
		}

		// === Gemini 内容摘要会话 Fallback 逻辑 ===
		// 当原有会话标识无效时（sessionBoundAccountID == 0），尝试基于内容摘要链匹配
		geminiDigestChain = ""
		geminiPrefixHash = ""
		geminiSessionUUID = ""
		matchedDigestChain = ""
		// 引用显式缓存的请求已锁定账号，不参与摘要链会话兜底。
		useDigestFallback = sessionBoundAccountID == 0 && cachedContentBinding == nil

		if useDigestFallback {
			// 解析 Gemini 请求体
			var geminiReq antigravity.GeminiRequest
			if err := json.Unmarshal(originalBody, &geminiReq); err == nil && len(geminiReq.Contents) > 0 {
				// 生成摘要链
				geminiDigestChain = service.BuildGeminiDigestChain(&geminiReq)
				if geminiDigestChain != "" {
					// 生成前缀 hash
					userAgent := c.GetHeader("User-Agent")
					clientIP := ip.GetClientIP(c)
					platform := ""
					if apiKey.Group != nil {
						platform = apiKey.Group.Platform
					}
					geminiPrefixHash = service.GenerateGeminiPrefixHash(
						authSubject.UserID,
						apiKey.ID,
						clientIP,
						userAgent,
						platform,
						modelName,
					)

					// 查找会话
					foundUUID, foundAccountID, foundMatchedChain, found := h.gatewayService.FindGeminiSession(
						c.Request.Context(),
						derefGroupID(apiKey.GroupID),
						geminiPrefixHash,
						geminiDigestChain,
					)
					if found {
						matchedDigestChain = foundMatchedChain
						sessionBoundAccountID = foundAccountID
						geminiSessionUUID = foundUUID
						reqLog.Info("gemini.digest_fallback_matched",
							zap.String("session_uuid_prefix", safeShortPrefix(foundUUID, 8)),
							zap.Int64("account_id", foundAccountID),
							zap.String("digest_chain", truncateDigestChain(geminiDigestChain)),
						)

						// 关键：如果原 sessionKey 为空，使用 prefixHash + uuid 作为 sessionKey
						// 这样 SelectAccountWithLoadAwareness 的粘性会话逻辑会优先使用匹配到的账号
						if sessionKey == "" {
							sessionKey = service.GenerateGeminiDigestSessionKey(geminiPrefixHash, foundUUID)
						}
						_ = h.gatewayService.BindStickySession(c.Request.Context(), apiKey.GroupID, sessionKey, foundAccountID)
					} else {
						// 生成新的会话 UUID
						geminiSessionUUID = uuid.New().String()
						// 为新会话也生成 sessionKey（用于后续请求的粘性会话）
						if sessionKey == "" {
							sessionKey = service.GenerateGeminiDigestSessionKey(geminiPrefixHash, geminiSessionUUID)
						}
					}
				}
			}
		}

		// 判断是否真的绑定了粘性会话：有 sessionKey 且已经绑定到某个账号
		hasBoundSession = sessionKey != "" && sessionBoundAccountID > 0
		cleanedForUnknownBinding = false

	}
	refreshNativeAffinity()

	// TS-02 S3b：Gemini 文本入口在 failover 循环前挂载单逻辑请求预算。
	// clientDeadline 本期不读，传零值；预算耗尽由 HandleFailoverError /
	// HandleSelectionExhausted 统一走 503 + no_available_group。
	maxAttemptSends, budgetWindow := h.gatewayService.RequestAttemptBudgetLimits(c.Request.Context())
	budgetCtx, attemptBudget := service.EnsureRequestAttemptBudget(c.Request.Context(), maxAttemptSends, budgetWindow, time.Time{})
	c.Request = c.Request.WithContext(budgetCtx)

	maxAccountSwitches := h.maxAccountSwitchesGemini
	var cachedContentExclusions map[int64]struct{}
	if cachedContentBinding != nil {
		// 缓存只存在于绑定账号：排除分组内其余账号，失败不换号。
		maxAccountSwitches = 0
		sessionBoundAccountID = cachedContentBinding.AccountID
		c.Request = c.Request.WithContext(service.WithGeminiCachedContentBound(c.Request.Context()))
		cachedContentExclusions, err = h.gatewayService.GeminiExplicitCacheExclusions(c.Request.Context(), apiKey.GroupID, cachedContentBinding.AccountID)
		if err != nil {
			reqLog.Warn("gemini.cached_content.list_accounts_failed", zap.Error(err))
			googleError(c, http.StatusServiceUnavailable, geminiCachedContentUnavailableMessage)
			return
		}
	}
	fs := NewFailoverState(maxAccountSwitches, hasBoundSession)
	// Signature cleanup rewrites sessionBoundAccountID during retries. Billing
	// needs the original binding of the group, not the last attempted account.
	billingBoundAccountID := sessionBoundAccountID
	reservationBase = service.WithRequestAttemptBudget(reservationBase, service.RequestAttemptBudgetFromContext(c.Request.Context()))
	// A recoverable account failure obtains its switch permit BEFORE the next
	// selection. Reuse that permit if its pool is empty; never charge it twice.
	pendingSwitchPermit := false
	var firstSentAccountID int64
	sentDifferentAccount := false
	semanticStart := service.OpenAICompactKeepaliveAdjustedWrittenSize(c)
	advanceGroup := func() normalGroupAdvance {
		if !groupChainActive {
			return normalGroupUnavailable
		}
		// 引用显式缓存的请求绑定在持有缓存的账号上：不跨分组换号（缓存只存在于该账号）。
		if cachedContentBinding != nil {
			return normalGroupUnavailable
		}
		// PRD-04: crossing into HA requires a retryable failure class; normal
		// advancement keeps its existing behaviour.
		nextID, nextIsHA, hasNext := groupPlan.peek(fs.LastFailoverErr == nil || fs.LastFailoverErr.ShouldRetryNextAccount())
		if !hasNext {
			return normalGroupUnavailable
		}
		if failoverClientGone(c) {
			return normalGroupTerminal
		}
		if requestAttemptBudgetExhausted(c.Request.Context(), "gemini_group_advance") || service.OpenAICompactKeepaliveAdjustedWrittenSize(c) != semanticStart {
			return normalGroupUnavailable
		}
		if fs.LastFailoverErr != nil && !fs.LastFailoverErr.ShouldRetryNextAccount() {
			return normalGroupUnavailable
		}
		// Group boundaries also spend the request-wide smaller switch allowance,
		// even for an empty pool. Unlike this allowance, attempt budget counts
		// only actual upstream sends. A permit granted by A can enter B once.
		if !pendingSwitchPermit {
			if fs.SwitchCount >= fs.MaxSwitches {
				return normalGroupUnavailable
			}
			fs.SwitchCount++
		}
		pendingSwitchPermit = false
		nextKey, nextSub, admitted := authorizeGroupCandidate(nextID, nextIsHA)
		if !admitted {
			return normalGroupTerminal
		}
		nextMapping, mappingErr := requestBilling.MappingFor(nextID)
		if mappingErr != nil {
			writeGoogleGatewayLockedBillingError(c, reqLog, "gemini.group_mapping_rejected", reqModel, mappingErr)
			return normalGroupTerminal
		}
		if action != "countTokens" && geminiImageGenerationRejected(c, nextKey, body, urlModel, reqModel, nextMapping.MappedModel) {
			googleError(c, http.StatusBadRequest, service.ImageGenerationPermissionMessage())
			return normalGroupTerminal
		}
		// No usage worker was submitted on the failed attempts. Release the old
		// handler reference once, then reserve with the destination billing identity.
		inflightRelease()
		inflightRelease = inflightNoop
		nextCtx := sharedResponsesExecutionContext(reservationBase, nextKey)
		if forced {
			nextCtx = context.WithValue(nextCtx, ctxkey.ForcePlatform, forcePlatform)
		}
		c.Request = c.Request.WithContext(nextCtx)
		if eligibilityErr := h.billingCacheService.CheckFinancialEligibility(nextCtx, nextKey.User, nextKey, nextKey.Group, nextSub, service.QuotaPlatform(nextCtx, nextKey)); eligibilityErr != nil {
			status, _, message, _ := billingErrorDetails(eligibilityErr)
			googleError(c, status, message)
			return normalGroupTerminal
		}
		if rpmErr := h.billingCacheService.CheckGroupRPMEligibility(nextCtx, nextKey.User, nextKey.Group); rpmErr != nil {
			status, _, message, retryAfter := billingErrorDetails(rpmErr)
			if retryAfter > 0 {
				c.Header("Retry-After", strconv.Itoa(retryAfter))
			}
			googleError(c, status, message)
			return normalGroupTerminal
		}
		var reserveErr error
		inflightRelease, reserveErr = reserveInflightBalance(c, h.billingCacheService, h.gatewayService, nextKey, nextSub, tokenInflightEstimate(reqModel, body))
		if reserveErr != nil {
			status, _, message, _ := billingErrorDetails(reserveErr)
			googleError(c, status, message)
			return normalGroupTerminal
		}
		// Commit only after every guard passed, so a rejected attempt never skips a
		// candidate.
		groupPlan.commit()
		groupIndex++
		apiKey, subscription, channelMapping = nextKey, nextSub, nextMapping
		lockedGemini.groupID, lockedGemini.mapping = nextID, nextMapping
		modelName = reqModel
		if nextMapping.Mapped {
			modelName = nextMapping.MappedModel
		}
		// Never reintroduce signatures carried for the previous account.
		body = service.CleanGeminiNativeThoughtSignatures(body)
		refreshNativeAffinity()
		fs.hasBoundSession = hasBoundSession
		billingBoundAccountID = sessionBoundAccountID
		c.Request = c.Request.WithContext(h.gatewayService.WithSingleAntigravityAccountGroupProbe(c.Request.Context(), apiKey.GroupID))
		return normalGroupAdvanced
	}

	// 单账号分组首次 503 就不设模型限流标记，避免设 29s 限流导致后续请求连续快速失败；
	// 是否单账号分组在 antigravity 账号遇到 503 或模型限流预检查时才判定。
	c.Request = c.Request.WithContext(h.gatewayService.WithSingleAntigravityAccountGroupProbe(c.Request.Context(), apiKey.GroupID))

	for {
		if failoverClientGone(c) {
			return
		}
		excludedAccountIDs := fs.FailedAccountIDs
		if cachedContentExclusions != nil {
			excludedAccountIDs = mergeAccountIDSets(cachedContentExclusions, fs.FailedAccountIDs)
		}
		selection, err := h.gatewayService.SelectAccountWithLoadAwareness(c.Request.Context(), apiKey.GroupID, sessionKey, modelName, excludedAccountIDs, "", int64(0)) // Gemini 不使用会话限制
		if err == nil && cachedContentBinding != nil && selection.Account.ID != cachedContentBinding.AccountID {
			if selection.Acquired && selection.ReleaseFunc != nil {
				selection.ReleaseFunc()
			}
			err = service.ErrNoAvailableAccounts
		}
		if err != nil {
			if failoverClientGone(c) {
				reqLog.Info("gemini.account_select_aborted_client_disconnected", zap.Error(err))
				return
			}
			if cachedContentBinding != nil {
				if fs.LastFailoverErr != nil {
					h.handleGeminiCachedContentFailoverExhausted(c, fs.LastFailoverErr)
					return
				}
				reqLog.Info("gemini.cached_content.bound_account_unavailable", zap.Int64("account_id", cachedContentBinding.AccountID), zap.Error(err))
				markOpsRoutingCapacityLimited(c)
				googleError(c, http.StatusServiceUnavailable, geminiCachedContentUnavailableMessage)
				return
			}
			if len(fs.FailedAccountIDs) == 0 {
				diagPlatform := service.PlatformGemini
				if p := effectiveAPIKeyPlatform(c, apiKey); p == service.PlatformAntigravity {
					diagPlatform = service.PlatformAntigravity
				}
				cls := classifyNoAccountErrorFromGin(c, h.gatewayService, apiKey, modelName, modelName, diagPlatform)
				if !cls.ModelNotFound {
					markOpsRoutingCapacityLimitedIfNoAvailable(c, err)
				}
				if !cls.ModelNotFound && errors.Is(err, service.ErrNoAvailableAccounts) {
					switch advanceGroup() {
					case normalGroupAdvanced:
						continue
					case normalGroupTerminal:
						return
					}
				}
				message := cls.Message
				if !cls.ModelNotFound {
					message = "No available Gemini accounts: " + err.Error()
				}
				googleError(c, cls.Status, message)
				return
			}
			if errors.Is(err, service.ErrNoAvailableAccounts) && fs.LastFailoverErr != nil && fs.LastFailoverErr.ShouldRetryNextAccount() {
				switch advanceGroup() {
				case normalGroupAdvanced:
					continue
				case normalGroupTerminal:
					return
				}
			}
			action := fs.HandleSelectionExhausted(c.Request.Context())
			switch action {
			case FailoverContinue:
				ctx := service.WithSingleAccountRetry(c.Request.Context(), true, h.metadataBridgeEnabled())
				c.Request = c.Request.WithContext(ctx)
				continue
			case FailoverCanceled:
				failoverClientGone(c)
				return
			default: // FailoverExhausted
				h.handleGeminiFailoverExhausted(c, fs.LastFailoverErr)
				return
			}
		}
		account := selection.Account
		if rejectSelectedAccountIfModerated(c, account.ID, selectionReleaseFunc(selection), googleSecurityAuditError) {
			return
		}
		setOpsSelectedAccount(c, account.ID, account.Platform)

		// 检测账号切换：如果粘性会话绑定的账号与当前选择的账号不同，清除 thoughtSignature
		// 注意：Gemini 原生 API 的 thoughtSignature 与具体上游账号强相关；跨账号透传会导致 400。
		if sessionBoundAccountID > 0 && sessionBoundAccountID != account.ID {
			reqLog.Info("gemini.sticky_session_account_switched",
				zap.Int64("from_account_id", sessionBoundAccountID),
				zap.Int64("to_account_id", account.ID),
				zap.Bool("clean_thought_signature", true),
			)
			body = service.CleanGeminiNativeThoughtSignatures(body)
			sessionBoundAccountID = account.ID
		} else if sessionKey != "" && sessionBoundAccountID == 0 && !cleanedForUnknownBinding && bytes.Contains(body, []byte(`"thoughtSignature"`)) {
			// 无缓存绑定但请求里已有 thoughtSignature：常见于缓存丢失/TTL 过期后，客户端继续携带旧签名。
			// 为避免第一次转发就 400，这里做一次确定性清理，让新账号重新生成签名链路。
			reqLog.Info("gemini.sticky_session_binding_missing",
				zap.Bool("clean_thought_signature", true),
			)
			body = service.CleanGeminiNativeThoughtSignatures(body)
			cleanedForUnknownBinding = true
			sessionBoundAccountID = account.ID
		} else if sessionBoundAccountID == 0 {
			// 记录本次请求中首次选择到的账号，便于同一请求内 failover 时检测切换。
			sessionBoundAccountID = account.ID
		}

		// 4) account concurrency slot
		accountReleaseFunc := selection.ReleaseFunc
		if !selection.Acquired {
			if selection.WaitPlan == nil {
				markOpsRoutingCapacityLimited(c)
				googleError(c, http.StatusServiceUnavailable, "No available Gemini accounts")
				return
			}
			accountWaitCounted := false
			canWait, err := geminiConcurrency.IncrementAccountWaitCount(c.Request.Context(), account.ID, selection.WaitPlan.MaxWaiting)
			if err != nil {
				reqLog.Warn("gemini.account_wait_counter_increment_failed", zap.Int64("account_id", account.ID), zap.Error(err))
			} else if !canWait {
				reqLog.Info("gemini.account_wait_queue_full",
					zap.Int64("account_id", account.ID),
					zap.Int("max_waiting", selection.WaitPlan.MaxWaiting),
				)
				googleError(c, http.StatusTooManyRequests, "Too many pending requests, please retry later")
				return
			}
			if err == nil && canWait {
				accountWaitCounted = true
			}
			defer func() {
				if accountWaitCounted {
					geminiConcurrency.DecrementAccountWaitCount(c.Request.Context(), account.ID)
				}
			}()

			accountReleaseFunc, err = geminiConcurrency.AcquireAccountSlotWithWaitTimeout(
				c,
				account.ID,
				selection.WaitPlan.MaxConcurrency,
				selection.WaitPlan.Timeout,
				stream,
				&streamStarted,
			)
			if err != nil {
				reqLog.Warn("gemini.account_slot_acquire_failed", zap.Int64("account_id", account.ID), zap.Error(err))
				googleConcurrencyError(c, err, "account")
				return
			}
			if accountWaitCounted {
				geminiConcurrency.DecrementAccountWaitCount(c.Request.Context(), account.ID)
				accountWaitCounted = false
			}
		}
		// 终检与准入后绑定使用选号结果携带的门（见 responses 同名注释）。
		admissionCtx := service.ContextWithSelectionProfitGate(c.Request.Context(), selection)
		latest, vetoed, reason := h.gatewayService.GatewayProfitControlVetoLatest(admissionCtx, account)
		if vetoed {
			if accountReleaseFunc != nil {
				accountReleaseFunc()
			}
			reqLog.Debug("gemini.account_slot_profit_vetoed", zap.Int64("account_id", account.ID), zap.String("reason", reason))
			if cachedContentBinding != nil {
				markOpsRoutingCapacityLimited(c)
				googleError(c, http.StatusServiceUnavailable, geminiCachedContentUnavailableMessage)
				return
			}
			if fs.RecordProfitVeto(account.ID) == FailoverExhausted {
				reqLog.Warn("gemini.profit_veto_attempts_exhausted", zap.Int("profit_veto_count", fs.ProfitVetoCount()))
				markOpsRoutingCapacityLimited(c)
				googleError(c, http.StatusServiceUnavailable, profitVetoExhaustedMessage)
				return
			}
			continue
		}
		account = latest
		selection.Account = latest
		// 等待路径保持既有 eager 绑定（无门时 helper 直接绑定）；调度器已抢槽
		// 的直达路径无门时由选号内部绑定，这里只在门下补准入后绑定。
		if selection.ProfitGateActive() || !selection.Acquired {
			if err := h.gatewayService.BindStickySessionAfterProfitAdmission(admissionCtx, apiKey.GroupID, sessionKey, account.ID); err != nil {
				reqLog.Warn("gemini.bind_sticky_session_after_profit_admission_failed", zap.Int64("account_id", account.ID), zap.Error(err))
			}
		}
		// C-1 锁价绑定：账号终检（含 sticky/digest/failover 后的最终账号）之后、
		// Forward 之前把实际执行账号写入冻结 bundle。绑定失败即 503，不转发、不扣费；
		// 换号后重新绑定，价格仍取自同一份请求级 bundle。
		if bound, bindErr := bindSharedGatewayLockedBillingAccount(c, lockedGemini, derefGroupID(apiKey.GroupID), account.ID, reqModel, reqLog); !bound {
			if accountReleaseFunc != nil {
				accountReleaseFunc()
			}
			status, _, message, _ := billingErrorDetails(bindErr)
			googleError(c, status, message)
			return
		}
		// 账号槽位/等待计数需要在超时或断开时安全回收
		accountReleaseFunc = wrapReleaseOnDone(c.Request.Context(), accountReleaseFunc)

		if priceErr := validateSharedGeminiImagePricing(c, lockedGemini, derefGroupID(apiKey.GroupID), account.ID, body); priceErr != nil {
			if accountReleaseFunc != nil {
				accountReleaseFunc()
			}
			writeGoogleGatewayLockedBillingError(c, reqLog, "gemini.image_pricing_rejected", reqModel, priceErr)
			return
		}
		// 5) forward (根据平台分流)
		pendingSwitchPermit = false
		usedBeforeForward := attemptBudget.Used()
		var result *service.ForwardResult
		requestCtx := c.Request.Context()
		if fs.SwitchCount > 0 {
			requestCtx = service.WithAccountSwitchCount(requestCtx, fs.SwitchCount, h.metadataBridgeEnabled())
		}
		sessionGroupID := derefGroupID(apiKey.GroupID)
		if account.Platform == service.PlatformAntigravity && account.Type != service.AccountTypeAPIKey {
			result, err = h.antigravityGatewayService.ForwardGemini(
				requestCtx,
				c,
				account,
				modelName,
				action,
				stream,
				body,
				hasBoundSession,
				service.WithForwardGeminiSession(sessionGroupID, sessionKey),
			)
		} else {
			// A native target must not inherit the previous group’s Antigravity
			// retry flag. Leave the lazy probe intact for actual Antigravity sends.
			if groupIndex > 0 && account.Platform == service.PlatformGemini {
				requestCtx = service.WithSingleAccountRetry(requestCtx, false, h.metadataBridgeEnabled())
			}
			result, err = h.geminiCompatService.ForwardNative(requestCtx, c, account, modelName, action, stream, body)
		}
		if attemptBudget.Used() > usedBeforeForward {
			if firstSentAccountID == 0 {
				firstSentAccountID = account.ID
			} else if firstSentAccountID != account.ID {
				sentDifferentAccount = true
			}
		}
		if accountReleaseFunc != nil {
			accountReleaseFunc()
		}
		submitForwardUsage := func(result *service.ForwardResult) {
			if result == nil {
				return
			}
			userAgent := c.GetHeader("User-Agent")
			clientIP := ip.GetClientIP(c)
			requestPayloadHash := service.HashUsageRequestPayload(body)
			inboundEndpoint := GetInboundEndpoint(c)
			upstreamEndpoint := GetUpstreamEndpoint(c, account.Platform)
			// ForceCacheBilling 提前拍成标量，避免 worker 闭包保活 failover 状态里的响应体。
			forceCacheBilling := fs.forceCacheBillingFor(billingBoundAccountID, account.ID)
			quotaPlatform := service.QuotaPlatform(c.Request.Context(), apiKey)
			sessionID := service.ExtractClientSessionID(c)
			// 长上下文阶梯由目录数据驱动，统一在计费路径内生效，入口无需声明。
			usageFields := clientRequestedUsageFields(c, channelMapping, reqModel, result.UpstreamModel)
			servedKey, servedSubscription := apiKey, subscription
			servedAccount := account
			var routingUsage *service.RoutingUsageMetadata
			// Scope zero (truly ungrouped keys) has no positive group identity. Keep
			// its historical NULLs rather than invent IDs or fail successful billing.
			if lockedGemini.active && requestBilling != nil {
				if requested := requestBilling.RequestedGroupID(); requested != nil && *requested > 0 && lockedGemini.groupID > 0 {
					failover := classifyGroupFailover(*requested, lockedGemini.groupID, haIDs, sentDifferentAccount)
					routingUsage = &service.RoutingUsageMetadata{RequestedGroupID: *requested, ServedGroupID: lockedGemini.groupID, Failover: failover, AttemptCount: attemptBudget.Used()}
				}
			}
			// All C6 scalars above are captured before the task is queued: the worker
			// must not read a later budget value, Gin context, or mutable group cursor.
			servedModel := modelName
			h.submitUsageRecordTask(c.Request.Context(), func(ctx context.Context) {
				if err := h.gatewayService.RecordUsage(ctx, &service.RecordUsageInput{
					Result:             result,
					RoutingUsage:       routingUsage,
					QuotaPlatform:      quotaPlatform,
					APIKey:             servedKey,
					User:               servedKey.User,
					Account:            servedAccount,
					Subscription:       servedSubscription,
					PricingAt:          pricingAt,
					InboundEndpoint:    inboundEndpoint,
					UpstreamEndpoint:   upstreamEndpoint,
					UserAgent:          userAgent,
					IPAddress:          clientIP,
					RequestPayloadHash: requestPayloadHash,
					ForceCacheBilling:  forceCacheBilling,
					APIKeyService:      h.apiKeyService,
					SessionID:          sessionID,
					ChannelUsageFields: usageFields,
				}); err != nil {
					logger.L().With(
						zap.String("component", "handler.gemini_v1beta.models"),
						zap.Int64("user_id", authSubject.UserID),
						zap.Int64("api_key_id", servedKey.ID),
						zap.Any("group_id", servedKey.GroupID),
						zap.String("model", servedModel),
						zap.Int64("account_id", servedAccount.ID),
					).Error("gemini.record_usage_failed", zap.Error(err))
				}
			})
		}
		if err != nil {
			if result != nil {
				submitForwardUsage(result)
				failoverClientGone(c)
				reqLog.Error("gemini.forward_failed", zap.Int64("account_id", account.ID), zap.Error(err))
				return
			}
			var failoverErr *service.UpstreamFailoverError
			if errors.As(err, &failoverErr) {
				if service.OpenAICompactKeepaliveAdjustedWrittenSize(c) != semanticStart {
					return
				}
				previousSwitchCount := fs.SwitchCount
				failoverAction := fs.HandleFailoverError(c.Request.Context(), h.gatewayService, account.ID, account.Platform, account.GetPoolModeRetryCount(), failoverErr)
				pendingSwitchPermit = failoverAction == FailoverContinue && fs.SwitchCount > previousSwitchCount
				switch failoverAction {
				case FailoverContinue:
					continue
				case FailoverExhausted:
					if cachedContentBinding != nil {
						h.handleGeminiCachedContentFailoverExhausted(c, fs.LastFailoverErr)
						return
					}
					h.handleGeminiFailoverExhausted(c, fs.LastFailoverErr)
					return
				case FailoverCanceled:
					failoverClientGone(c)
					return
				}
			}
			// 转发层已写出错误响应；客户端断开时转发层不写，响应未提交则标记 499。
			failoverClientGone(c)
			reqLog.Error("gemini.forward_failed", zap.Int64("account_id", account.ID), zap.Error(err))
			return
		}

		// 保存 Gemini 内容摘要会话（用于 Fallback 匹配）
		if useDigestFallback && geminiDigestChain != "" && geminiPrefixHash != "" {
			if err := h.gatewayService.SaveGeminiSession(
				c.Request.Context(),
				derefGroupID(apiKey.GroupID),
				geminiPrefixHash,
				geminiDigestChain,
				geminiSessionUUID,
				account.ID,
				matchedDigestChain,
			); err != nil {
				reqLog.Warn("gemini.digest_session_save_failed", zap.Int64("account_id", account.ID), zap.Error(err))
			}
		}

		// 使用量记录通过有界 worker 池提交，避免请求热路径创建无界 goroutine。
		submitForwardUsage(result)
		reqLog.Debug("gemini.request_completed",
			zap.Int64("account_id", account.ID),
			zap.Int("switch_count", fs.SwitchCount),
		)
		return
	}
}

func parseGeminiModelAction(rest string) (model string, action string, err error) {
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return "", "", &pathParseError{"missing path"}
	}

	// Standard: {model}:{action}
	if i := strings.Index(rest, ":"); i > 0 && i < len(rest)-1 {
		return rest[:i], rest[i+1:], nil
	}

	// Fallback: {model}/{action}
	if i := strings.Index(rest, "/"); i > 0 && i < len(rest)-1 {
		return rest[:i], rest[i+1:], nil
	}

	return "", "", &pathParseError{"invalid model action path"}
}

func (h *GatewayHandler) handleGeminiFailoverExhausted(c *gin.Context, failoverErr *service.UpstreamFailoverError) {
	if failoverErr == nil {
		googleError(c, http.StatusBadGateway, "Upstream request failed")
		return
	}
	if failoverErr.Reason == service.RequestAttemptBudgetReason {
		googleError(c, http.StatusServiceUnavailable, strings.TrimSpace(failoverErr.ClientMessage))
		return
	}

	statusCode := failoverErr.StatusCode
	responseBody := failoverErr.ResponseBody

	// 先检查透传规则
	if h.errorPassthroughService != nil && len(responseBody) > 0 {
		if rule := h.errorPassthroughService.MatchRule(service.PlatformGemini, statusCode, responseBody); rule != nil {
			// 确定响应状态码
			respCode := statusCode
			if !rule.PassthroughCode && rule.ResponseCode != nil {
				respCode = *rule.ResponseCode
			}

			// 确定响应消息
			msg := service.ExtractUpstreamErrorMessage(responseBody)
			if !rule.PassthroughBody && rule.CustomMessage != nil {
				msg = *rule.CustomMessage
			}

			if rule.SkipMonitoring {
				c.Set(service.OpsSkipPassthroughKey, true)
			}

			// 按透传规则改写的是上游错误，不登记本地错误类型。
			googleErrorWithType(c, respCode, "", "", msg)
			return
		}
	}

	// 记录原始上游状态码，以便 ops 错误日志捕获真实的上游错误
	upstreamMsg := service.ExtractUpstreamErrorMessage(responseBody)
	service.SetOpsUpstreamError(c, statusCode, upstreamMsg, "")

	// 使用默认的错误映射
	status, message := mapGeminiUpstreamError(statusCode)
	googleError(c, status, message)
}

func mapGeminiUpstreamError(statusCode int) (int, string) {
	switch statusCode {
	case 401:
		return http.StatusBadGateway, "Upstream authentication failed, please contact administrator"
	case 403:
		return http.StatusBadGateway, "Upstream access forbidden, please contact administrator"
	case 429:
		return http.StatusTooManyRequests, "Upstream rate limit exceeded, please retry later"
	case 529:
		return http.StatusServiceUnavailable, "Upstream service overloaded, please retry later"
	case 500, 502, 503, 504:
		return http.StatusBadGateway, "Upstream service temporarily unavailable"
	default:
		return http.StatusBadGateway, "Upstream request failed"
	}
}

type pathParseError struct{ msg string }

func (e *pathParseError) Error() string { return e.msg }

// googleError 以 Google 错误格式回写网关产生的错误，并按状态码向 ops 登记错误类型：
// 4xx 为客户端请求问题，其余状态码不登记（按平台错误统计）。
func googleError(c *gin.Context, status int, message string) {
	googleErrorWithType(c, status, googleClientErrorType(status), "", message)
}

// googlePlatformError 以 Google 错误格式回写由平台侧原因（如管理员未完成配置）导致的错误，ops 按平台错误统计。
func googlePlatformError(c *gin.Context, status int, message string) {
	googleErrorWithType(c, status, "", "", message)
}

// googleErrorWithType 以 Google 错误格式回写错误，并向 ops 登记错误类型与错误码（Google 错误体没有 type 字段），
// 与 Claude / OpenAI 格式错误同口径分类；errType 为空时不登记。
func googleErrorWithType(c *gin.Context, status int, errType, code, message string) {
	service.SetOpsLocalErrorType(c, errType, code)
	c.JSON(status, gin.H{
		"error": gin.H{
			"code":    status,
			"message": message,
			"status":  googleapi.HTTPStatusToGoogleStatus(status),
		},
	})
}

// googleClientErrorType 返回客户端请求类 4xx 状态码对应的 ops 错误类型；其余状态码返回空串。
func googleClientErrorType(status int) string {
	switch status {
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge:
		return "invalid_request_error"
	case http.StatusUnauthorized:
		return "authentication_error"
	case http.StatusForbidden:
		return "permission_error"
	case http.StatusNotFound:
		return "not_found_error"
	default:
		return ""
	}
}

// googleConcurrencyError 以 Google 错误格式回写并发槽获取失败，状态码与文案
// 沿用 concurrencyErrorResponse 的统一映射（客户端断开为 499）。
func googleConcurrencyError(c *gin.Context, err error, slotType string) {
	status, errType, code, message := concurrencyErrorResponse(err, slotType)
	googleErrorWithType(c, status, errType, code, message)
}

func writeUpstreamResponse(c *gin.Context, res *service.UpstreamHTTPResult) {
	if res == nil {
		googleError(c, http.StatusBadGateway, "Empty upstream response")
		return
	}
	for k, vv := range res.Headers {
		// Avoid overriding content-length and hop-by-hop headers.
		if strings.EqualFold(k, "Content-Length") || strings.EqualFold(k, "Transfer-Encoding") || strings.EqualFold(k, "Connection") {
			continue
		}
		for _, v := range vv {
			c.Writer.Header().Add(k, v)
		}
	}
	contentType := res.Headers.Get("Content-Type")
	if contentType == "" {
		contentType = "application/json"
	}
	c.Data(res.StatusCode, contentType, res.Body)
}

func shouldFallbackGeminiModels(res *service.UpstreamHTTPResult) bool {
	if res == nil {
		return true
	}
	if res.StatusCode != http.StatusUnauthorized && res.StatusCode != http.StatusForbidden {
		return false
	}
	if strings.Contains(strings.ToLower(res.Headers.Get("Www-Authenticate")), "insufficient_scope") {
		return true
	}
	if strings.Contains(strings.ToLower(string(res.Body)), "insufficient authentication scopes") {
		return true
	}
	if strings.Contains(strings.ToLower(string(res.Body)), "access_token_scope_insufficient") {
		return true
	}
	return false
}

func shouldFallbackGeminiModel(modelName string, res *service.UpstreamHTTPResult) bool {
	if shouldFallbackGeminiModels(res) {
		return true
	}
	if res == nil || res.StatusCode != http.StatusNotFound {
		return false
	}
	return gemini.HasFallbackModel(modelName)
}

// extractGeminiCLISessionHash 从 Gemini CLI 请求中提取会话标识。
// 组合 x-gemini-api-privileged-user-id header 和请求体中的 tmp 目录哈希。
//
// 会话标识生成策略：
//  1. 从请求体中提取 tmp 目录哈希（64位十六进制）
//  2. 从 header 中提取 privileged-user-id（UUID）
//  3. 组合两者生成 SHA256 哈希作为最终的会话标识
//
// 如果找不到 tmp 目录哈希，返回空字符串（不使用粘性会话）。
//
// extractGeminiCLISessionHash extracts session identifier from Gemini CLI requests.
// Combines x-gemini-api-privileged-user-id header with tmp directory hash from request body.
func extractGeminiCLISessionHash(c *gin.Context, body []byte) string {
	// 1. 从请求体中提取 tmp 目录哈希
	match := geminiCLITmpDirRegex.FindSubmatch(body)
	if len(match) < 2 {
		return "" // 没有找到 tmp 目录，不使用粘性会话
	}
	tmpDirHash := string(match[1])

	// 2. 提取 privileged-user-id
	privilegedUserID := strings.TrimSpace(c.GetHeader("x-gemini-api-privileged-user-id"))

	// 3. 组合生成最终的 session hash
	if privilegedUserID != "" {
		// 组合两个标识符：privileged-user-id + tmp 目录哈希
		combined := privilegedUserID + ":" + tmpDirHash
		hash := sha256.Sum256([]byte(combined))
		return hex.EncodeToString(hash[:])
	}

	// 如果没有 privileged-user-id，直接使用 tmp 目录哈希
	return tmpDirHash
}

// truncateDigestChain 截断摘要链用于日志显示
func truncateDigestChain(chain string) string {
	if len(chain) <= 50 {
		return chain
	}
	return chain[:50] + "..."
}

// safeShortPrefix 返回字符串前 n 个字符；长度不足时返回原字符串。
// 用于日志展示，避免切片越界。
func safeShortPrefix(value string, n int) string {
	if n <= 0 || len(value) <= n {
		return value
	}
	return value[:n]
}

// derefGroupID 安全解引用 *int64，nil 返回 0
func derefGroupID(groupID *int64) int64 {
	if groupID == nil {
		return 0
	}
	return *groupID
}

func servesCompositeAntigravityGemini(apiKey *service.APIKey, effectivePlatform string) bool {
	return apiKey.Group != nil && apiKey.Group.Platform == service.PlatformComposite && effectivePlatform == service.PlatformAntigravity
}

func isAntigravityGeminiModel(model string) bool {
	trimmed := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(model, "models/")))
	if trimmed == "" || strings.HasPrefix(trimmed, "claude-") {
		return false
	}
	detected, ok := service.DetectModelPlatform(trimmed)
	return ok && detected == service.PlatformGemini
}
