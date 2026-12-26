package handler

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

// ChatCompletions handles OpenAI Chat Completions API endpoint for Anthropic platform groups.
// POST /v1/chat/completions
// This converts Chat Completions requests to Anthropic format (via Responses format chain),
// forwards to Anthropic upstream, and converts responses back to Chat Completions format.
func (h *GatewayHandler) ChatCompletions(c *gin.Context) {
	streamStarted := false

	requestStart := time.Now()

	apiKey, ok := middleware2.GetAPIKeyFromContext(c)
	if !ok {
		h.chatCompletionsErrorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid API key")
		return
	}

	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		h.chatCompletionsErrorResponse(c, http.StatusInternalServerError, "api_error", "User context not found")
		return
	}
	reqLog := requestLogger(
		c,
		"handler.gateway.chat_completions",
		zap.Int64("user_id", subject.UserID),
		zap.Int64("api_key_id", apiKey.ID),
		zap.Any("group_id", apiKey.GroupID),
	)

	// Read request body
	body, err := readLenientJSONRequestBodyWithPrealloc(c.Request, h.cfg)
	if err != nil {
		if handleRequestBodyReadError(c, reqLog, err) {
			return
		}
		status, message := requestBodyReadFailure(reqLog, c.Request, err)
		h.chatCompletionsErrorResponse(c, status, "invalid_request_error", message)
		return
	}

	if len(body) == 0 {
		h.chatCompletionsErrorResponse(c, http.StatusBadRequest, "invalid_request_error", "Request body is empty")
		return
	}

	setOpsRequestContext(c, "", false)

	// Validate JSON
	if !gjson.ValidBytes(body) {
		logRequestBodyParseFailure(reqLog, body, nil)
		h.chatCompletionsErrorResponse(c, http.StatusBadRequest, "invalid_request_error", "Failed to parse request body")
		return
	}

	// Extract model and stream
	modelResult := gjson.GetBytes(body, "model")
	if !modelResult.Exists() || modelResult.Type != gjson.String || modelResult.String() == "" {
		h.chatCompletionsErrorResponse(c, http.StatusBadRequest, "invalid_request_error", "model is required")
		return
	}
	// N-03：空 messages 直接 400，不转发上游、不计费（各协议入口同口径）。
	if rejectEmptyMessages(c, body, h.chatCompletionsErrorResponse) {
		return
	}
	reqModel := modelResult.String()
	reqStream, ok := parseOpenAICompatibleStream(body)
	if !ok {
		h.chatCompletionsErrorResponse(c, http.StatusBadRequest, "invalid_request_error", invalidStreamFieldTypeMessage)
		return
	}
	setOpsRequestContext(c, reqModel, reqStream)
	setOpsEndpointContext(c, "", int16(service.RequestTypeFromLegacy(reqStream, false)))
	apiKey, probeBlocked := applyGatewayProbePolicy(c, h.cfg, apiKey, service.ContentModerationProtocolOpenAIChat, body, reqStream)
	if probeBlocked {
		return
	}
	bindRequestedReasoningEffort(c, body, reqModel)
	ensureCompositeTargetPlatform(c, apiKey, reqModel)
	if !compositeTargetPlatformResolved(c, apiKey, reqModel) {
		h.chatCompletionsErrorResponse(c, http.StatusBadRequest, "invalid_request_error", "Model is not supported by composite groups")
		return
	}
	if rejectSystemOneOnlyPlatform(c, apiKey, h.chatCompletionsErrorResponse) {
		return
	}
	if cappedBody, changed, err := applyOpenAIReasoningEffortPolicyForRequest(c, apiKey, body); err != nil {
		respondOpenAIReasoningEffortPolicyError(c, err, h.chatCompletionsErrorResponse)
		return
	} else if changed {
		body = cappedBody
	}
	if service.IsGPTImageGenerationModel(reqModel) {
		h.chatCompletionsErrorResponse(c, http.StatusBadRequest, "invalid_request_error", "This model is not supported on the Chat Completions endpoint")
		return
	}
	reqLog = reqLog.With(zap.String("model", reqModel), zap.Bool("stream", reqStream))

	pricingCtx, pricingAt := h.gatewayService.WithGatewayTokenRequestPricing(c.Request.Context())
	c.Request = c.Request.WithContext(pricingCtx)

	// 解析渠道级模型映射
	channelMapping, _ := h.gatewayService.ResolveChannelMappingAndRestrict(c.Request.Context(), apiKey.GroupID, reqModel)

	// Claude Code only restriction: /v1/chat/completions is never a Claude Code
	// endpoint. With a fallback group the request continues and account selection
	// (checkClaudeCodeRestriction) schedules it in the fallback group; without one
	// it is rejected here.
	if apiKey.Group != nil && apiKey.Group.ClaudeCodeOnly && apiKey.Group.FallbackGroupID == nil {
		h.chatCompletionsErrorResponse(c, http.StatusForbidden, "permission_error",
			"This group is restricted to Claude Code clients (/v1/messages only)")
		return
	}
	if geminiImageGenerationRejected(c, apiKey, nil, reqModel, channelMapping.MappedModel) {
		h.chatCompletionsErrorResponse(c, http.StatusBadRequest, "invalid_request_error", service.ImageGenerationPermissionMessage())
		return
	}

	// C-1 请求锁价（共享入口切片 / 非 OpenAI 平台的 Chat Completions）。
	// 位置在"参数/协议/平台"拒绝之后，与 Messages 参考入口一致：
	//   - 仅非 composite 分组启用（composite/HA 的成员分组绑定属 S5 边界）；
	//   - 本入口没有 warmup/intercept/mock 本机分支（全量走真实上游），因此只排除
	//     composite，不做额外的 mock 豁免；
	//   - 其余请求的缺价模型在上游请求前即 503 pricing_unavailable；
	//   - 渠道映射以请求建立时冻结的 bundle 为准，覆盖上面解析出的 live 映射。
	// F7 修复：Antigravity 兼容出站按转换后的 Claude thinking 选档位变体
	// （antigravity_gateway_compat.go:215-227），冻结侧必须拿到同一档位，否则
	// reasoning_effort=medium + 裸 gemini 名时冻结值停在默认 high、实际出站是 medium
	// → 等值核对失败 → 用户 200 但整笔零计费。走与出站相同的转换链推导，保证同源。
	{
		thinkingEnabled, thinkingLevel := service.ChatCompletionsThinkingPreferenceFromBody(body)
		c.Request = c.Request.WithContext(service.WithGatewayRequestThinkingPreference(
			c.Request.Context(), thinkingEnabled, thinkingLevel))
	}

	lockedCCBilling := apiKey.Group == nil || apiKey.Group.Platform != service.PlatformComposite
	lockedCC, lockedCCOK := prepareSharedGatewayLockedBillingWithErrorWriter(
		c, h.gatewayService, apiKey, reqModel, body, service.APIProtocolChatCompletions, reqLog, lockedCCBilling, false, writeOpenAIGatewayLockedBillingError,
	)
	if !lockedCCOK {
		return
	}
	channelMapping = lockedCC.apply(channelMapping)

	if decision := h.checkSecurityAudit(c, reqLog, apiKey, subject, service.ContentModerationProtocolOpenAIChat, reqModel, body); decision != nil && !decision.AllowNextStage {
		h.openAISecurityAuditError(c, decision)
		return
	}

	// Error passthrough binding
	if h.errorPassthroughService != nil {
		service.BindErrorPassthroughService(c, h.errorPassthroughService)
	}

	subscription, _ := middleware2.GetSubscriptionFromContext(c)
	requestBilling := service.GatewayRequestBillingFromContext(c.Request.Context())
	var normalIDs []int64
	var haIDs []int64
	if lockedCC.active {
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
	crossChat := chatCrossFamilyChain(apiKey)
	// authorizeChatCandidate selects the normal or HA gate for the candidate's phase.
	// Both phases share the platform, allowlist, Claude-Code and subscription policy.
	authorizeChatCandidate := func(original *service.APIKey, id int64, isHA bool) (*service.APIKey, *service.UserSubscription, bool) {
		if crossChat {
			// The frozen allow-set must match the phase: a normal candidate is
			// authorized against the normal chain, an HA candidate against the HA set.
			allowSet := normalIDs
			if isHA {
				allowSet = haIDs
			}
			return authorizeChatExecutionGroupCandidate(c, h.apiKeyService, h.subscriptionService, original, id, allowSet, reqModel, func(status int, code, msg string) { h.chatCompletionsErrorResponse(c, status, code, msg) }, true, isHA)
		}
		return h.authorizeSharedTextGroupPolicyWith(c, original, id, normalIDs, haIDs, isHA, body, true, false, h.chatCompletionsErrorResponse)
	}
	groupIndex := 0
	if groupChainActive {
		var admitted bool
		// Start from the plan's first candidate rather than normalIDs[0]: a chain may
		// hold only HA links, and the phase must match what the plan serves.
		startID, startIsHA, hasStart := groupPlan.first()
		if !hasStart {
			h.chatCompletionsErrorResponse(c, http.StatusServiceUnavailable, "no_available_group", "No group candidate available for this request")
			return
		}
		apiKey, subscription, admitted = authorizeChatCandidate(originalAPIKey, startID, startIsHA)
		if !admitted {
			return
		}
		c.Request = c.Request.WithContext(sharedResponsesExecutionContext(c.Request.Context(), apiKey))
	}
	// Keep an unreserved base for switching financial identities. A nil reservation
	// does NOT mask a previous reservation in the context helper.
	reservationBase := c.Request.Context()

	service.SetOpsLatencyMs(c, service.OpsAuthLatencyMsKey, time.Since(requestStart).Milliseconds())

	userReleaseFunc, err := h.concurrencyHelper.AcquireUserSlotWithWait(c, subject.UserID, subject.Concurrency, reqStream, &streamStarted)
	if err != nil {
		reqLog.Warn("gateway.cc.user_slot_acquire_failed", zap.Error(err))
		h.handleConcurrencyError(c, err, "user", streamStarted)
		return
	}
	userReleaseFunc = wrapReleaseOnDone(c.Request.Context(), userReleaseFunc)
	if userReleaseFunc != nil {
		defer userReleaseFunc()
	}

	// 2. Re-check billing
	if err := h.billingCacheService.CheckBillingEligibility(c.Request.Context(), apiKey.User, apiKey, apiKey.Group, subscription, service.QuotaPlatform(c.Request.Context(), apiKey)); err != nil {
		reqLog.Info("gateway.cc.billing_check_failed", zap.Error(err))
		status, code, message, retryAfter := billingErrorDetails(err)
		if retryAfter > 0 {
			c.Header("Retry-After", strconv.Itoa(retryAfter))
		}
		h.chatCompletionsErrorResponse(c, status, code, message)
		return
	}

	// 余额模式在途预留：防止并发请求在预检时看到同一份余额而集体透支。
	inflightRelease, err := reserveInflightBalance(c, h.billingCacheService, h.gatewayService, apiKey, subscription, tokenInflightEstimate(reqModel, body))
	if err != nil {
		reqLog.Info("gateway.cc.inflight_reservation_rejected", zap.Error(err))
		status, code, message, retryAfter := billingErrorDetails(err)
		if retryAfter > 0 {
			c.Header("Retry-After", strconv.Itoa(retryAfter))
		}
		h.chatCompletionsErrorResponse(c, status, code, message)
		return
	}
	defer func() { inflightRelease() }()

	// Parse request for session hash
	// body 已在本函数开头用 gjson.ValidBytes 校验过，之后只经过 sjson 改写
	// （applyOpenAIReasoningEffortPolicyForRequest），合法性保持，因此跳过重复校验。
	bodyRef := service.NewRequestBodyRef(body)
	parsedReq, _ := service.ParseGatewayRequestValidated(bodyRef, "chat_completions")
	if parsedReq == nil {
		parsedReq = &service.ParsedRequest{Model: reqModel, Stream: reqStream, Body: bodyRef}
	}
	parsedReq.SessionContext = &service.SessionContext{
		ClientIP:  ip.GetClientIP(c),
		UserAgent: c.GetHeader("User-Agent"),
		APIKeyID:  apiKey.ID,
	}
	sessionHash := h.gatewayService.GenerateSessionHash(parsedReq)
	groupPlatform := effectiveAPIKeyPlatform(c, apiKey)
	selectionSessionHash := sessionHash
	if groupPlatform == service.PlatformGemini && selectionSessionHash != "" {
		selectionSessionHash = "gemini:" + selectionSessionHash
	}

	// TS-02 S3b：Chat Completions 文本入口在 failover 循环前挂载单逻辑请求预算。
	// clientDeadline 本期不读，传零值；预算耗尽由 HandleSelectionExhausted /
	// HandleFailoverError 统一走 503 + no_available_group。
	maxAttemptSends, budgetWindow := h.gatewayService.RequestAttemptBudgetLimits(c.Request.Context())
	budgetCtx, attemptBudget := service.EnsureRequestAttemptBudget(c.Request.Context(), maxAttemptSends, budgetWindow, time.Time{})
	c.Request = c.Request.WithContext(budgetCtx)

	// composite 账号池请求状态（B2：generic CC 循环池化）。池激活判定与 generic
	// 调度器共用同一谓词（ctx 携带候选池且无 resolved 平台）；非池请求 poolDenials
	// 恒为空、attempt 策略与委派分支不生效，整条路径零变化。
	isPoolRequest := service.GenericCompositePoolActive(c.Request.Context())
	if isPoolRequest && h.rejectCompositePoolCyberSessionBlocked(c, apiKey, body, reqModel, cyberBlockFormatChat) {
		return
	}
	poolDenials := newCompositePoolPlatformDenials()
	// 委派 CC 链的 promptCacheKey 语义对齐 OpenAI handler CC 路径（headers →
	// prompt_cache_key 提取，仅池激活时计算，非池请求不新增解析）。
	var poolPromptCacheKey string
	if isPoolRequest {
		poolPromptCacheKey = h.openAIGatewayService.ExtractSessionID(c, body)
	}
	// 3. Account selection + failover loop
	fs := NewFailoverState(h.maxAccountSwitches, false)
	if groupPlatform == service.PlatformGemini {
		fs = NewFailoverState(h.maxAccountSwitchesGemini, false)
	}
	var lastPolicyFailure compositePoolAttemptPolicyFailure
	schedAPIKey := apiKey
	schedChannelMapping := channelMapping
	schedReqModel := reqModel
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
		if failoverClientGone(c) {
			return normalGroupTerminal
		}
		if requestAttemptBudgetExhausted(c.Request.Context(), "cc_group_advance") || service.OpenAICompactKeepaliveAdjustedWrittenSize(c) != semanticStart {
			return normalGroupUnavailable
		}
		if fs.LastFailoverErr != nil && !fs.LastFailoverErr.ShouldRetryNextAccount() {
			return normalGroupUnavailable
		}
		nextID, nextIsHA, hasNext := groupPlan.peek(fs.LastFailoverErr == nil || fs.LastFailoverErr.ShouldRetryNextAccount())
		if !hasNext {
			return normalGroupUnavailable
		}
		nextKey, nextSub, admitted := authorizeChatCandidate(originalAPIKey, nextID, nextIsHA)
		if !admitted {
			return normalGroupTerminal
		}
		// Tighten to the destination platform BEFORE using any transition permit.
		targetLimit := h.maxAccountSwitches
		if nextKey.Group.Platform == service.PlatformGemini {
			targetLimit = h.maxAccountSwitchesGemini
		}
		if targetLimit < fs.MaxSwitches {
			fs.MaxSwitches = targetLimit
		}
		if fs.SwitchCount > fs.MaxSwitches {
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
		nextMapping, mappingErr := requestBilling.MappingFor(nextID)
		if mappingErr != nil {
			writeOpenAIGatewayLockedBillingError(c, reqLog, "gateway.cc.group_mapping_rejected", reqModel, mappingErr)
			return normalGroupTerminal
		}
		if geminiImageGenerationRejected(c, nextKey, nil, reqModel, nextMapping.MappedModel) {
			h.chatCompletionsErrorResponse(c, http.StatusBadRequest, "invalid_request_error", service.ImageGenerationPermissionMessage())
			return normalGroupTerminal
		}
		// No usage worker was submitted on the failed attempts. Release the old
		// handler reference once, then reserve with the destination billing identity.
		inflightRelease()
		inflightRelease = inflightNoop
		nextCtx := sharedResponsesExecutionContext(reservationBase, nextKey)
		if crossChat && nextKey.Group.Platform == service.PlatformOpenAI {
			if h.openAIGatewayService == nil {
				h.chatCompletionsErrorResponse(c, 503, "no_available_group", "OpenAI service unavailable")
				return normalGroupTerminal
			}
			nextCtx, _ = h.openAIGatewayService.WithOpenAIRequestPricingContext(nextCtx, nextKey.GroupID)
		}
		c.Request = c.Request.WithContext(nextCtx)
		if eligibilityErr := h.billingCacheService.CheckFinancialEligibility(nextCtx, nextKey.User, nextKey, nextKey.Group, nextSub, service.QuotaPlatform(nextCtx, nextKey)); eligibilityErr != nil {
			status, code, message, _ := billingErrorDetails(eligibilityErr)
			h.chatCompletionsErrorResponse(c, status, code, message)
			return normalGroupTerminal
		}
		if rpmErr := h.billingCacheService.CheckGroupRPMEligibility(nextCtx, nextKey.User, nextKey.Group); rpmErr != nil {
			status, code, message, retryAfter := billingErrorDetails(rpmErr)
			if retryAfter > 0 {
				c.Header("Retry-After", strconv.Itoa(retryAfter))
			}
			h.chatCompletionsErrorResponse(c, status, code, message)
			return normalGroupTerminal
		}
		var reserveErr error
		estimator := inflightReservationEstimator(h.gatewayService)
		if crossChat {
			estimator = chatTargetEstimator(nextKey.Group.Platform, h.gatewayService, h.openAIGatewayService)
		}
		inflightRelease, reserveErr = reserveInflightBalance(c, h.billingCacheService, estimator, nextKey, nextSub, tokenInflightEstimate(reqModel, body))
		if reserveErr != nil {
			status, code, message, _ := billingErrorDetails(reserveErr)
			h.chatCompletionsErrorResponse(c, status, code, message)
			return normalGroupTerminal
		}
		// Commit only after every guard passed, so a rejected attempt never skips a
		// candidate.
		groupPlan.commit()
		groupIndex++
		apiKey, subscription, channelMapping = nextKey, nextSub, nextMapping
		schedAPIKey, schedChannelMapping, schedReqModel = nextKey, nextMapping, reqModel
		lockedCC.groupID, lockedCC.mapping = nextID, nextMapping
		groupPlatform = nextKey.Group.Platform
		selectionSessionHash = sessionHash
		if groupPlatform == service.PlatformGemini && sessionHash != "" {
			selectionSessionHash = "gemini:" + sessionHash
		}
		return normalGroupAdvanced
	}

	for {
		if failoverClientGone(c) {
			return
		}
		var selection *service.AccountSelectionResult
		var err error
		if crossChat && groupPlatform == service.PlatformOpenAI {
			selection, _, err = h.openAIGatewayService.SelectAccountWithSchedulerForCapability(c.Request.Context(), apiKey.GroupID, "", selectionSessionHash, openAIChannelForwardModel(channelMapping, reqModel), fs.FailedAccountIDs, service.OpenAIUpstreamTransportAny, service.OpenAIEndpointCapabilityChatCompletions, false, false, true, groupPlatform)
		} else {
			// 池请求把业务限制 deny 过的平台按 deniedPlatforms 整平台 mask 后重选
			//（候选池 immutable，mask 只叠加在当前请求 ctx 之上）；无 deny 时
			// 返回原 ctx，非池请求不经此分支，选号 ctx 与原行为一致。
			selectCtx := c.Request.Context()
			if isPoolRequest {
				if maskedCtx, ok := compositePoolSelectionRetryContext(selectCtx, poolDenials); ok {
					selectCtx = maskedCtx
				}
			}
			selection, err = h.gatewayService.SelectAccountWithLoadAwareness(selectCtx, schedAPIKey.GroupID, selectionSessionHash, schedReqModel, fs.FailedAccountIDs, "", int64(0))
		}
		if err != nil {
			if failoverClientGone(c) {
				reqLog.Info("gateway.cc.account_select_aborted_client_disconnected", zap.Error(err))
				return
			}
			if len(fs.FailedAccountIDs) == 0 {
				cls := classifyNoAccountErrorFromGin(c, h.gatewayService, apiKey, reqModel, reqModel, groupPlatform)
				cls = classifySelectionFailureError(err, cls)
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
					message = "No available accounts: " + err.Error()
				}
				h.chatCompletionsErrorResponse(c, cls.Status, cls.ErrType, message)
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
				continue
			case FailoverCanceled:
				failoverClientGone(c)
				return
			default:
				if fs.LastFailoverErr != nil {
					h.handleCCFailoverExhausted(c, fs.LastFailoverErr, streamStarted)
				} else if lastPolicyFailure.denied() {
					streamAwareWrite := func(cc *gin.Context, status int, code, message string) {
						if streamStarted {
							h.handleStreamingAwareError(cc, status, code, message, true)
							return
						}
						h.chatCompletionsErrorResponse(cc, status, code, message)
					}
					respondCompositePoolAttemptPolicyFailure(c, lastPolicyFailure, streamAwareWrite)
				} else if streamStarted {
					h.handleStreamingAwareError(c, http.StatusBadGateway, "server_error", "All available accounts exhausted", true)
				} else {
					h.chatCompletionsErrorResponse(c, http.StatusBadGateway, "server_error", "All available accounts exhausted")
				}
				return
			}
		}
		account := selection.Account
		if rejectSelectedAccountIfModerated(c, account.ID, selectionReleaseFunc(selection), h.openAISecurityAuditError) {
			return
		}
		prevQuotaPlatform := service.QuotaPlatform(c.Request.Context(), apiKey)
		var switchedGroup bool
		var nextCtx context.Context
		schedAPIKey, nextCtx, schedChannelMapping, schedReqModel, isPoolRequest, poolDenials, switchedGroup = h.syncSelectionEffectiveGroup(
			c, apiKey, schedAPIKey, c.Request.Context(), schedChannelMapping, reqModel, schedReqModel, isPoolRequest, poolDenials, selection)
		if switchedGroup && compositeOrPoolDispatchActive(isPoolRequest, schedAPIKey) && poolPromptCacheKey == "" && h.openAIGatewayService != nil {
			poolPromptCacheKey = h.openAIGatewayService.ExtractSessionID(c, body)
		}
		if switchedGroup && !isPoolRequest {
			if nextQuotaPlatform := service.QuotaPlatform(nextCtx, apiKey); nextQuotaPlatform != "" && nextQuotaPlatform != prevQuotaPlatform {
				if quotaErr := compositePoolAttemptQuotaError(h.billingCacheService, nextCtx, apiKey, subscription, nextQuotaPlatform); quotaErr != nil {
					releaseCompositePoolSelection(selection)
					h.gatewayService.ReleaseAccountSession(context.Background(), account, selectionSessionHash)
					streamAwareWrite := func(cc *gin.Context, status int, code, message string) {
						if streamStarted {
							h.handleStreamingAwareError(cc, status, code, message, true)
							return
						}
						h.chatCompletionsErrorResponse(cc, status, code, message)
					}
					respondCompositePoolAttemptPolicyFailure(c, compositePoolAttemptPolicyFailure{QuotaErr: quotaErr}, streamAwareWrite)
					return
				}
			}
		}
		setOpsSelectedAccount(c, account.ID, account.Platform)

		// composite 账号池 per-attempt 平台策略：对实际选中平台补做 user×platform
		// 配额预检与渠道映射/限制（准入 CheckBillingEligibility 时池没有 resolved
		// 平台、这两个维度被跳过；不得只后扣不预检）。检查为纯读，不写 RPM/计数，
		// 放在槽位获取前：deny 不占并发槽。CC 循环无 previous_response_id 状态，
		// 无 pinned 分支；deny 记入 poolDenials 后按 masked 候选池整平台重选，
		// 候选全部被业务限制时按原语义终止，不误报 model unsupported。
		attemptPolicy := compositePoolAttemptPolicy{AttemptCtx: c.Request.Context(), Mapping: schedChannelMapping}
		isPoolAttempt := false
		if isPoolRequest && compositePoolAttemptPolicyApplies(c, schedAPIKey) {
			attemptPolicy = evaluateCompositePoolAttemptPolicyForBillingGroup(
				c.Request.Context(), h.billingCacheService, h.openAIGatewayService, apiKey, schedAPIKey, subscription, account, reqModel, false)
			isPoolAttempt = true
			if attemptPolicy.Failure.denied() {
				releaseCompositePoolSelection(selection)
				// 选号链可能已为该账号注册会话槽（键与选号一致）：排除前释放
				//（镜像 Messages 池分支）。
				h.gatewayService.ReleaseAccountSession(context.Background(), account, selectionSessionHash)
				if attemptPolicy.Failure.deniesPlatform() {
					poolDenials.deny(account.Platform)
				}
				lastPolicyFailure = attemptPolicy.Failure
				fs.FailedAccountIDs[account.ID] = struct{}{}
				// 候选全部被业务限制：按 deny 原因明确终止（后续重选不再尝试）。
				if _, ok := compositePoolSelectionRetryContext(c.Request.Context(), poolDenials); !ok {
					streamAwareWrite := func(cc *gin.Context, status int, code, message string) {
						if streamStarted {
							h.handleStreamingAwareError(cc, status, code, message, true)
							return
						}
						h.chatCompletionsErrorResponse(cc, status, code, message)
					}
					respondCompositePoolAttemptPolicyFailure(c, attemptPolicy.Failure, streamAwareWrite)
					return
				}
				continue
			}
		}

		// 4. Acquire account concurrency slot
		accountReleaseFunc := selection.ReleaseFunc
		if !selection.Acquired {
			if selection.WaitPlan == nil {
				markOpsRoutingCapacityLimited(c)
				h.chatCompletionsErrorResponse(c, http.StatusServiceUnavailable, "api_error", "No available accounts")
				return
			}
			accountReleaseFunc, err = h.concurrencyHelper.AcquireAccountSlotWithWaitTimeout(
				c,
				account.ID,
				selection.WaitPlan.MaxConcurrency,
				selection.WaitPlan.Timeout,
				reqStream,
				&streamStarted,
			)
			if err != nil {
				reqLog.Warn("gateway.cc.account_slot_acquire_failed", zap.Int64("account_id", account.ID), zap.Error(err))
				h.handleConcurrencyError(c, err, "account", streamStarted)
				return
			}
		}
		// 终检与准入后绑定使用选号结果携带的门（见 responses 同名注释）。
		admissionCtx := service.ContextWithSelectionProfitGate(c.Request.Context(), selection)
		var latest *service.Account
		var vetoed bool
		var reason string
		if crossChat && account.Platform == service.PlatformOpenAI {
			latest, vetoed, reason = h.openAIGatewayService.ProfitControlVetoLatest(admissionCtx, account)
		} else {
			latest, vetoed, reason = h.gatewayService.GatewayProfitControlVetoLatest(admissionCtx, account)
		}
		if vetoed {
			if accountReleaseFunc != nil {
				accountReleaseFunc()
			}
			reqLog.Debug("gateway.cc.account_slot_profit_vetoed", zap.Int64("account_id", account.ID), zap.String("reason", reason))
			if fs.RecordProfitVeto(account.ID) == FailoverExhausted {
				reqLog.Warn("gateway.cc.profit_veto_attempts_exhausted", zap.Int("profit_veto_count", fs.ProfitVetoCount()))
				h.chatCompletionsErrorResponse(c, http.StatusServiceUnavailable, "api_error", profitVetoExhaustedMessage)
				return
			}
			continue
		}
		account = latest
		selection.Account = latest
		// Exactly one binder must run per admitted account. The bridge path
		// (crossChat on an OpenAI account) goes through the OpenAI service because
		// that is the service that selected the account; every other combination —
		// including a plain OpenAI group where crossChat is false — keeps the
		// original shared-gateway bind. Excluding the whole OpenAI platform here
		// left that last quadrant with no sticky binding at all, so a session lost
		// its affinity after the first admitted request.
		bindViaOpenAIService := chatStickyBinderViaOpenAIService(crossChat, account)
		if selection.ProfitGateActive() && !bindViaOpenAIService {
			if err := h.gatewayService.BindStickySessionAfterProfitAdmission(admissionCtx, apiKey.GroupID, selectionSessionHash, account.ID); err != nil {
				reqLog.Warn("gateway.cc.bind_sticky_session_after_profit_admission_failed", zap.Int64("account_id", account.ID), zap.Error(err))
			}
		}
		if bindViaOpenAIService && selection.ProfitGateActive() {
			if e := h.openAIGatewayService.BindStickySessionAfterProfitAdmission(admissionCtx, apiKey.GroupID, selectionSessionHash, account.ID); e != nil {
				reqLog.Warn("chat_bridge.sticky_bind_failed", zap.Error(e))
			}
		}
		accountReleaseFunc = wrapReleaseOnDone(c.Request.Context(), accountReleaseFunc)

		if groupPlatform == service.PlatformGemini && account.Platform != service.PlatformGemini {
			if accountReleaseFunc != nil {
				accountReleaseFunc()
			}
			fs.FailedAccountIDs[account.ID] = struct{}{}
			continue
		}

		// C-1 锁价绑定：账号终检与平台一致性过滤之后、Forward 之前，把实际执行账号
		// 写入冻结 bundle。绑定失败（账号不在冻结映射表内/冻结价缺失）即 503，不转发、
		// 不扣费；failover 换号后重新绑定，价格仍取自同一份请求级 bundle。
		if bound, bindErr := bindSharedGatewayLockedBillingAccount(c, lockedCC, derefGroupID(apiKey.GroupID), account.ID, reqModel, reqLog); !bound {
			if accountReleaseFunc != nil {
				accountReleaseFunc()
			}
			status, code, message, _ := billingErrorDetails(bindErr)
			h.chatCompletionsErrorResponse(c, status, code, message)
			return
		}

		pendingSwitchPermit = false
		usedBeforeForward := attemptBudget.Used()
		// 5. Forward request
		writerSizeBeforeForward := c.Writer.Size()
		// 渠道模型映射只作用于本次账号尝试：池请求按选中平台的渠道映射（attempt
		// 策略产出，platform-scoped）派生，非池保持请求级映射语义不变。
		attemptChannelMapping := schedChannelMapping
		if isPoolAttempt {
			attemptChannelMapping = attemptPolicy.Mapping
		}
		billingChannelMapping := resolveBillingChannelMappingForAttempt(apiKey, schedAPIKey, channelMapping, attemptChannelMapping)
		forwardBody := body
		if attemptChannelMapping.Mapped {
			forwardBody = h.gatewayService.ReplaceModelInBody(body, attemptChannelMapping.MappedModel)
		}
		// 账号池按选中账号应用分组推理强度策略（与单目标同语义，覆盖 openai / anthropic 账号）。
		if isPoolRequest {
			cappedBody, changed, policyErr := applyCompositePoolReasoningEffortPolicyForSelectedAccount(c, schedAPIKey, account, forwardBody)
			if policyErr != nil {
				if accountReleaseFunc != nil {
					accountReleaseFunc()
				}
				h.gatewayService.ReleaseAccountSession(context.Background(), account, selectionSessionHash)
				streamAwareWrite := func(cc *gin.Context, status int, code, message string) {
					if streamStarted {
						h.handleStreamingAwareError(cc, status, code, message, true)
						return
					}
					h.chatCompletionsErrorResponse(cc, status, code, message)
				}
				respondOpenAIReasoningEffortPolicyError(c, policyErr, streamAwareWrite)
				return
			}
			if changed {
				forwardBody = cappedBody
			}
		}
		if crossChat {
			decision := chatBridgeAssess(c.Request.Context(), derefGroupID(apiKey.GroupID), account, forwardBody, "", h.openAIGatewayService)
			if decision.Class != chatBridgeCompatible {
				if accountReleaseFunc != nil {
					accountReleaseFunc()
				}
				if decision.Class == chatBridgeIllegal {
					h.chatCompletionsErrorResponse(c, 400, "invalid_request_error", decision.Reason)
					return
				}
				if fs.SwitchCount >= fs.MaxSwitches {
					h.chatCompletionsErrorResponse(c, 503, "no_available_group", "No compatible Chat target")
					return
				}
				fs.FailedAccountIDs[account.ID] = struct{}{}
				fs.SwitchCount++
				fs.LastFailoverErr = &service.UpstreamFailoverError{StatusCode: 503}
				pendingSwitchPermit = true
				continue
			}
		}
		var openAIResult *service.OpenAIForwardResult
		var result *service.ForwardResult
		// 池委派 OpenAI 网关链时的原始结果：按 OpenAI 口径入账（见 submitDelegatedOpenAIUsage）。
		var delegatedResult *service.OpenAIForwardResult
		delegated := false
		setActualUpstreamEndpoint(c, "")
		// 池请求的 attempt 局部 ctx 携带选中平台（不写回 c.Request）：forward 内的
		// 渠道定价作用域与计费 QuotaPlatform 跟随实际平台，对齐 Messages 池 attempt 语义。
		attemptCtx := c.Request.Context()
		if isPoolRequest {
			attemptCtx = compositePoolAttemptContext(attemptCtx, account)
		}
		if crossChat && account.Platform == service.PlatformOpenAI {
			openAIResult, err = h.openAIGatewayService.ForwardAsChatCompletions(attemptCtx, c, account, forwardBody, h.openAIGatewayService.ExtractSessionID(c, body), "")
		} else if account.Platform == service.PlatformGemini {
			if h.geminiCompatService == nil {
				h.chatCompletionsErrorResponse(c, http.StatusBadGateway, "upstream_error", "Gemini compatibility service is not configured")
				if accountReleaseFunc != nil {
					accountReleaseFunc()
				}
				return
			}
			result, err = h.geminiCompatService.ForwardAsChatCompletions(attemptCtx, c, account, forwardBody)
		} else if shouldUseAntigravityCompat(account) {
			if h.antigravityGatewayService == nil {
				h.chatCompletionsErrorResponse(c, http.StatusBadGateway, "upstream_error", "Antigravity compatibility service is not configured")
				if accountReleaseFunc != nil {
					accountReleaseFunc()
				}
				return
			}
			setActualUpstreamEndpoint(c, EndpointAntigravityGenerateContent)
			result, err = h.antigravityGatewayService.ForwardAsChatCompletions(attemptCtx, c, account, forwardBody, parsedReq)
		} else if compositeOrPoolDispatchActive(isPoolRequest, schedAPIKey) && compositePoolAccountDelegatesChatCompletionsToOpenAI(account) {
			// OpenAI 兼容族账号在池激活时委派 OpenAI 网关 CC 链：入站同族优先
			//（零转换，adaptive 账号由该链直转供应商原生 CC 端点），响应写回与
			// failover 错误信封都由该链完成，错误信封已是 OpenAI CC 风格，不再二次
			// 包装。defaultMappedModel 传 ""，与 OpenAI handler CC 路径一致。
			delegatedResult, err = h.openAIGatewayService.ForwardAsChatCompletions(
				attemptCtx, c, account, forwardBody, poolPromptCacheKey, "")
			delegated = true
			result = adaptOpenAIForwardResultToForwardResult(delegatedResult)
		} else {
			result, err = h.gatewayService.ForwardAsChatCompletions(attemptCtx, c, account, forwardBody, parsedReq)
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
		if delegated {
			h.recordDelegatedCyberPolicyIfMarked(c, apiKey, account, subscription, reqModel, err != nil, body, clientRequestedUsageFields(c, billingChannelMapping, reqModel, ""))
		}

		// 池委派 OpenAI 网关链的结果按 OpenAI 口径入账（见 submitDelegatedOpenAIUsage）。
		submitDelegatedUsage := func() {
			quotaPlatform := service.QuotaPlatform(c.Request.Context(), apiKey)
			if isPoolAttempt {
				quotaPlatform = service.QuotaPlatform(attemptPolicy.AttemptCtx, apiKey)
			}
			h.submitDelegatedOpenAIUsage(c, delegatedOpenAIUsage{
				Result:             delegatedResult,
				APIKey:             apiKey,
				Account:            account,
				Subscription:       subscription,
				QuotaPlatform:      quotaPlatform,
				PricingAt:          pricingAt,
				RequestPayloadHash: service.HashUsageRequestPayload(body),
				ChannelUsageFields: clientRequestedUsageFields(c, billingChannelMapping, reqModel, delegatedResult.UpstreamModel),
				LogComponent:       "handler.gateway.chat_completions",
			})
		}

		// 提交 usage 记录。成功路径与"流中断但 Forward 已观测到 usage 的部分结果"
		// 错误路径共用；failover 错误恒定 result=nil，不会重复计费。
		submitForwardUsage := func(result *service.ForwardResult) {
			stampForwardRequestedReasoningEffort(result, service.RequestedReasoningEffortFromContext(c.Request.Context()))
			input := chatSharedUsageSnapshot(c, result, apiKey, subscription, account, reqModel, body, billingChannelMapping, pricingAt, attemptBudget.Used(), sentDifferentAccount, h.apiKeyService)
			if !lockedCC.active || (input.RoutingUsage != nil && (input.RoutingUsage.RequestedGroupID <= 0 || input.RoutingUsage.ServedGroupID <= 0)) {
				input.RoutingUsage = nil
			}
			if isPoolAttempt {
				input.QuotaPlatform = service.QuotaPlatform(attemptPolicy.AttemptCtx, apiKey)
			}
			h.submitUsageRecordTask(c.Request.Context(), func(ctx context.Context) {
				if err := h.gatewayService.RecordUsage(ctx, input); err != nil {
					reqLog.Error("gateway.cc.record_usage_failed",
						zap.Int64("account_id", account.ID),
						zap.Error(err),
					)
				}
			})
		}

		if openAIResult != nil {
			if err == nil {
				h.openAIGatewayService.ReportOpenAIAccountScheduleResult(account, openAIAccountScheduleModel(c, account, reqModel, false, openAIResult), true, openAIResult.FirstTokenMs)
			}
			stampOpenAIRequestedReasoningEffort(openAIResult, c)
			input := chatOpenAIUsageSnapshot(c, openAIResult, apiKey, subscription, account, reqModel, billingChannelMapping, pricingAt, attemptBudget.Used(), sentDifferentAccount, h.apiKeyService)
			h.submitUsageRecordTask(c.Request.Context(), func(ctx context.Context) {
				if e := h.openAIGatewayService.RecordUsage(ctx, input); e != nil {
					reqLog.Error("chat_bridge.record_usage_failed", zap.Error(e))
				}
			})
			if err != nil && !gatewayForwardErrorAlreadyCommunicated(c, writerSizeBeforeForward, err) {
				h.ensureForwardErrorResponse(c, streamStarted)
			}
			return
		}
		if err != nil {
			var failoverErr *service.UpstreamFailoverError
			if errors.As(err, &failoverErr) {
				if service.OpenAICompactKeepaliveAdjustedWrittenSize(c) != semanticStart {
					h.handleCCFailoverExhausted(c, failoverErr, true)
					return
				}
				previousSwitchCount := fs.SwitchCount
				action := fs.HandleFailoverError(c.Request.Context(), h.gatewayService, account.ID, account.Platform, account.GetPoolModeRetryCount(), failoverErr)
				pendingSwitchPermit = action == FailoverContinue && fs.SwitchCount > previousSwitchCount
				switch action {
				case FailoverContinue:
					continue
				case FailoverExhausted:
					h.handleCCFailoverExhausted(c, fs.LastFailoverErr, streamStarted)
					return
				case FailoverCanceled:
					failoverClientGone(c)
					return
				}
			}
			upstreamErrorAlreadyCommunicated := compositePoolDelegatedForwardErrorAlreadyCommunicated(c, delegated, writerSizeBeforeForward, err)
			wroteFallback := false
			if !upstreamErrorAlreadyCommunicated {
				wroteFallback = h.ensureForwardErrorResponse(c, streamStarted)
			}
			reqLog.Error("gateway.cc.forward_failed",
				zap.Int64("account_id", account.ID),
				zap.Bool("fallback_error_response_written", wroteFallback),
				zap.Bool("upstream_error_response_already_written", upstreamErrorAlreadyCommunicated),
				zap.Error(err),
			)
			h.gatewayService.ReleaseStickySessionAfterCommittedNoContent(context.WithoutCancel(c.Request.Context()), apiKey.GroupID, selectionSessionHash, account.ID, err)
			// 委派链流中断与 OpenAI handler 同语义：上游已计量的部分 usage 照常入账（#5148）；
			// failover 错误恒定 result=nil，不会重复计费。
			if delegatedResult != nil {
				submitDelegatedUsage()
			} else if result != nil {
				submitForwardUsage(result)
			}
			return
		}

		// 6. Record usage
		if delegatedResult != nil {
			submitDelegatedUsage()
		} else if result != nil {
			submitForwardUsage(result)
		}
		return
	}
}

// chatCompletionsErrorResponse writes an error in OpenAI Chat Completions format.
func (h *GatewayHandler) chatCompletionsErrorResponse(c *gin.Context, status int, errType, message string) {
	h.chatCompletionsErrorResponseWithCode(c, status, errType, "", message)
}

// chatCompletionsErrorResponseWithCode is chatCompletionsErrorResponse plus an
// optional protocol-level error code (C-7 / TS-02 budget exits use no_available_group).
func (h *GatewayHandler) chatCompletionsErrorResponseWithCode(c *gin.Context, status int, errType, code, message string) {
	errorObject := gin.H{"type": errType, "message": message}
	if code != "" {
		errorObject["code"] = code
	}
	c.JSON(status, gin.H{
		"error": errorObject,
	})
}

// handleCCFailoverExhausted writes a failover-exhausted error in CC format.
func (h *GatewayHandler) handleCCFailoverExhausted(c *gin.Context, lastErr *service.UpstreamFailoverError, streamStarted bool) {
	if streamStarted {
		return
	}
	if lastErr != nil {
		applyRateLimitRetryAfter(c, lastErr, h.cfg)
	}
	if lastErr != nil && lastErr.Reason == service.RequestAttemptBudgetReason {
		h.chatCompletionsErrorResponseWithCode(c, http.StatusServiceUnavailable, "api_error", requestAttemptBudgetExhaustedCode, strings.TrimSpace(lastErr.ClientMessage))
		return
	}
	if lastErr != nil && lastErr.IsCredentialFailure() {
		status, message := credentialFailoverClientResponse(lastErr)
		h.chatCompletionsErrorResponse(c, status, "server_error", message)
		return
	}
	if lastErr != nil && lastErr.IsOpenAICapacityShed() && strings.TrimSpace(lastErr.ClientMessage) != "" {
		status := lastErr.ClientStatusCode
		if status <= 0 {
			status = http.StatusServiceUnavailable
		}
		h.chatCompletionsErrorResponse(c, status, "server_error", lastErr.ClientMessage)
		return
	}
	statusCode := http.StatusBadGateway
	if lastErr != nil && lastErr.StatusCode > 0 {
		statusCode = lastErr.StatusCode
	}
	if lastErr != nil && service.IsOpenAISilentRefusalErrorBody(lastErr.ResponseBody) {
		service.SetOpsUpstreamError(c, statusCode, service.OpenAISilentRefusalClientMessage(), "")
		h.chatCompletionsErrorResponse(c, http.StatusBadGateway, "upstream_error", service.OpenAISilentRefusalClientMessage())
		return
	}
	h.chatCompletionsErrorResponse(c, statusCode, "server_error", "All available accounts exhausted")
}
