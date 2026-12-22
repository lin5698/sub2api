package repository

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// groupUsageRollupSnapshot 是一次汇总水位的快照。
// closedBefore / retainedFrom 在水位无效时退化为 1970-01-01，
// 与此前 SQL 里 CASE WHEN valid 的语义一一对应。
type groupUsageRollupSnapshot struct {
	valid         bool
	closedBefore  string    // date，历史日桶的右开边界
	retainedDate  string    // retained_from 在服务端时区内的日期，历史日桶的左闭边界
	expiredBefore time.Time // 早于此边界的自然日不能用缺失的桶推断为零
	tailStart     time.Time // 尾段（还没进日桶的那部分 usage_logs）的起点，不早于 expired_before
}

// readGroupUsageRollupSnapshot 读一次汇总水位并在 Go 侧判定有效性。
//
// 判定条件与原先 SQL 里的 state_values CTE 完全一致：
// 恰好一行、时区名与当前服务端配置相同、且水位不在未来。
// expired_before 之前的 usage_logs 已超出保留期：无论水位是否有效都不进入尾段，
// 其所在日之前的日桶也不读取。
func (r *usageLogRepository) readGroupUsageRollupSnapshot(ctx context.Context, timezoneName, todayDate string) (groupUsageRollupSnapshot, error) {
	var rowCount int
	var closedBefore sql.NullString
	var retainedFrom sql.NullTime
	var stateTimezone sql.NullString
	var expiredBefore sql.NullTime
	if err := scanSingleRow(ctx, r.sql, `
		SELECT
			COUNT(*),
			MAX(closed_before)::text,
			MAX(retained_from),
			MAX(timezone_name),
			MAX(expired_before)
		FROM usage_group_rollup_state
		WHERE id = 1
	`, nil, &rowCount, &closedBefore, &retainedFrom, &stateTimezone, &expiredBefore); err != nil {
		return groupUsageRollupSnapshot{}, fmt.Errorf("读取分组用量汇总水位: %w", err)
	}

	tailFloor := time.Unix(0, 0).UTC()
	if rowCount == 1 && expiredBefore.Valid && expiredBefore.Time.After(tailFloor) {
		tailFloor = expiredBefore.Time.UTC()
	}
	invalid := groupUsageRollupSnapshot{
		closedBefore:  "1970-01-01",
		retainedDate:  "1970-01-01",
		expiredBefore: tailFloor,
		tailStart:     tailFloor,
	}
	if rowCount == 1 && stateTimezone.Valid && stateTimezone.String != timezoneName {
		// 时区变更时不得用配置时区重新解释旧日桶：任何数字都是误导，
		// 必须 fail-closed，交由对账/补正流程处理。
		return groupUsageRollupSnapshot{}, fmt.Errorf(
			"group usage rollup timezone mismatch: state=%s configured=%s (reconciliation required)",
			stateTimezone.String, timezoneName)
	}
	if rowCount != 1 || !closedBefore.Valid || !retainedFrom.Valid ||
		!stateTimezone.Valid || closedBefore.String > todayDate {
		return invalid, nil
	}

	tailStart, err := service.ParseGroupUsageDate(closedBefore.String)
	if err != nil {
		// 水位值解析不出来，按无效处理：宁可多扫一次，也不要算错钱。
		return invalid, nil //nolint:nilerr // 与上面的 valid 判定同语义，均降级为全量重算
	}
	tailStart = tailStart.UTC()
	if tailFloor.After(tailStart) {
		tailStart = tailFloor
	}
	retainedDate := service.GroupUsageDate(retainedFrom.Time)
	if expiredDate := service.GroupUsageDate(tailFloor); expiredDate > retainedDate {
		retainedDate = expiredDate
	}
	return groupUsageRollupSnapshot{
		valid:         true,
		closedBefore:  closedBefore.String,
		retainedDate:  retainedDate,
		expiredBefore: tailFloor,
		tailStart:     tailStart,
	}, nil
}

func (r *usageLogRepository) groupUsageSummaryState(ctx context.Context, todayStart time.Time) (groupUsageRollupSnapshot, bool, error) {
	timezoneName := service.GroupUsageTimezoneName()
	todayDate := service.GroupUsageDate(todayStart)
	state, err := r.readGroupUsageRollupSnapshot(ctx, timezoneName, todayDate)
	if err != nil {
		return state, false, err
	}
	// This check and the rollup/raw reads run in one repeatable-read snapshot.
	// Published quarantined buckets are also unsafe: they may predate a manual
	// deletion. Checking only the raw tail would still return a stale total.
	retainedStart, err := service.ParseGroupUsageDate(state.retainedDate)
	if err != nil {
		return state, false, err
	}
	var complete bool
	if err := scanSingleRow(ctx, r.sql, `SELECT
		EXISTS (SELECT 1 FROM usage_stats_repair_control
			WHERE id = 1 AND timezone_name = $1 AND raw_safe_from <= $2)
		AND NOT EXISTS (SELECT 1 FROM usage_stats_repair_days
			WHERE state = 'quarantine'
			AND (timezone_name <> $1 OR day_end > $3))`,
		[]any{timezoneName, state.tailStart, retainedStart}, &complete); err != nil {
		return state, false, fmt.Errorf("read group usage completeness: %w", err)
	}
	return state, complete, nil
}

func (r *usageLogRepository) getAllGroupUsageSummaryFromRollups(ctx context.Context, todayStart time.Time) ([]usagestats.GroupUsageSummary, error) {
	todayStart = service.GroupUsageTodayStart(todayStart)
	if usagestats.IsLocalUsage(ctx) {
		// An empty rollup interval leaves the entire period to the raw query.
		date := service.GroupUsageDate(todayStart)
		tomorrowStart := service.GroupUsageTodayStart(todayStart.Add(36 * time.Hour))
		return r.queryGroupUsageSummary(ctx, groupUsageRollupSnapshot{retainedDate: date, closedBefore: date}, todayStart, tomorrowStart)
	}
	state, complete, err := r.groupUsageSummaryState(ctx, todayStart)
	if err != nil {
		return nil, err
	}
	if !complete {
		start, err := service.ParseGroupUsageDate(state.retainedDate)
		if err != nil {
			return nil, err
		}
		if state.tailStart.Before(start) {
			start = state.tailStart
		}
		if start.Before(state.expiredBefore) {
			start = state.expiredBefore
		}
		return nil, r.groupUsageIncomplete(ctx, start, service.GroupUsageTodayStart(todayStart.Add(36*time.Hour)), state.tailStart, state.expiredBefore)
	}
	return r.queryGroupUsageSummary(ctx, state, todayStart, time.Time{})
}

// Describe the same rejected group read. Published days need no raw log
// coverage, whereas the unaggregated tail and expired days have separate bounds.
func (r *usageLogRepository) groupUsageIncomplete(ctx context.Context, start, end, rawStart, expired time.Time) error {
	zone := timezone.Location()
	start, end = start.In(zone), end.In(zone)
	c, gaps, err := r.usageCoverageGaps(ctx, start, end)
	if err != nil {
		return err
	}
	if c.RawSafeFrom == nil {
		return service.NewUsageStatsIncompleteError(c)
	}
	var foreign bool
	if err := scanSingleRow(ctx, r.sql, "SELECT EXISTS (SELECT FROM usage_stats_repair_days WHERE state='quarantine' AND timezone_name<>$1)", []any{zone.String()}, &foreign); err != nil {
		return err
	}
	if foreign {
		// Group watermarks cannot be combined across configured timezones.
		gaps = []usagestats.UsageCoverageSegment{{Start: start, End: end, Reason: "timezone_changed"}}
	} else {
		if start.Before(expired) {
			gaps = append(gaps, usagestats.UsageCoverageSegment{Start: start, End: expired.In(zone), Reason: "raw_history_incomplete"})
		}
		if rawStart.Before(*c.RawSafeFrom) {
			gaps = append(gaps, usagestats.UsageCoverageSegment{Start: rawStart.In(zone), End: *c.RawSafeFrom, Reason: "raw_history_incomplete"})
		}
	}
	splitUsageCoverage(c, start, end, gaps)
	return service.NewUsageStatsIncompleteError(c)
}

// GetGroupUsageSections evaluates each column and reads its amounts in the same snapshot.
func (r *usageLogRepository) GetGroupUsageSections(ctx context.Context, todayStart time.Time) ([]service.GroupUsageSections, error) {
	todayStart = service.GroupUsageTodayStart(todayStart)
	yesterdayStart := service.GroupUsageYesterdayStart(todayStart)
	tomorrowStart := service.GroupUsageTodayStart(todayStart.Add(36 * time.Hour))
	var result []service.GroupUsageSections
	err := r.readUsageStatsSnapshot(ctx, func(snapshot *usageLogRepository) error {
		state, total, err := snapshot.groupUsageSummaryState(ctx, todayStart)
		if err != nil {
			return err
		}
		// A published yesterday does not require raw coverage, but a quarantined
		// bucket or a day before the retention boundary is never a known zero.
		yesterdayDate := service.GroupUsageDate(yesterdayStart)
		published := state.valid && state.retainedDate <= yesterdayDate && state.closedBefore == service.GroupUsageDate(todayStart)
		var today, yesterday bool
		err = scanSingleRow(ctx, snapshot.sql, `WITH coverage AS (
			SELECT raw_safe_from FROM usage_stats_repair_control WHERE id = 1 AND timezone_name = $1
		), blocked AS (
			SELECT timezone_name, day_start, day_end FROM usage_stats_repair_days WHERE state = 'quarantine'
		)
		SELECT EXISTS (SELECT 1 FROM coverage WHERE raw_safe_from <= $2)
			AND NOT EXISTS (SELECT 1 FROM blocked WHERE timezone_name <> $1 OR (day_start < $3 AND day_end > $2)),
			EXISTS (SELECT 1 FROM coverage WHERE $5 OR raw_safe_from <= $4)
			AND NOT EXISTS (SELECT 1 FROM blocked WHERE timezone_name <> $1 OR (day_start < $2 AND day_end > $4))`,
			[]any{service.GroupUsageTimezoneName(), todayStart, tomorrowStart, yesterdayStart, published}, &today, &yesterday)
		if err != nil {
			return fmt.Errorf("read group daily usage completeness: %w", err)
		}
		today = today && !state.expiredBefore.After(todayStart)
		yesterday = yesterday && !state.expiredBefore.After(yesterdayStart)
		if !total && !today && !yesterday {
			rawStart := yesterdayStart
			if published {
				rawStart = todayStart
			}
			return snapshot.groupUsageIncomplete(ctx, yesterdayStart, tomorrowStart, rawStart, state.expiredBefore)
		}

		// When the total is unknown, read only the proven day(s), never the
		// potentially unbounded raw tail behind an old publication watermark.
		end := tomorrowStart
		if !total {
			state.valid = published && yesterday
			state.retainedDate = yesterdayDate
			state.tailStart = todayStart
			if yesterday && !published {
				state.tailStart = yesterdayStart
			}
			if !today {
				end = todayStart
			}
		}
		rows, err := snapshot.queryGroupUsageSummary(ctx, state, todayStart, end)
		if err != nil {
			return err
		}
		result = make([]service.GroupUsageSections, len(rows))
		for i, row := range rows {
			result[i].GroupID = row.GroupID
			if total {
				result[i].TotalCost = &row.TotalCost
			}
			if today {
				result[i].TodayCost = &row.TodayCost
			}
			if yesterday {
				result[i].YesterdayCost = &row.YesterdayCost
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (r *usageLogRepository) queryGroupUsageSummary(ctx context.Context, state groupUsageRollupSnapshot, todayStart, end time.Time) (results []usagestats.GroupUsageSummary, err error) {
	yesterdayStart := service.GroupUsageYesterdayStart(todayStart)
	yesterdayDate := service.GroupUsageDate(yesterdayStart)

	// 尾段起点必须以**查询参数**的形式给进来。
	//
	// 此前它是在同一条 SQL 里由 state CTE 算出、再 CROSS JOIN 给 tail 用的，
	// 于是 created_at 的下界对 planner 来说是个运行期才知道的值：既进不了
	// index cond，也估不准选择性，只能退化成 usage_logs 全表扫。
	// 生产实测（1721 万行 / PostgreSQL 17）：
	//   Seq Scan on usage_logs … rows=17212870, Rows Removed by Join Filter: 17178082
	//   Execution Time: 48720 ms
	// 换成参数之后走 idx_usage_logs_created_at：
	//   Index Scan … Index Cond: (created_at >= $7)
	//   Execution Time: 34 ms
	const query = `
		WITH historical AS (
			SELECT
				rollup.group_id,
				COALESCE(SUM(rollup.actual_cost), 0) AS actual_cost,
				COALESCE(SUM(rollup.actual_cost) FILTER (
					WHERE rollup.bucket_date = $3::date
				), 0) AS yesterday_cost
			FROM usage_group_daily_rollups rollup
			WHERE $4::boolean
				AND rollup.bucket_date >= $5::date
				AND rollup.bucket_date < $6::date
			GROUP BY rollup.group_id
		),
		tail AS (
			SELECT
				ul.group_id,
				COALESCE(SUM(ul.actual_cost), 0) AS actual_cost,
				COALESCE(SUM(ul.actual_cost) FILTER (WHERE ul.created_at >= $1), 0) AS today_cost,
				COALESCE(SUM(ul.actual_cost) FILTER (
					WHERE ul.created_at >= $2
						AND ul.created_at < $1
				), 0) AS yesterday_cost
			FROM usage_logs ul
			WHERE ul.created_at >= $7 %s
			GROUP BY ul.group_id
		)
		SELECT
			g.id AS group_id,
			COALESCE(historical.actual_cost, 0) + COALESCE(tail.actual_cost, 0) AS total_cost,
			COALESCE(tail.today_cost, 0) AS today_cost,
			COALESCE(historical.yesterday_cost, 0) + COALESCE(tail.yesterday_cost, 0) AS yesterday_cost
		FROM groups g
		LEFT JOIN historical ON historical.group_id = g.id
		LEFT JOIN tail ON tail.group_id = g.id
		ORDER BY g.id
	`

	args := []any{todayStart, yesterdayStart, yesterdayDate, state.valid, state.retainedDate, state.closedBefore, state.tailStart}
	upperBound := ""
	if !end.IsZero() {
		upperBound = "AND ul.created_at < $8"
		args = append(args, end)
	}
	rows, err := r.sql.QueryContext(ctx, fmt.Sprintf(query, upperBound), args...)
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil && err == nil {
			err = closeErr
			results = nil
		}
	}()

	results = make([]usagestats.GroupUsageSummary, 0)
	for rows.Next() {
		var row usagestats.GroupUsageSummary
		if err := rows.Scan(&row.GroupID, &row.TotalCost, &row.TodayCost, &row.YesterdayCost); err != nil {
			return nil, err
		}
		results = append(results, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return results, nil
}

const (
	groupUsageRollupBuildLockSQL   = "SELECT pg_try_advisory_lock(hashtext('usage_group_daily_rollups:build'))"
	groupUsageRollupBuildUnlockSQL = "SELECT pg_advisory_unlock(hashtext('usage_group_daily_rollups:build'))"
	// groupUsageRollupBuildMaxRounds 限定一次同步内因并发变更重算脏区间的轮数；
	// 未收敛的部分保持未发布，由下一次同步继续。
	groupUsageRollupBuildMaxRounds = 3
)

var errGroupUsageRollupBuildPreempted = errors.New("分组用量汇总重建登记已被替换")

// groupUsageRollupBuildPlan 是一轮日桶重建：用 [rowsFrom, rowsBefore) 的 usage_logs
// 重算 [startDate, targetDate) 的日桶，并清理 retainedDate 之前的日桶。
type groupUsageRollupBuildPlan struct {
	startDate    string
	targetDate   string
	retainedDate string
	rowsFrom     time.Time
	rowsBefore   time.Time
	timezoneName string
}

// groupUsageRollupTxRunner 在一个事务里执行 fn。
type groupUsageRollupTxRunner func(ctx context.Context, fn func(q *sql.Tx) error) error

// SyncGroupUsageRollups 将服务端配置时区今日以前的用量发布为分组日桶。
//
// 每轮分三个事务：登记（FOR UPDATE，写入 building_until）、计算（FOR KEY SHARE，重算日桶）、
// 发布（FOR UPDATE，水位推进到 build_dirty_from 或目标日期）。usage_logs 写入与失效触发器只持
// FOR KEY SHARE，因此只与登记、发布这两个短事务串行，计算阶段不阻塞写入。
// 以 *sql.DB 构造时，整个过程持有会话级 advisory lock，同一时刻只有一个重建；
// 以事务构造时，三个阶段在调用方事务内顺序执行。
func (r *dashboardAggregationRepository) SyncGroupUsageRollups(ctx context.Context, todayStart time.Time) error {
	if r == nil || r.sql == nil {
		return nil
	}
	todayStart = service.GroupUsageTodayStart(todayStart)
	db, ok := r.sql.(*sql.DB)
	if !ok {
		tx, ok := r.sql.(*sql.Tx)
		if !ok {
			return fmt.Errorf("cannot sync group usage rollups without a database transaction")
		}
		return syncGroupUsageRollupRounds(ctx, func(ctx context.Context, fn func(q *sql.Tx) error) error {
			return fn(tx)
		}, todayStart)
	}

	upToDate, err := groupUsageRollupsUpToDate(ctx, db, todayStart)
	if err != nil {
		return err
	}
	if upToDate {
		return nil
	}

	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	var locked bool
	if err := scanSingleRow(ctx, conn, groupUsageRollupBuildLockSQL, nil, &locked); err != nil {
		// 查询出错时服务端可能已授予锁，丢弃该物理连接以免锁随连接回到连接池。
		discardGroupUsageRollupBuildConn(conn)
		return fmt.Errorf("获取分组用量汇总重建锁: %w", err)
	}
	if !locked {
		return conn.Close()
	}
	defer releaseGroupUsageRollupBuildLock(conn)

	return syncGroupUsageRollupRounds(ctx, func(ctx context.Context, fn func(q *sql.Tx) error) error {
		tx, err := conn.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if err := fn(tx); err != nil {
			_ = tx.Rollback()
			return err
		}
		return tx.Commit()
	}, todayStart)
}

// releaseGroupUsageRollupBuildLock 释放重建锁；释放失败时丢弃该物理连接，由服务端随会话结束释放锁，
// 避免锁随连接回到连接池。
func releaseGroupUsageRollupBuildLock(conn *sql.Conn) {
	unlockCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var unlocked bool
	if err := scanSingleRow(unlockCtx, conn, groupUsageRollupBuildUnlockSQL, nil, &unlocked); err != nil || !unlocked {
		discardGroupUsageRollupBuildConn(conn)
		return
	}
	_ = conn.Close()
}

// discardGroupUsageRollupBuildConn 关闭底层物理连接而不是归还连接池，会话级锁随会话结束释放。
func discardGroupUsageRollupBuildConn(conn *sql.Conn) {
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
	_ = conn.Close()
}

// groupUsageRollupsUpToDate 不加锁地判断今日以前的日桶是否已全部发布。
func groupUsageRollupsUpToDate(ctx context.Context, q sqlQueryer, todayStart time.Time) (bool, error) {
	var closedBefore string
	var stateTimezoneName string
	var idle bool
	err := scanSingleRow(ctx, q, `
		SELECT closed_before::text, timezone_name, building_until IS NULL
		FROM usage_group_rollup_state
		WHERE id = 1
	`, nil, &closedBefore, &stateTimezoneName, &idle)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("读取分组用量汇总水位: %w", err)
	}
	return idle &&
		closedBefore == service.GroupUsageDate(todayStart) &&
		stateTimezoneName == service.GroupUsageTimezoneName(), nil
}

func syncGroupUsageRollupRounds(ctx context.Context, run groupUsageRollupTxRunner, todayStart time.Time) error {
	for range groupUsageRollupBuildMaxRounds {
		var plan *groupUsageRollupBuildPlan
		if err := run(ctx, func(q *sql.Tx) error {
			var err error
			plan, err = beginGroupUsageRollupBuild(ctx, q, todayStart)
			return err
		}); err != nil {
			return err
		}
		if plan == nil {
			return nil
		}
		if err := run(ctx, func(q *sql.Tx) error {
			return buildGroupUsageRollups(ctx, q, plan)
		}); err != nil {
			return err
		}
		var dirty bool
		if err := run(ctx, func(q *sql.Tx) error {
			var err error
			dirty, err = publishGroupUsageRollups(ctx, q, plan)
			return err
		}); err != nil {
			return err
		}
		if !dirty {
			return nil
		}
	}
	return nil
}

// beginGroupUsageRollupBuild 在 FOR UPDATE 下确定重建区间并登记 building_until。
// 日桶已发布到今日时返回 nil。
func beginGroupUsageRollupBuild(ctx context.Context, q *sql.Tx, todayStart time.Time) (*groupUsageRollupBuildPlan, error) {
	var closedBefore string
	var retainedFrom time.Time
	var stateTimezoneName string
	var expiredBefore time.Time
	var buildingUntil sql.NullString
	if _, err := q.ExecContext(ctx, "LOCK TABLE ONLY usage_logs IN ACCESS SHARE MODE"); err != nil {
		return nil, err
	}
	if err := scanSingleRow(ctx, q, `
		SELECT closed_before::text, retained_from, timezone_name, expired_before, building_until::text
		FROM usage_group_rollup_state
		WHERE id = 1
		FOR UPDATE
	`, nil, &closedBefore, &retainedFrom, &stateTimezoneName, &expiredBefore, &buildingUntil); err != nil {
		return nil, fmt.Errorf("读取分组用量汇总水位: %w", err)
	}

	todayDate := service.GroupUsageDate(todayStart)
	timezoneName := service.GroupUsageTimezoneName()
	timezoneChanged := stateTimezoneName != timezoneName
	control, err := readUsageRepairControl(ctx, q)
	if err != nil {
		return nil, err
	}
	if control.timezoneName != timezoneName {
		return nil, fmt.Errorf("用量统计完整性控制时区不匹配: %s != %s", control.timezoneName, timezoneName)
	}
	coverageStart := expiredBefore.UTC()
	if !timezoneChanged {
		closedTime, err := service.ParseGroupUsageDate(closedBefore)
		if err != nil {
			return nil, fmt.Errorf("解析分组用量汇总水位 %q: %w", closedBefore, err)
		}
		todayDateTime, err := service.ParseGroupUsageDate(todayDate)
		if err != nil {
			return nil, err
		}
		if closedTime.After(todayDateTime) {
			return nil, fmt.Errorf("分组用量汇总水位位于未来: %s", closedBefore)
		}
		if closedBefore == todayDate {
			if buildingUntil.Valid {
				if _, err := q.ExecContext(ctx, `
					UPDATE usage_group_rollup_state
					SET building_until = NULL,
						build_dirty_from = NULL,
						updated_at = NOW()
					WHERE id = 1
				`); err != nil {
					return nil, fmt.Errorf("清除分组用量汇总重建登记: %w", err)
				}
			}
			return nil, nil
		}
		// 过期日不参与重建。MIN(created_at) 只能减少扫描，不能证明历史完整。
		if closedTime.After(coverageStart) {
			coverageStart = closedTime.UTC()
		}
	}
	if control.rawSafeFrom.After(coverageStart) {
		if timezoneChanged {
			return nil, fmt.Errorf("group usage rollup timezone mismatch: incomplete retained history")
		}
		// 迁移日的部分明细不能覆盖完整旧桶。逐个自然日隔离缺口，水位留在原处。
		for day := service.GroupUsageTodayStart(coverageStart); day.Before(control.rawSafeFrom) && day.Before(todayStart); {
			next := service.GroupUsageTodayStart(day.Add(36 * time.Hour))
			if err := quarantineUsageRepairDay(ctx, q, day, next, "raw_history_incomplete"); err != nil {
				return nil, err
			}
			day = next
		}
		return nil, nil
	}

	// 只登记隔离日前的连续完整区间，避免清理和重建越过缺口。
	publishEnd, err := groupUsageRollupSafeEnd(ctx, q, coverageStart, todayStart)
	if err != nil {
		return nil, err
	}
	if timezoneChanged && publishEnd.Before(todayStart) {
		return nil, fmt.Errorf("group usage rollup timezone mismatch: quarantined history")
	}
	if !publishEnd.After(coverageStart) {
		return nil, nil
	}
	publishEndDate := service.GroupUsageDate(publishEnd)

	// 可读日桶从 retained_from 所在日开始，且不早于保留下界。
	if retainedFrom.Before(expiredBefore) {
		retainedFrom = expiredBefore
	}
	// closed_before 不晚于保留起点时，可读日桶为空，按保留起点全量重建；否则从水位续建。
	retainedDate := service.GroupUsageDate(retainedFrom)
	startDate := closedBefore
	if timezoneChanged || closedBefore <= retainedDate {
		var earliest sql.NullTime
		if err := scanSingleRow(ctx, q, `
			SELECT MIN(created_at)
			FROM usage_logs
			WHERE created_at >= $1
		`, []any{expiredBefore.UTC()}, &earliest); err != nil {
			return nil, fmt.Errorf("读取最早用量记录: %w", err)
		}
		retainedFrom = publishEnd
		if earliest.Valid && earliest.Time.Before(publishEnd) {
			retainedFrom = earliest.Time.UTC()
		}
		retainedDate = service.GroupUsageDate(retainedFrom)
		startDate = retainedDate
	}

	if _, err := q.ExecContext(ctx, `
		UPDATE usage_group_rollup_state
		SET closed_before = $1::date,
			retained_from = $2,
			timezone_name = $3,
			building_until = $4::date,
			build_dirty_from = NULL,
			updated_at = NOW()
		WHERE id = 1
	`, startDate, retainedFrom.UTC(), timezoneName, publishEndDate); err != nil {
		return nil, fmt.Errorf("登记分组用量汇总重建: %w", err)
	}

	startTime, err := service.ParseGroupUsageDate(startDate)
	if err != nil {
		return nil, err
	}
	rowsFrom := startTime.UTC()
	if expiredBefore.After(rowsFrom) {
		rowsFrom = expiredBefore.UTC()
	}
	return &groupUsageRollupBuildPlan{
		startDate:    startDate,
		targetDate:   publishEndDate,
		retainedDate: retainedDate,
		rowsFrom:     rowsFrom,
		rowsBefore:   publishEnd.UTC(),
		timezoneName: timezoneName,
	}, nil
}

// buildGroupUsageRollups 重算 [startDate, targetDate) 的日桶，只写入本地日期不早于 startDate 的桶。
// 状态行只持 FOR KEY SHARE，与 usage_logs 写入和失效触发器兼容；登记与发布的 FOR UPDATE 须等待本事务结束。
func buildGroupUsageRollups(ctx context.Context, q sqlExecutor, plan *groupUsageRollupBuildPlan) error {
	// 与清理分区一致，先锁父表再锁状态行，避免与 DROP 形成反向等待。
	if _, err := q.ExecContext(ctx, "LOCK TABLE ONLY usage_logs IN ACCESS SHARE MODE"); err != nil {
		return err
	}
	var buildingUntil sql.NullString
	var stateTimezoneName string
	if err := scanSingleRow(ctx, q, `
		SELECT building_until::text, timezone_name
		FROM usage_group_rollup_state
		WHERE id = 1
		FOR KEY SHARE
	`, nil, &buildingUntil, &stateTimezoneName); err != nil {
		return fmt.Errorf("读取分组用量汇总重建登记: %w", err)
	}
	if !buildingUntil.Valid || buildingUntil.String != plan.targetDate || stateTimezoneName != plan.timezoneName {
		return errGroupUsageRollupBuildPreempted
	}

	if _, err := q.ExecContext(ctx, `
		DELETE FROM usage_group_daily_rollups
		WHERE bucket_date < $1::date
			OR (bucket_date >= $2::date AND bucket_date < $3::date)
	`, plan.retainedDate, plan.startDate, plan.targetDate); err != nil {
		return fmt.Errorf("清理分组用量日桶: %w", err)
	}

	if _, err := q.ExecContext(ctx, `
		INSERT INTO usage_group_daily_rollups (bucket_date, group_id, actual_cost, computed_at)
		SELECT
			(created_at AT TIME ZONE $3::text)::date AS bucket_date,
			group_id,
			COALESCE(SUM(actual_cost), 0) AS actual_cost,
			NOW()
		FROM usage_logs
		WHERE group_id IS NOT NULL
			AND created_at >= $1
			AND created_at < $2
			AND (created_at AT TIME ZONE $3::text)::date >= $4::date
		GROUP BY 1, 2
		ON CONFLICT (bucket_date, group_id)
		DO UPDATE SET
			actual_cost = EXCLUDED.actual_cost,
			computed_at = EXCLUDED.computed_at
	`, plan.rowsFrom, plan.rowsBefore, plan.timezoneName, plan.startDate); err != nil {
		return fmt.Errorf("重建分组用量日桶: %w", err)
	}
	return nil
}

// 登记和发布均在状态行独占锁下检查，计算阶段不锁脏日队列。
func groupUsageRollupSafeEnd(ctx context.Context, q sqlQueryer, start, end time.Time) (time.Time, error) {
	var blocked sql.NullTime
	if err := scanSingleRow(ctx, q, `
		SELECT MIN(day_start) FROM usage_stats_repair_days
		WHERE state = 'quarantine' AND day_end > $1 AND day_start < $2
	`, []any{start.UTC(), end.UTC()}, &blocked); err != nil {
		return time.Time{}, fmt.Errorf("读取分组用量隔离日: %w", err)
	}
	if blocked.Valid {
		return service.GroupUsageTodayStart(blocked.Time), nil
	}
	return end, nil
}

// publishGroupUsageRollups 在 FOR UPDATE 下发布本轮结果并清除登记，返回是否存在需要重算的脏区间。
//
// 登记之后 [startDate, targetDate) 内的源记录变更都记入了 build_dirty_from，[startDate, build_dirty_from)
// 的日桶与计算快照一致；水位低于 startDate 说明有未记脏的失效，此时发布不越过当前水位。
func publishGroupUsageRollups(ctx context.Context, q *sql.Tx, plan *groupUsageRollupBuildPlan) (bool, error) {
	var closedBefore string
	var buildingUntil sql.NullString
	var dirtyFrom sql.NullString
	if err := scanSingleRow(ctx, q, `
		SELECT closed_before::text, building_until::text, build_dirty_from::text
		FROM usage_group_rollup_state
		WHERE id = 1
		FOR UPDATE
	`, nil, &closedBefore, &buildingUntil, &dirtyFrom); err != nil {
		return false, fmt.Errorf("读取分组用量汇总重建登记: %w", err)
	}
	if !buildingUntil.Valid || buildingUntil.String != plan.targetDate {
		return false, errGroupUsageRollupBuildPreempted
	}

	// 登记后若隔离日或保留边界改变，本轮不得越过新的完整性缺口。
	control, err := readUsageRepairControl(ctx, q)
	if err != nil {
		return false, err
	}
	if control.timezoneName != plan.timezoneName || control.rawSafeFrom.After(plan.rowsFrom) {
		return false, service.ErrUsageStatsIncomplete
	}
	safeEnd, err := groupUsageRollupSafeEnd(ctx, q, plan.rowsFrom, plan.rowsBefore)
	if err != nil {
		return false, err
	}
	publishBefore := service.GroupUsageDate(safeEnd)
	dirty := false
	if dirtyFrom.Valid && dirtyFrom.String < publishBefore {
		publishBefore = dirtyFrom.String
		dirty = true
	}
	if closedBefore < plan.startDate && closedBefore < publishBefore {
		publishBefore = closedBefore
		dirty = true
	}

	if _, err := q.ExecContext(ctx, `
		UPDATE usage_group_rollup_state
		SET closed_before = $1::date,
			building_until = NULL,
			build_dirty_from = NULL,
			updated_at = NOW()
		WHERE id = 1
	`, publishBefore); err != nil {
		return false, fmt.Errorf("发布分组用量汇总水位: %w", err)
	}
	return dirty, nil
}

func lockGroupUsageRollupState(ctx context.Context, q sqlExecutor) error {
	var id int16
	return scanSingleRow(ctx, q, `SELECT id FROM usage_group_rollup_state WHERE id = 1 FOR UPDATE`, nil, &id)
}

// expireGroupUsageRollupsBefore 把保留下界推进到 cutoff：早于 cutoff 的 usage_logs 不属于任何可读日桶，
// 删除它们不触发失效。cutoff 须为服务端配置时区的自然日零点，使边界日桶不包含被删除的记录。
func expireGroupUsageRollupsBefore(ctx context.Context, q sqlExecutor, cutoff time.Time) error {
	result, err := q.ExecContext(ctx, `
		UPDATE usage_group_rollup_state
		SET expired_before = GREATEST(expired_before, $1),
			retained_from = GREATEST(retained_from, $1),
			updated_at = NOW()
		WHERE id = 1 AND timezone_name = $2
			AND EXISTS (SELECT 1 FROM usage_stats_repair_control WHERE id = 1 AND timezone_name = $2)
	`, cutoff.UTC(), service.GroupUsageTimezoneName())
	if err != nil {
		return fmt.Errorf("推进分组用量汇总保留下界: %w", err)
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		return fmt.Errorf("推进分组用量汇总保留下界失败: %w", service.ErrUsageStatsIncomplete)
	}
	return nil
}

// invalidateGroupUsageRollupsAt 使 affectedAt 所在自然日及之后的日桶失效；早于保留下界的时刻不生效。
func invalidateGroupUsageRollupsAt(ctx context.Context, q sqlExecutor, affectedAt time.Time) error {
	_, err := q.ExecContext(ctx,
		"SELECT invalidate_group_usage_rollups_at($1, $2)",
		affectedAt.UTC(), service.GroupUsageTimezoneName(),
	)
	return err
}
