//go:build unit

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestDashboardGapReturnsCoverage(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db := review29DB(t)
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET raw_safe_from='2026-12-15 00:00+08';
        INSERT INTO usage_stats_repair_days(timezone_name,day_start,day_end,state,generation,reason_code)
        VALUES ('Asia/Shanghai','2026-12-20 00:00+08','2026-12-21 00:00+08','quarantine',2,'billing_usage_gap')`)
	end := time.Date(2026, 12, 21, 15, 5, 8, 276000000, timezone.Location())
	repo := newUsageLogRepositoryWithSQL(nil, db)
	err := repo.CheckUsageStatsAvailable(context.Background(), end.Add(-24*time.Hour), end)
	require.ErrorIs(t, err, service.ErrUsageStatsIncomplete)
	coverage := service.UsageStatsErrorCoverage(err)
	require.NotNil(t, coverage, "strict errors must explain partial coverage")
	require.Len(t, coverage.Segments, 2)
	require.Len(t, coverage.Excluded, 1)
	require.Equal(t, "billing_usage_gap", coverage.Excluded[0].Reason)
	require.Equal(t, "2026-12-20", coverage.Excluded[0].Date)
	require.Equal(t, end.Add(-24*time.Hour), coverage.Excluded[0].Start)
	require.Equal(t, timezone.StartOfDay(end), coverage.Excluded[0].End)
	require.Equal(t, coverage.Excluded[0].End, *coverage.SafeFrom)
	require.Equal(t, coverage.Excluded[0].End, coverage.Covered[0].Start)
	require.Equal(t, end, coverage.Covered[0].End)
}

func TestUsageStatsCoverageBoundaries(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db := review29DB(t)
	repo := newUsageLogRepositoryWithSQL(nil, db)
	ctx := context.Background()
	boundary := time.Date(2026, 12, 15, 0, 0, 0, 0, timezone.Location())
	gap := boundary.AddDate(0, 0, 5)
	next := gap.AddDate(0, 0, 1)
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET raw_safe_from='2026-12-15 00:00+08';
 INSERT INTO usage_stats_repair_days(timezone_name,day_start,day_end,state,generation,reason_code) VALUES
 ('Asia/Shanghai','2026-12-20 00:00+08','2026-12-21 00:00+08','quarantine',2,'billing_usage_gap'),
 ('Asia/Shanghai','2026-12-18 00:00+08','2026-12-19 00:00+08','quarantine',1,'dashboard_accepted_existing')`)
	for _, tc := range []struct {
		name       string
		start, end time.Time
		raw        bool
		reasons    []string
	}{
		{"full", boundary, boundary.Add(time.Hour), true, []string{""}},
		{"ends at gap", gap.Add(-time.Hour), gap, true, []string{""}},
		{"1ms before", gap.Add(-time.Hour), gap.Add(time.Millisecond), true, []string{"", "billing_usage_gap"}},
		{"1ms after", next.Add(-time.Millisecond), next.Add(time.Hour), true, []string{"billing_usage_gap", ""}},
		{"ends at next midnight", gap, next, true, []string{"billing_usage_gap"}},
		{"starts at next midnight", next, next.Add(time.Hour), true, []string{""}},
		{"multiple", boundary.Add(-time.Hour), next.Add(time.Hour), true, []string{"raw_history_incomplete", "", "dashboard_accepted_existing", "", "billing_usage_gap", ""}},
		{"aggregate before retention", boundary.Add(-time.Hour), boundary.Add(time.Hour), false, []string{""}},
		{"quarantined aggregate", gap, next, false, []string{"billing_usage_gap"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := repo.UsageStatsCoverage(ctx, tc.start, tc.end, tc.raw)
			require.NoError(t, err)
			require.Equal(t, boundary, *c.RawSafeFrom)
			require.Len(t, c.Segments, len(tc.reasons))
			cursor := tc.start
			for i, part := range c.Segments {
				require.Equal(t, cursor, part.Start)
				require.True(t, part.End.After(cursor))
				require.Equal(t, tc.reasons[i], part.Reason)
				cursor = part.End
			}
			require.Equal(t, tc.end, cursor)
			require.Equal(t, len(c.Segments), len(c.Covered)+len(c.Excluded))
			if tc.name == "1ms before" {
				require.Equal(t, next, *c.SafeFrom)
			}
		})
	}
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET timezone_name='UTC'`)
	c, err := repo.UsageStatsCoverage(ctx, gap, next, false)
	require.NoError(t, err)
	require.Equal(t, "timezone_mismatch", c.Excluded[0].Reason)
	require.Nil(t, c.SafeFrom)
	require.Empty(t, c.Covered)
	review29Exec(t, db, `DELETE FROM usage_stats_repair_control`)
	c, err = repo.UsageStatsCoverage(ctx, gap, next, true)
	require.NoError(t, err)
	require.Equal(t, "control_missing", c.Excluded[0].Reason)
	require.Nil(t, c.SafeFrom)
	require.Empty(t, c.Covered)
}

func TestCoverageOverlappingReasonsAndFailedRepair(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db := review29DB(t)
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET raw_safe_from='2026-12-20 15:00+08';
 INSERT INTO usage_stats_repair_days(timezone_name,day_start,day_end,state,generation,reason_code,attempts) VALUES
 ('Asia/Shanghai','2026-12-20 00:00+08','2026-12-21 00:00+08','quarantine',2,'billing_usage_gap',0),
 ('UTC','2026-12-20 00:00+00','2026-12-21 00:00+00','quarantine',1,'timezone_changed',0),
 ('Asia/Shanghai','2026-12-22 00:00+08','2026-12-23 00:00+08','quarantine',1,'pq: internal query details',100)`)
	start := time.Date(2026, 12, 19, 0, 0, 0, 0, timezone.Location())
	c, err := newUsageLogRepositoryWithSQL(nil, db).UsageStatsCoverage(context.Background(), start, start.AddDate(0, 0, 4), true)
	require.NoError(t, err)
	var reasons []string
	for _, s := range c.Segments {
		reasons = append(reasons, s.Reason)
	}
	require.Equal(t, []string{"raw_history_incomplete", "billing_usage_gap", "timezone_changed", "", "repair_failed"}, reasons)
	require.Len(t, c.Covered, 1)
	require.Equal(t, 16*time.Hour, c.Covered[0].End.Sub(c.Covered[0].Start))
}
