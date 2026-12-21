package service

import (
	"context"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
)

type usageStatsIncompleteError struct {
	coverage *usagestats.UsageStatsCoverage
}

func (e *usageStatsIncompleteError) Error() string { return ErrUsageStatsIncomplete.Error() }
func (e *usageStatsIncompleteError) Unwrap() error { return ErrUsageStatsIncomplete }

// NewUsageStatsIncompleteError keeps the strict error contract while describing
// the gaps from the same snapshot that refused the read.
func NewUsageStatsIncompleteError(coverage *usagestats.UsageStatsCoverage) error {
	return &usageStatsIncompleteError{coverage: coverage}
}

func UsageStatsErrorCoverage(err error) *usagestats.UsageStatsCoverage {
	var incomplete *usageStatsIncompleteError
	if errors.As(err, &incomplete) {
		return incomplete.coverage
	}
	return nil
}

// WithAdminStatsCoverage checks the window before any calendar cache lookup.
// A miss reads its values in the same snapshot as the cache version.
func (s *UsageService) WithAdminStatsCoverage(ctx context.Context, filters usagestats.UsageLogFilters, read func(*UsageService, *usagestats.UsageStatsCoverage) error) error {
	repo, ok := s.usageRepo.(interface {
		WithUsageStatsSnapshot(context.Context, func(UsageLogRepository) error) error
	})
	if !ok {
		return read(s, nil)
	}
	return repo.WithUsageStatsSnapshot(ctx, func(snapshot UsageLogRepository) error {
		coverage, err := checkRawUsageCoverage(ctx, snapshot, *filters.StartTime, *filters.EndTime, !usagestats.IsLocalUsage(ctx))
		if err != nil {
			return err
		}
		return read(&UsageService{usageRepo: snapshot}, coverage)
	})
}

func checkRawUsageCoverage(ctx context.Context, source UsageLogRepository, start, end time.Time, requireComplete bool) (*usagestats.UsageStatsCoverage, error) {
	if requireComplete {
		ctx = usagestats.WithVerifiedUsage(ctx)
	}
	repo, ok := source.(interface {
		UsageStatsCoverage(context.Context, time.Time, time.Time, bool) (*usagestats.UsageStatsCoverage, error)
	})
	if !ok {
		if strict, ok := source.(interface {
			CheckUsageStatsAvailable(context.Context, time.Time, time.Time) error
		}); ok {
			return nil, strict.CheckUsageStatsAvailable(ctx, start, end)
		}
		return nil, ErrUsageStatsIncomplete
	}
	coverage, err := repo.UsageStatsCoverage(ctx, start, end, true)
	if err != nil {
		return nil, err
	}
	if requireComplete && len(coverage.Excluded) > 0 {
		return coverage, NewUsageStatsIncompleteError(coverage)
	}
	return coverage, nil
}
