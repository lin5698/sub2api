package service

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type cachePlanGroupStub map[int64]bool

func (g cachePlanGroupStub) GetByID(_ context.Context, id int64) (*Group, error) {
	if !g[id] {
		return nil, ErrGroupNotFound
	}
	return &Group{ID: id}, nil
}

func (g cachePlanGroupStub) ExistsByIDs(_ context.Context, ids []int64) (map[int64]bool, error) {
	found := make(map[int64]bool)
	for _, id := range ids {
		found[id] = g[id]
	}
	return found, nil
}

type cachePlanRepoStub struct {
	panelRateLimitSettingRepo
	reads             [][]string
	readErr, writeErr error
}

func (r *cachePlanRepoStub) GetMultiple(ctx context.Context, keys []string) (map[string]string, error) {
	r.reads = append(r.reads, keys)
	if r.readErr != nil {
		return nil, r.readErr
	}
	return r.panelRateLimitSettingRepo.GetMultiple(ctx, keys)
}

func (r *cachePlanRepoStub) Set(ctx context.Context, key, value string) error {
	if r.writeErr != nil {
		return r.writeErr
	}
	return r.panelRateLimitSettingRepo.Set(ctx, key, value)
}

func cachePlanFixture() (*SettingService, *cachePlanRepoStub, cachePlanGroupStub) {
	repo := &cachePlanRepoStub{}
	groups := cachePlanGroupStub{1: true, 2: true, 3: true, 4: true}
	svc := NewSettingService(repo, &config.Config{})
	svc.SetDefaultSubscriptionGroupReader(groups)
	return svc, repo, groups
}

func TestCachePlanDefaultsInheritanceAndIsolation(t *testing.T) {
	s, repo, _ := cachePlanFixture()
	ctx := t.Context()
	initial, err := s.GetCachePlan(ctx, 0)
	require.NoError(t, err)
	require.Equal(t, CachePlan{Mode: "off", TargetPct: 95, ModelTargets: map[string]float64{}, WindowHours: 24, LossPct: 2, UpstreamMultiplier: 0.2, MarginPct: 20}, initial.Plan)
	require.Equal(t, initial.Plan, initial.Defaults)
	require.Empty(t, repo.values)
	global := initial.Plan
	global.Mode, global.TargetPct, global.LossPct, global.WindowHours = "custom", 97.25, 8, 168
	global.ModelTargets = map[string]float64{" Model-A ": 0, "model-b": 100}
	global.IncludeWrites, global.UpstreamMultiplier, global.MarginPct = true, 0.123456, 23.05
	saved, err := s.SetCachePlan(ctx, 0, global)
	require.NoError(t, err)
	require.Equal(t, saved.Plan, saved.Defaults)
	require.Equal(t, map[string]float64{"Model-A": 0, "model-b": 100}, saved.Plan.ModelTargets)
	first, err := s.GetCachePlan(ctx, 1)
	require.NoError(t, err)
	require.Equal(t, "inherit", first.Plan.Mode)
	require.Equal(t, saved.Plan.ModelTargets, first.Plan.ModelTargets)
	require.Equal(t, 24, first.Plan.WindowHours)
	require.Equal(t, 2.0, first.Plan.LossPct)
	require.False(t, first.Plan.DynamicEnabled)
	require.False(t, first.Plan.ShowToUsers)
	first.Plan.DynamicEnabled, first.Plan.ShowToUsers = true, true
	first.Plan.WindowHours, first.Plan.LossPct = 1, 0
	_, err = s.SetCachePlan(ctx, 1, first.Plan)
	require.NoError(t, err)
	second := initial.Plan
	second.Mode, second.TargetPct = "custom", 0
	second.ModelTargets = map[string]float64{"separate": 12.34}
	_, err = s.SetCachePlan(ctx, 2, second)
	require.NoError(t, err)
	global.TargetPct, global.ModelTargets, global.IncludeWrites = 90, map[string]float64{}, false
	global.UpstreamMultiplier, global.MarginPct = 0.000001, 0
	updated, err := s.SetCachePlan(ctx, 0, global)
	require.NoError(t, err)
	inherited, err := s.GetCachePlan(ctx, 1)
	require.NoError(t, err)
	require.Equal(t, updated.Plan, inherited.Defaults)
	require.Equal(t, CachePlan{Mode: "inherit", TargetPct: 90, ModelTargets: map[string]float64{}, DynamicEnabled: true, WindowHours: 1, LossPct: 0, ShowToUsers: true, UpstreamMultiplier: 0.000001, MarginPct: 0}, inherited.Plan)
	independent, err := s.GetCachePlan(ctx, 2)
	require.NoError(t, err)
	require.Equal(t, second, independent.Plan)
	require.Len(t, repo.values, 3)
}

func TestCachePlanRejectsInvalidWithoutWriting(t *testing.T) {
	s, repo, _ := cachePlanFixture()
	ctx := t.Context()
	for _, id := range []int64{-1, 999} {
		_, err := s.GetCachePlan(ctx, id)
		require.Error(t, err)
		_, err = s.SetCachePlan(ctx, id, defaultCachePlan())
		require.Error(t, err)
	}
	for name, change := range map[string]func(*CachePlan){
		"mode":                 func(p *CachePlan) { p.Mode = "auto" },
		"global inheritance":   func(p *CachePlan) { p.Mode = "inherit" },
		"global dynamic":       func(p *CachePlan) { p.DynamicEnabled = true },
		"global visibility":    func(p *CachePlan) { p.ShowToUsers = true },
		"negative":             func(p *CachePlan) { p.TargetPct = -0.01 },
		"over hundred":         func(p *CachePlan) { p.TargetPct = 100.01 },
		"precision":            func(p *CachePlan) { p.TargetPct = 0.001 },
		"nan":                  func(p *CachePlan) { p.LossPct = math.NaN() },
		"loss limit":           func(p *CachePlan) { p.LossPct = 100.01 },
		"loss precision":       func(p *CachePlan) { p.LossPct = 0.001 },
		"window":               func(p *CachePlan) { p.WindowHours = 2 },
		"multiplier":           func(p *CachePlan) { p.UpstreamMultiplier = 0 },
		"multiplier precision": func(p *CachePlan) { p.UpstreamMultiplier = 0.0000001 },
		"infinite":             func(p *CachePlan) { p.UpstreamMultiplier = math.Inf(1) },
		"margin":               func(p *CachePlan) { p.MarginPct = 100 },
		"margin precision":     func(p *CachePlan) { p.MarginPct = 0.001 },
		"null models":          func(p *CachePlan) { p.ModelTargets = nil },
		"model range":          func(p *CachePlan) { p.ModelTargets["m"] = 100.01 },
		"model precision":      func(p *CachePlan) { p.ModelTargets["m"] = 1.111 },
		"model duplicate":      func(p *CachePlan) { p.ModelTargets = map[string]float64{" Test ": 5, "test": 90} },
		"empty model":          func(p *CachePlan) { p.ModelTargets[" "] = 1 },
		"oversize model":       func(p *CachePlan) { p.ModelTargets[strings.Repeat("m", 256)] = 1 },
		"control in model":     func(p *CachePlan) { p.ModelTargets["a\nb"] = 1 },
	} {
		t.Run(name, func(t *testing.T) {
			plan := defaultCachePlan()
			change(&plan)
			_, err := s.SetCachePlan(ctx, 0, plan)
			require.Error(t, err)
			require.Empty(t, repo.values)
		})
	}
}

func TestCachePlanPreviewsOptInOnlyAndPublicIsolation(t *testing.T) {
	s, repo, groups := cachePlanFixture()
	ctx := t.Context()
	empty, err := s.GetGroupCachePlanPreviews(ctx, nil)
	require.NoError(t, err)
	require.Empty(t, empty)
	require.Empty(t, repo.reads)
	global := defaultCachePlan()
	global.Mode, global.TargetPct, global.IncludeWrites = "custom", 86.45, true
	global.ModelTargets["test-private-model"] = 70
	_, err = s.SetCachePlan(ctx, 0, global)
	require.NoError(t, err)
	plan := defaultCachePlan()
	plan.Mode, plan.ShowToUsers, plan.DynamicEnabled, plan.WindowHours = "inherit", true, true, 168
	_, err = s.SetCachePlan(ctx, 1, plan)
	require.NoError(t, err)
	plan.Mode, plan.TargetPct, plan.DynamicEnabled = "custom", 0, false
	_, err = s.SetCachePlan(ctx, 2, plan)
	require.NoError(t, err)
	plan.Mode = "off"
	_, err = s.SetCachePlan(ctx, 3, plan)
	require.NoError(t, err)
	plan.Mode, plan.ShowToUsers = "custom", false
	_, err = s.SetCachePlan(ctx, 4, plan)
	require.NoError(t, err)
	repo.reads = nil
	onlyCustom, err := s.GetGroupCachePlanPreviews(ctx, []int64{2, 2, 0, -1})
	require.NoError(t, err)
	require.Len(t, onlyCustom, 1)
	require.Contains(t, onlyCustom, int64(2))
	require.Equal(t, [][]string{{cachePlanKey(2)}}, repo.reads)
	visible, err := s.GetGroupCachePlanPreviews(ctx, []int64{1, 2, 3, 4})
	require.NoError(t, err)
	require.Len(t, visible, 2)
	raw, err := json.Marshal(visible[1])
	require.NoError(t, err)
	require.JSONEq(t, `{"target_pct":86.45,"model_targets":{"test-private-model":70},"include_writes":true,"dynamic_enabled":true,"window_hours":168}`, string(raw))
	require.Zero(t, visible[2].TargetPct)
	require.False(t, visible[2].DynamicEnabled)
	require.Empty(t, visible[2].ModelTargets)
	public, err := s.GetPublicSettings(ctx)
	require.NoError(t, err)
	publicJSON, err := json.Marshal(public)
	require.NoError(t, err)
	require.NotContains(t, string(publicJSON), "test-private-model")
	require.NotContains(t, string(publicJSON), "upstream_multiplier")
	global.Mode = "off"
	_, err = s.SetCachePlan(ctx, 0, global)
	require.NoError(t, err)
	delete(groups, 2)
	visible, err = s.GetGroupCachePlanPreviews(ctx, []int64{1, 2, 3, 4})
	require.NoError(t, err)
	require.Empty(t, visible)
	_, err = s.GetCachePlan(ctx, 2)
	require.ErrorIs(t, err, ErrGroupNotFound)
}

func TestCachePlanStorageFailureAndMalformedValues(t *testing.T) {
	s, repo, _ := cachePlanFixture()
	ctx := t.Context()
	repo.readErr = errors.New("read failed")
	_, err := s.GetCachePlan(ctx, 0)
	require.ErrorIs(t, err, repo.readErr)
	_, err = s.GetGroupCachePlanPreviews(ctx, []int64{1})
	require.ErrorIs(t, err, repo.readErr)
	repo.readErr = nil
	repo.writeErr = errors.New("write failed")
	_, err = s.SetCachePlan(ctx, 0, defaultCachePlan())
	require.ErrorIs(t, err, repo.writeErr)
	repo.values = map[string]string{cachePlanKey(1): `{"mode":"custom","show_to_users":true}`}
	_, err = s.GetCachePlan(ctx, 1)
	require.Error(t, err)
	previews, err := s.GetGroupCachePlanPreviews(ctx, []int64{1})
	require.NoError(t, err)
	require.Empty(t, previews)
}
