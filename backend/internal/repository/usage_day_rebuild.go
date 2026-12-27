package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/lib/pq"
)

// A usage write advances d.generation, invalidating the previous check even
// though the billing quarantine deliberately survives the write.
const rebuiltUsageDaySQL = `EXISTS (SELECT FROM usage_stats_repair_audit a
 WHERE a.operation='rebuild' AND a.timezone_name=d.timezone_name AND a.day_start=d.day_start
   AND a.day_end=d.day_end AND a.generation=d.generation)`

// An explicit rollback must remain visible until the source changes.
const handledUsageDaySQL = `EXISTS (SELECT FROM usage_stats_repair_audit a
 WHERE a.operation IN ('rebuild','rollback') AND a.timezone_name=d.timezone_name AND a.day_start=d.day_start
   AND a.day_end=d.day_end AND a.generation=d.generation)`

// RebuildBillingUsageDay checks one closed day per worker pass. Formal billing
// review is independent of the usage aggregates and their audit.
func (r *usageStatsRepairQueueSQL) RebuildBillingUsageDay(ctx context.Context) (err error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	var day, end time.Time
	var report UsageDayReport
	defer func() {
		retry := err != nil && report.Generation != 0
		rollbackUsageDay(tx, &err)
		if !retry {
			return
		}
		// Move the failed day behind other due work even after a query timeout.
		// A later generation or a formal decision owns its own schedule.
		retryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_, scheduleErr := r.db.ExecContext(retryCtx, `UPDATE usage_stats_repair_days SET next_retry_at=clock_timestamp()
 WHERE timezone_name=$1 AND day_start=$2 AND generation=$3 AND state='quarantine' AND reason_code='billing_usage_gap'`,
			timezone.Name(), day, report.Generation)
		err = errors.Join(err, scheduleErr)
	}()
	if _, err := tx.ExecContext(ctx, `LOCK TABLE ONLY usage_logs IN ACCESS SHARE MODE`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `SELECT set_config('TimeZone',$1,true)`, timezone.Name()); err != nil {
		return err
	}
	// Keep the retention lock order. Shared locks allow ordinary log inserts
	// on other days, while concurrent workers skip the selected day.
	err = tx.QueryRowContext(ctx, `SELECT d.day_start,d.day_end,d.generation,c.generation
 FROM usage_group_rollup_state g JOIN usage_stats_repair_control c USING(id,timezone_name)
 JOIN usage_stats_repair_days d ON d.timezone_name=c.timezone_name
 WHERE c.id=1 AND c.timezone_name=$1 AND g.building_until IS NULL
   AND d.state='quarantine' AND d.reason_code='billing_usage_gap' AND d.next_retry_at<=clock_timestamp()
   AND d.day_start>=GREATEST(c.raw_safe_from,g.expired_before) AND d.day_end<=CURRENT_TIMESTAMP
   AND d.day_start=d.day_start::date::timestamptz AND d.day_end=(d.day_start::date+1)::timestamptz
   AND NOT EXISTS (SELECT FROM usage_stats_repair_days q WHERE q.state='quarantine'
     AND q.day_start<d.day_end AND q.day_end>d.day_start
     AND (q.timezone_name,q.day_start)<>(d.timezone_name,d.day_start))
   AND NOT `+handledUsageDaySQL+`
 ORDER BY d.next_retry_at,d.day_start LIMIT 1 FOR SHARE OF g,c SKIP LOCKED FOR UPDATE OF d SKIP LOCKED`,
		timezone.Name()).Scan(&day, &end, &report.Generation, &report.ControlGeneration)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	day, end = day.In(timezone.Location()), end.In(timezone.Location())
	report.Date, report.Timezone = day.Format(time.DateOnly), timezone.Name()
	// A worker can commit between the candidate snapshot and the row lock.
	// Recheck with a fresh snapshot. The write trigger now prevents changes to
	// this day's usage from committing until this transaction finishes.
	err = tx.QueryRowContext(ctx, `SELECT d.state,d.reason_code,d.applied_generation
 FROM usage_stats_repair_days d WHERE d.timezone_name=$1 AND d.day_start=$2 AND NOT `+handledUsageDaySQL,
		report.Timezone, day).Scan(&report.State, &report.Reason, &report.AppliedGeneration)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	report.Plan = &UsageDayPlan{Date: report.Date, Timezone: report.Timezone, Generation: report.Generation, Decisions: []UsageDayDecision{}}
	if err := report.Current.read(ctx, tx, day, end, "[]"); err != nil {
		return err
	}
	if err := report.Differences.read(ctx, tx, day, end, "[]"); err != nil {
		return err
	}
	if err := report.fingerprint(); err != nil {
		return err
	}
	audit := usageDayAudit{Plan: report.Plan, Before: report.Current, After: report.Current, Restored: pq.Int64Array{}}
	if report.Differences != (UsageDayDifferences{}) {
		if err := rebuildUsageDayBuckets(ctx, tx, day, end, report.Current.Requests); err != nil {
			return err
		}
		if err := report.Differences.read(ctx, tx, day, end, "[]"); err != nil {
			return err
		}
		if report.Differences != (UsageDayDifferences{}) {
			return errors.New("rebuilt statistics differ from usage records")
		}
	}
	req := UsageDayRequest{Mode: "rebuild", Operator: "usage_stats_repair_worker"}
	if err := report.record(ctx, tx, day, end, req, report, audit); err != nil {
		return err
	}
	return tx.Commit()
}
