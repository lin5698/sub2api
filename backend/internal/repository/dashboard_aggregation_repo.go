package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

type dashboardAggregationRepository struct {
	sql   sqlExecutor
	clock func() time.Time
}

const usageLogsCleanupBatchSize = 10000

// usageLogsPartitionDropLockTimeout 限定删除分区时等待父表锁的时长。
const usageLogsPartitionDropLockTimeout = 3 * time.Second
const usageBillingDedupCleanupBatchSize = 10000

// NewDashboardAggregationRepository 创建仪表盘预聚合仓储。
func NewDashboardAggregationRepository(sqlDB *sql.DB) service.DashboardAggregationRepository {
	if sqlDB == nil {
		return nil
	}
	if !isPostgresDriver(sqlDB) {
		log.Printf("[DashboardAggregation] 检测到非 PostgreSQL 驱动，已自动禁用预聚合")
		return nil
	}
	return newDashboardAggregationRepositoryWithSQL(sqlDB)
}

func newDashboardAggregationRepositoryWithSQL(sqlq sqlExecutor) *dashboardAggregationRepository {
	return &dashboardAggregationRepository{sql: sqlq, clock: time.Now}
}

func (r *dashboardAggregationRepository) now() time.Time {
	if r.clock != nil {
		return r.clock()
	}
	return time.Now()
}

func isPostgresDriver(db *sql.DB) bool {
	if db == nil {
		return false
	}
	_, ok := db.Driver().(*pq.Driver)
	return ok
}

func (r *dashboardAggregationRepository) AggregateRange(ctx context.Context, start, end time.Time) error {
	if r == nil || r.sql == nil {
		return nil
	}
	loc := timezone.Location()
	startLocal := start.In(loc)
	endLocal := end.In(loc)
	if !endLocal.After(startLocal) {
		return nil
	}

	hourStart := startLocal.Truncate(time.Hour)
	hourEnd := endLocal.Truncate(time.Hour)
	if endLocal.After(hourEnd) {
		hourEnd = hourEnd.Add(time.Hour)
	}

	dayStart := truncateToDay(startLocal)
	dayEnd := truncateToDay(endLocal)
	if endLocal.After(dayEnd) {
		dayEnd = timezone.CalendarDayStart(dayEnd, 1)
	}

	tx, ownedTx, err := r.aggregationTx(ctx)
	if err != nil {
		return err
	}
	if ownedTx != nil {
		defer func() { _ = ownedTx.Rollback() }()
	}
	if _, err := tx.ExecContext(ctx, "LOCK TABLE ONLY usage_logs IN ACCESS SHARE MODE"); err != nil {
		return err
	}
	if err := lockGroupUsageRollupState(ctx, tx); err != nil {
		return err
	}
	control, err := readUsageRepairControl(ctx, tx)
	if err != nil {
		return err
	}
	days, hasGap, err := loadDashboardRepairDays(ctx, tx, dayStart, dayEnd)
	if err != nil {
		return err
	}
	txRepo := newDashboardAggregationRepositoryWithSQL(tx)
	var incomplete error
	now := r.now()
	for day := dayStart; day.Before(dayEnd); day = timezone.CalendarDayStart(day, 1) {
		next := timezone.CalendarDayStart(day, 1)
		if days[day.UTC()] == "quarantine" {
			incomplete = service.ErrUsageStatsIncomplete
			continue
		}
		reason := ""
		if control.timezoneName != timezone.Name() {
			reason = "timezone_changed"
		} else if day.Before(control.rawSafeFrom) {
			reason = "raw_history_incomplete"
		}
		if reason != "" {
			if err := quarantineUsageRepairDay(ctx, tx, day, next, reason); err != nil {
				return err
			}
			incomplete = service.ErrUsageStatsIncomplete
			continue
		}
		// A gap pins the watermark. A published closed day stays valid until
		// its source changes and the repair trigger increments its generation.
		if hasGap && days[day.UTC()] == "clean" && !next.After(now) {
			continue
		}
		first, last := hourStart, hourEnd
		if first.Before(day) {
			first = day
		}
		if last.After(next) {
			last = next
		}
		if err := txRepo.aggregateRangeInTx(ctx, first, last, day, next); err != nil {
			return err
		}
	}
	// Commit safe days even when a preceding gap prevents publishing a complete
	// watermark. Otherwise an upgrade-day quarantine would halt all later days.
	if ownedTx != nil {
		if err := ownedTx.Commit(); err != nil {
			return err
		}
	}
	return incomplete
}

// aggregationTx 返回聚合使用的执行器：
//   - *sql.DB：自建事务，由 AggregateRange 负责提交/回滚（ownedTx 非 nil）；
//   - 调用方已开启的事务（*sql.Tx、ent.Tx）：直接复用，提交/回滚由调用方负责；
//   - 其它执行器（例如 ent.Client）无法保证聚合的原子性，直接报错。
func (r *dashboardAggregationRepository) aggregationTx(ctx context.Context) (sqlExecutor, *sql.Tx, error) {
	if db, ok := r.sql.(*sql.DB); ok {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return nil, nil, err
		}
		return tx, tx, nil
	}
	switch r.sql.(type) {
	case *sql.Tx, *dbent.Tx:
		return r.sql, nil, nil
	}
	return nil, nil, fmt.Errorf("cannot aggregate usage statistics without a database transaction")
}

func (r *dashboardAggregationRepository) aggregateRangeInTx(ctx context.Context, hourStart, hourEnd, dayStart, dayEnd time.Time) error {
	// 以桶边界聚合，允许覆盖 end 所在桶的剩余区间。
	if err := r.insertHourlyActiveUsers(ctx, hourStart, hourEnd); err != nil {
		return err
	}
	if err := r.insertDailyActiveUsers(ctx, dayStart, dayEnd); err != nil {
		return err
	}
	if err := r.upsertHourlyAggregates(ctx, hourStart, hourEnd); err != nil {
		return err
	}
	if err := r.upsertDailyAggregates(ctx, dayStart, dayEnd); err != nil {
		return err
	}
	return nil
}

func (r *dashboardAggregationRepository) RecomputeRange(ctx context.Context, start, end time.Time) error {
	if r == nil || r.sql == nil {
		return nil
	}
	loc := timezone.Location()
	startLocal := start.In(loc)
	endLocal := end.In(loc)
	if !endLocal.After(startLocal) {
		return nil
	}

	hourStart := startLocal.Truncate(time.Hour)
	hourEnd := endLocal.Truncate(time.Hour)
	if endLocal.After(hourEnd) {
		hourEnd = hourEnd.Add(time.Hour)
	}

	dayStart := truncateToDay(startLocal)
	dayEnd := truncateToDay(endLocal)
	if endLocal.After(dayEnd) {
		dayEnd = timezone.CalendarDayStart(dayEnd, 1)
	}

	if db, ok := r.sql.(*sql.DB); ok {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "LOCK TABLE ONLY usage_logs IN ACCESS SHARE MODE"); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := lockGroupUsageRollupState(ctx, tx); err != nil {
			_ = tx.Rollback()
			return err
		}
		unsafe, err := quarantineUnsafeUsageRepairRange(ctx, tx, dayStart, dayEnd)
		if err != nil {
			_ = tx.Rollback()
			return err
		}
		if unsafe {
			if err := tx.Commit(); err != nil {
				return err
			}
			return fmt.Errorf("cannot safely recompute usage statistics: incomplete source or timezone mismatch")
		}
		if err := invalidateGroupUsageRollupsAt(ctx, tx, start); err != nil {
			_ = tx.Rollback()
			return err
		}
		// 只清掉已证实可重算、已失效的旧桶。重建由后台同步完成，期间读原始尾段。
		if _, err := tx.ExecContext(ctx, `DELETE FROM usage_group_daily_rollups
			WHERE bucket_date >= $1::date AND bucket_date < $2::date
			AND bucket_date >= (SELECT closed_before FROM usage_group_rollup_state WHERE id = 1)`,
			service.GroupUsageDate(dayStart), service.GroupUsageDate(dayEnd)); err != nil {
			_ = tx.Rollback()
			return err
		}
		txRepo := newDashboardAggregationRepositoryWithSQL(tx)
		if err := txRepo.recomputeRangeInTx(ctx, hourStart, hourEnd, dayStart, dayEnd); err != nil {
			_ = tx.Rollback()
			return err
		}
		return tx.Commit()
	}
	return fmt.Errorf("cannot safely recompute usage statistics without a database transaction")
}

type usageRepairControl struct {
	rawSafeFrom  time.Time
	timezoneName string
}

func readUsageRepairControl(ctx context.Context, q sqlExecutor) (usageRepairControl, error) {
	var control usageRepairControl
	err := scanSingleRow(ctx, q, `SELECT raw_safe_from, timezone_name FROM usage_stats_repair_control WHERE id = 1 FOR UPDATE`, nil, &control.rawSafeFrom, &control.timezoneName)
	if err != nil {
		return usageRepairControl{}, fmt.Errorf("read usage statistics repair control: %w", err)
	}
	return control, nil
}

func quarantineUsageRepairDay(ctx context.Context, q sqlExecutor, day, next time.Time, reason string) error {
	result, err := q.ExecContext(ctx, `INSERT INTO usage_stats_repair_days
		(timezone_name, day_start, day_end, generation, applied_generation, state, reason_code, updated_at)
	VALUES ($1, $2, $3, 1, 0, 'quarantine', $4, clock_timestamp())
	ON CONFLICT (timezone_name, day_start) DO UPDATE SET
		-- Re-observing a quarantined day is not a source change. Actual log
		-- writes still advance the generation through bump_usage_stats_repair_day.
		generation = CASE WHEN usage_stats_repair_days.state = 'quarantine'
			THEN usage_stats_repair_days.generation ELSE usage_stats_repair_days.generation + 1 END,
		state = 'quarantine',
		reason_code = CASE WHEN usage_stats_repair_days.state = 'quarantine' THEN usage_stats_repair_days.reason_code ELSE EXCLUDED.reason_code END,
		updated_at = clock_timestamp()
	WHERE usage_stats_repair_days.day_end = EXCLUDED.day_end`,
		timezone.Name(), day.UTC(), next.UTC(), reason)
	if err != nil {
		return fmt.Errorf("record unsafe usage statistics day: %w", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("read quarantine affected rows: %w", err)
	}
	if count != 1 {
		return fmt.Errorf("record unsafe usage statistics day: unexpected affected rows %d", count)
	}
	return nil
}

// Only a matching published day can be reused. Explicit recomputes always
// rebuild the entire safe range and reject any quarantine.
func loadDashboardRepairDays(ctx context.Context, q sqlExecutor, start, end time.Time) (map[time.Time]string, bool, error) {
	rows, err := q.QueryContext(ctx, `SELECT day_start, state
		FROM usage_stats_repair_days r
		WHERE timezone_name = $1 AND day_start >= $2 AND day_start < $3
			AND (state = 'quarantine' OR (
				state = 'clean' AND generation = applied_generation
				AND EXISTS (SELECT 1 FROM usage_dashboard_daily d
					WHERE d.bucket_date = (r.day_start AT TIME ZONE $1)::date
					AND r.day_end = (d.bucket_date + 1)::timestamp AT TIME ZONE $1)
			))`, timezone.Name(), start.UTC(), end.UTC())
	if err != nil {
		return nil, false, fmt.Errorf("read dashboard repair days: %w", err)
	}
	defer func() { _ = rows.Close() }()
	days := make(map[time.Time]string)
	hasGap := false
	for rows.Next() {
		var dayStart time.Time
		var state string
		if err := rows.Scan(&dayStart, &state); err != nil {
			return nil, false, err
		}
		days[dayStart.UTC()] = state
		hasGap = hasGap || state == "quarantine"
	}
	return days, hasGap, rows.Err()
}

// quarantineUnsafeUsageRepairRange runs after the group-state lock and before any bucket mutation.
func quarantineUnsafeUsageRepairRange(ctx context.Context, tx *sql.Tx, start, end time.Time) (bool, error) {
	control, err := readUsageRepairControl(ctx, tx)
	if err != nil {
		return false, err
	}
	days, _, err := loadDashboardRepairDays(ctx, tx, start, end)
	if err != nil {
		return false, err
	}
	for day := start; day.Before(end); day = timezone.CalendarDayStart(day, 1) {
		if days[day.UTC()] == "quarantine" {
			// 范围内任一已有隔离日即整体拒绝：重算会先 DELETE 再重建，绝不能用
			// 不完整明细覆盖已隔离的旧桶。
			return true, nil
		}
		reason := ""
		if control.timezoneName != timezone.Name() {
			reason = "timezone_changed"
		} else if day.Before(control.rawSafeFrom) {
			reason = "raw_history_incomplete"
		}
		if reason == "" {
			continue
		}
		if err := quarantineUsageRepairDay(ctx, tx, day, timezone.CalendarDayStart(day, 1), reason); err != nil {
			return false, err
		}
		return true, nil
	}
	return false, nil
}

func (r *dashboardAggregationRepository) recomputeRangeInTx(ctx context.Context, hourStart, hourEnd, dayStart, dayEnd time.Time) error {
	// 先清空范围内桶，再重建（避免仅增量插入导致活跃用户等指标无法回退）。
	if _, err := r.sql.ExecContext(ctx, "DELETE FROM usage_dashboard_hourly WHERE bucket_start >= $1 AND bucket_start < $2", hourStart, hourEnd); err != nil {
		return err
	}
	if _, err := r.sql.ExecContext(ctx, "DELETE FROM usage_dashboard_hourly_users WHERE bucket_start >= $1 AND bucket_start < $2", hourStart, hourEnd); err != nil {
		return err
	}
	if _, err := r.sql.ExecContext(ctx, "DELETE FROM usage_dashboard_daily WHERE bucket_date >= $1::date AND bucket_date < $2::date", dayStart, dayEnd); err != nil {
		return err
	}
	if _, err := r.sql.ExecContext(ctx, "DELETE FROM usage_dashboard_daily_users WHERE bucket_date >= $1::date AND bucket_date < $2::date", dayStart, dayEnd); err != nil {
		return err
	}

	if err := r.insertHourlyActiveUsers(ctx, hourStart, hourEnd); err != nil {
		return err
	}
	if err := r.insertDailyActiveUsers(ctx, dayStart, dayEnd); err != nil {
		return err
	}
	if err := r.upsertHourlyAggregates(ctx, hourStart, hourEnd); err != nil {
		return err
	}
	if err := r.upsertDailyAggregates(ctx, dayStart, dayEnd); err != nil {
		return err
	}
	return nil
}

func (r *dashboardAggregationRepository) GetAggregationWatermark(ctx context.Context) (time.Time, error) {
	var ts time.Time
	query := "SELECT last_aggregated_at FROM usage_dashboard_aggregation_watermark WHERE id = 1"
	if err := scanSingleRow(ctx, r.sql, query, nil, &ts); err != nil {
		if err == sql.ErrNoRows {
			return time.Unix(0, 0).UTC(), nil
		}
		return time.Time{}, err
	}
	return ts.UTC(), nil
}

func (r *dashboardAggregationRepository) UpdateAggregationWatermark(ctx context.Context, aggregatedAt time.Time) error {
	query := `
		INSERT INTO usage_dashboard_aggregation_watermark (id, last_aggregated_at, updated_at)
		VALUES (1, $1, NOW())
		ON CONFLICT (id)
		DO UPDATE SET last_aggregated_at = EXCLUDED.last_aggregated_at, updated_at = EXCLUDED.updated_at
	`
	_, err := r.sql.ExecContext(ctx, query, aggregatedAt.UTC())
	return err
}

func (r *dashboardAggregationRepository) CleanupAggregates(ctx context.Context, hourlyCutoff, dailyCutoff time.Time) error {
	hourlyCutoffUTC := hourlyCutoff.UTC()
	dailyCutoffUTC := dailyCutoff.UTC()
	if _, err := r.sql.ExecContext(ctx, "DELETE FROM usage_dashboard_hourly WHERE bucket_start < $1", hourlyCutoffUTC); err != nil {
		return err
	}
	if _, err := r.sql.ExecContext(ctx, "DELETE FROM usage_dashboard_hourly_users WHERE bucket_start < $1", hourlyCutoffUTC); err != nil {
		return err
	}
	if _, err := r.sql.ExecContext(ctx, "DELETE FROM usage_dashboard_daily WHERE bucket_date < $1::date", dailyCutoffUTC); err != nil {
		return err
	}
	if _, err := r.sql.ExecContext(ctx, "DELETE FROM usage_dashboard_daily_users WHERE bucket_date < $1::date", dailyCutoffUTC); err != nil {
		return err
	}
	return nil
}

// CleanupUsageLogs 删除服务端配置时区内 cutoff 所在自然日零点之前的 usage_logs。
// 删除前先把分组日汇总的保留下界推进到该零点，被删除的记录不触发日桶失效。
func (r *dashboardAggregationRepository) CleanupUsageLogs(ctx context.Context, cutoff time.Time) error {
	cutoff = service.GroupUsageTodayStart(cutoff)
	if err := expireGroupUsageRollupsBefore(ctx, r.sql, cutoff); err != nil {
		return err
	}
	isPartitioned, err := r.isUsageLogsPartitioned(ctx)
	if err != nil {
		return err
	}
	if isPartitioned {
		if err := r.dropUsageLogsPartitions(ctx, cutoff); err != nil {
			return err
		}
	}
	// Remove the expired part of the boundary partition as well, so a retention
	// window measured in days does not silently round up to a whole month.
	if err := r.cleanupUsageLogsBatches(ctx, cutoff); err != nil {
		return err
	}
	return r.SyncGroupUsageRollups(ctx, service.GroupUsageTodayStart(r.now()))
}

func (r *dashboardAggregationRepository) cleanupUsageLogsBatches(ctx context.Context, cutoff time.Time) error {
	db, _ := r.sql.(*sql.DB)
	tx, _ := r.sql.(*sql.Tx)
	if db == nil && tx == nil {
		// 非事务执行器无法保证「推进完整性边界 + 隔离 + 删除」的原子性，
		// 直接删除会让已发布日桶被静默破坏，fail-closed。
		return fmt.Errorf("cannot clean usage statistics source without a database transaction")
	}
	for {
		var affected int64
		var err error
		if tx != nil {
			affected, err = cleanupUsageLogsBatchInTx(ctx, tx, cutoff)
		} else {
			affected, err = cleanupUsageLogsBatchWithRollupInvalidation(ctx, db, cutoff)
		}
		if err != nil {
			return err
		}
		if affected < usageLogsCleanupBatchSize {
			return nil
		}
	}
}

func cleanupUsageLogsBatchWithRollupInvalidation(ctx context.Context, db *sql.DB, cutoff time.Time) (int64, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	affected, err := cleanupUsageLogsBatchInTx(ctx, tx, cutoff)
	if err != nil || affected == 0 {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return affected, nil
}

func cleanupUsageLogsBatchInTx(ctx context.Context, tx *sql.Tx, cutoff time.Time) (int64, error) {
	if _, err := tx.ExecContext(ctx, "LOCK TABLE ONLY usage_logs IN ROW EXCLUSIVE MODE"); err != nil {
		return 0, err
	}
	if err := lockGroupUsageRollupState(ctx, tx); err != nil {
		return 0, err
	}
	if err := advanceUsageRawSafeFrom(ctx, tx, cutoff); err != nil {
		return 0, err
	}
	// All CTEs see the pre-delete queue. Migration 260's statement trigger
	// advances exactly once per affected civil day. Carry forward only a
	// published report, an untouched legacy day, or a previous batch of this
	// same report. A manual change between batches breaks the generation chain.
	var affected int64
	err := tx.QueryRowContext(ctx, `
        WITH victims AS (
            SELECT tableoid, ctid
            FROM usage_logs
            WHERE created_at < $1
            ORDER BY created_at ASC, id ASC
            LIMIT $2
        ), deleted AS (
            DELETE FROM usage_logs
            WHERE (tableoid, ctid) IN (SELECT tableoid, ctid FROM victims)
            RETURNING created_at
        ), days AS (
            SELECT DISTINCT (created_at AT TIME ZONE $3)::date AS bucket_date FROM deleted
        ), carried AS (
            INSERT INTO usage_dashboard_retained_days (bucket_date, timezone_name, generation, computed_at)
            SELECT a.bucket_date, $3, COALESCE(d.generation,0)+1, a.computed_at
            FROM days JOIN usage_dashboard_daily a USING (bucket_date)
            LEFT JOIN usage_stats_repair_days d ON d.timezone_name=$3
                AND d.day_start=a.bucket_date::timestamp AT TIME ZONE $3
            WHERE (a.bucket_date+1)::timestamp AT TIME ZONE $3 <= LEAST($1, a.computed_at, CURRENT_TIMESTAMP)
                AND (d.day_start IS NULL OR (d.day_end=(a.bucket_date+1)::timestamp AT TIME ZONE $3 AND (
                    (d.state='clean' AND d.applied_generation=d.generation)
                    OR (d.state='quarantine' AND d.reason_code='billing_usage_gap' AND `+rebuiltUsageDaySQL+`)
                    OR EXISTS (SELECT FROM usage_dashboard_retained_days m WHERE m.bucket_date=a.bucket_date
                        AND m.timezone_name=d.timezone_name AND m.generation=d.generation AND m.computed_at=a.computed_at)
                )))
            ON CONFLICT (bucket_date) DO UPDATE SET timezone_name=EXCLUDED.timezone_name,
                generation=EXCLUDED.generation,computed_at=EXCLUDED.computed_at
        )
        SELECT COUNT(*) FROM deleted
    `, cutoff.UTC(), usageLogsCleanupBatchSize, timezone.Name()).Scan(&affected)
	return affected, err
}

// advanceUsageRawSafeFrom is called with the group-state lock held, before retention removes any source row.
func advanceUsageRawSafeFrom(ctx context.Context, tx *sql.Tx, cutoff time.Time) error {
	control, err := readUsageRepairControl(ctx, tx)
	if err != nil {
		return err
	}
	if control.timezoneName != timezone.Name() {
		return fmt.Errorf("cannot clean usage statistics source: timezone mismatch")
	}
	boundary := service.GroupUsageTodayStart(cutoff)
	if boundary.Before(cutoff) {
		boundary = service.GroupUsageTodayStart(boundary.Add(36 * time.Hour))
	}
	if boundary.Before(control.rawSafeFrom) {
		boundary = control.rawSafeFrom
	}
	result, err := tx.ExecContext(ctx, `UPDATE usage_stats_repair_control
		SET raw_safe_from = GREATEST(raw_safe_from, $1), generation = generation + 1, updated_at = clock_timestamp()
		WHERE id = 1`, boundary.UTC())
	if err != nil {
		return fmt.Errorf("advance usage statistics completeness boundary: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected != 1 {
		return fmt.Errorf("usage statistics control row missing")
	}
	_, err = tx.ExecContext(ctx, `UPDATE usage_stats_repair_days SET
		state = 'quarantine', reason_code = 'raw_history_incomplete', updated_at = clock_timestamp()
		WHERE state = 'dirty' AND day_start < $1`, boundary.UTC())
	return err
}

func (r *dashboardAggregationRepository) CleanupUsageBillingDedup(ctx context.Context, cutoff time.Time) error {
	for {
		res, err := r.sql.ExecContext(ctx, `
			WITH victims AS (
				SELECT ctid, request_id, api_key_id, request_fingerprint, created_at
				FROM usage_billing_dedup
				WHERE created_at < $1
				LIMIT $2
			), archived AS (
				INSERT INTO usage_billing_dedup_archive (request_id, api_key_id, request_fingerprint, created_at)
				SELECT request_id, api_key_id, request_fingerprint, created_at
				FROM victims
				ON CONFLICT (request_id, api_key_id) DO NOTHING
			)
			DELETE FROM usage_billing_dedup
			WHERE ctid IN (SELECT ctid FROM victims)
		`, cutoff.UTC(), usageBillingDedupCleanupBatchSize)
		if err != nil {
			return err
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if affected < usageBillingDedupCleanupBatchSize {
			return nil
		}
	}
}

func (r *dashboardAggregationRepository) EnsureUsageLogsPartitions(ctx context.Context, now time.Time) error {
	isPartitioned, err := r.isUsageLogsPartitioned(ctx)
	if err != nil || !isPartitioned {
		return err
	}
	monthStart := truncateToMonthUTC(now)
	prevMonth := monthStart.AddDate(0, -1, 0)
	nextMonth := monthStart.AddDate(0, 1, 0)

	for _, m := range []time.Time{prevMonth, monthStart, nextMonth} {
		if err := r.createUsageLogsPartition(ctx, m); err != nil {
			return err
		}
	}
	return nil
}

func (r *dashboardAggregationRepository) insertHourlyActiveUsers(ctx context.Context, start, end time.Time) error {
	tzName := timezone.Name()
	query := `
		INSERT INTO usage_dashboard_hourly_users (bucket_start, user_id)
		SELECT DISTINCT
			date_trunc('hour', created_at, $3) AS bucket_start,
			user_id
		FROM usage_logs
		WHERE created_at >= $1 AND created_at < $2
		ON CONFLICT DO NOTHING
	`
	_, err := r.sql.ExecContext(ctx, query, start, end, tzName)
	return err
}

func (r *dashboardAggregationRepository) insertDailyActiveUsers(ctx context.Context, start, end time.Time) error {
	tzName := timezone.Name()
	query := `
		INSERT INTO usage_dashboard_daily_users (bucket_date, user_id)
		SELECT DISTINCT
			(created_at AT TIME ZONE $3)::date AS bucket_date,
			user_id
		FROM usage_logs
		WHERE created_at >= $1 AND created_at < $2
		ON CONFLICT DO NOTHING
	`
	_, err := r.sql.ExecContext(ctx, query, start, end, tzName)
	return err
}

func (r *dashboardAggregationRepository) upsertHourlyAggregates(ctx context.Context, start, end time.Time) error {
	tzName := timezone.Name()
	query := `
		WITH hourly AS (
			SELECT
				date_trunc('hour', created_at, $3) AS bucket_start,
				COUNT(*) AS total_requests,
				COALESCE(SUM(input_tokens), 0) AS input_tokens,
				COALESCE(SUM(output_tokens), 0) AS output_tokens,
				COALESCE(SUM(cache_creation_tokens), 0) AS cache_creation_tokens,
				COALESCE(SUM(cache_read_tokens), 0) AS cache_read_tokens,
				COALESCE(SUM(cache_read_tokens) FILTER (WHERE is_probe), 0) AS probe_read_tokens,
				COALESCE(SUM(input_tokens::bigint + cache_creation_tokens + cache_read_tokens) FILTER (WHERE is_probe), 0) AS probe_prompt_tokens,
				COALESCE(SUM(total_cost), 0) AS total_cost,
				COALESCE(SUM(actual_cost), 0) AS actual_cost,
				COALESCE(SUM(COALESCE(account_stats_cost, total_cost) * COALESCE(account_rate_multiplier, 1)), 0) AS account_cost,
				COALESCE(SUM(COALESCE(duration_ms, 0)), 0) AS total_duration_ms
			FROM usage_logs
			WHERE created_at >= $1 AND created_at < $2
			GROUP BY 1
		),
		user_counts AS (
			SELECT bucket_start, COUNT(*) AS active_users
			FROM usage_dashboard_hourly_users
			WHERE bucket_start >= $1 AND bucket_start < $2
			GROUP BY bucket_start
		)
		INSERT INTO usage_dashboard_hourly (
			bucket_start,
			total_requests,
			input_tokens,
			output_tokens,
			cache_creation_tokens,
			cache_read_tokens,
			probe_read_tokens, probe_prompt_tokens,
			total_cost,
			actual_cost,
			account_cost,
			total_duration_ms,
			active_users,
			computed_at
		)
		SELECT
			hourly.bucket_start,
			hourly.total_requests,
			hourly.input_tokens,
			hourly.output_tokens,
			hourly.cache_creation_tokens,
			hourly.cache_read_tokens,
			hourly.probe_read_tokens, hourly.probe_prompt_tokens,
			hourly.total_cost,
			hourly.actual_cost,
			hourly.account_cost,
			hourly.total_duration_ms,
			COALESCE(user_counts.active_users, 0) AS active_users,
			NOW()
		FROM hourly
		LEFT JOIN user_counts ON user_counts.bucket_start = hourly.bucket_start
		ON CONFLICT (bucket_start)
		DO UPDATE SET
			total_requests = EXCLUDED.total_requests,
			input_tokens = EXCLUDED.input_tokens,
			output_tokens = EXCLUDED.output_tokens,
			cache_creation_tokens = EXCLUDED.cache_creation_tokens,
			cache_read_tokens = EXCLUDED.cache_read_tokens,
			probe_read_tokens = EXCLUDED.probe_read_tokens,
			probe_prompt_tokens = EXCLUDED.probe_prompt_tokens,
			total_cost = EXCLUDED.total_cost,
			actual_cost = EXCLUDED.actual_cost,
			account_cost = EXCLUDED.account_cost,
			total_duration_ms = EXCLUDED.total_duration_ms,
			active_users = EXCLUDED.active_users,
			computed_at = EXCLUDED.computed_at
	`
	_, err := r.sql.ExecContext(ctx, query, start, end, tzName)
	return err
}

func (r *dashboardAggregationRepository) upsertDailyAggregates(ctx context.Context, start, end time.Time) error {
	tzName := timezone.Name()
	query := `
		WITH daily AS (
			SELECT
				(created_at AT TIME ZONE $5)::date AS bucket_date,
				COUNT(*) AS total_requests,
				COALESCE(SUM(input_tokens), 0) AS input_tokens,
				COALESCE(SUM(output_tokens), 0) AS output_tokens,
				COALESCE(SUM(cache_creation_tokens), 0) AS cache_creation_tokens,
				COALESCE(SUM(cache_read_tokens), 0) AS cache_read_tokens,
				COALESCE(SUM(cache_read_tokens) FILTER (WHERE is_probe), 0) AS probe_read_tokens,
				COALESCE(SUM(input_tokens::bigint + cache_creation_tokens + cache_read_tokens) FILTER (WHERE is_probe), 0) AS probe_prompt_tokens,
				COALESCE(SUM(total_cost), 0) AS total_cost,
				COALESCE(SUM(actual_cost), 0) AS actual_cost,
				COALESCE(SUM(COALESCE(account_stats_cost, total_cost) * COALESCE(account_rate_multiplier, 1)), 0) AS account_cost,
				COALESCE(SUM(COALESCE(duration_ms, 0)), 0) AS total_duration_ms
			FROM usage_logs
			WHERE created_at >= $1 AND created_at < $2
			GROUP BY (created_at AT TIME ZONE $5)::date
		),
		user_counts AS (
			SELECT bucket_date, COUNT(*) AS active_users
			FROM usage_dashboard_daily_users
			WHERE bucket_date >= $3::date AND bucket_date < $4::date
			GROUP BY bucket_date
		)
		INSERT INTO usage_dashboard_daily (
			bucket_date,
			total_requests,
			input_tokens,
			output_tokens,
			cache_creation_tokens,
			cache_read_tokens,
			probe_read_tokens, probe_prompt_tokens,
			total_cost,
			actual_cost,
			account_cost,
			total_duration_ms,
			active_users,
			computed_at
		)
		SELECT
			daily.bucket_date,
			daily.total_requests,
			daily.input_tokens,
			daily.output_tokens,
			daily.cache_creation_tokens,
			daily.cache_read_tokens,
			daily.probe_read_tokens, daily.probe_prompt_tokens,
			daily.total_cost,
			daily.actual_cost,
			daily.account_cost,
			daily.total_duration_ms,
			COALESCE(user_counts.active_users, 0) AS active_users,
			NOW()
		FROM daily
		LEFT JOIN user_counts ON user_counts.bucket_date = daily.bucket_date
		ON CONFLICT (bucket_date)
		DO UPDATE SET
			total_requests = EXCLUDED.total_requests,
			input_tokens = EXCLUDED.input_tokens,
			output_tokens = EXCLUDED.output_tokens,
			cache_creation_tokens = EXCLUDED.cache_creation_tokens,
			cache_read_tokens = EXCLUDED.cache_read_tokens,
			probe_read_tokens = EXCLUDED.probe_read_tokens,
			probe_prompt_tokens = EXCLUDED.probe_prompt_tokens,
			total_cost = EXCLUDED.total_cost,
			actual_cost = EXCLUDED.actual_cost,
			account_cost = EXCLUDED.account_cost,
			total_duration_ms = EXCLUDED.total_duration_ms,
			active_users = EXCLUDED.active_users,
			computed_at = EXCLUDED.computed_at
	`
	_, err := r.sql.ExecContext(ctx, query, start, end, start, end, tzName)
	return err
}

func (r *dashboardAggregationRepository) isUsageLogsPartitioned(ctx context.Context) (bool, error) {
	query := `
		SELECT EXISTS(
			SELECT 1
			FROM pg_partitioned_table pt
			JOIN pg_class c ON c.oid = pt.partrelid
			WHERE c.relname = 'usage_logs'
		)
	`
	var partitioned bool
	if err := scanSingleRow(ctx, r.sql, query, nil, &partitioned); err != nil {
		return false, err
	}
	return partitioned, nil
}

func (r *dashboardAggregationRepository) dropUsageLogsPartitions(ctx context.Context, cutoff time.Time) error {
	rows, err := r.sql.QueryContext(ctx, `
		SELECT c.relname
		FROM pg_inherits
		JOIN pg_class c ON c.oid = pg_inherits.inhrelid
		JOIN pg_class p ON p.oid = pg_inherits.inhparent
		WHERE p.relname = 'usage_logs'
	`)
	if err != nil {
		return err
	}
	cutoffMonth := truncateToMonthUTC(cutoff)
	type usageLogsPartition struct {
		name  string
		month time.Time
	}
	partitions := make([]usageLogsPartition, 0)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			_ = rows.Close()
			return err
		}
		if !strings.HasPrefix(name, "usage_logs_") {
			continue
		}
		suffix := strings.TrimPrefix(name, "usage_logs_")
		month, err := time.Parse("200601", suffix)
		if err != nil {
			continue
		}
		month = month.UTC()
		if month.Before(cutoffMonth) {
			partitions = append(partitions, usageLogsPartition{name: name, month: month})
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}

	sort.Slice(partitions, func(i, j int) bool {
		return partitions[i].month.Before(partitions[j].month)
	})
	for _, partition := range partitions {
		if err := r.dropUsageLogsPartition(ctx, partition.name); err != nil {
			// 父表锁等待超时：保留该分区，其中的过期记录由随后的按行删除清理，空分区在下次清理时删除。
			if isPostgresLockNotAvailable(err) {
				log.Printf("[DashboardAggregation] 删除分区 %s 等待锁超时，本次改为按行删除", partition.name)
				continue
			}
			return err
		}
	}
	return nil
}

func isPostgresLockNotAvailable(err error) bool {
	var pqErr *pq.Error
	return errors.As(err, &pqErr) && pqErr.Code == "55P03"
}

// 分区名称仅用于筛选。建表时区可能让前一个月的分区仍含保留期内的记录。
func (r *dashboardAggregationRepository) dropUsageLogsPartition(ctx context.Context, name string) error {
	db, ok := r.sql.(*sql.DB)
	if !ok {
		return fmt.Errorf("cannot drop usage_logs partitions without a database transaction")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("SET LOCAL lock_timeout = '%dms'", usageLogsPartitionDropLockTimeout.Milliseconds())); err != nil {
		_ = tx.Rollback()
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// 先锁表再读保留下界，避免检查和 DROP 之间又写入应保留的行。
	if _, err := tx.ExecContext(ctx, "LOCK TABLE ONLY usage_logs IN ACCESS EXCLUSIVE MODE"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "LOCK TABLE "+pq.QuoteIdentifier(name)+" IN ACCESS EXCLUSIVE MODE"); err != nil {
		return err
	}
	var expiredBefore time.Time
	if err := tx.QueryRowContext(ctx, `SELECT expired_before FROM usage_group_rollup_state WHERE id = 1 FOR UPDATE`).Scan(&expiredBefore); err != nil {
		return fmt.Errorf("读取分组用量汇总保留下界: %w", err)
	}
	var earliestRetained sql.NullTime
	if err := scanSingleRow(ctx, tx,
		fmt.Sprintf("SELECT MIN(created_at) FROM %s WHERE created_at >= $1", pq.QuoteIdentifier(name)),
		[]any{expiredBefore.UTC()}, &earliestRetained,
	); err != nil {
		return err
	}
	if earliestRetained.Valid {
		// 交给后续按行清理，保留未过期记录。
		return nil
	}
	if err := advanceUsageRawSafeFrom(ctx, tx, expiredBefore); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("DROP TABLE IF EXISTS %s", pq.QuoteIdentifier(name))); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *dashboardAggregationRepository) createUsageLogsPartition(ctx context.Context, month time.Time) error {
	monthStart := truncateToMonthUTC(month)
	nextMonth := monthStart.AddDate(0, 1, 0)
	name := fmt.Sprintf("usage_logs_%s", monthStart.Format("200601"))
	query := fmt.Sprintf(
		"CREATE TABLE IF NOT EXISTS %s PARTITION OF usage_logs FOR VALUES FROM (%s) TO (%s)",
		pq.QuoteIdentifier(name),
		pq.QuoteLiteral(monthStart.Format("2006-01-02")),
		pq.QuoteLiteral(nextMonth.Format("2006-01-02")),
	)
	_, err := r.sql.ExecContext(ctx, query)
	return err
}

func truncateToDay(t time.Time) time.Time {
	return timezone.StartOfDay(t)
}

func truncateToMonthUTC(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}
