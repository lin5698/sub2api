//go:build unit

package service

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type plazaUsageFunc func(context.Context, string, string, map[int64]int64, time.Time) (map[int64]PlazaUsageSnapshot, error)

func (f plazaUsageFunc) ReadPlazaUsage(ctx context.Context, p, m string, scope map[int64]int64, at time.Time) (map[int64]PlazaUsageSnapshot, error) {
	return f(ctx, p, m, scope, at)
}

type plazaUsageCacheStub struct {
	entries map[string][]byte
	ttl     time.Duration
}

func (c *plazaUsageCacheStub) GetPlazaUsage(_ context.Context, key string) ([]byte, error) {
	return c.entries[key], nil
}

func (c *plazaUsageCacheStub) SetPlazaUsage(_ context.Context, key string, data []byte, ttl time.Duration) error {
	if c.entries == nil {
		c.entries = make(map[string][]byte)
	}
	c.entries[key] = data
	c.ttl = ttl
	return nil
}

type plazaUnavailableAccounts struct{ AccountRepository }

func (plazaUnavailableAccounts) ListSchedulable(context.Context) ([]Account, error) {
	return nil, errors.New("account catalog temporarily unavailable")
}

func TestPlazaEstimatesChannelPriceDoesNotNeedFullAccountCatalog(t *testing.T) {
	groups := []Group{{ID: 1, Platform: PlatformOpenAI}}
	channel := plazaPricedChannel(1, "chat", []int64{1}, PlatformOpenAI, "alias")
	catalog := newPlazaService([]Channel{channel}, groups, nil)
	catalog.accountRepo = plazaUnavailableAccounts{}
	items, err := catalog.listGroups(context.Background(), groups, PlatformOpenAI, "alias")
	require.NoError(t, err)
	require.Len(t, items, 1)
	_, err = catalog.listGroups(context.Background(), groups, PlatformOpenAI, "account-only")
	require.ErrorContains(t, err, "account catalog temporarily unavailable")
	_, err = catalog.ListGroups(context.Background())
	require.ErrorContains(t, err, "account catalog temporarily unavailable")
}

func TestPlazaEstimatesOnlyAvailableMonitoredBillableGroupsAndPersonalRates(t *testing.T) {
	ctx := context.Background()
	cfg := &channelMonitorV2RepoStub{config: ChannelMonitorV2Config{Enabled: true, GroupIDs: []int64{1, 2, 3, 4, 5, 6, 7}, Platforms: []ChannelMonitorV2PlatformConfig{
		{Enabled: true, Platform: PlatformOpenAI, Models: []string{"alias", "missing"}}, {Enabled: false, Platform: PlatformGemini},
	}}}
	groups := []Group{
		{ID: 1, Platform: PlatformComposite, RateMultiplier: 2}, {ID: 2, Platform: PlatformOpenAI, RateMultiplier: 3},
		{ID: 3, Platform: PlatformGemini}, {ID: 4, Platform: PlatformOpenAI}, {ID: 5, Platform: PlatformOpenAI},
		{ID: 7, Platform: PlatformOpenAI}, {ID: 8, Platform: PlatformOpenAI},
	}
	channel := plazaPricedChannel(1, "chat", []int64{1, 2, 3, 6, 7, 8}, PlatformOpenAI, "alias", "hidden")
	image := plazaPricedChannel(2, "image", []int64{5}, PlatformOpenAI, "alias")
	image.ModelPricing[0].BillingMode = BillingModePerRequest
	image.ModelPricing[0].PerRequestPrice = testPtrFloat64(2)
	catalog := newPlazaService([]Channel{channel, image}, groups, nil)
	store := &plazaUsageCacheStub{}
	var calls atomic.Int32
	usage := plazaUsageFunc(func(_ context.Context, platform, model string, scope map[int64]int64, asOf time.Time) (map[int64]PlazaUsageSnapshot, error) {
		calls.Add(1)
		if platform != PlatformOpenAI || model != "alias" || !maps.Equal(scope, map[int64]int64{1: 0, 2: 0}) {
			return nil, errors.New("unscoped lookup")
		}
		a := NewPlazaUsageAccumulator(asOf)
		for range 8 {
			a.Add(PlazaUsageSample{GroupID: 1, CreatedAt: asOf.Add(-time.Second), Input: 3, Output: 1})
		}
		return a.Snapshots(), nil
	})
	svc := NewPlazaEstimateService(catalog, NewChannelMonitorV2Service(cfg), usage, store)
	wanted := []int64{8, 6, 5, 4, 3, 2, 1, 1}
	result, err := svc.Estimates(ctx, groups, map[int64]float64{1: 0.25}, PlatformOpenAI, "alias", wanted)
	require.NoError(t, err)
	require.Len(t, result, 2)
	require.Equal(t, int64(1), result[0].GroupID)
	require.InDelta(t, 1.5, *result[0].PricePerMillion, 1e-9)
	require.Nil(t, result[1].PricePerMillion)
	require.Len(t, result[1].Hours, 24)
	raw, err := json.Marshal(result)
	require.NoError(t, err)
	for _, key := range []string{"Requests", "Parts", "Tokens", "user_id", "request_count", "actual_cost"} {
		require.NotContains(t, string(raw), key)
	}
	for _, tc := range []struct {
		rates map[int64]float64
		want  float64
	}{{nil, 12}, {map[int64]float64{1: 0}, 0}} {
		result, err = svc.Estimates(ctx, groups, tc.rates, PlatformOpenAI, "alias", []int64{2, 1})
		require.NoError(t, err)
		require.InDelta(t, tc.want, *result[0].PricePerMillion, 1e-9)
	}
	require.Equal(t, int32(1), calls.Load(), "cache only the anonymized batch, never a user's quote")
	const batchKey = `model-plaza:usage:v1:"openai":"alias":map[1:0 2:0]`
	require.Len(t, store.entries, 1)
	require.Contains(t, store.entries, batchKey)
	require.Equal(t, 3*time.Minute, store.ttl)
	for _, query := range [][2]string{{PlatformOpenAI, "hidden"}, {PlatformOpenAI, "missing"}, {PlatformOpenAI, ChannelMonitorV2OtherModel}, {PlatformGemini, "alias"}} {
		got, err := svc.Estimates(ctx, groups, nil, query[0], query[1], wanted)
		require.NoError(t, err)
		require.Empty(t, got)
	}
	got, err := svc.Estimates(ctx, nil, nil, PlatformOpenAI, "alias", wanted)
	require.NoError(t, err)
	require.Empty(t, got)
	cfg.config.Enabled = false
	_, err = svc.Estimates(ctx, groups, nil, PlatformOpenAI, "alias", wanted)
	require.ErrorIs(t, err, ErrChannelMonitorDisabled)
	require.Equal(t, int32(1), calls.Load())
}

func TestPlazaEstimatesRefreshWhenFirstTierChanges(t *testing.T) {
	ctx := context.Background()
	cfg := &channelMonitorV2RepoStub{config: ChannelMonitorV2Config{Enabled: true, Platforms: []ChannelMonitorV2PlatformConfig{{Enabled: true, Platform: PlatformOpenAI}}}}
	groups := []Group{{ID: 1, Platform: PlatformOpenAI, RateMultiplier: 1, LongContextPricingEnabled: true}}
	channel := plazaPricedChannel(1, "chat", []int64{1}, PlatformOpenAI, "alias")
	limit := 128000
	channel.ModelPricing[0].Intervals = []PricingInterval{{MaxTokens: &limit}, {MinTokens: limit}}
	var scans atomic.Int32
	usage := plazaUsageFunc(func(_ context.Context, _, _ string, scope map[int64]int64, _ time.Time) (map[int64]PlazaUsageSnapshot, error) {
		scans.Add(1)
		if scope[1] != int64(limit) {
			return nil, errors.New("first-tier bound not applied")
		}
		return nil, nil
	})
	svc := NewPlazaEstimateService(newPlazaService([]Channel{channel}, groups, nil), NewChannelMonitorV2Service(cfg), usage, &plazaUsageCacheStub{})
	for _, n := range []int{128000, 128000, 256000} {
		limit = n
		_, err := svc.Estimates(ctx, groups, nil, PlatformOpenAI, "alias", []int64{1})
		require.NoError(t, err)
	}
	require.Equal(t, int32(2), scans.Load())
}

func TestPlazaEstimateCancelledAndFailedReadsDoNotBecomeZeroQuotes(t *testing.T) {
	store := &plazaUsageCacheStub{}
	var scans atomic.Int32
	cause := errors.New("sample source unavailable")
	usage := plazaUsageFunc(func(context.Context, string, string, map[int64]int64, time.Time) (map[int64]PlazaUsageSnapshot, error) {
		if scans.Add(1) == 1 {
			return nil, cause
		}
		return nil, nil
	})
	svc := NewPlazaEstimateService(nil, nil, usage, store)
	scope := map[int64]int64{1: 0}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := svc.snapshots(ctx, PlatformOpenAI, "alias", scope)
	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, scans.Load())
	ctx = context.Background()
	_, err = svc.snapshots(ctx, PlatformOpenAI, "alias", scope)
	require.ErrorIs(t, err, cause)
	require.Empty(t, store.entries)
	batch, err := svc.snapshots(ctx, PlatformOpenAI, "alias", scope)
	require.NoError(t, err)
	require.False(t, batch[1].AsOf.IsZero())
	require.Zero(t, batch[1].Recent.Requests)
	require.Len(t, store.entries, 1)
}

func TestPlazaEstimateNoCache(t *testing.T) {
	var scans atomic.Int32
	usage := plazaUsageFunc(func(context.Context, string, string, map[int64]int64, time.Time) (map[int64]PlazaUsageSnapshot, error) {
		scans.Add(1)
		return nil, nil
	})
	svc := NewPlazaEstimateService(nil, nil, usage, nil)
	for range 2 {
		batch, err := svc.snapshots(context.Background(), PlatformOpenAI, "alias", map[int64]int64{1: 0})
		require.NoError(t, err)
		require.False(t, batch[1].AsOf.IsZero())
	}
	require.Equal(t, int32(2), scans.Load())
}
