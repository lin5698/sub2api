//go:build unit

package service

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPlazaUsageAdjacentWindowsAndCacheRoundTrip(t *testing.T) {
	asOf := time.Date(2026, 12, 15, 16, 30, 0, 0, time.UTC)
	a := NewPlazaUsageAccumulator(asOf)
	for range 4 {
		a.Add(PlazaUsageSample{GroupID: 9, CreatedAt: asOf.Add(-time.Minute), Input: 22_500_000})
	}
	// The mixed request straddles the 100M boundary. The previous window ends
	// partway through the last output request. The hourly bucket includes both in full.
	a.Add(PlazaUsageSample{GroupID: 9, CreatedAt: asOf.Add(-2 * time.Minute), Input: 10_000_000, Output: 10_000_000})
	for range 4 {
		a.Add(PlazaUsageSample{GroupID: 9, CreatedAt: asOf.Add(-3 * time.Minute), Output: 25_000_000})
	}
	raw, err := json.Marshal(a.Snapshots()[9])
	require.NoError(t, err)
	var snapshot PlazaUsageSnapshot
	require.NoError(t, json.Unmarshal(raw, &snapshot))
	price := &ChannelModelPricing{BillingMode: BillingModeToken, InputPrice: testPtrFloat64(5e-6), OutputPrice: testPtrFloat64(1e-6)}
	quote := snapshot.Estimate(9, price, .5)
	require.True(t, quote.FullWindow)
	require.Equal(t, int64(9), quote.GroupID)
	require.Equal(t, "USD", quote.Currency)
	require.Equal(t, 0.5, quote.RateMultiplier)
	require.Equal(t, asOf, quote.AsOf)
	require.InDelta(t, 2.4, *quote.PricePerMillion, 1e-12) // 95M input, 5M output
	require.InDelta(t, 300, *quote.ChangePercent, 1e-10)   // previous price 0.6
	require.InDelta(t, .5*610/210, *quote.Hours[23].PricePerMillion, 1e-12)
	// The same snapshot is re-priced with the viewer's current multiplier and prices.
	price.InputPrice = testPtrFloat64(1e-6)
	repriced := snapshot.Estimate(9, price, 2)
	require.InDelta(t, 2, *repriced.PricePerMillion, 1e-12)
	require.InDelta(t, 0, *repriced.ChangePercent, 1e-10)
	require.Nil(t, snapshot.Estimate(9, price, 0).ChangePercent)
}

func TestPlazaUsageMixPricesCacheClassesOnce(t *testing.T) {
	asOf := time.Date(2026, 12, 15, 16, 30, 0, 0, time.UTC)
	a := NewPlazaUsageAccumulator(asOf)
	for range 5 {
		a.Add(PlazaUsageSample{GroupID: 42, CreatedAt: asOf, Input: 10, Output: 3, Read: 80, Write: 4, Write1h: 2, Write12h: 1})
		a.Add(PlazaUsageSample{GroupID: 43, CreatedAt: asOf, Output: 100})
	}
	snapshots := a.Snapshots()
	price := &ChannelModelPricing{BillingMode: BillingModeToken, Currency: "CNY",
		InputPrice: testPtrFloat64(2e-6), OutputPrice: testPtrFloat64(5e-6), CacheReadPrice: testPtrFloat64(.25e-6),
		CacheWritePrice: testPtrFloat64(3e-6), CacheWrite1hPrice: testPtrFloat64(4e-6), CacheWrite12hPrice: testPtrFloat64(0)}
	quote := snapshots[42].Estimate(42, price, 2)
	require.Equal(t, "CNY", quote.Currency)
	require.Equal(t, 2.0, quote.RateMultiplier)
	require.False(t, quote.FullWindow)
	require.Nil(t, quote.ChangePercent)
	require.InDelta(t, 1.5, *quote.PricePerMillion, 1e-12)
	require.InDelta(t, 10, *snapshots[43].Estimate(43, price, 2).PricePerMillion, 1e-12)
	price.CacheWrite1hPrice, price.CacheWrite12hPrice = nil, nil
	flat := snapshots[42].Estimate(42, price, 2)
	require.NotNil(t, flat.PricePerMillion, "flat cache writes follow the aggregate price")
	require.InDelta(t, 1.52, *flat.PricePerMillion, 1e-12)
	price.CacheWritePrice = nil
	require.Nil(t, snapshots[42].Estimate(42, price, 2).PricePerMillion, "missing required prices are not free")
	require.NotNil(t, snapshots[43].Estimate(43, price, 2).PricePerMillion, "unused missing components do not block a quote")
	price.OutputPrice = testPtrFloat64(0)
	require.Zero(t, *snapshots[43].Estimate(43, price, 2).PricePerMillion)
	price.BillingMode = BillingModePerRequest
	require.Nil(t, snapshots[43].Estimate(43, price, 2).PricePerMillion)
}

func TestPlazaUsageMinimumSamplesAndHourCoverage(t *testing.T) {
	asOf := time.Date(2026, 12, 15, 16, 30, 0, 0, time.UTC)
	a := NewPlazaUsageAccumulator(asOf)
	price := &ChannelModelPricing{BillingMode: BillingModeToken, InputPrice: testPtrFloat64(1e-6), OutputPrice: testPtrFloat64(2e-6)}
	empty := PlazaUsageSnapshot{AsOf: asOf}.Estimate(17, price, 1)
	require.Nil(t, empty.PricePerMillion)
	require.Len(t, empty.Hours, 24)
	require.Equal(t, time.Date(2026, 12, 14, 17, 0, 0, 0, time.UTC), empty.Hours[0].Hour)
	require.Equal(t, time.Date(2026, 12, 15, 16, 0, 0, 0, time.UTC), empty.Hours[23].Hour)
	for _, h := range empty.Hours {
		require.Nil(t, h.PricePerMillion)
	}
	payload, err := json.Marshal(empty)
	require.NoError(t, err)
	require.Contains(t, string(payload), "\"price_per_million\":null")
	require.Contains(t, string(payload), "\"change_percent\":null")
	a.Add(PlazaUsageSample{GroupID: 17, CreatedAt: asOf.Add(time.Minute), Input: 1})
	for range 4 {
		a.Add(PlazaUsageSample{GroupID: 17, CreatedAt: asOf, Output: 100})
	}
	a.Add(PlazaUsageSample{GroupID: 17, CreatedAt: asOf})
	require.Nil(t, a.Snapshots()[17].Estimate(17, price, 1).PricePerMillion)
	for range 5 {
		a.Add(PlazaUsageSample{GroupID: 17, CreatedAt: asOf.Add(-time.Hour), Input: 100})
	}
	for range 5 {
		a.Add(PlazaUsageSample{GroupID: 17, CreatedAt: empty.Hours[0].Hour, Output: 100})
	}
	q := a.Snapshots()[17].Estimate(17, price, 1)
	require.Nil(t, q.Hours[23].PricePerMillion)
	require.InDelta(t, 1, *q.Hours[22].PricePerMillion, 1e-12)
	require.Nil(t, q.Hours[21].PricePerMillion)
	require.InDelta(t, 2, *q.Hours[0].PricePerMillion, 1e-12)
	a.MarkTruncated(empty.Hours[0].Hour)
	truncated := a.Snapshots()[17].Estimate(17, price, 1)
	require.Nil(t, truncated.Hours[0].PricePerMillion)
	require.NotNil(t, truncated.Hours[22].PricePerMillion)
	require.InDelta(t, *q.PricePerMillion, *truncated.PricePerMillion, 1e-12)
}

func TestPlazaUsagePreviousWindowMustBeCompleteAndPriced(t *testing.T) {
	asOf := time.Date(2026, 12, 15, 16, 30, 0, 0, time.UTC)
	price := &ChannelModelPricing{BillingMode: BillingModeToken, InputPrice: testPtrFloat64(1e-6), OutputPrice: testPtrFloat64(2e-6)}
	a := NewPlazaUsageAccumulator(asOf)
	for range 5 {
		a.Add(PlazaUsageSample{GroupID: 1, CreatedAt: asOf, Input: 20_000_000})
	}
	for range 5 {
		a.Add(PlazaUsageSample{GroupID: 1, CreatedAt: asOf.Add(-30 * time.Hour), Output: 19_999_999})
	}
	q := a.Snapshots()[1].Estimate(1, price, 1)
	require.True(t, q.FullWindow)
	require.Nil(t, q.ChangePercent)
	a.Add(PlazaUsageSample{GroupID: 1, CreatedAt: asOf.Add(-31 * time.Hour), Output: 5})
	s := a.Snapshots()[1]
	require.InDelta(t, -50, *s.Estimate(1, price, 1).ChangePercent, 1e-10)
	price.OutputPrice = testPtrFloat64(0)
	require.Nil(t, s.Estimate(1, price, 1).ChangePercent)
	price.OutputPrice = nil
	require.Nil(t, s.Estimate(1, price, 1).ChangePercent)
	for _, rate := range []float64{-1, math.Inf(1), math.NaN()} {
		require.Nil(t, s.Estimate(1, price, rate).PricePerMillion)
	}
}
