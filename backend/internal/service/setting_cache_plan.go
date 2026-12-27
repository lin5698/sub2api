package service

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// CachePlan is a simulation preference. It is never applied to upstream requests,
// usage records, account selection or billing.
type CachePlan struct {
	Mode               string             `json:"mode"`
	TargetPct          float64            `json:"target_pct"`
	ModelTargets       map[string]float64 `json:"model_targets"`
	DynamicEnabled     bool               `json:"dynamic_enabled"`
	WindowHours        int                `json:"window_hours"`
	LossPct            float64            `json:"loss_pct"`
	IncludeWrites      bool               `json:"include_writes"`
	ShowToUsers        bool               `json:"show_to_users"`
	UpstreamMultiplier float64            `json:"upstream_multiplier"`
	MarginPct          float64            `json:"margin_pct"`
}

type CachePlanSettings struct {
	Plan     CachePlan `json:"plan"`
	Defaults CachePlan `json:"defaults"`
}

// CachePlanPreview deliberately excludes the private cost and margin assumptions.
type CachePlanPreview struct {
	TargetPct      float64            `json:"target_pct"`
	ModelTargets   map[string]float64 `json:"model_targets"`
	IncludeWrites  bool               `json:"include_writes"`
	DynamicEnabled bool               `json:"dynamic_enabled"`
	WindowHours    int                `json:"window_hours"`
}

const cachePlanDefaultKey = "cache_plan_default"

// A zero group ID denotes the global scope internally. HTTP callers must omit group_id for it.
func cachePlanKey(groupID int64) string {
	if groupID == 0 {
		return cachePlanDefaultKey
	}
	return "cache_plan_group_" + strconv.FormatInt(groupID, 10)
}

func defaultCachePlan() CachePlan {
	return CachePlan{
		Mode: "off", TargetPct: 95, ModelTargets: map[string]float64{},
		WindowHours: 24, LossPct: 2, UpstreamMultiplier: 0.2, MarginPct: 20,
	}
}

// resolve keeps the inheritance marker for the editor. Visibility, dynamic previews
// and their observation window and loss estimate always belong to the group.
func (p CachePlan) resolve(defaults CachePlan) CachePlan {
	if p.Mode != "inherit" {
		return p
	}
	defaults.Mode = "inherit"
	defaults.DynamicEnabled, defaults.ShowToUsers = p.DynamicEnabled, p.ShowToUsers
	defaults.WindowHours, defaults.LossPct = p.WindowHours, p.LossPct
	return defaults
}

func cachePlanPrecision(v float64, digits int) bool {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return false
	}
	_, fraction, _ := strings.Cut(strconv.FormatFloat(v, 'f', -1, 64), ".")
	return len(fraction) <= digits
}

func cachePlanPercent(v float64) bool {
	return v >= 0 && v <= 100 && cachePlanPrecision(v, 2)
}

func (p *CachePlan) normalize(global bool) error {
	switch p.Mode {
	case "off", "custom":
	case "inherit":
		if global {
			return errors.New("the global cache plan cannot inherit")
		}
	default:
		return errors.New("invalid cache plan mode")
	}
	if global && (p.DynamicEnabled || p.ShowToUsers) {
		return errors.New("dynamic_enabled and show_to_users are group-only options")
	}
	if !cachePlanPercent(p.TargetPct) || !cachePlanPercent(p.LossPct) {
		return errors.New("target_pct and loss_pct must be between 0 and 100 with at most two decimal places")
	}
	if !cachePlanPercent(p.MarginPct) || p.MarginPct >= 100 {
		return errors.New("margin_pct must be at least 0 and below 100 with at most two decimal places")
	}
	if p.WindowHours != 1 && p.WindowHours != 24 && p.WindowHours != 168 {
		return errors.New("window_hours must be 1, 24 or 168")
	}
	if p.UpstreamMultiplier <= 0 || !cachePlanPrecision(p.UpstreamMultiplier, 6) {
		return errors.New("upstream_multiplier must be positive with at most six decimal places")
	}
	if p.ModelTargets == nil {
		return errors.New("model_targets must be an object")
	}
	names := make(map[string]bool, len(p.ModelTargets))
	targets := make(map[string]float64, len(p.ModelTargets))
	for raw, value := range p.ModelTargets {
		name := strings.TrimSpace(raw)
		if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 255 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			return errors.New("invalid model ID")
		}
		key := strings.ToLower(name)
		if names[key] {
			return errors.New("duplicate model ID")
		}
		if !cachePlanPercent(value) {
			return errors.New("model targets must be between 0 and 100 with at most two decimal places")
		}
		names[key] = true
		targets[name] = value
	}
	p.ModelTargets = targets
	return nil
}

// The production group repository checks all non-deleted IDs in one query.
func (s *SettingService) cachePlanGroups(ctx context.Context, ids []int64) (map[int64]bool, error) {
	if s.defaultSubGroupReader == nil {
		return nil, errors.New("cache plan group reader is unavailable")
	}
	if batch, ok := s.defaultSubGroupReader.(groupExistenceBatchReader); ok {
		return batch.ExistsByIDs(ctx, ids)
	}
	exists := make(map[int64]bool, len(ids))
	for _, id := range ids {
		group, err := s.defaultSubGroupReader.GetByID(ctx, id)
		if errors.Is(err, ErrGroupNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		exists[id] = group != nil
	}
	return exists, nil
}

func (s *SettingService) checkCachePlanScope(ctx context.Context, groupID int64) error {
	if groupID == 0 {
		return nil
	}
	if groupID < 0 {
		return infraerrors.BadRequest("INVALID_GROUP_ID", "invalid group ID")
	}
	exists, err := s.cachePlanGroups(ctx, []int64{groupID})
	if err != nil {
		return err
	}
	if !exists[groupID] {
		return ErrGroupNotFound
	}
	return nil
}

func storedCachePlan(values map[string]string, groupID int64) (CachePlan, error) {
	raw, found := values[cachePlanKey(groupID)]
	if !found {
		p := defaultCachePlan()
		if groupID != 0 {
			p.Mode = "inherit"
		}
		return p, nil
	}
	var p CachePlan
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return CachePlan{}, fmt.Errorf("decode stored cache plan: %w", err)
	}
	if err := p.normalize(groupID == 0); err != nil {
		return CachePlan{}, fmt.Errorf("invalid stored cache plan: %w", err)
	}
	return p, nil
}

func (s *SettingService) cachePlanDefaults(ctx context.Context) (CachePlan, error) {
	values, err := s.settingRepo.GetMultiple(ctx, []string{cachePlanDefaultKey})
	if err != nil {
		return CachePlan{}, err
	}
	return storedCachePlan(values, 0)
}

func (s *SettingService) GetCachePlan(ctx context.Context, groupID int64) (CachePlanSettings, error) {
	if err := s.checkCachePlanScope(ctx, groupID); err != nil {
		return CachePlanSettings{}, err
	}
	keys := []string{cachePlanDefaultKey}
	if groupID != 0 {
		keys = append(keys, cachePlanKey(groupID))
	}
	values, err := s.settingRepo.GetMultiple(ctx, keys)
	if err != nil {
		return CachePlanSettings{}, err
	}
	defaults, err := storedCachePlan(values, 0)
	if err != nil {
		return CachePlanSettings{}, err
	}
	plan := defaults
	if groupID != 0 {
		plan, err = storedCachePlan(values, groupID)
		if err != nil {
			return CachePlanSettings{}, err
		}
	}
	return CachePlanSettings{Plan: plan.resolve(defaults), Defaults: defaults}, nil
}

func (s *SettingService) SetCachePlan(ctx context.Context, groupID int64, plan CachePlan) (CachePlanSettings, error) {
	if err := plan.normalize(groupID == 0); err != nil {
		return CachePlanSettings{}, infraerrors.BadRequest("INVALID_CACHE_PLAN", err.Error())
	}
	if err := s.checkCachePlanScope(ctx, groupID); err != nil {
		return CachePlanSettings{}, err
	}
	defaults := plan
	if groupID != 0 {
		var err error
		defaults, err = s.cachePlanDefaults(ctx)
		if err != nil {
			return CachePlanSettings{}, err
		}
		// Never persist a snapshot of global model targets as group overrides.
		plan = plan.resolve(defaultCachePlan())
	}
	data, err := json.Marshal(plan)
	if err != nil {
		return CachePlanSettings{}, err
	}
	if err = s.settingRepo.Set(ctx, cachePlanKey(groupID), string(data)); err != nil {
		return CachePlanSettings{}, err
	}
	return CachePlanSettings{Plan: plan.resolve(defaults), Defaults: defaults}, nil
}

// GetGroupCachePlanPreviews receives only IDs already visible to the caller. Read
// the shared defaults only if a visible, explicitly opted-in group inherits them.
func (s *SettingService) GetGroupCachePlanPreviews(ctx context.Context, groupIDs []int64) (map[int64]CachePlanPreview, error) {
	result := make(map[int64]CachePlanPreview)
	keys := make([]string, 0, len(groupIDs))
	ids := make(map[int64]bool, len(groupIDs))
	for _, id := range groupIDs {
		if id > 0 && !ids[id] {
			ids[id] = true
			keys = append(keys, cachePlanKey(id))
		}
	}
	if len(keys) == 0 {
		return result, nil
	}
	values, err := s.settingRepo.GetMultiple(ctx, keys)
	if err != nil {
		return nil, err
	}
	plans := make(map[int64]CachePlan)
	candidates := make([]int64, 0, len(values))
	for id := range ids {
		if _, found := values[cachePlanKey(id)]; !found {
			continue
		}
		plan, err := storedCachePlan(values, id)
		if err != nil {
			slog.Warn("ignoring invalid cache plan preview", "group_id", id, "error", err)
			continue
		}
		if plan.Mode != "off" && plan.ShowToUsers {
			plans[id] = plan
			candidates = append(candidates, id)
		}
	}
	if len(candidates) == 0 {
		return result, nil
	}
	exists, err := s.cachePlanGroups(ctx, candidates)
	if err != nil {
		return nil, err
	}
	var defaults CachePlan
	for id, plan := range plans {
		if !exists[id] {
			continue
		}
		if plan.Mode == "inherit" {
			if defaults.Mode == "" {
				defaults, err = s.cachePlanDefaults(ctx)
				if err != nil {
					return nil, err
				}
			}
			if defaults.Mode != "custom" {
				continue
			}
			plan = plan.resolve(defaults)
		}
		result[id] = CachePlanPreview{
			TargetPct: plan.TargetPct, ModelTargets: plan.ModelTargets, IncludeWrites: plan.IncludeWrites,
			DynamicEnabled: plan.DynamicEnabled, WindowHours: plan.WindowHours,
		}
	}
	return result, nil
}
