package repository

import (
	"context"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *usageLogRepository) WithUserUsageStatsSnapshot(ctx context.Context, userID, apiKeyID int64, start, end time.Time, read func(service.UsageLogRepository) error) error {
	return r.WithUserUsageCoverage(usagestats.WithVerifiedUsage(ctx), userID, apiKeyID, start, end, func(snapshot service.UserUsageSnapshot) error {
		if len(snapshot.Coverage.Excluded) > 0 {
			return service.NewUsageStatsIncompleteError(snapshot.Coverage)
		}
		return read(snapshot.Repository)
	})
}

// The registration date proves that no request before it can belong to this
// user or key. The earliest surviving usage log cannot establish that bound.
func (r *usageLogRepository) WithUserUsageCoverage(ctx context.Context, userID, apiKeyID int64, start, end time.Time, read func(service.UserUsageSnapshot) error) error {
	return r.readUsageStatsSnapshot(ctx, func(snapshot *usageLogRepository) error {
		var created time.Time
		query, args := "SELECT created_at FROM users WHERE id=$1", []any{userID}
		if apiKeyID > 0 {
			query, args = "SELECT created_at FROM api_keys WHERE user_id=$1 AND id=$2", []any{userID, apiKeyID}
		}
		if err := scanSingleRow(ctx, snapshot.sql, query, args, &created); err != nil {
			return err
		}
		from := start
		if created.After(start) && created.Before(end) {
			from = created.In(start.Location())
		}
		coverage, err := snapshot.UsageStatsCoverage(ctx, from, end, true)
		if err != nil {
			return err
		}
		// Keep the original chart axis even when registration narrows SQL reads.
		// Configuration errors mark the whole window as unverified.
		if !created.Before(end) {
			from = end
		}
		switch {
		case coverage.RawSafeFrom == nil:
			coverage.Segments[0].Start = start
			coverage.Segments[0].Date = start.Format(time.DateOnly)
			coverage.Excluded = coverage.Segments
		case !created.Before(end):
			coverage.Segments = []usagestats.UsageCoverageSegment{{Start: start, End: end}}
			coverage.Covered = coverage.Segments
			coverage.Excluded = []usagestats.UsageCoverageSegment{}
			coverage.SafeFrom = nil
			coverage.BillingReviewUntil = nil
		case start.Before(from) && coverage.Segments[0].Reason == "":
			coverage.Segments[0].Start = start
			coverage.Covered[0].Start = start
		case start.Before(from):
			empty := usagestats.UsageCoverageSegment{Start: start, End: from}
			coverage.Segments = append([]usagestats.UsageCoverageSegment{empty}, coverage.Segments...)
			coverage.Covered = append([]usagestats.UsageCoverageSegment{empty}, coverage.Covered...)
		}
		readSection := func(query func() error) error {
			// A failed SQL statement aborts the whole PostgreSQL transaction unless
			// rolled back to a savepoint before reading the next requested section.
			if _, err := snapshot.sql.ExecContext(ctx, "SAVEPOINT usage_section"); err != nil {
				return err
			}
			err := query()
			if err != nil {
				if _, rollbackErr := snapshot.sql.ExecContext(ctx, "ROLLBACK TO SAVEPOINT usage_section"); rollbackErr != nil {
					return errors.Join(err, rollbackErr)
				}
			}
			_, releaseErr := snapshot.sql.ExecContext(ctx, "RELEASE SAVEPOINT usage_section")
			return errors.Join(err, releaseErr)
		}
		return read(service.UserUsageSnapshot{Repository: snapshot, Coverage: coverage, Start: from, ReadSection: readSection})
	})
}
