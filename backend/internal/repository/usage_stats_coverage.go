package repository

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// Only these codes may be published. A failed repair stores its internal
// error text in reason_code. The order also resolves overlapping exclusions.
var usageGapReasons = []string{"billing_usage_gap", "timezone_changed", "day_end_mismatch", "dashboard_accepted_existing", "repair_failed", "quarantine", "raw_history_incomplete"}

// DashboardPublicationCurrent guards an already cached complete summary.
// A new quarantine can precede a control-generation change.
func (r *usageLogRepository) DashboardPublicationCurrent(ctx context.Context, generation int64) (bool, error) {
	var current bool
	err := scanSingleRow(ctx, r.sql, `SELECT EXISTS (SELECT FROM usage_stats_repair_control WHERE id=1 AND timezone_name=$1 AND generation=$2)
  AND NOT EXISTS (SELECT FROM usage_stats_repair_days WHERE state='quarantine')`, []any{timezone.Name(), generation}, &current)
	return current, err
}

// UsageStatsCoverage reads control and exclusions in one statement. Callers that
// also read chart data use the same repeatable-read transaction for both.
func (r *usageLogRepository) UsageStatsCoverage(ctx context.Context, start, end time.Time, raw bool) (*usagestats.UsageStatsCoverage, error) {
	c, gaps, err := r.usageCoverageGaps(ctx, start, end)
	if err != nil || c.RawSafeFrom == nil {
		return c, err
	}
	if raw && start.Before(*c.RawSafeFrom) {
		gaps = append(gaps, usagestats.UsageCoverageSegment{Start: start, End: *c.RawSafeFrom, Reason: "raw_history_incomplete"})
	}
	splitUsageCoverage(c, start, end, gaps)
	return c, nil
}

func (r *usageLogRepository) usageCoverageGaps(ctx context.Context, start, end time.Time) (c *usagestats.UsageStatsCoverage, gaps []usagestats.UsageCoverageSegment, err error) {
	rows, err := r.sql.QueryContext(ctx, `SELECT c.timezone_name, c.raw_safe_from, c.generation,
 d.day_start, d.day_end, COALESCE(d.reason_code,''), COALESCE(d.attempts,0),
 CASE WHEN d.reason_code='billing_usage_gap' AND d.timezone_name=c.timezone_name THEN `+rebuiltUsageDaySQL+` ELSE false END
 FROM usage_stats_repair_control c
 LEFT JOIN usage_stats_repair_days d ON d.state='quarantine' AND d.day_start < $2 AND d.day_end > $1
 WHERE c.id=1`, start, end)
	if err != nil {
		return nil, nil, err
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			c, gaps, err = nil, nil, errors.Join(err, closeErr)
		}
	}()
	zone := start.Location()
	c = &usagestats.UsageStatsCoverage{Timezone: zone.String(), Covered: []usagestats.UsageCoverageSegment{}, Excluded: []usagestats.UsageCoverageSegment{}}
	if usagestats.IsLocalUsage(ctx) {
		c.Basis = "local"
	}
	var configured string
	var boundary time.Time
	for rows.Next() {
		var from, to sql.NullTime
		var reason string
		var attempts int
		var rebuilt bool
		if err := rows.Scan(&configured, &boundary, &c.Generation, &from, &to, &reason, &attempts, &rebuilt); err != nil {
			return nil, nil, err
		}
		if rebuilt && c.Basis == "local" && configured == timezone.Name() {
			if c.BillingReviewUntil == nil || c.BillingReviewUntil.Before(to.Time) {
				until := to.Time.In(zone)
				c.BillingReviewUntil = &until
			}
			continue
		}
		if from.Valid {
			if !slices.Contains(usageGapReasons, reason) {
				reason = "quarantine"
				if attempts >= service.UsageStatsRepairMaxAttempts {
					reason = "repair_failed"
				}
			}
			gaps = append(gaps, usagestats.UsageCoverageSegment{Start: from.Time.In(zone), End: to.Time.In(zone), Reason: reason})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	if configured != timezone.Name() || configured == "" {
		reason := "timezone_mismatch"
		if configured == "" {
			reason = "control_missing"
		}
		c.Segments = []usagestats.UsageCoverageSegment{{Start: start, End: end, Reason: reason, Date: start.Format(time.DateOnly)}}
		c.Excluded = c.Segments
		return c, nil, nil
	}
	boundary = boundary.In(zone)
	c.RawSafeFrom = &boundary
	return c, gaps, nil
}

// Intervals from a prior configured timezone can overlap, as can the raw
// retention boundary and a quarantined day. Sweep their endpoints, preferring
// a specific reconciliation reason to a generic retention gap.
func splitUsageCoverage(c *usagestats.UsageStatsCoverage, start, end time.Time, gaps []usagestats.UsageCoverageSegment) {
	type event struct {
		at     time.Time
		reason string
		delta  int
	}
	events := make([]event, 0, 2*len(gaps)+1)
	for _, g := range gaps {
		if c.SafeFrom == nil || c.SafeFrom.Before(g.End) {
			safeFrom := g.End
			c.SafeFrom = &safeFrom
		}
		if g.Start.Before(start) {
			g.Start = start
		}
		if g.End.After(end) {
			g.End = end
		}
		events = append(events, event{g.Start, g.Reason, 1}, event{g.End, g.Reason, -1})
	}
	events = append(events, event{at: end})
	slices.SortFunc(events, func(a, b event) int { return a.at.Compare(b.at) })
	active := make(map[string]int)
	cursor := start
	for _, e := range events {
		if cursor.Before(e.at) {
			reason := ""
			for _, key := range usageGapReasons {
				if active[key] > 0 {
					reason = key
					break
				}
			}
			part := usagestats.UsageCoverageSegment{Start: cursor, End: e.at, Reason: reason}
			if reason != "" {
				part.Date = cursor.Format(time.DateOnly)
			}
			// A lower-priority overlap must not split one quarantine into multiple notices.
			last := len(c.Segments) - 1
			if last >= 0 && c.Segments[last].Reason == reason && c.Segments[last].Date == part.Date {
				c.Segments[last].End = e.at
			} else {
				c.Segments = append(c.Segments, part)
			}
			cursor = e.at
		}
		active[e.reason] += e.delta
		if active[e.reason] == 0 {
			delete(active, e.reason)
		}
	}
	for _, part := range c.Segments {
		if part.Reason == "" {
			c.Covered = append(c.Covered, part)
		} else {
			c.Excluded = append(c.Excluded, part)
		}
	}
}
