package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/lib/pq"
)

// The billing path claims a key before inserting a log. Acquire both key
// tables before the log table and *before* the first snapshot-taking SELECT.
// Dedup-only changes never bump a usage day generation.
func lockUsageDay(ctx context.Context, tx *sql.Tx, day time.Time) error {
	if _, err := tx.ExecContext(ctx, `LOCK TABLE usage_billing_dedup, usage_billing_dedup_archive IN SHARE MODE;
   LOCK TABLE usage_logs IN SHARE ROW EXCLUSIVE MODE;
   LOCK TABLE billing_usage_entries IN SHARE MODE`); err != nil {
		return err
	}
	if err := lockGroupUsageRollupState(ctx, tx); err != nil {
		return err
	}
	if _, err := readUsageRepairControl(ctx, tx); err != nil {
		return err
	}
	var ready bool
	if err := tx.QueryRowContext(ctx, `SELECT s.timezone_name=d.timezone_name AND s.expired_before<=d.day_start AND s.building_until IS NULL
   FROM usage_stats_repair_days d CROSS JOIN usage_group_rollup_state s
   WHERE s.id=1 AND d.timezone_name=$1 AND d.day_start=$2 FOR UPDATE OF d`, timezone.Name(), day).Scan(&ready); err != nil {
		return err
	}
	if !ready {
		return errors.New("group rollup is rebuilding or outside the retained timezone and range")
	}
	return nil
}

type usageDayAudit struct {
	Plan     *UsageDayPlan              `json:"plan"`
	Before   UsageDayTotals             `json:"before"`
	After    UsageDayTotals             `json:"after"`
	Buckets  map[string]json.RawMessage `json:"buckets"`
	Restored pq.Int64Array              `json:"-"`
}

// Static identifiers only. Snapshots include original computed_at values.
var usageDayBuckets = []struct{ table, predicate string }{
	{"usage_dashboard_hourly", "bucket_start >= $1 AND bucket_start < $2"},
	{"usage_dashboard_hourly_users", "bucket_start >= $1 AND bucket_start < $2"},
	{"usage_dashboard_daily", "bucket_date >= $1::date AND bucket_date < $2::date"},
	{"usage_dashboard_daily_users", "bucket_date >= $1::date AND bucket_date < $2::date"},
	{"usage_group_daily_rollups", "bucket_date >= $1::date AND bucket_date < $2::date"},
}

func (audit *usageDayAudit) backup(ctx context.Context, tx *sql.Tx, day, end time.Time) error {
	var priorGroup json.RawMessage
	if err := tx.QueryRowContext(ctx, `SELECT jsonb_build_object('closed_before',closed_before,'retained_from',retained_from)
	  FROM usage_group_rollup_state WHERE id=1`).Scan(&priorGroup); err != nil {
		return err
	}
	audit.Buckets["usage_group_rollup_state"] = priorGroup
	for _, b := range usageDayBuckets {
		var raw json.RawMessage
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(jsonb_agg(b),'[]') FROM `+b.table+` b WHERE `+b.predicate, day, end).Scan(&raw); err != nil {
			return err
		}
		audit.Buckets[b.table] = raw
	}
	return nil
}

func rebuildUsageDayBuckets(ctx context.Context, tx *sql.Tx, day, end time.Time, requests int64) error {
	if err := newDashboardAggregationRepositoryWithSQL(tx).recomputeRangeInTx(ctx, day, end, day, end); err != nil {
		return err
	}
	// A checked empty day has a report, unlike an unreported day.
	if requests == 0 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO usage_dashboard_daily(bucket_date) VALUES ($1::date)`, day); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM usage_group_daily_rollups WHERE bucket_date=$1::date`, day); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO usage_group_daily_rollups(bucket_date,group_id,actual_cost)
    SELECT $1::timestamptz::date,group_id,SUM(actual_cost) FROM usage_logs WHERE group_id IS NOT NULL
      AND created_at >= $1 AND created_at < $2 GROUP BY group_id`, day, end); err != nil {
		return err
	}
	return nil
}

func (r *UsageDayReport) apply(ctx context.Context, tx *sql.Tx, day, end time.Time, req UsageDayRequest, additions string) error {
	before := *r
	audit := usageDayAudit{Plan: req.Plan, Before: r.Current, After: *r.Projected, Buckets: make(map[string]json.RawMessage), Restored: pq.Int64Array{}}
	if err := audit.backup(ctx, tx, day, end); err != nil {
		return err
	}
	if additions != "[]" {
		// Restore archived records verbatim, allocating only a fresh database ID.
		// This path never invokes billing, creates dedup claims or edits balances.
		if err := tx.QueryRowContext(ctx, `WITH restored AS (
   INSERT INTO usage_logs SELECT l.* FROM jsonb_array_elements($1::jsonb) item
   CROSS JOIN LATERAL jsonb_populate_record(NULL::usage_logs,
     item || jsonb_build_object('id',nextval(pg_get_serial_sequence('usage_logs','id')))) l
   RETURNING id
  ) SELECT array_agg(id) FROM restored`, additions).Scan(&audit.Restored); err != nil {
			return err
		}
	}
	if err := rebuildUsageDayBuckets(ctx, tx, day, end, r.Projected.Requests); err != nil {
		return err
	}
	if err := r.read(ctx, tx, day, end); err != nil {
		return err
	}
	if err := r.checkResults(audit); err != nil {
		return err
	}
	// The insert trigger can increment generation. Publish that current value,
	// advancing once more even if every decision required no data change.
	if err := tx.QueryRowContext(ctx, `UPDATE usage_stats_repair_days SET state='clean',reason_code='reconciled_billing_usage_gap',
  generation=generation+1, applied_generation=generation+1,updated_at=clock_timestamp()
  WHERE timezone_name=$1 AND day_start=$2 AND state='quarantine' AND reason_code='billing_usage_gap'
  RETURNING state,reason_code,generation,applied_generation`, r.Timezone, day).Scan(&r.State, &r.Reason, &r.Generation, &r.AppliedGeneration); err != nil {
		return err
	}
	// The recovered day may precede the first previously retained bucket.
	// Publish only that day, keeping earlier unfinished work on the raw tail.
	if _, err := tx.ExecContext(ctx, `UPDATE usage_group_rollup_state
    SET closed_before=$2::date,retained_from=LEAST(retained_from,$1::timestamptz),updated_at=clock_timestamp()
    WHERE id=1 AND (closed_before=$1::timestamptz::date
      OR (closed_before>$1::timestamptz::date AND retained_from::date>$1::timestamptz::date))`, day, end); err != nil {
		return err
	}
	return r.record(ctx, tx, day, end, req, before, audit)
}

func (r *UsageDayReport) checkResults(audit usageDayAudit) error {
	if r.Current != audit.After || r.Differences != (UsageDayDifferences{}) {
		return errors.New("aggregate or raw totals differ from the reviewed publication")
	}
	var remaining []UsageDayDecision
	for _, d := range audit.Plan.Decisions {
		if d.Resolution != "restore_log" {
			remaining = append(remaining, d)
		}
	}
	if !r.Plan.matches(remaining) || len(audit.Restored) != len(audit.Plan.Decisions)-len(remaining) {
		return errors.New("remaining differences are not covered by the reviewed decisions")
	}
	return nil
}

func (r *UsageDayReport) record(ctx context.Context, tx *sql.Tx, day, end time.Time, req UsageDayRequest, before UsageDayReport, audit usageDayAudit) error {
	if req.Mode != "rebuild" {
		if err := tx.QueryRowContext(ctx, `UPDATE usage_stats_repair_control SET generation=generation+1,updated_at=clock_timestamp() WHERE id=1 RETURNING generation`).Scan(&r.ControlGeneration); err != nil {
			return err
		}
	}
	payload, err := json.Marshal(audit)
	if err != nil {
		return err
	}
	return tx.QueryRowContext(ctx, `INSERT INTO usage_stats_repair_audit (timezone_name,day_start,day_end,operation,operator_name,prior_state,prior_reason_code,
   prior_generation,prior_applied_generation,generation,plan,fingerprint,before_totals,after_totals,bucket_backup,restored_ids,reverses_id)
   VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11::jsonb->'plan',$12,$11::jsonb->'before',$11::jsonb->'after',
    CASE WHEN $4='apply' THEN ($11::jsonb->'buckets') || jsonb_build_object('group_published_at',
      (SELECT updated_at FROM usage_group_rollup_state WHERE id=1)) ELSE '{}'::jsonb END,$13,NULLIF($14::bigint,0))
   RETURNING id`, r.Timezone, day, end, req.Mode, req.Operator, before.State, before.Reason, before.Generation, before.AppliedGeneration, r.Generation,
		string(payload), r.Fingerprint, audit.Restored, req.AuditID).Scan(&r.AuditID)
}

func (r *UsageDayReport) checkPublication(ctx context.Context, tx *sql.Tx, day, end time.Time, req UsageDayRequest) error {
	if r.State != "clean" || r.Reason != "reconciled_billing_usage_gap" || r.AppliedGeneration != r.Generation {
		return errors.New("day is not a current reconciliation publication")
	}
	var audit usageDayAudit
	var priorApplied int64
	var groupUnchanged bool
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT id,prior_applied_generation,fingerprint,restored_ids,
   (SELECT updated_at FROM usage_group_rollup_state WHERE id=1) = (bucket_backup->>'group_published_at')::timestamptz,
   jsonb_build_object('plan',plan,'before',before_totals,'after',after_totals,
     'buckets',CASE WHEN $5 THEN bucket_backup ELSE '{}'::jsonb END)
   FROM usage_stats_repair_audit a WHERE timezone_name=$1 AND day_start=$2 AND day_end=$3
   AND generation=$4 AND operation='apply' AND NOT EXISTS (SELECT FROM usage_stats_repair_audit b WHERE b.reverses_id=a.id)
   ORDER BY id DESC LIMIT 1`, r.Timezone, day, end, r.Generation, req.Mode == "rollback").Scan(&r.AuditID, &priorApplied, &r.Fingerprint, &audit.Restored, &groupUnchanged, &raw)
	if err != nil {
		return fmt.Errorf("load current publication: %w", err)
	}
	if err := json.Unmarshal(raw, &audit); err != nil {
		return err
	}
	if err := r.checkResults(audit); err != nil {
		return err
	}
	if req.Mode == "verify" {
		repo := newUsageLogRepositoryWithSQL(nil, tx)
		if !req.WindowStart.IsZero() {
			if err := repo.CheckUsageStatsAvailable(ctx, req.WindowStart, req.WindowEnd); err != nil {
				return fmt.Errorf("dashboard window: %w", err)
			}
			r.WindowTotals = &UsageDayTotals{}
			if err := r.WindowTotals.read(ctx, tx, req.WindowStart, req.WindowEnd, "[]"); err != nil {
				return err
			}
		}
		r.VerifiedTotals, err = repo.verifiedDashboardTotals(ctx, timezone.Today())
		return err
	}
	if req.AuditID != r.AuditID {
		return errors.New("rollback requires the current audit ID")
	}
	before := *r
	if len(audit.Restored) > 0 {
		// billing_usage_entries has ON DELETE CASCADE. Do not remove a log if a
		// charge was linked to it after reconciliation.
		result, err := tx.ExecContext(ctx, `DELETE FROM usage_logs l WHERE id=ANY($1) AND created_at >= $2 AND created_at < $3
    AND NOT EXISTS (SELECT FROM billing_usage_entries b WHERE b.usage_log_id=l.id)`, audit.Restored, day, end)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count != int64(len(audit.Restored)) {
			return errors.New("restored logs changed or have linked billing entries")
		}
	}
	for _, b := range usageDayBuckets {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+b.table+" WHERE "+b.predicate, day, end); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO "+b.table+" SELECT * FROM jsonb_populate_recordset(NULL::"+b.table+",$1::jsonb)", string(audit.Buckets[b.table])); err != nil {
			return err
		}
	}
	// Deleting restored rows also invalidates the watermark. Restore the original
	// bounds only if no other rollup was published or invalidated since apply.
	if _, err := tx.ExecContext(ctx, `UPDATE usage_group_rollup_state SET
	  closed_before=CASE WHEN $2 THEN ($3::jsonb->>'closed_before')::date ELSE LEAST(closed_before,$1::date) END,
	  retained_from=CASE WHEN $2 THEN ($3::jsonb->>'retained_from')::timestamptz ELSE retained_from END,
	  updated_at=clock_timestamp() WHERE id=1`, day, groupUnchanged, string(audit.Buckets["usage_group_rollup_state"])); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE usage_stats_repair_days SET state='quarantine',reason_code='billing_usage_gap',
    generation=generation+1,applied_generation=$3,updated_at=clock_timestamp() WHERE timezone_name=$1 AND day_start=$2`, r.Timezone, day, priorApplied); err != nil {
		return err
	}
	if err := r.read(ctx, tx, day, end); err != nil {
		return err
	}
	if r.Current != audit.Before || !r.Plan.matches(audit.Plan.Decisions) {
		return errors.New("rollback does not reproduce the audited raw data")
	}
	audit.Before, audit.After = audit.After, audit.Before
	audit.Buckets = map[string]json.RawMessage{}
	return r.record(ctx, tx, day, end, req, before, audit)
}
