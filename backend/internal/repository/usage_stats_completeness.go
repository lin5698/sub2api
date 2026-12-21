package repository

import (
	"context"
	"database/sql"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// Watermark, quarantine and statistics must describe the same committed state.
func (r *usageLogRepository) readUsageStatsSnapshot(ctx context.Context, read func(*usageLogRepository) error) error {
	db, ok := r.sql.(*sql.DB)
	if !ok {
		return read(r) // A caller-owned transaction keeps its own isolation contract.
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := read(&usageLogRepository{sql: tx}); err != nil {
		return err
	}
	return tx.Commit()
}

// CheckUsageStatsAvailable is used before dashboard raw chart sections. Raw
// retention gaps and quarantine must remain visible even for filtered charts.
func (r *usageLogRepository) CheckUsageStatsAvailable(ctx context.Context, start, end time.Time) error {
	return r.requireUsageStatsCoverage(ctx, start, end, true)
}

func (r *usageLogRepository) requireUsageStatsCoverage(ctx context.Context, start, end time.Time, raw bool) error {
	coverage, err := r.UsageStatsCoverage(usagestats.WithVerifiedUsage(ctx), start, end, raw)
	if err != nil {
		return err
	}
	if len(coverage.Excluded) > 0 {
		return service.NewUsageStatsIncompleteError(coverage)
	}
	return nil
}

// WithUsageStatsSnapshot keeps dashboard section checks and their data reads in
// the same repeatable-read transaction, including raw model/user chart queries.
func (r *usageLogRepository) WithUsageStatsSnapshot(ctx context.Context, read func(service.UsageLogRepository) error) error {
	return r.readUsageStatsSnapshot(ctx, func(snapshot *usageLogRepository) error { return read(snapshot) })
}

// Existing published buckets are preserved on incomplete days, but must not be
// presented as current totals. A later safe range remains independently readable.
func (r *usageLogRepository) requireUsageStatsAvailable(ctx context.Context, start, end time.Time) error {
	return r.requireUsageStatsCoverage(ctx, start, end, false)
}
