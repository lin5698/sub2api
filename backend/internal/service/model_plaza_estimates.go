package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"time"

	"golang.org/x/sync/singleflight"
)

// PlazaUsageRepository returns anonymous, bounded samples, never viewer prices or charges.
type PlazaUsageRepository interface {
	// scope maps each eligible group to its inclusive first-tier context limit (0 = unlimited).
	ReadPlazaUsage(ctx context.Context, platform, model string, scope map[int64]int64, asOf time.Time) (map[int64]PlazaUsageSnapshot, error)
}

// PlazaUsageCache stores an entire anonymous snapshot batch under one key.
type PlazaUsageCache interface {
	// A cache miss returns nil, nil.
	GetPlazaUsage(ctx context.Context, key string) ([]byte, error)
	SetPlazaUsage(ctx context.Context, key string, data []byte, ttl time.Duration) error
}

type PlazaEstimateService struct {
	catalog *ModelPlazaService
	monitor *ChannelMonitorV2Service
	usage   PlazaUsageRepository
	cache   PlazaUsageCache
	loads   singleflight.Group
	slots   chan struct{}
}

func NewPlazaEstimateService(catalog *ModelPlazaService, monitor *ChannelMonitorV2Service, usage PlazaUsageRepository, cache PlazaUsageCache) *PlazaEstimateService {
	return &PlazaEstimateService{catalog: catalog, monitor: monitor, usage: usage, cache: cache, slots: make(chan struct{}, 3)}
}

// Only named models within the configured user monitor scope may expose usage-derived data.
func plazaEligibleGroups(cfg *ChannelMonitorV2Config, available []Group, platform, model string, requested []int64) []Group {
	if model == "" || model == ChannelMonitorV2OtherModel || !slices.ContainsFunc(cfg.Platforms, func(p ChannelMonitorV2PlatformConfig) bool {
		return p.Enabled && p.Platform == platform && (len(p.Models) == 0 || slices.Contains(p.Models, model))
	}) {
		return nil
	}
	selected := make(map[int64]bool, len(requested))
	for _, id := range requested {
		selected[id] = true
	}
	groups := make([]Group, 0, min(len(available), len(selected)))
	for i := range available {
		g := &available[i]
		if selected[g.ID] && (g.Platform == platform || g.Platform == PlatformComposite) && (len(cfg.GroupIDs) == 0 || slices.Contains(cfg.GroupIDs, g.ID)) {
			groups = append(groups, *g)
		}
	}
	return groups
}

func (s *PlazaEstimateService) Estimates(ctx context.Context, available []Group, rates map[int64]float64, platform, model string, requested []int64) ([]PlazaEstimate, error) {
	cfg, err := s.monitor.getEnabledConfig(ctx)
	if err != nil {
		return nil, err
	}
	groups := plazaEligibleGroups(cfg, available, platform, model, requested)
	if len(groups) == 0 {
		return []PlazaEstimate{}, nil
	}
	catalog, err := s.catalog.listGroups(ctx, groups, platform, model)
	if err != nil {
		return nil, err
	}
	scope := make(map[int64]int64, len(catalog))
	billable := make(map[int64]*PlazaGroup, len(catalog))
	for i := range catalog {
		g := &catalog[i]
		m := g.Models[0]
		if m.ReferenceOnly || m.Pricing == nil || m.Pricing.BillingMode != BillingModeToken {
			continue
		}
		var limit int64
		if first := m.Pricing.GetIntervalForContext(1); first != nil && first.MaxTokens != nil {
			limit = int64(*first.MaxTokens)
		}
		scope[g.ID] = limit
		billable[g.ID] = g
	}
	if len(scope) == 0 {
		return []PlazaEstimate{}, nil
	}
	snapshots, err := s.snapshots(ctx, platform, model, scope)
	if err != nil {
		return nil, err
	}
	out := make([]PlazaEstimate, 0, len(scope))
	for _, id := range slices.Sorted(maps.Keys(scope)) {
		g := billable[id]
		rate, ok := rates[id]
		if !ok {
			rate = g.RateMultiplier
		}
		if snap, found := snapshots[id]; found {
			out = append(out, snap.Estimate(id, g.Models[0].Pricing, rate))
		}
	}
	return out, nil
}

// An entire sorted batch shares a scan limit, so a truncated batch must not populate
// a per-group cache. Re-check permissions, catalogue and user rates on every request.
func (s *PlazaEstimateService) snapshots(ctx context.Context, platform, model string, scope map[int64]int64) (map[int64]PlazaUsageSnapshot, error) {
	// fmt prints integer map keys in ascending order. Changing a tier limit invalidates that batch.
	key := fmt.Sprintf("model-plaza:usage:v1:%q:%q:%v", platform, model, scope)
	firstID := slices.Min(slices.Collect(maps.Keys(scope)))
	var cached map[int64]PlazaUsageSnapshot
	if s.cache != nil {
		readCtx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
		raw, err := s.cache.GetPlazaUsage(readCtx, key)
		cancel()
		if err == nil && raw != nil {
			if err = json.Unmarshal(raw, &cached); err != nil {
				cached = nil
			}
		}
		if err != nil && ctx.Err() == nil {
			slog.Warn("model_plaza_usage_cache_read_failed", "error", err)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if cached != nil && time.Since(cached[firstID].AsOf) < time.Minute {
		return cached, nil
	}
	// A warm snapshot remains usable for up to three minutes during refresh.
	// Bound both the query time and concurrency, even if the first viewer closes the dialog.
	result := s.loads.DoChan(key, func() (any, error) {
		queryCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		select {
		case s.slots <- struct{}{}:
			defer func() { <-s.slots }()
		case <-queryCtx.Done():
			return nil, queryCtx.Err()
		}
		asOf := time.Now().UTC()
		batch, err := s.usage.ReadPlazaUsage(queryCtx, platform, model, scope, asOf)
		if err != nil {
			slog.Warn("model_plaza_usage_query_failed", "error", err)
			return nil, err
		}
		if batch == nil {
			batch = make(map[int64]PlazaUsageSnapshot, len(scope))
		}
		for id := range scope {
			if _, ok := batch[id]; !ok {
				batch[id] = PlazaUsageSnapshot{AsOf: asOf}
			}
		}
		if s.cache != nil {
			raw, err := json.Marshal(batch)
			if err == nil {
				writeCtx, done := context.WithTimeout(queryCtx, 250*time.Millisecond)
				err = s.cache.SetPlazaUsage(writeCtx, key, raw, 3*time.Minute)
				done()
			}
			if err != nil {
				slog.Warn("model_plaza_usage_cache_write_failed", "error", err)
			}
		}
		return batch, nil
	})
	if cached != nil && time.Since(cached[firstID].AsOf) < 3*time.Minute {
		return cached, nil
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-result:
		if r.Err != nil {
			return nil, r.Err
		}
		batch, ok := r.Val.(map[int64]PlazaUsageSnapshot)
		if !ok {
			return nil, fmt.Errorf("unexpected model plaza usage result type %T", r.Val)
		}
		return batch, nil
	}
}
