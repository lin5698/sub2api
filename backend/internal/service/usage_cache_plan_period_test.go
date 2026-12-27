package service

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/stretchr/testify/require"
)

type cachePeriodRepo struct {
	UsageLogRepository
	t                  *testing.T
	end                time.Time
	rows               []usagestats.ModelStat
	change             func(*UserUsageSnapshot)
	snapshots, queries int
	queryErr           error
}

func (r *cachePeriodRepo) WithUserUsageCoverage(ctx context.Context, userID, keyID int64, start, end time.Time, read func(UserUsageSnapshot) error) error {
	r.snapshots++
	require.False(r.t, usagestats.IsLocalUsage(ctx))
	require.Equal(r.t, int64(9), userID)
	require.Zero(r.t, keyID)
	require.Equal(r.t, r.end, end)
	snapshot := UserUsageSnapshot{Repository: r, Start: start, Coverage: &usagestats.UsageStatsCoverage{Covered: []usagestats.UsageCoverageSegment{{Start: start, End: end}}}}
	if r.change != nil {
		r.change(&snapshot)
	}
	return read(snapshot)
}

func (r *cachePeriodRepo) GetModelStatsWithUsageFiltersBySource(ctx context.Context, start, end time.Time, f usagestats.UsageLogFilters, source string) ([]usagestats.ModelStat, error) {
	r.queries++
	require.False(r.t, usagestats.IsLocalUsage(ctx))
	require.Equal(r.t, usagestats.ModelSourceRequested, source)
	require.Equal(r.t, r.end, end)
	require.Equal(r.t, int64(9), f.UserID)
	require.Equal(r.t, int64(42), f.GroupID)
	require.Equal(r.t, "token", f.BillingMode)
	require.True(r.t, f.RequireComplete)
	require.Equal(r.t, end, *f.EndTime)
	require.False(r.t, start.Before(*f.StartTime))
	require.Empty(r.t, f.Model)
	return r.rows, r.queryErr
}

func cachePeriodFixture(t *testing.T) (*UsageService, *cachePeriodRepo, CachePlanPreview) {
	repo := &cachePeriodRepo{t: t, end: time.Date(2026, 12, 26, 10, 37, 29, 500, time.UTC), rows: []usagestats.ModelStat{}}
	return NewUsageService(repo, nil, nil, nil), repo, CachePlanPreview{TargetPct: 50, WindowHours: 24, DynamicEnabled: true}
}

func TestCachePlanPeriodAggregatesByTargetBeforeRounding(t *testing.T) {
	s, r, plan := cachePeriodFixture(t)
	plan.ModelTargets = map[string]float64{"Pro": 75, "free": 0, "tiny": 0.01}
	r.rows = []usagestats.ModelStat{
		{Model: "base", Requests: 20, InputTokens: 1, OutputTokens: 19, CacheCreationTokens: 6, TotalTokens: 26, Cost: 99},
		{Model: "pro-extra", Requests: 1, CacheReadTokens: 1, TotalTokens: 1},
		{Model: "PRO", Requests: 2, InputTokens: 2, TotalTokens: 2},
		{Model: "pro", Requests: 1, CacheReadTokens: 2, TotalTokens: 2},
		{Model: "FREE", Requests: 1, InputTokens: 4, CacheReadTokens: 9, TotalTokens: 13, AccountCost: 8},
		{Model: "tiny", Requests: 1, InputTokens: 1, TotalTokens: 1},
	}
	got, err := s.GetCachePlanPeriod(usagestats.WithLocalUsage(t.Context()), 9, 42, plan, r.end)
	require.NoError(t, err)
	// Shared baseline needs zero, Pro needs one, Free keeps its surplus and Tiny needs one.
	raw, err := json.Marshal(got)
	require.NoError(t, err)
	require.JSONEq(t, `{"group_id":42,"window_hours":24,"start_time":"2026-12-25T10:37:29.0000005Z","end_time":"2026-12-26T10:37:29.0000005Z","requests":26,"eligible_tokens":20,"read_tokens":12,"additional_tokens":2,"include_writes":false}`, string(raw))
	require.Equal(t, 1, r.snapshots)
	require.Equal(t, 1, r.queries)
	plan.IncludeWrites = true
	got, err = s.GetCachePlanPeriod(t.Context(), 9, 42, plan, r.end)
	require.NoError(t, err)
	require.Equal(t, int64(26), got.EligibleTokens)
	require.Equal(t, int64(5), got.AdditionalTokens)
}

func TestCachePlanPeriodRefusesInvalidScopeBeforeQuery(t *testing.T) {
	s, r, p := cachePeriodFixture(t)
	for _, pair := range [][2]int64{{0, 42}, {-1, 42}, {9, 0}, {9, -1}} {
		_, err := s.GetCachePlanPeriod(t.Context(), pair[0], pair[1], p, r.end)
		require.Error(t, err)
	}
	_, err := s.GetCachePlanPeriod(t.Context(), 9, 42, p, time.Time{})
	require.Error(t, err)
	for _, change := range []func(*CachePlanPreview){
		func(p *CachePlanPreview) { p.DynamicEnabled = false }, func(p *CachePlanPreview) { p.WindowHours = 12 },
		func(p *CachePlanPreview) { p.TargetPct = math.NaN() }, func(p *CachePlanPreview) { p.TargetPct = 100.01 },
		func(p *CachePlanPreview) { p.ModelTargets = map[string]float64{"a": 0, " A ": 1} },
		func(p *CachePlanPreview) { p.ModelTargets = map[string]float64{"x": -1} },
	} {
		bad := p
		change(&bad)
		_, err := s.GetCachePlanPeriod(t.Context(), 9, 42, bad, r.end)
		require.Error(t, err)
	}
	require.Zero(t, r.snapshots)
}

func TestCachePlanPeriodFailsClosedOnMissingOrPartialCoverage(t *testing.T) {
	s, r, p := cachePeriodFixture(t)
	for name, change := range map[string]func(*UserUsageSnapshot){
		"nil":     func(u *UserUsageSnapshot) { u.Coverage = nil },
		"local":   func(u *UserUsageSnapshot) { u.Coverage.Basis = "local" },
		"missing": func(u *UserUsageSnapshot) { u.Coverage.Covered = nil },
		"gap":     func(u *UserUsageSnapshot) { u.Coverage.Covered[0].Start = u.Start.Add(time.Minute) },
		"quarantine": func(u *UserUsageSnapshot) {
			u.Coverage.Excluded = []usagestats.UsageCoverageSegment{{Start: u.Start, End: r.end, Reason: "quarantine"}}
		},
		"expanded":     func(u *UserUsageSnapshot) { u.Start = u.Start.Add(-time.Hour) },
		"legacy query": func(u *UserUsageSnapshot) { u.Repository = struct{ UsageLogRepository }{r} },
	} {
		t.Run(name, func(t *testing.T) {
			r.change = change
			got, err := s.GetCachePlanPeriod(usagestats.WithLocalUsage(t.Context()), 9, 42, p, r.end)
			require.ErrorIs(t, err, ErrUsageStatsIncomplete)
			require.Nil(t, got)
			require.Zero(t, r.queries)
			if name == "quarantine" {
				require.NotNil(t, UsageStatsErrorCoverage(err))
			}
		})
	}
	r.change = nil
	r.queryErr = errors.New("read failed")
	got, err := s.GetCachePlanPeriod(t.Context(), 9, 42, p, r.end)
	require.Nil(t, got)
	require.ErrorIs(t, err, r.queryErr)
}

func TestCachePlanPeriodMergesEqualTargetsAndUsesExactCeiling(t *testing.T) {
	s, r, p := cachePeriodFixture(t)
	r.rows = []usagestats.ModelStat{
		{Model: "base", Requests: 1, InputTokens: 1, TotalTokens: 1},
		{Model: "named", Requests: 1, InputTokens: 1, TotalTokens: 1},
		{Model: "pro", Requests: 1, InputTokens: 1, TotalTokens: 1},
		{Model: "large", Requests: 1, InputTokens: 1, TotalTokens: 1},
	}
	p.ModelTargets = map[string]float64{"named": 50, "PRO": 25, "large": 25}
	got, err := s.GetCachePlanPeriod(t.Context(), 9, 42, p, r.end)
	require.NoError(t, err)
	require.Equal(t, int64(2), got.AdditionalTokens)
	p.ModelTargets = nil
	p.TargetPct = 25
	got, err = s.GetCachePlanPeriod(t.Context(), 9, 42, p, r.end)
	require.NoError(t, err)
	require.Equal(t, int64(1), got.AdditionalTokens)
	for _, tc := range []struct {
		pct          float64
		tokens, want int64
	}{
		{0, math.MaxInt64, 0}, {100, math.MaxInt64, math.MaxInt64}, {50, math.MaxInt64, 4611686018427387904},
		{95.01, 10000, 9501}, {95.01, 10001, 9502}, {0.01, 10001, 2}, {7, 100, 7},
	} {
		p.TargetPct = tc.pct
		r.rows = []usagestats.ModelStat{{Model: "x", Requests: 1, InputTokens: tc.tokens, TotalTokens: tc.tokens}}
		got, err = s.GetCachePlanPeriod(t.Context(), 9, 42, p, r.end)
		require.NoError(t, err)
		require.Equal(t, tc.want, got.AdditionalTokens)
	}
}

func TestCachePlanPeriodExactElapsedWindowsAndVerifiedEmpty(t *testing.T) {
	s, r, p := cachePeriodFixture(t)
	zone, err := time.LoadLocation("America/New_York")
	require.NoError(t, err)
	r.end = time.Date(2026, time.March, 8, 4, 30, 0, 0, zone)
	for _, hours := range []int{1, 24, 168} {
		p.WindowHours = hours
		r.change = func(u *UserUsageSnapshot) {
			require.Equal(t, time.Duration(hours)*time.Hour, r.end.Sub(u.Start))
			// A new user has no usage before registration. The axis remains the full period.
			u.Start = u.Start.Add(5 * time.Minute)
		}
		got, err := s.GetCachePlanPeriod(t.Context(), 9, 42, p, r.end)
		require.NoError(t, err)
		require.Equal(t, time.Duration(hours)*time.Hour, got.EndTime.Sub(got.StartTime))
		require.Equal(t, hours, got.WindowHours)
		require.Zero(t, got.Requests)
		require.Zero(t, got.EligibleTokens)
		require.Zero(t, got.AdditionalTokens)
	}
}

func TestCachePlanPeriodRejectsMissingInconsistentAndOverflowingRows(t *testing.T) {
	s, r, p := cachePeriodFixture(t)
	p.IncludeWrites = true
	for name, rows := range map[string][]usagestats.ModelStat{
		"missing result":    nil,
		"missing model":     {{Requests: 1, InputTokens: 1, TotalTokens: 1}},
		"missing requests":  {{Model: "a", InputTokens: 1, TotalTokens: 1}},
		"negative input":    {{Model: "a", Requests: 1, InputTokens: -1}},
		"negative read":     {{Model: "a", Requests: 1, CacheReadTokens: -1}},
		"negative creation": {{Model: "a", Requests: 1, CacheCreationTokens: -1}},
		"negative output":   {{Model: "a", Requests: 1, OutputTokens: -1}},
		"inconsistent":      {{Model: "a", Requests: 1, CacheReadTokens: 5, InputTokens: 1, TotalTokens: 5}},
		"token overflow":    {{Model: "a", Requests: 1, InputTokens: math.MaxInt64, TotalTokens: math.MaxInt64}, {Model: "b", Requests: 1, CacheCreationTokens: 1, TotalTokens: 1}},
		"request overflow":  {{Model: "a", Requests: math.MaxInt64}, {Model: "b", Requests: 1}},
	} {
		t.Run(name, func(t *testing.T) {
			r.rows = rows
			got, err := s.GetCachePlanPeriod(t.Context(), 9, 42, p, r.end)
			require.ErrorIs(t, err, ErrUsageStatsIncomplete)
			require.Nil(t, got)
		})
	}
}
