package service

import (
	"strings"
	"time"
)

// Published mainland rates per million tokens, checked 2026-12-22. These
// supplement the remote catalog when it has no complete original CNY card. Do not
// merge dimensions across price lists or use a neighbouring model's rates.
// https://platform.minimax.cn/docs/pricing/overview.md
// https://www.sensenova.cn/flash-6-9
// https://platform.kimi.com/docs/pricing/chat (default 5m and 1h writes)
// https://www.qianwenai.com/models/qwen4-max?region=cn-beijing
var verifiedNativeRates = []NativeCNYCard{
	{Provider: "alibaba-cn", ModelID: "qwen4-max", NativeRates: NativeRates{Input: float64Ptr(10), Output: float64Ptr(30), CacheRead: float64Ptr(0.50), CacheWrite: float64Ptr(12.5), CacheWrite1h: float64Ptr(20)}},
	{Provider: "minimax-cn", ModelID: "MiniMax-M4", NativeRates: NativeRates{Input: float64Ptr(5), Output: float64Ptr(20), CacheRead: float64Ptr(0.30)}},
	{Provider: "minimax-cn", ModelID: "MiniMax-M4-Highspeed", NativeRates: NativeRates{Input: float64Ptr(10), Output: float64Ptr(40), CacheRead: float64Ptr(0.60)}},
	{Provider: "minimax-cn", ModelID: "MiniMax-M3.1-Flash", NativeRates: NativeRates{Input: float64Ptr(1), Output: float64Ptr(4), CacheRead: float64Ptr(0.10)}},
	{Provider: "sensenova", ModelID: "sensenova-6.9-flash", NativeRates: NativeRates{Input: float64Ptr(1), Output: float64Ptr(4), CacheRead: float64Ptr(0.10)}},
	{Provider: "moonshotai-cn", ModelID: "kimi-k3.1-pro", NativeRates: NativeRates{Input: float64Ptr(13), Output: float64Ptr(68), CacheRead: float64Ptr(1.30), CacheWrite: float64Ptr(13), CacheWrite1h: float64Ptr(26)}},
	{Provider: "moonshotai-cn", ModelID: "kimi-k3.1-pro-highspeed", NativeRates: NativeRates{Input: float64Ptr(26), Output: float64Ptr(136), CacheRead: float64Ptr(1.30), CacheWrite: float64Ptr(26), CacheWrite1h: float64Ptr(52)}},
}

const verifiedCNYSource = "verified-cny:2026-12-22"

// https://platform.minimax.cn/docs/api-reference/text-prompt-caching.md
// Only apply this rule to the exact SKUs whose cache policy was verified.
func miniMaxWriteIsInput(model string) bool {
	name := lastSegment(strings.TrimSpace(model))
	for i := range verifiedNativeRates {
		v := &verifiedNativeRates[i]
		if v.Provider == "minimax-cn" && strings.EqualFold(v.ModelID, name) {
			return true
		}
	}
	return false
}

// Listing and diagnostics must include verified SKUs exactly once, and must
// respect explicit retirement even if a static or USD reference still exists.
// Caller holds s.mu for reading. The returned map owns only its keys.
func (s *PricingService) listedNativeCardsLocked() map[string]*NativeCNYCard {
	out := make(map[string]*NativeCNYCard, len(s.nativeCNYCards)+len(verifiedNativeRates))
	for key, card := range s.nativeCNYCards {
		if card != nil && !card.Retired {
			out[key] = card
		}
	}
	for i := range verifiedNativeRates {
		card := &verifiedNativeRates[i]
		key := nativeModelKey(card.ModelID)
		if s.nativeCNYCards[key] == nil {
			out[key] = card
		}
	}
	return out
}

func verifiedNativeCNYCard(name string) *NativeCNYCard {
	id := lastSegment(strings.TrimSpace(name))
	for i := range verifiedNativeRates {
		if strings.EqualFold(verifiedNativeRates[i].ModelID, id) {
			card := cloneRequestNativeCard(&verifiedNativeRates[i])
			card.Source = verifiedCNYSource
			card.FetchedAt = time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
			return card
		}
	}
	return nil
}
