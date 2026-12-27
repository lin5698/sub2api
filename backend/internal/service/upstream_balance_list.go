package service

import (
	"context"
	"math"
)

// List is a local read, even on a cache miss. It never decrypts tokens or
// contacts an upstream. Grouping is scoped to the server-filtered account set.
func (s *UpstreamBalanceService) List(ctx context.Context, accounts []Account) (*UpstreamBalanceList, error) {
	result := &UpstreamBalanceList{Items: make([]UpstreamBalanceItem, len(accounts))}
	if len(accounts) == 0 {
		return result, nil
	}
	ids := make([]int64, len(accounts))
	for i := range accounts {
		ids[i] = accounts[i].ID
	}
	configs, err := s.repo.Configs(ctx, ids)
	if err != nil {
		return nil, err
	}
	groups := make(map[string][]int)
	keys := make([]string, 0, len(configs))
	for i := range accounts {
		a := &accounts[i]
		cfg := configs[a.ID]
		item := &result.Items[i]
		*item = UpstreamBalanceItem{AccountID: a.ID, Name: a.Name, AccountType: a.Type, Platform: a.Platform, SourceID: a.ID, Shared: 1,
			Templates: upstreamBalanceTemplates(a), Template: cfg.Template, Threshold: cfg.Threshold, IntervalMinutes: cfg.IntervalMinutes,
			Version: cfg.Version, UserID: cfg.UserID, State: "off"}
		if len(item.Templates) == 0 {
			item.Templates = []string{}
			item.State = "unsupported"
		} else {
			base := upstreamBalanceBaseURL(a, item.Templates[0])
			item.Source = balanceSourceHost(base)
			if item.Templates[0] == "sub2api" {
				item.TargetRevision = balanceTargetRevision(a, base)
			}
		}
		if cfg.Template == "" {
			continue
		}
		if !balanceConfigMatches(a, cfg) {
			item.State, item.ErrorCode = "failed", "source_changed"
			continue
		}
		item.HasAccessToken = cfg.Template == "newapi" && cfg.EncryptedToken != ""
		if _, ok := groups[cfg.SourceKey]; !ok {
			keys = append(keys, cfg.SourceKey)
		}
		groups[cfg.SourceKey] = append(groups[cfg.SourceKey], i)
	}
	if len(keys) == 0 {
		return result, nil
	}
	snapshots, err := s.repo.Snapshots(ctx, keys)
	if err != nil {
		return nil, err
	}
	// Add each wallet once, at its native numeric value (1 CNY = 1 USD =
	// 1 quota unit). Keep actual zero distinct from no confirmed wallets.
	var total, compensation float64
	for _, key := range keys {
		members := groups[key]
		first := ids[members[0]]
		for _, i := range members[1:] {
			first = min(first, ids[i])
		}
		snap, ok := snapshots[key]
		for _, i := range members {
			item := &result.Items[i]
			item.SourceID, item.Shared, item.State = first, len(members), "pending"
			if ok {
				applyBalanceSnapshot(item, snap)
			}
		}
		if !ok || snap.Reading == nil || snap.Reading.Kind != "wallet" {
			continue
		}
		if snap.ErrorCode != "" || snap.Reading.Amount == nil || snap.SuccessAt == nil {
			result.ExcludedCount++
			continue
		}
		value := *snap.Reading.Amount - compensation
		next := total + value
		if math.IsNaN(next) || math.IsInf(next, 0) {
			return nil, ErrUpstreamBalanceUnavailable
		}
		compensation = (next - total) - value
		total = next
		result.WalletCount++
	}
	if result.WalletCount > 0 {
		result.WalletTotal = &total
	}
	return result, nil
}

func applyBalanceSnapshot(item *UpstreamBalanceItem, snap UpstreamBalanceSnapshot) {
	item.CheckedAt, item.SuccessAt, item.RetryAt = &snap.CheckedAt, snap.SuccessAt, snap.RetryAt
	item.Reading, item.ErrorCode = snap.Reading, snap.ErrorCode
	switch {
	case snap.ErrorCode != "":
		item.State = "failed"
	case snap.Reading == nil || snap.SuccessAt == nil || (snap.Reading.Amount == nil && !snap.Reading.Unlimited):
		item.State, item.ErrorCode = "failed", "invalid_response"
	case snap.Reading.Unlimited:
		item.State = "ok"
	case *snap.Reading.Amount <= 0:
		item.State = "empty"
	case *snap.Reading.Amount < item.Threshold:
		item.State = "low"
	default:
		item.State = "ok"
	}
}
