package service

import (
	"maps"
	"time"
)

// ModelDefaultPricing is a one-time snapshot of current base token rates.
// Nullable cache fields distinguish unknown native CNY rates from explicit zero.
type ModelDefaultPricing struct {
	NativeCNY                  bool               `json:"native_cny,omitempty"`
	NativeSourceKind           string             `json:"native_source_kind,omitempty"`
	Found                      bool               `json:"found"`
	SnapshotReady              bool               `json:"snapshot_ready"`
	Currency                   string             `json:"currency"`
	PricingSource              string             `json:"pricing_source"`
	InputPrice                 float64            `json:"input_price"`
	OutputPrice                float64            `json:"output_price"`
	CacheWritePrice            *float64           `json:"cache_write_price"`
	CacheWriteAsInput          bool               `json:"cache_write_as_input,omitempty"`
	CacheWrite1hPrice          *float64           `json:"cache_write_1h_price"`
	CacheWrite12hPrice         *float64           `json:"cache_write_12h_price"`
	CacheReadPrice             *float64           `json:"cache_read_price"`
	ImageInputPrice            float64            `json:"image_input_price"`
	ImageOutputPrice           float64            `json:"image_output_price"`
	ReasoningEffortMultipliers map[string]float64 `json:"reasoning_effort_multipliers"`
}

// ModelDefaultPricingAt returns the channel editor's default price at the selected instant.
func (s *BillingService) ModelDefaultPricingAt(model string, at time.Time) ModelDefaultPricing {
	p, err := s.getModelPricingAt(model, at)
	if err != nil {
		return ModelDefaultPricing{}
	}
	if p.policyModel != "" {
		model = p.policyModel
	}
	if p.Currency == "USD" && isDeepSeekFlashModel(model) {
		if p.PricingSource != "catalog" {
			return ModelDefaultPricing{}
		}
		// Only official mode stops applying the peak multiplier after a manual
		// price is saved. Other modes need the base rate to avoid charging twice.
		if s.pricingService.deepSeekPeakPolicy().Mode == "official" {
			quote := ResolvedPricing{deepseekCalendar: s.pricingService.deepseekCalendarAt(at)}
			p = quote.applyDeepSeekPeriod(p, at)
		}
	}
	quote := p.DefaultPricingSnapshot()
	if quote.NativeCNY {
		switch {
		case p.NativeCard.Retained:
			quote.NativeSourceKind = "retained"
		case p.NativeCard.Source == verifiedCNYSource:
			quote.NativeSourceKind = "verified"
		case p.NativeCard.Source == nativeCNYSupplementDefaultURL || (s.pricingService.cfg != nil && p.NativeCard.Source != "" && p.NativeCard.Source == s.pricingService.cfg.Pricing.NativeCNYSupplementURL):
			quote.NativeSourceKind = "supplement"
		default:
			quote.NativeSourceKind = "primary"
		}
	}
	return quote
}

func (p *ModelPricing) DefaultPricingSnapshot() ModelDefaultPricing {
	if p == nil {
		return ModelDefaultPricing{}
	}
	result := ModelDefaultPricing{
		Found: true, SnapshotReady: true, Currency: p.Currency, PricingSource: p.PricingSource,
		InputPrice: p.InputPricePerToken, OutputPrice: p.OutputPricePerToken,
		CacheWritePrice: &p.CacheCreationPricePerToken, CacheReadPrice: &p.CacheReadPricePerToken,
		CacheWrite12hPrice: p.CacheCreation12hPricePerToken,
		ImageInputPrice:    p.ImageInputPricePerToken, ImageOutputPrice: p.ImageOutputPricePerToken,
		ReasoningEffortMultipliers: maps.Clone(p.ReasoningEffortMultipliers),
	}
	if result.Currency == "" {
		result.Currency = "USD"
	}
	// Catalog entries for per-image/per-second billing can exist without any
	// token rates. Do not turn them into a free token card during auto pricing.
	if p.NativeCard == nil && !p.manualTokenPricing && p.InputPricePerToken == 0 && p.OutputPricePerToken == 0 &&
		p.ImageInputPricePerToken == 0 && p.ImageOutputPricePerToken == 0 {
		result.SnapshotReady = false
	}
	if p.SupportsCacheBreakdown {
		if p.CacheCreation5mPrice > 0 {
			result.CacheWritePrice = &p.CacheCreation5mPrice
		}
		result.CacheWrite1hPrice = &p.CacheCreation1hPrice
	}
	if p.NativeCard != nil && !p.manualTokenPricing {
		base := *p.NativeCard
		at := p.NativePricingAt
		if at.IsZero() {
			at = time.Now()
		}
		rates := base.ratesAt(0, at)
		result.CacheReadPrice, result.CacheWritePrice = nativePerToken(rates.CacheRead), nativePerToken(rates.CacheWrite)
		result.CacheWrite1hPrice = nativePerToken(rates.CacheWrite1h)
		result.CacheWriteAsInput = rates.cacheWriteAsInput
		if !validNativeRates(rates, true) {
			result.SnapshotReady = false
			return result
		}
		// 当前时段的原币价只能预览，即使不支持缓存写入也要标记。
		result.NativeCNY = p.tokenPricingError == nil
		result.InputPrice, result.OutputPrice = *rates.Input/1e6, *rates.Output/1e6
		if rates.CacheRead == nil {
			result.CacheReadPrice = nil
		}
		if rates.CacheWrite == nil {
			result.CacheWritePrice = nil
		}
		result.SnapshotReady = result.CacheReadPrice != nil && result.CacheWritePrice != nil
	}
	// Missing source fields deserialize to zero; never persist them as a manual free rate.
	if p.tokenPricingError != nil || (p.TokenPricePresence.Known && tokenPriceCompletenessError(p) != nil) {
		result.SnapshotReady = false
	}
	return result
}
