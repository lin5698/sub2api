package service

import (
	"context"
	"fmt"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
)

type pricingAccountSnapshot func(context.Context, *APIKey, string) (map[int64]requestAccountMapping, error)

// ClaudeCodeOnly 降级只改变调度组。冻结表仍挂在主组，价格和渠道归属由主组决定。
func (s *GatewayService) withClaudeFallbackSnapshot(inboundProtocol string, snapshot pricingAccountSnapshot) pricingAccountSnapshot {
	return func(ctx context.Context, key *APIKey, model string) (map[int64]requestAccountMapping, error) {
		if key.Group == nil || !key.Group.ClaudeCodeOnly || key.Group.FallbackGroupID == nil || IsClaudeCodeClient(ctx) {
			return snapshot(ctx, key, model)
		}
		group, id, err := s.checkClaudeCodeRestriction(s.withGroupContext(ctx, key.Group), key.GroupID)
		if err != nil {
			return nil, fmt.Errorf("%w: resolve Claude Code fallback: %w", ErrModelPricingUnavailable, err)
		}
		if group == nil || id == nil || *id == key.Group.ID { // 强制平台沿用原组。
			return snapshot(ctx, key, model)
		}
		original, channels := requestSnapshotSource(ctx, model)
		ctx = s.withGroupContext(WithoutCompositeRouteContext(ctx), group)
		ctx, _, _, err = s.resolvePlatform(ctx, id, group, original)
		if err != nil {
			return nil, fmt.Errorf("%w: resolve fallback platform: %w", ErrModelPricingUnavailable, err)
		}
		// 池内各平台独立解析渠道。单目标按显式路由、降级组渠道、账号映射的顺序处理。
		target := original
		if !GenericCompositePoolActive(ctx) {
			if upstream, ok := ResolvedUpstreamModelFromContext(ctx); ok && upstream != "" {
				target = upstream
			}
			if channels != nil {
				if mapping := channels.ResolveChannelMapping(ctx, *id, target); mapping.Mapped {
					target = mapping.MappedModel
				}
			}
		}
		if group.Platform == PlatformComposite && inboundProtocol == APIProtocolAnthropic {
			// 与 Messages 选号策略一致：池内禁用的平台不参与锁价，避免其缺价阻断其他平台。
			if GenericCompositePoolActive(ctx) && !group.AllowMessagesDispatch {
				ctx = WithCompositePoolDeniedPlatforms(ctx, []string{PlatformOpenAI})
			}
			ctx = context.WithValue(ctx, delegatedMessagesKey{}, delegatedMessages{
				dispatchModel: ResolveMessagesDispatchMappedModel(ctx, group, original),
				openAIAllowed: group.AllowMessagesDispatch,
			})
		}
		return snapshot(ctx, &APIKey{GroupID: id, Group: group, User: key.User}, target)
	}
}

// delegatedMessages 是降级到 composite 分组后，/v1/messages 委派 OpenAI 网关转发时的模型
// 解析输入。只写入冻结快照的局部 ctx，不进入转发。
type delegatedMessages struct {
	dispatchModel string
	openAIAllowed bool
}

type delegatedMessagesKey struct{}

// resolveDelegatedMessagesUpstreamModel 与 ForwardAsAnthropic 的出站模型同源；该账号不会经
// 这条链转发时返回 false。禁用 OpenAI 调度的单平台分组保持原有冻结与权限检查语义。
func (s *GatewayService) resolveDelegatedMessagesUpstreamModel(ctx context.Context, account *Account, model string) (string, bool) {
	route, ok := ctx.Value(delegatedMessagesKey{}).(delegatedMessages)
	if !ok || !account.DelegatesMessagesToOpenAIGateway() || (account.IsOpenAI() && !route.openAIAllowed) {
		return "", false
	}
	normalized := apicompat.AnthropicRequest{Model: model}
	applyOpenAICompatModelNormalization(&normalized)
	_, native := resolveOpenAIConvertedModels(account, model, route.dispatchModel)
	_, converted := resolveOpenAIConvertedModels(account, normalized.Model, route.dispatchModel)
	if native == converted {
		return converted, true
	}
	// 原生 Anthropic 端点直通，不去推理强度后缀。协议判断与转发一致，可能要查上游模型目录
	// （进程内共享缓存），因此只在两种结果不同时才判断。
	forwarder := &OpenAIGatewayService{cfg: s.cfg, httpUpstream: s.httpUpstream}
	if forwarder.resolveUpstreamProtocolFor(ctx, account, APIProtocolAnthropic, native) == APIProtocolAnthropic {
		return native, true
	}
	return converted, true
}
