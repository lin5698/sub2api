package service

import (
	"context"
	"math"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
)

// CachePlanPeriod is a private simulation for one user and billing group.
// Individual models, prices and internal cost assumptions never leave the service.
type CachePlanPeriod struct {
	GroupID          int64     `json:"group_id"`
	WindowHours      int       `json:"window_hours"`
	StartTime        time.Time `json:"start_time"`
	EndTime          time.Time `json:"end_time"`
	Requests         int64     `json:"requests"`
	EligibleTokens   int64     `json:"eligible_tokens"`
	ReadTokens       int64     `json:"read_tokens"`
	AdditionalTokens int64     `json:"additional_tokens"`
	IncludeWrites    bool      `json:"include_writes"`
}

type cachePlanCoverageSource interface {
	UsageLogRepository
	WithUserUsageCoverage(context.Context, int64, int64, time.Time, time.Time, func(UserUsageSnapshot) error) error
}

// The generic dashboard also supports legacy repositories that drop BillingMode.
// Refuse such a snapshot before it can read rows outside the selected scope.
type cachePlanPeriodSource struct{ cachePlanCoverageSource }

func (r cachePlanPeriodSource) WithUserUsageCoverage(ctx context.Context, userID, keyID int64, start, end time.Time, read func(UserUsageSnapshot) error) error {
	return r.cachePlanCoverageSource.WithUserUsageCoverage(ctx, userID, keyID, start, end, func(snapshot UserUsageSnapshot) error {
		c := snapshot.Coverage
		if c == nil || c.Basis == "local" || snapshot.Start.Before(start) || snapshot.Start.After(end) {
			return ErrUsageStatsIncomplete
		}
		if len(c.Excluded) > 0 {
			return NewUsageStatsIncompleteError(c)
		}
		cursor := start
		for _, span := range c.Covered {
			if span.Reason != "" || !span.Start.Equal(cursor) || !span.End.After(cursor) {
				return ErrUsageStatsIncomplete
			}
			cursor = span.End
		}
		if !cursor.Equal(end) {
			return ErrUsageStatsIncomplete
		}
		if _, ok := snapshot.Repository.(interface {
			GetModelStatsWithUsageFiltersBySource(context.Context, time.Time, time.Time, usagestats.UsageLogFilters, string) ([]usagestats.ModelStat, error)
		}); !ok {
			return ErrUsageStatsIncomplete
		}
		return read(snapshot)
	})
}

// GetCachePlanPeriod uses the complete rolling window, independent of list filters
// or pagination. Authorization and explicit visibility are checked by the caller.
func (s *UsageService) GetCachePlanPeriod(ctx context.Context, userID, groupID int64, plan CachePlanPreview, end time.Time) (*CachePlanPeriod, error) {
	if userID <= 0 || groupID <= 0 || end.IsZero() || !plan.DynamicEnabled ||
		(plan.WindowHours != 1 && plan.WindowHours != 24 && plan.WindowHours != 168) || !cachePlanPercent(plan.TargetPct) {
		return nil, infraerrors.BadRequest("INVALID_CACHE_PLAN_PERIOD", "invalid cache plan period")
	}
	overrides := make(map[string]int64, len(plan.ModelTargets))
	for id, pct := range plan.ModelTargets {
		key := strings.ToLower(strings.TrimSpace(id))
		if _, exists := overrides[key]; exists || key == "" || !cachePlanPercent(pct) {
			return nil, infraerrors.BadRequest("INVALID_CACHE_PLAN_PERIOD", "invalid model targets")
		}
		overrides[key] = int64(math.Round(pct * 100))
	}
	source, ok := s.usageRepo.(cachePlanCoverageSource)
	if !ok {
		return nil, ErrUsageStatsIncomplete
	}
	start := end.Add(-time.Duration(plan.WindowHours) * time.Hour)
	filters := usagestats.UsageLogFilters{
		UserID: userID, GroupID: groupID, BillingMode: string(BillingModeToken),
		StartTime: &start, EndTime: &end, RequireComplete: true,
	}
	strict := UsageService{usageRepo: cachePlanPeriodSource{source}}
	dashboard, err := strict.GetUserUsageDashboard(usagestats.WithVerifiedUsage(ctx), filters, UserUsageDashboardQuery{Models: true})
	if err != nil {
		return nil, err
	}
	if dashboard.Coverage == nil || dashboard.Models == nil {
		return nil, ErrUsageStatsIncomplete
	}
	result := &CachePlanPeriod{
		GroupID: groupID, WindowHours: plan.WindowHours, StartTime: start, EndTime: end,
		IncludeWrites: plan.IncludeWrites,
	}
	// Models with the same effective target share one bucket, even if some have
	// explicit overrides. Surplus reads count only against that bucket's deficit.
	type bucket struct{ eligible, read int64 }
	buckets := make(map[int64]bucket)
	baseline := int64(math.Round(plan.TargetPct * 100))
	for _, row := range dashboard.Models {
		model := strings.ToLower(strings.TrimSpace(row.Model))
		if model == "" || row.Requests <= 0 || row.Requests > math.MaxInt64-result.Requests {
			return nil, ErrUsageStatsIncomplete
		}
		// The model query reports the sum of all four components. Subtract
		// them one by one to reject inconsistent or overflowing aggregates.
		remaining := row.TotalTokens
		for _, n := range [...]int64{row.InputTokens, row.CacheReadTokens, row.CacheCreationTokens, row.OutputTokens} {
			if n < 0 || n > remaining {
				return nil, ErrUsageStatsIncomplete
			}
			remaining -= n
		}
		eligible := row.InputTokens + row.CacheReadTokens
		if plan.IncludeWrites {
			eligible += row.CacheCreationTokens
		}
		if remaining != 0 || eligible > math.MaxInt64-result.EligibleTokens {
			return nil, ErrUsageStatsIncomplete
		}
		target, ok := overrides[model]
		if !ok {
			target = baseline
		}
		b := buckets[target]
		result.EligibleTokens += eligible
		b.eligible += eligible
		result.Requests += row.Requests
		result.ReadTokens += row.CacheReadTokens
		b.read += row.CacheReadTokens
		buckets[target] = b
	}
	for bp, b := range buckets {
		// Split before multiplying to keep the ceiling exact across the int64 range.
		needed := b.eligible/10000*bp + (b.eligible%10000*bp+9999)/10000
		if needed > b.read {
			result.AdditionalTokens += needed - b.read
		}
	}
	return result, nil
}
