package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
)

// DashboardDaySummary keeps the control total in PostgreSQL's exact decimal form.
type DashboardDaySummary struct {
	Requests   int64
	Tokens     int64
	ActualCost string
}

// AcceptDashboardDay previews one closed day straddling the retention boundary.
// Supplying the reviewed totals rebuilds just that day's dashboard buckets. The
// day remains quarantined for every reader requiring complete source history.
func AcceptDashboardDay(ctx context.Context, db *sql.DB, day time.Time, expected *DashboardDaySummary) (DashboardDaySummary, error) {
	var summary DashboardDaySummary
	if day.Location().String() != timezone.Name() {
		return summary, errors.New("dashboard day must use the configured timezone")
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: expected == nil})
	if err != nil {
		return summary, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `SELECT set_config('TimeZone', $1, true)`, timezone.Name()); err != nil {
		return summary, err
	}

	query := `SELECT r.day_end, r.reason_code = 'dashboard_accepted_existing' AND r.applied_generation = r.generation
		FROM usage_stats_repair_control c
		JOIN usage_stats_repair_days r ON r.timezone_name = c.timezone_name
		WHERE c.id = 1 AND c.timezone_name = $1 AND r.day_start = $2
			AND r.day_start = r.day_start::date::timestamptz AND r.day_end = (r.day_start::date + 1)::timestamptz
			AND r.day_end <= CURRENT_TIMESTAMP AND r.day_start < c.raw_safe_from AND c.raw_safe_from < r.day_end
			AND r.state = 'quarantine' AND r.reason_code IN ('raw_history_incomplete', 'dashboard_accepted_existing')
			AND NOT EXISTS (SELECT 1 FROM usage_stats_repair_days q
				WHERE q.state = 'quarantine' AND q.day_start < r.day_end AND q.day_end > r.day_start
					AND (q.timezone_name, q.day_start) <> (r.timezone_name, r.day_start))`
	var expectedCost any
	if expected != nil {
		// Match retention lock order. Writes to other days can proceed. The
		// usage_logs triggers advance the locked day generation on later edits.
		if _, err := tx.ExecContext(ctx, "LOCK TABLE ONLY usage_logs IN ACCESS SHARE MODE"); err != nil {
			return summary, err
		}
		query += " FOR SHARE OF c FOR UPDATE OF r"
		expectedCost = expected.ActualCost
	}
	var end time.Time
	var accepted bool
	err = tx.QueryRowContext(ctx, query, timezone.Name(), day).Scan(&end, &accepted)
	if errors.Is(err, sql.ErrNoRows) {
		return summary, errors.New("date is not an eligible closed dashboard boundary day")
	}
	if err != nil {
		return summary, err
	}

	var costMatches bool
	err = tx.QueryRowContext(ctx, `SELECT COUNT(*),
		SUM(input_tokens::bigint + output_tokens + cache_creation_tokens + cache_read_tokens),
		SUM(actual_cost)::text, $3::numeric IS NULL OR SUM(actual_cost) = $3::numeric
		FROM usage_logs WHERE created_at >= $1 AND created_at < $2 HAVING COUNT(*) > 0`,
		day, end, expectedCost).Scan(&summary.Requests, &summary.Tokens, &summary.ActualCost, &costMatches)
	if errors.Is(err, sql.ErrNoRows) {
		return summary, errors.New("no surviving usage logs for the selected day")
	}
	if err != nil {
		return summary, err
	}
	if expected == nil {
		return summary, tx.Commit()
	}
	if summary.Requests != expected.Requests || summary.Tokens != expected.Tokens || !costMatches {
		return summary, errors.New("dashboard totals differ from the reviewed values; preview the day again")
	}
	if !accepted {
		repo := newDashboardAggregationRepositoryWithSQL(tx)
		if err := repo.recomputeRangeInTx(ctx, day, end, day, end); err != nil {
			return summary, fmt.Errorf("rebuild dashboard day: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE usage_stats_repair_days
			SET reason_code = 'dashboard_accepted_existing', applied_generation = generation, updated_at = clock_timestamp()
			WHERE timezone_name = $1 AND day_start = $2`, timezone.Name(), day); err != nil {
			return summary, err
		}
	}
	return summary, tx.Commit()
}
