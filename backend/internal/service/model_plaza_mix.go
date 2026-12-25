package service

import (
	"cmp"
	"math"
	"time"
)

const (
	plazaWindowTokens = 100_000_000
	plazaWindowHours  = 24
	plazaMinRequests  = 5
)

// PlazaUsageSample 仅含普通档请求的互斥用量；Write 已扣掉 1h、12h 写入。
type PlazaUsageSample struct {
	GroupID                                       int64
	CreatedAt                                     time.Time
	Input, Output, Read, Write, Write1h, Write12h int64
}

// 仅缓存匿名构成。边界请求按比例切分，窗口大小另外以整数精确计数。
type plazaTokenMix struct {
	Tokens   int64
	Requests int
	Parts    [6]float64 // 输入、输出、缓存读、短写、1h 写、12h 写
}

// PlazaUsageSnapshot 不含用户、单价或实扣数据，同一份构成可以用不同倍率重新报价。
type PlazaUsageSnapshot struct {
	AsOf             time.Time
	Recent, Previous plazaTokenMix
	Hours            [plazaWindowHours]plazaTokenMix
}

type PlazaEstimateHour struct {
	Hour            time.Time `json:"hour"`
	PricePerMillion *float64  `json:"price_per_million"`
}

type PlazaEstimate struct {
	GroupID         int64               `json:"group_id"`
	Currency        string              `json:"currency"`
	RateMultiplier  float64             `json:"rate_multiplier"`
	PricePerMillion *float64            `json:"price_per_million"`
	ChangePercent   *float64            `json:"change_percent"`
	Hours           []PlazaEstimateHour `json:"hours"`
	FullWindow      bool                `json:"full_window"`
	AsOf            time.Time           `json:"as_of"`
}

type PlazaUsageAccumulator struct {
	asOf   time.Time
	start  time.Time
	groups map[int64]*PlazaUsageSnapshot
}

func plazaFirstHour(asOf time.Time) time.Time {
	return asOf.Truncate(time.Hour).Add(-(plazaWindowHours - 1) * time.Hour)
}

func NewPlazaUsageAccumulator(asOf time.Time) *PlazaUsageAccumulator {
	return &PlazaUsageAccumulator{asOf: asOf, start: plazaFirstHour(asOf), groups: make(map[int64]*PlazaUsageSnapshot)}
}

func (b *plazaTokenMix) add(parts [6]int64, take, total int64) {
	if take == 0 {
		return
	}
	b.Tokens += take
	b.Requests++
	fraction := float64(take) / float64(total)
	for i, n := range parts {
		b.Parts[i] += float64(n) * fraction
	}
}

// Add 按 created_at DESC, id DESC 接收样本。小时桶独立于两个定长窗口。
func (a *PlazaUsageAccumulator) Add(sample PlazaUsageSample) {
	parts := [6]int64{sample.Input, sample.Output, sample.Read, sample.Write, sample.Write1h, sample.Write12h}
	var total int64
	for _, n := range parts {
		total += n
	}
	if total <= 0 || sample.CreatedAt.After(a.asOf) {
		return
	}
	s := a.groups[sample.GroupID]
	if s == nil {
		s = &PlazaUsageSnapshot{AsOf: a.asOf}
		a.groups[sample.GroupID] = s
	}
	if !sample.CreatedAt.Before(a.start) {
		hour := sample.CreatedAt.Sub(a.start) / time.Hour
		s.Hours[hour].add(parts, total, total)
	}
	latest := min(total, plazaWindowTokens-s.Recent.Tokens)
	s.Recent.add(parts, latest, total)
	s.Previous.add(parts, min(total-latest, plazaWindowTokens-s.Previous.Tokens), total)
}

// MarkTruncated 全批达到扫描上限时，截断点所在小时的构成可能偏向最近请求。
// 样本按时间倒序，之前各小时均无记录；定长窗口继续按实际取得的用量展示。
func (a *PlazaUsageAccumulator) MarkTruncated(firstOmitted time.Time) {
	if firstOmitted.Before(a.start) || firstOmitted.After(a.asOf) {
		return
	}
	hour := firstOmitted.Sub(a.start) / time.Hour
	for _, s := range a.groups {
		s.Hours[hour] = plazaTokenMix{}
	}
}

func (a *PlazaUsageAccumulator) Snapshots() map[int64]PlazaUsageSnapshot {
	result := make(map[int64]PlazaUsageSnapshot, len(a.groups))
	for id, s := range a.groups {
		result[id] = *s
	}
	return result
}

func (b *plazaTokenMix) price(pricing *ChannelModelPricing, rate float64) *float64 {
	if b.Requests < plazaMinRequests || b.Tokens <= 0 || pricing == nil || pricing.BillingMode != BillingModeToken || rate < 0 {
		return nil
	}
	// 与 applyChannelTokenPriceOverrides、openAICacheCreationTTLCost 同口径：
	// 通用写价覆盖未单独配置的时长；单独配置的零价不能被覆盖。
	prices := [6]*float64{
		pricing.InputPrice, pricing.OutputPrice, pricing.CacheReadPrice, pricing.CacheWritePrice,
		cmp.Or(pricing.CacheWrite1hPrice, pricing.CacheWritePrice),
		cmp.Or(pricing.CacheWrite12hPrice, pricing.CacheWritePrice),
	}
	var cost float64
	for i, n := range b.Parts {
		if n == 0 {
			continue
		}
		price := prices[i]
		if price == nil || *price < 0 {
			return nil
		}
		cost += *price * n
	}
	perMillion := cost / float64(b.Tokens) * 1_000_000 * rate
	if math.IsInf(perMillion, 0) || math.IsNaN(perMillion) {
		return nil
	}
	return &perMillion
}

// Estimate 用当前标准档单价重估各时间段，走势反映用量构成而非历史扣费。
func (s PlazaUsageSnapshot) Estimate(groupID int64, pricing *ChannelModelPricing, rate float64) PlazaEstimate {
	e := PlazaEstimate{
		GroupID: groupID, AsOf: s.AsOf, Hours: make([]PlazaEstimateHour, plazaWindowHours),
		Currency: "USD", RateMultiplier: rate,
		PricePerMillion: s.Recent.price(pricing, rate),
		FullWindow:      s.Recent.Tokens == plazaWindowTokens,
	}
	if pricing != nil && pricing.Currency == "CNY" {
		e.Currency = "CNY"
	}
	if e.FullWindow && s.Previous.Tokens == plazaWindowTokens && e.PricePerMillion != nil {
		if prior := s.Previous.price(pricing, rate); prior != nil && *prior > 0 {
			delta := (*e.PricePerMillion - *prior) / *prior * 100
			if !math.IsInf(delta, 0) {
				e.ChangePercent = &delta
			}
		}
	}
	start := plazaFirstHour(s.AsOf)
	for i := range s.Hours {
		e.Hours[i] = PlazaEstimateHour{Hour: start.Add(time.Duration(i) * time.Hour), PricePerMillion: s.Hours[i].price(pricing, rate)}
	}
	return e
}
