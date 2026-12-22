package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

const nativeCNYDefaultURL = "https://basellm.github.io/llm-metadata/api/all.json"
const nativeCNYSupplementDefaultURL = "https://raw.githubusercontent.com/szp2005/llm-prices-cn/main/prices.json"

// NativeRates are always original CNY per million tokens, never converted USD.
type NativeRates struct {
	cacheWriteAsInput bool     // Only set on resolved rates, not an independently published fee.
	Input             *float64 `json:"input"`
	Output            *float64 `json:"output"`
	CacheRead         *float64 `json:"cache_read"`
	CacheWrite        *float64 `json:"cache_write"`
	CacheWrite1h      *float64 `json:"cache_write_1h,omitempty"`
	Reasoning         *float64 `json:"reasoning,omitempty"`
}
type NativeTier struct {
	NativeRates
	Tier struct {
		Size int    `json:"size"`
		Type string `json:"type"`
	} `json:"tier"`
}
type NativeWindow struct {
	NativeRates
	Weekdays   []int        `json:"weekdays"`
	HourRanges []string     `json:"hours"`
	Tiers      []NativeTier `json:"tiers,omitempty"`
}
type NativeSchedule struct {
	Timezone string         `json:"timezone"`
	Windows  []NativeWindow `json:"windows"`
}
type NativeCNYCard struct {
	ModelID         string `json:"model_id,omitempty"`
	Retired         bool   `json:"retired,omitempty"`
	Retained        bool   `json:"retained,omitempty"`
	holidayCalendar *deepseekHolidayCalendar
	NativeRates
	Tiers        []NativeTier    `json:"tiers,omitempty"`
	Schedule     *NativeSchedule `json:"schedule,omitempty"`
	Provider     string          `json:"provider"`
	Source       string          `json:"source"`
	FetchedAt    time.Time       `json:"fetched_at"`
	deepSeek     bool
	peakDisabled bool // Disabled and a missing holiday table must not have the same meaning.
}

// 4.1 Flash uses the stable deepseek-flash SKU (DeepSeek updates, 2026-12-14).
// Pricing only: never strip version, capability or date from the routed model.
var deepSeekFlash41 = regexp.MustCompile("^deepseek-v?4[.-]1-flash(?:-([0-9]{4}|[0-9]{8}))?$")

func deepSeekPriceKeys(model string) []string {
	name := strings.ToLower(strings.TrimSpace(model))
	m := deepSeekFlash41.FindStringSubmatch(lastSegment(name))
	if m == nil {
		return nil
	}
	bases := []string{"deepseek-v4.1-flash", "deepseek-4.1-flash", "deepseek-v4-1-flash", "deepseek-4-1-flash"}
	var keys []string
	if m[1] != "" {
		layout := "0102"
		if len(m[1]) == 8 {
			layout = "20060102"
		}
		if _, err := time.Parse(layout, m[1]); err != nil {
			return nil
		}
		for _, base := range bases {
			keys = append(keys, base+"-"+m[1])
		}
	}
	return append(append(keys, bases...), "deepseek-flash")
}

func nativeModelKey(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return -1
	}, name)
}

func isNativeCNModel(name string) bool {
	name = strings.ToLower(strings.TrimSpace(name))
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	// These generic words need explicit model families, not arbitrary prefixes.
	for _, family := range []string{"spark-lite", "spark-pro", "spark-max", "spark-ultra", "spark-x1", "spark-x2"} {
		if name == family || strings.HasPrefix(name, family+"-") {
			return true
		}
	}
	step := strings.TrimPrefix(name, "step")
	step = strings.TrimPrefix(step, "-")
	if strings.HasPrefix(name, "step") && len(step) > 0 && step[0] >= '0' && step[0] <= '9' {
		return true
	}
	for _, prefix := range []string{"deepseek", "qwen", "qwq", "qvq", "glm", "kimi", "moonshot", "minimax", "doubao", "ernie", "hunyuan", "mimo", "baichuan", "longcat", "bailing", "sensenova"} {
		if name == prefix || strings.HasPrefix(name, prefix+"-") || strings.HasPrefix(name, prefix+"_") ||
			(strings.HasPrefix(name, prefix) && len(name) > len(prefix) && name[len(prefix)] >= '0' && name[len(prefix)] <= '9') {
			return true
		}
	}
	return false
}

func (s *PricingService) nativeCardForModel(model string) (*NativeCNYCard, bool) {
	name := s.canonicalPricingModel(model)
	s.mu.RLock()
	card := s.nativeCNYCards[nativeModelKey(name)]
	if card == nil {
		for _, key := range deepSeekPriceKeys(name) {
			if card = s.nativeCNYCards[nativeModelKey(key)]; card != nil {
				break
			}
		}
	}
	if card == nil && isDeepSeekFlashModel(name) {
		card = s.nativeCNYCards["deepseekflash"]
	}
	s.mu.RUnlock()
	if card != nil && card.Retired {
		return nil, true
	}
	if verified := verifiedNativeCNYCard(name); verified != nil && (card == nil || nativeCacheRatesMissing(verified, card)) {
		// Keep the entire published quote when a feed cannot represent a known TTL.
		card = verified
	}
	return card, card != nil || isNativeCNModel(name)
}

func (s *PricingService) RequiresNativeCNY(model string) bool {
	if s == nil || !s.GetControls().NativeCNYEnabled {
		return false
	}
	_, required := s.nativeCardForModel(model)
	return required
}

func validNativeRates(r NativeRates, complete bool) bool {
	if complete && (r.Input == nil || r.Output == nil) {
		return false
	}
	if complete && r.CacheWrite1h != nil && r.CacheWrite == nil {
		return false
	}
	for _, p := range []*float64{r.Input, r.Output, r.CacheRead, r.CacheWrite, r.CacheWrite1h, r.Reasoning} {
		if p != nil && (math.IsNaN(*p) || math.IsInf(*p, 0) || *p < 0) {
			return false
		}
	}
	// The gateway counts reasoning tokens in output; distinct rates require a
	// complete manual card rather than silently charging the cheaper rate.
	if r.Reasoning != nil && r.Output != nil && *r.Reasoning != *r.Output {
		return false
	}
	return true
}
func validNativeCard(c *NativeCNYCard) bool {
	if c == nil || c.Retired {
		return false
	}
	if !validNativeRates(c.NativeRates, true) {
		return false
	}
	validTiers := func(tiers []NativeTier) bool {
		for _, tier := range tiers {
			if tier.Tier.Type != "context" || tier.Tier.Size < 0 || !validNativeRates(tier.NativeRates, false) {
				return false
			}
		}
		return true
	}
	if !validTiers(c.Tiers) {
		return false
	}
	if c.Schedule != nil {
		if !validNativeScheduleWindows(c.Schedule) {
			return false
		}
		if _, err := time.LoadLocation(c.Schedule.Timezone); err != nil {
			return false
		}
		for _, w := range c.Schedule.Windows {
			if !validNativeRates(w.NativeRates, false) || !validTiers(w.Tiers) || len(w.Weekdays) == 0 || len(w.HourRanges) == 0 {
				return false
			}
			for _, d := range w.Weekdays {
				if d < 0 || d > 6 {
					return false
				}
			}
			for _, hours := range w.HourRanges {
				parts := strings.Split(hours, "-")
				if len(parts) != 2 {
					return false
				}
				if _, ok := nativeMinute(parts[0]); !ok {
					return false
				}
				if _, ok := nativeMinute(parts[1]); !ok {
					return false
				}
			}
		}
	}
	return true
}

func parseNativeCNYCatalog(body []byte, source string, at time.Time) (map[string]*NativeCNYCard, error) {
	return parseNativeCNYCatalogRows(body, source, at, nil)
}
func parseNativeCNYCatalogRows(body []byte, source string, at time.Time, retired map[string]*NativeCNYCard) (map[string]*NativeCNYCard, error) {
	type row struct {
		Retired bool   `json:"retired"`
		ID      string `json:"id"`
		Cost    struct {
			NativeRates
			Currency        string          `json:"currency"`
			Tiers           []NativeTier    `json:"tiers"`
			Schedule        *NativeSchedule `json:"schedule"`
			CurrencyOptions map[string]struct {
				NativeRates
				Tiers    []NativeTier    `json:"tiers"`
				Schedule *NativeSchedule `json:"schedule"`
			} `json:"currency_options"`
		} `json:"cost"`
	}
	var providers map[string]struct {
		Subscription bool                       `json:"subscription"`
		Models       map[string]json.RawMessage `json:"models"`
	}
	if err := json.Unmarshal(body, &providers); err != nil {
		return nil, err
	}
	result := make(map[string]*NativeCNYCard)
	// Only native domestic endpoints; regional/international USD estimates are ignored.
	for _, providerID := range []string{"deepseek", "zhipuai", "alibaba-cn", "moonshotai-cn", "minimax-cn", "volcengine", "xiaomi", "stepfun", "stepfun-ai", "bailing", "longcat", "sensenova", "tencent-tokenhub"} {
		provider := providers[providerID]
		if provider.Subscription {
			continue
		}
		for id, raw := range provider.Models {
			var model row
			if json.Unmarshal(raw, &model) != nil {
				continue
			}
			if model.ID != "" {
				id = model.ID
			}
			if !isNativeCNModel(id) {
				continue
			}
			if model.Retired {
				if retired != nil {
					retired[nativeModelKey(id)] = &NativeCNYCard{ModelID: id, Provider: providerID, Source: source, FetchedAt: at, Retired: true}
				}
				continue
			}
			c := &NativeCNYCard{ModelID: id, NativeRates: model.Cost.NativeRates, Tiers: model.Cost.Tiers, Schedule: model.Cost.Schedule, Provider: providerID, Source: source, FetchedAt: at}
			if model.Cost.Currency != "CNY" {
				alt, ok := model.Cost.CurrencyOptions["CNY"]
				if !ok {
					continue
				}
				c.NativeRates, c.Tiers, c.Schedule = alt.NativeRates, alt.Tiers, alt.Schedule
			}
			if validNativeCard(c) {
				result[nativeModelKey(id)] = c
			}
		}
	}
	if len(result) == 0 && len(retired) == 0 {
		return nil, fmt.Errorf("native catalog has no explicit valid CNY token prices")
	}
	return result, nil
}

func parseNativeCNYSupplement(body []byte, source string, at time.Time) (map[string]*NativeCNYCard, error) {
	return parseNativeCNYSupplementRows(body, source, at, nil)
}
func parseNativeCNYSupplementRows(body []byte, source string, at time.Time, retired map[string]*NativeCNYCard) (map[string]*NativeCNYCard, error) {
	type row struct {
		ID       string   `json:"id"`
		Vendor   string   `json:"vendor_id"`
		Currency string   `json:"billing_currency"`
		Retired  bool     `json:"retired"`
		Input    *float64 `json:"input_price_orig_per_m"`
		Output   *float64 `json:"output_price_orig_per_m"`
		Cache    *float64 `json:"cached_input_price_orig_per_m"`
		Tiers    []struct {
			UpTo   *int     `json:"up_to_input_tokens"`
			Input  *float64 `json:"input_price_orig_per_m"`
			Output *float64 `json:"output_price_orig_per_m"`
			Cache  *float64 `json:"cached_input_price_orig_per_m"`
		} `json:"price_tiers"`
	}
	var feed struct {
		Models []json.RawMessage `json:"models"`
	}
	if err := json.Unmarshal(body, &feed); err != nil {
		return nil, err
	}
	result := make(map[string]*NativeCNYCard)
	hasRetirements := false
	for _, raw := range feed.Models {
		var model row
		if json.Unmarshal(raw, &model) != nil || !isNativeCNModel(model.ID) {
			continue
		}
		if model.Retired {
			hasRetirements = retired != nil
			if retired != nil && retired[nativeModelKey(model.ID)] == nil {
				retired[nativeModelKey(model.ID)] = &NativeCNYCard{ModelID: model.ID, Provider: model.Vendor, Source: source, FetchedAt: at, Retired: true}
			}
			continue
		}
		if model.Currency != "CNY" {
			continue
		}
		c := &NativeCNYCard{ModelID: model.ID, NativeRates: NativeRates{Input: model.Input, Output: model.Output, CacheRead: model.Cache}, Provider: model.Vendor, Source: source, FetchedAt: at}
		for i, tier := range model.Tiers {
			r := NativeRates{Input: tier.Input, Output: tier.Output, CacheRead: tier.Cache}
			if i == 0 {
				c.NativeRates = r
				continue
			}
			prev := model.Tiers[i-1].UpTo
			if prev == nil {
				continue
			}
			t := NativeTier{NativeRates: r}
			t.Tier.Type = "context"
			t.Tier.Size = *prev
			c.Tiers = append(c.Tiers, t)
		}
		if validNativeCard(c) {
			result[nativeModelKey(model.ID)] = c
		}
	}
	if len(result) == 0 && !hasRetirements {
		return nil, fmt.Errorf("supplement has no valid original CNY prices")
	}
	return result, nil
}

func mergeNativeRates(base, patch NativeRates) NativeRates {
	if patch.Input != nil {
		base.Input = patch.Input
	}
	if patch.Output != nil {
		base.Output = patch.Output
	}
	if patch.CacheRead != nil {
		base.CacheRead = patch.CacheRead
	}
	if patch.CacheWrite != nil {
		base.CacheWrite = patch.CacheWrite
	}
	if patch.CacheWrite1h != nil {
		base.CacheWrite1h = patch.CacheWrite1h
	}
	return base
}
func nativeMinute(clock string) (int, bool) {
	if clock == "24:00" {
		return 1440, true
	}
	t, err := time.Parse("15:04", clock)
	if err != nil {
		return 0, false
	}
	return t.Hour()*60 + t.Minute(), true
}
func (c *NativeCNYCard) ratesAt(contextTokens int, at time.Time) NativeRates {
	rates, tiers := c.NativeRates, c.Tiers
	deepSeek := c.deepSeek || strings.EqualFold(c.Provider, "deepseek")
	period := DeepSeekPricingPeriod{}
	if deepSeek && !c.peakDisabled {
		period = deepseekPricingPeriodWithCalendar(at, c.holidayCalendar)
	}
	matchedWindow := false
	if c.Schedule != nil && (!deepSeek || period.Label == "peak") {
		loc, _ := time.LoadLocation(c.Schedule.Timezone)
		now := at.In(loc)
		for _, w := range c.Schedule.Windows {
			if nativeWindowMatches(w, int(now.Weekday()), now.Hour()*60+now.Minute()) {
				if deepSeek {
					rates = scaleNativeRates(rates, period.multiplier())
					tiers = scaleNativeTiers(tiers, period.multiplier())
				}
				rates = mergeNativeRates(rates, w.NativeRates)
				if len(w.Tiers) > 0 {
					tiers = w.Tiers
				}
				matchedWindow = true
				break
			}
		}
	}
	ordered := append([]NativeTier(nil), tiers...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Tier.Size < ordered[j].Tier.Size })
	for _, tier := range ordered {
		if contextTokens > tier.Tier.Size {
			rates = mergeNativeRates(rates, tier.NativeRates)
		}
	}
	// Absolute native peak windows already contain the peak price. If the
	// source only supplies base rates, apply the approved 2x policy once.
	if deepSeek && !matchedWindow {
		rates = scaleNativeRates(rates, period.multiplier())
	}
	// MiniMax charges non-hit input once. Both gateway adapters expose
	// non-overlapping input/read/creation counts, so a separately reported
	// write uses the current input rate, unless the feed prices it explicitly.
	if rates.CacheWrite == nil && miniMaxWriteIsInput(c.ModelID) {
		rates.CacheWrite, rates.cacheWriteAsInput = rates.Input, true
	}
	return rates
}

func (s *PricingService) nativeCNYPath() string {
	return filepath.Join(s.cfg.Pricing.DataDir, "model_pricing_cny.json")
}

func nativePerToken(value *float64) *float64 {
	if value == nil {
		return nil
	}
	price := *value / 1e6
	return &price
}
func (s *PricingService) recordNativeCNYError(err error) {
	if errors.Is(err, ErrPricingPullDisabled) || errors.Is(err, context.Canceled) {
		return
	}
	s.mu.Lock()
	s.nativeCNYError = err.Error()
	s.mu.Unlock()
	s.recordPricingSyncResult("CNY", err)
}
func (s *PricingService) loadNativeCNYCache() {
	body, err := os.ReadFile(s.nativeCNYPath())
	if err != nil {
		return
	}
	var cards map[string]*NativeCNYCard
	if json.Unmarshal(body, &cards) != nil {
		return
	}
	var retained []string
	for key, c := range cards {
		if c == nil || (c.ModelID != "" && nativeModelKey(c.ModelID) != key) ||
			(!validNativeCard(c) && (!c.Retired || !isNativeCNModel(c.ModelID))) {
			delete(cards, key)
			continue
		}
		if c.Retained {
			retained = append(retained, c.ModelID)
		}
	}
	s.mu.Lock()
	s.nativeCNYCards = cards
	if partial := nativeCNYPartialError(retained); partial != nil {
		s.nativeCNYError = partial.Error()
	}
	for _, c := range cards {
		// A pre-catalog cache lacks the original display IDs. Refresh via the normal remote controls.
		if c.ModelID == "" {
			s.nativeCNYUpdated = time.Time{}
			break
		}
		if c.FetchedAt.After(s.nativeCNYUpdated) {
			s.nativeCNYUpdated = c.FetchedAt
		}
	}
	s.mu.Unlock()
}

var errNativeCNYPartial = errors.New("partial native CNY sync")

// Keep a single coherent quote when previously priced cache dimensions disappear.
// Explicit zero remains a price. Retirement and primary-source reactivation win.
func nativeCacheRatesMissing(old, next *NativeCNYCard) bool {
	return (old.CacheRead != nil && next.CacheRead == nil) ||
		(old.CacheWrite != nil && next.CacheWrite == nil) ||
		(old.CacheWrite1h != nil && next.CacheWrite1h == nil)
}

func nativeCNYPartialError(retained []string) error {
	if len(retained) == 0 {
		return nil
	}
	sort.Strings(retained)
	return fmt.Errorf("%w: retained %d previous CNY prices for missing or invalid quotes: %.300q", errNativeCNYPartial, len(retained), strings.Join(retained[:min(8, len(retained))], ", "))
}

func (s *PricingService) syncNativeCNY(force bool) (resultErr error) {
	s.checkDeepseekCalendarCoverage(time.Now())
	if !s.GetControls().NativeCNYEnabled {
		return nil
	}
	s.mu.RLock()
	last := s.nativeCNYUpdated
	s.mu.RUnlock()
	interval := time.Duration(s.PricingSyncIntervalHours()) * time.Hour
	if interval < time.Hour {
		interval = 24 * time.Hour
	}
	if !force && time.Since(last) < interval {
		return nil
	}
	var supplementErr error
	var superseded bool
	defer func() {
		if superseded {
			return
		}
		if resultErr != nil {
			s.recordNativeCNYError(resultErr)
		} else {
			s.recordPricingSyncResult("CNY", nil)
		}
		if resultErr == nil || errors.Is(resultErr, errNativeCNYPartial) {
			s.recordPricingSyncResult("CNY supplement", supplementErr)
		}
	}()
	ctx, finish, generation, err := s.beginRemoteRequest(30 * time.Second)
	if err != nil {
		return err
	}
	defer finish()
	address := s.cfg.Pricing.NativeCNYURL
	if address == "" {
		address = nativeCNYDefaultURL
	}
	address, err = s.validatePricingURL(address)
	if err != nil {
		return err
	}
	when := time.Now()
	body, err := s.remoteClient.FetchPricingJSON(ctx, address)
	if err != nil {
		return err
	}
	retired := make(map[string]*NativeCNYCard)
	cards, err := parseNativeCNYCatalogRows(body, address, when, retired)
	if err != nil {
		return err
	}
	supplement := s.cfg.Pricing.NativeCNYSupplementURL
	if supplement == "" {
		supplement = nativeCNYSupplementDefaultURL
	}
	supplement, err = s.validatePricingURL(supplement)
	if err != nil {
		supplementErr = err
	} else {
		body, err = s.remoteClient.FetchPricingJSON(ctx, supplement)
		if err != nil {
			supplementErr = err
		} else {
			var extra map[string]*NativeCNYCard
			extra, err = parseNativeCNYSupplementRows(body, supplement, when, retired)
			if err != nil {
				supplementErr = err
			} else {
				for key, c := range extra {
					if _, exists := cards[key]; !exists {
						cards[key] = c
					}
				}
			}
		}
	}
	s.controlsMu.Lock()
	defer s.controlsMu.Unlock()
	if !s.controlsLocked().RemoteEnabled || !s.controlsLocked().NativeCNYEnabled || generation != s.remoteGeneration || errors.Is(ctx.Err(), context.Canceled) {
		return ErrPricingPullDisabled
	}
	// A timed-out supplementary feed must not discard a valid primary response.
	// Its error is reported separately and existing supplementary cards survive.
	if ctx.Err() != nil && supplementErr == nil {
		return ctx.Err()
	}
	// A lower priority feed cannot replace a known primary quote or revive a retired SKU.
	for key, tombstone := range retired {
		if next := cards[key]; next == nil || next.Source != address {
			cards[key] = tombstone
		}
	}
	s.mu.RLock()
	// An overlapping pull has already committed a newer snapshot.
	if s.nativeCNYUpdated.After(when) {
		s.mu.RUnlock()
		superseded = true
		return nil
	}
	var retained []string
	for key, old := range s.nativeCNYCards {
		if old == nil || old.FetchedAt.IsZero() || nativeModelKey(old.ModelID) != key || !isNativeCNModel(old.ModelID) || (old.Source != address && old.Source != supplement) {
			continue
		}
		next := cards[key]
		if next != nil && (next.Source == address || old.Source == supplement) &&
			(next.Retired || old.Retired || old.Source != next.Source || !nativeCacheRatesMissing(old, next)) {
			continue
		}
		if old.Retired {
			cards[key] = old
			continue
		}
		if !validNativeCard(old) {
			continue
		}
		clone := *old
		clone.Retained = true
		cards[key] = &clone
		if old.Source != supplement || supplementErr == nil {
			retained = append(retained, old.ModelID)
		}
	}
	s.mu.RUnlock()
	resultErr = nativeCNYPartialError(retained)
	body, err = json.Marshal(cards)
	if err != nil {
		return err
	}
	if err = writePricingCacheFile(s.nativeCNYPath(), body); err != nil {
		return err
	}
	s.mu.Lock()
	s.nativeCNYCards = cards
	s.nativeCNYUpdated = when
	s.nativeCNYError = ""
	if supplementErr != nil {
		s.nativeCNYError = supplementErr.Error()
	}
	s.mu.Unlock()
	return resultErr
}

func (s *PricingService) nativePricingAt(model string, at time.Time) (*ModelPricing, error) {
	return s.nativePricingForChannelAt(model, at, 0, false)
}

func (s *PricingService) nativePricingForChannelAt(model string, at time.Time, channelID int64, customTime bool) (*ModelPricing, error) {
	return s.nativePricingForPeakAt(context.Background(), model, at, s.deepSeekPeakPolicy().applies(channelID, 0, customTime))
}

func (s *PricingService) nativePricingForPeakAt(ctx context.Context, model string, at time.Time, usePeak bool) (*ModelPricing, error) {
	card, _ := s.nativeCardForModel(model)
	if !validNativeCard(card) {
		return nil, fmt.Errorf("%w: no valid original CNY price for %s", ErrModelPricingUnavailable, model)
	}
	if at.IsZero() {
		at = time.Now()
	}
	clone := *card
	clone.deepSeek = isDeepSeekModel(s.canonicalPricingModel(model)) || strings.EqualFold(card.Provider, "deepseek")
	if clone.deepSeek {
		clone.peakDisabled = !usePeak
		clone.holidayCalendar = requestDeepseekCalendar(ctx, s, at)
	}
	card = &clone
	rates := card.ratesAt(0, at)
	p := &ModelPricing{Currency: "CNY", PricingSource: card.Source, NativeCard: card, NativePricingAt: at, CacheCreationPriceExplicit: true}
	applyNativeRates(p, rates)
	return p, nil
}
func applyNativeRates(p *ModelPricing, r NativeRates) {
	p.InputPricePerToken = *r.Input / 1e6
	p.OutputPricePerToken = *r.Output / 1e6
	p.CacheReadPricePerToken = 0
	if r.CacheRead != nil {
		p.CacheReadPricePerToken = *r.CacheRead / 1e6
	}
	p.CacheCreationPricePerToken = 0
	if r.CacheWrite != nil {
		p.CacheCreationPricePerToken = *r.CacheWrite / 1e6
	}
	p.SupportsCacheBreakdown = r.CacheWrite1h != nil
	p.CacheCreation5mPrice, p.CacheCreation1hPrice = 0, 0
	if r.CacheWrite1h != nil {
		p.CacheCreation5mPrice = p.CacheCreationPricePerToken
		p.CacheCreation1hPrice = *r.CacheWrite1h / 1e6
	}
	// Defaults for providers without independently priced image input tokens.
	p.ImageInputPricePerToken = 0
	p.ImageCacheReadPricePerToken = 0
}

func freezeNativeDeepseekCalendar(p *ModelPricing, calendar *deepseekHolidayCalendar) *ModelPricing {
	if p == nil || p.NativeCard == nil || (!p.NativeCard.deepSeek && !strings.EqualFold(p.NativeCard.Provider, "deepseek")) {
		return p
	}
	cloned := *p
	card := *p.NativeCard
	card.peakDisabled = calendar == nil
	card.holidayCalendar = calendar
	cloned.NativeCard = &card
	applyNativeRates(&cloned, card.ratesAt(0, p.NativePricingAt))
	return &cloned
}

var missingNativeCachePriceWarned sync.Map

func resolveNativeTokenPricing(p *ModelPricing, tokens UsageTokens, at time.Time) (*ModelPricing, error) {
	if p == nil {
		return nil, ErrModelPricingUnavailable
	}
	if p.tokenPricingError != nil {
		return nil, p.tokenPricingError
	}
	if p.NativeCard == nil || p.manualTokenPricing {
		return p, nil
	}
	if at.IsZero() {
		at = p.NativePricingAt
	}
	if at.IsZero() {
		at = time.Now()
	}
	r := p.NativeCard.ratesAt(tokens.InputTokens+tokens.CacheReadTokens+tokens.CacheCreationTokens, at)
	hasWrite := tokens.CacheCreationTokens > 0 || tokens.CacheCreation5mTokens > 0 || tokens.CacheCreation1hTokens > 0
	if (tokens.CacheReadTokens > 0 && r.CacheRead == nil) || (hasWrite && r.CacheWrite == nil) {
		key := fmt.Sprintf("%s:%t:%t", p.NativeCard.Provider, r.CacheRead == nil, r.CacheWrite == nil)
		if _, seen := missingNativeCachePriceWarned.LoadOrStore(key, struct{}{}); !seen {
			slog.Warn("CNY pricing unavailable: usage includes cache tokens without explicit price; refusing to assume free caching",
				"provider", p.NativeCard.Provider, "cache_read_price_missing", r.CacheRead == nil, "cache_write_price_missing", r.CacheWrite == nil)
		}
		return nil, fmt.Errorf("%w: CNY cache price is missing", ErrModelPricingUnavailable)
	}
	cloned := *p
	applyNativeRates(&cloned, r)
	return &cloned, nil
}
