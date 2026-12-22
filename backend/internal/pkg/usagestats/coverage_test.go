package usagestats

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestReadCoveredTrendKeepsBucketIdentity(t *testing.T) {
	start := time.Date(2026, 12, 20, 1, 0, 0, 0, time.UTC)
	coverage := &UsageStatsCoverage{Timezone: "UTC", Covered: []UsageCoverageSegment{
		{Start: start, End: start.Add(time.Hour)},
		{Start: start.Add(4 * time.Hour), End: start.Add(5 * time.Hour)},
	}}
	var reads []UsageCoverageSegment
	points, err := ReadCoveredTrend(context.Background(), coverage, func(ctx context.Context, a, b time.Time) ([]TrendDataPoint, error) {
		zone, exact := ExactDashboardZone(ctx)
		require.True(t, exact)
		require.Equal(t, "UTC", zone)
		reads = append(reads, UsageCoverageSegment{Start: a, End: b})
		return []TrendDataPoint{{Date: a.Format(time.DateOnly), Requests: 1}}, nil
	})
	require.NoError(t, err)
	require.Equal(t, coverage.Covered, reads)
	require.Equal(t, []TrendDataPoint{{Date: "2026-12-20", Requests: 1, CoverageIndex: 1}, {Date: "2026-12-20", Requests: 1, CoverageIndex: 2}}, points)
	failure := errors.New("read failed")
	points, err = ReadCoveredTrend(context.Background(), coverage, func(ctx context.Context, a, b time.Time) ([]TrendDataPoint, error) {
		if a.Equal(start) {
			return []TrendDataPoint{{Requests: 1}}, nil
		}
		return nil, failure
	})
	require.ErrorIs(t, err, failure)
	require.Nil(t, points)
}
