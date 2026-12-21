package usagestats

import (
	"context"
	"time"
)

type localUsageKey struct{}

// WithLocalUsage selects a read-only account of all stored usage logs. It does
// not change publication status or authorize a strict export or reconciliation.
func WithLocalUsage(ctx context.Context) context.Context {
	return context.WithValue(ctx, localUsageKey{}, true)
}

// WithVerifiedUsage keeps billing quarantines in strict reads, even when the
// caller also requested a local display in the same context.
func WithVerifiedUsage(ctx context.Context) context.Context {
	return context.WithValue(ctx, localUsageKey{}, false)
}

func IsLocalUsage(ctx context.Context) bool {
	return ctx.Value(localUsageKey{}) == true
}

// Intervals are half-open. A missing reason means the entire segment is covered.
type UsageCoverageSegment struct {
	Start  time.Time `json:"start_time"`
	End    time.Time `json:"end_time"`
	Reason string    `json:"reason_code,omitempty"`
	Date   string    `json:"date,omitempty"`
}

// SafeFrom is the last blocking boundary before clipping to the requested window.
// It is absent for a configuration error, where the next safe time is unknown.
type UsageStatsCoverage struct {
	// In local results Excluded identifies intervals excluded from verification,
	// not from the displayed sums.
	Basis              string                 `json:"basis,omitempty"`
	Timezone           string                 `json:"timezone"`
	RawSafeFrom        *time.Time             `json:"raw_safe_from,omitempty"`
	SafeFrom           *time.Time             `json:"safe_from,omitempty"`
	BillingReviewUntil *time.Time             `json:"billing_review_until,omitempty"`
	Segments           []UsageCoverageSegment `json:"segments"`
	Covered            []UsageCoverageSegment `json:"covered"`
	Excluded           []UsageCoverageSegment `json:"excluded"`
	Generation         int64                  `json:"-"`
}

// ReadCoveredTrend uses raw, half-open reads so a bucket crossing a gap can
// never include excluded data. Two spans can share the same local date label.
func ReadCoveredTrend(ctx context.Context, coverage *UsageStatsCoverage, read func(context.Context, time.Time, time.Time) ([]TrendDataPoint, error)) ([]TrendDataPoint, error) {
	ctx = WithExactDashboardZone(ctx, coverage.Timezone)
	points := make([]TrendDataPoint, 0)
	for i, span := range coverage.Covered {
		part, err := read(ctx, span.Start, span.End)
		if err != nil {
			return nil, err
		}
		for j := range part {
			part[j].CoverageIndex = i + 1
		}
		points = append(points, part...)
	}
	return points, nil
}
