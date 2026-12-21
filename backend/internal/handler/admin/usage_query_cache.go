package admin

import (
	"context"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// 与 dashboard 查询缓存同款:30s TTL 进程内缓存,仅服务 /admin/usage/stats 读路径。
var usageStatsCache = newSnapshotCache(30 * time.Second)

type usageStatsCacheKeyData struct {
	StartTime             string `json:"start_time"`
	EndTime               string `json:"end_time"`
	UserID                int64  `json:"user_id"`
	APIKeyID              int64  `json:"api_key_id"`
	AccountID             int64  `json:"account_id"`
	GroupID               int64  `json:"group_id"`
	Model                 string `json:"model"`
	BillingMode           string `json:"billing_mode"`
	RequestType           *int16 `json:"request_type"`
	Stream                *bool  `json:"stream"`
	NativeCompactionV2    *bool  `json:"native_compaction_v2"`
	BillingType           *int8  `json:"billing_type"`
	UpstreamModelMismatch *bool  `json:"upstream_model_mismatch"`
}

func usageStatsCacheKey(filters usagestats.UsageLogFilters) string {
	start := ""
	if filters.StartTime != nil {
		start = filters.StartTime.UTC().Format(time.RFC3339Nano)
	}
	end := ""
	if filters.EndTime != nil {
		end = filters.EndTime.UTC().Format(time.RFC3339Nano)
	}
	return mustMarshalDashboardCacheKey(usageStatsCacheKeyData{
		StartTime:             start,
		EndTime:               end,
		UserID:                filters.UserID,
		APIKeyID:              filters.APIKeyID,
		AccountID:             filters.AccountID,
		GroupID:               filters.GroupID,
		Model:                 filters.Model,
		BillingMode:           filters.BillingMode,
		RequestType:           filters.RequestType,
		Stream:                filters.Stream,
		NativeCompactionV2:    filters.NativeCompactionV2,
		BillingType:           filters.BillingType,
		UpstreamModelMismatch: filters.UpstreamModelMismatch,
	})
}

func (h *UsageHandler) getStatsCached(ctx context.Context, filters usagestats.UsageLogFilters) (stats *usagestats.UsageStats, hit bool, err error) {
	err = h.usageService.WithAdminStatsCoverage(ctx, filters, func(snapshot *service.UsageService, coverage *usagestats.UsageStatsCoverage) error {
		filters.RequireComplete = coverage == nil // Coverage has already been read in this transaction.
		if coverage != nil && coverage.Basis == "local" {
			var readErr error
			stats, readErr = snapshot.GetStatsWithFilters(ctx, filters)
			if readErr != nil {
				return readErr
			}
			stats.UsageBasis, stats.UsageCoverage = coverage.Basis, coverage
			return nil
		}
		key := usagePublicationCacheKey(usageStatsCacheKey(filters), coverage)
		entry, found, err := usageStatsCache.GetOrLoad(key, func() (any, error) { return snapshot.GetStatsWithFilters(ctx, filters) })
		if err != nil {
			return err
		}
		hit = found
		stats, err = snapshotPayloadAs[*usagestats.UsageStats](entry.Payload)
		return err
	})
	return stats, hit, err
}
