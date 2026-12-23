//go:build unit

package repository

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

const (
	groupRollupPrecheckQuery = `SELECT closed_before::text, timezone_name, building_until IS NULL`
	groupRollupLockQuery     = `SELECT pg_try_advisory_lock\(hashtext\('usage_group_daily_rollups:build'\)\)`
	groupRollupUnlockQuery   = `SELECT pg_advisory_unlock\(hashtext\('usage_group_daily_rollups:build'\)\)`
	groupRollupBeginQuery    = `(?s)SELECT closed_before::text, retained_from, timezone_name, expired_before, building_until::text.*FOR UPDATE`
	groupRollupBuildQuery    = `(?s)SELECT building_until::text, timezone_name.*FOR KEY SHARE`
	groupRollupPublishQuery  = `(?s)SELECT closed_before::text, building_until::text, build_dirty_from::text.*FOR UPDATE`
	groupRollupRegisterExec  = `(?s)UPDATE usage_group_rollup_state.*building_until = \$4::date`
	groupRollupPublishExec   = `(?s)UPDATE usage_group_rollup_state.*SET closed_before = \$1::date,\s+building_until = NULL`
	groupRollupExpireExec    = `(?s)UPDATE usage_group_rollup_state.*expired_before = GREATEST\(expired_before, \$1\)`
	groupRollupInvalidateSQL = `SELECT invalidate_group_usage_rollups_at\(\$1, \$2\)`
)

var groupRollupEpoch = time.Unix(0, 0).UTC()

func expectGroupRollupPrecheck(mock sqlmock.Sqlmock, closedBefore, timezoneName string, idle bool) {
	mock.ExpectQuery(groupRollupPrecheckQuery).
		WillReturnRows(sqlmock.NewRows([]string{"closed_before", "timezone_name", "idle"}).
			AddRow(closedBefore, timezoneName, idle))
}

func expectGroupRollupLock(mock sqlmock.Sqlmock, locked bool) {
	mock.ExpectQuery(groupRollupLockQuery).
		WillReturnRows(sqlmock.NewRows([]string{"locked"}).AddRow(locked))
}

func expectGroupRollupUnlock(mock sqlmock.Sqlmock) {
	mock.ExpectQuery(groupRollupUnlockQuery).
		WillReturnRows(sqlmock.NewRows([]string{"unlocked"}).AddRow(true))
}

func groupRollupBeginRows(closedBefore string, retainedFrom time.Time, timezoneName string, expiredBefore time.Time, buildingUntil any) *sqlmock.Rows {
	return sqlmock.NewRows([]string{"closed_before", "retained_from", "timezone_name", "expired_before", "building_until"}).
		AddRow(closedBefore, retainedFrom, timezoneName, expiredBefore, buildingUntil)
}

func expectGroupRepairControl(mock sqlmock.Sqlmock, safeFrom time.Time, zone string) {
	mock.ExpectQuery(`SELECT raw_safe_from, timezone_name FROM usage_stats_repair_control.*FOR UPDATE`).
		WillReturnRows(sqlmock.NewRows([]string{"raw_safe_from", "timezone_name"}).AddRow(safeFrom, zone))
}

func expectGroupSafeEnd(mock sqlmock.Sqlmock, blocked any) {
	mock.ExpectQuery(`SELECT MIN[(]day_start[)] FROM usage_stats_repair_days.*state = 'quarantine' AND day_end > [$]1 AND day_start < [$]2`).
		WillReturnRows(sqlmock.NewRows([]string{"min"}).AddRow(blocked))
}

func expectGroupBuildStart(mock sqlmock.Sqlmock, begin *sqlmock.Rows, safeFrom time.Time, zone string) {
	mock.ExpectBegin()
	mock.ExpectExec(`LOCK TABLE ONLY usage_logs IN ACCESS SHARE MODE`).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery(groupRollupBeginQuery).WillReturnRows(begin)
	expectGroupRepairControl(mock, safeFrom, zone)
}

// expectGroupRollupRound 期望一轮完整的登记、计算、发布。
func expectGroupRollupRound(
	mock sqlmock.Sqlmock,
	begin *sqlmock.Rows,
	minCreatedAt *sqlmock.Rows,
	minCreatedAfter time.Time,
	register []any,
	deleteArgs []any,
	insertArgs []any,
	publishRows *sqlmock.Rows,
	publishBefore string,
) {
	zone := register[2].(string)
	expectGroupBuildStart(mock, begin, groupRollupEpoch, zone)
	expectGroupSafeEnd(mock, nil)
	if minCreatedAt != nil {
		mock.ExpectQuery(`(?s)SELECT MIN\(created_at\)\s+FROM usage_logs\s+WHERE created_at >= \$1`).
			WithArgs(minCreatedAfter).
			WillReturnRows(minCreatedAt)
	}
	mock.ExpectExec(groupRollupRegisterExec).
		WithArgs(toDriverValues(register)...).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	mock.ExpectBegin()
	mock.ExpectExec(`LOCK TABLE ONLY usage_logs IN ACCESS SHARE MODE`).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery(groupRollupBuildQuery).
		WillReturnRows(sqlmock.NewRows([]string{"building_until", "timezone_name"}).AddRow(register[3], register[2]))
	mock.ExpectExec(`DELETE FROM usage_group_daily_rollups.*bucket_date >= [$]2::date AND bucket_date < [$]3::date`).
		WithArgs(toDriverValues(append(append([]any{}, deleteArgs...), register[3]))...).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`INSERT INTO usage_group_daily_rollups`).
		WithArgs(toDriverValues(append(append([]any{}, insertArgs...), register[0]))...).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	mock.ExpectBegin()
	mock.ExpectQuery(groupRollupPublishQuery).WillReturnRows(publishRows)
	expectGroupRepairControl(mock, groupRollupEpoch, zone)
	expectGroupSafeEnd(mock, nil)
	mock.ExpectExec(groupRollupPublishExec).
		WithArgs(publishBefore).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
}

func toDriverValues(values []any) []driver.Value {
	args := make([]driver.Value, 0, len(values))
	for _, value := range values {
		args = append(args, sqlmockValue{value: value})
	}
	return args
}

// sqlmockValue 按时刻比较 time.Time（忽略 Location），其余值按相等比较。
type sqlmockValue struct{ value any }

func (v sqlmockValue) Match(actual driver.Value) bool {
	if expectedTime, ok := v.value.(time.Time); ok {
		actualTime, ok := actual.(time.Time)
		return ok && actualTime.Equal(expectedTime)
	}
	return actual == v.value
}

func publishRows(closedBefore, buildingUntil string, dirtyFrom any) *sqlmock.Rows {
	return sqlmock.NewRows([]string{"closed_before", "building_until", "build_dirty_from"}).
		AddRow(closedBefore, buildingUntil, dirtyFrom)
}

func TestDashboardAggregationRepositorySyncGroupUsageRollupsNoopsWithoutLockingAtCurrentDate(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db, mock := newSQLMock(t)
	repo := newDashboardAggregationRepositoryWithSQL(db)
	todayStart := time.Date(2026, 8, 13, 16, 0, 0, 0, time.UTC)

	expectGroupRollupPrecheck(mock, "2026-08-14", "Asia/Shanghai", true)

	require.NoError(t, repo.SyncGroupUsageRollups(context.Background(), todayStart))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDashboardAggregationRepositorySyncGroupUsageRollupsSkipsWhenAnotherBuildHoldsLock(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db, mock := newSQLMock(t)
	repo := newDashboardAggregationRepositoryWithSQL(db)
	todayStart := time.Date(2026, 8, 13, 16, 0, 0, 0, time.UTC)

	expectGroupRollupPrecheck(mock, "2026-08-13", "Asia/Shanghai", true)
	expectGroupRollupLock(mock, false)

	require.NoError(t, repo.SyncGroupUsageRollups(context.Background(), todayStart))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDashboardAggregationRepositorySyncGroupUsageRollupsBuildsAndPublishesInSeparateTransactions(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db, mock := newSQLMock(t)
	repo := newDashboardAggregationRepositoryWithSQL(db)
	todayStart := time.Date(2026, 8, 13, 16, 0, 0, 0, time.UTC)
	rebuildStart := time.Date(2026, 8, 12, 16, 0, 0, 0, time.UTC)
	retainedFrom := time.Date(2026, 5, 1, 3, 0, 0, 0, time.UTC)

	expectGroupRollupPrecheck(mock, "2026-08-13", "Asia/Shanghai", true)
	expectGroupRollupLock(mock, true)
	expectGroupRollupRound(mock,
		groupRollupBeginRows("2026-08-13", retainedFrom, "Asia/Shanghai", groupRollupEpoch, nil),
		nil, time.Time{},
		[]any{"2026-08-13", retainedFrom, "Asia/Shanghai", "2026-08-14"},
		[]any{"2026-05-01", "2026-08-13"},
		[]any{rebuildStart, todayStart, "Asia/Shanghai"},
		publishRows("2026-08-13", "2026-08-14", nil),
		"2026-08-14",
	)
	expectGroupRollupUnlock(mock)

	require.NoError(t, repo.SyncGroupUsageRollups(context.Background(), todayStart))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDashboardAggregationRepositorySyncGroupUsageRollupsRebuildsDirtyRangeBeforeFullPublish(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db, mock := newSQLMock(t)
	repo := newDashboardAggregationRepositoryWithSQL(db)
	todayStart := time.Date(2026, 8, 13, 16, 0, 0, 0, time.UTC)
	retainedFrom := time.Date(2026, 5, 1, 3, 0, 0, 0, time.UTC)

	expectGroupRollupPrecheck(mock, "2026-08-11", "Asia/Shanghai", true)
	expectGroupRollupLock(mock, true)
	// 第一轮计算期间有 08-12 的迟到写入：只发布到 08-12。
	expectGroupRollupRound(mock,
		groupRollupBeginRows("2026-08-11", retainedFrom, "Asia/Shanghai", groupRollupEpoch, nil),
		nil, time.Time{},
		[]any{"2026-08-11", retainedFrom, "Asia/Shanghai", "2026-08-14"},
		[]any{"2026-05-01", "2026-08-11"},
		[]any{time.Date(2026, 8, 10, 16, 0, 0, 0, time.UTC), todayStart, "Asia/Shanghai"},
		publishRows("2026-08-11", "2026-08-14", "2026-08-12"),
		"2026-08-12",
	)
	// 第二轮只重算脏日期之后的区间。
	expectGroupRollupRound(mock,
		groupRollupBeginRows("2026-08-12", retainedFrom, "Asia/Shanghai", groupRollupEpoch, nil),
		nil, time.Time{},
		[]any{"2026-08-12", retainedFrom, "Asia/Shanghai", "2026-08-14"},
		[]any{"2026-05-01", "2026-08-12"},
		[]any{time.Date(2026, 8, 11, 16, 0, 0, 0, time.UTC), todayStart, "Asia/Shanghai"},
		publishRows("2026-08-12", "2026-08-14", nil),
		"2026-08-14",
	)
	expectGroupRollupUnlock(mock)

	require.NoError(t, repo.SyncGroupUsageRollups(context.Background(), todayStart))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDashboardAggregationRepositorySyncGroupUsageRollupsStopsAfterMaxRoundsWithoutOverPublishing(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db, mock := newSQLMock(t)
	repo := newDashboardAggregationRepositoryWithSQL(db)
	todayStart := time.Date(2026, 8, 13, 16, 0, 0, 0, time.UTC)
	retainedFrom := time.Date(2026, 5, 1, 3, 0, 0, 0, time.UTC)

	expectGroupRollupPrecheck(mock, "2026-08-12", "Asia/Shanghai", true)
	expectGroupRollupLock(mock, true)
	for range groupUsageRollupBuildMaxRounds {
		expectGroupRollupRound(mock,
			groupRollupBeginRows("2026-08-12", retainedFrom, "Asia/Shanghai", groupRollupEpoch, nil),
			nil, time.Time{},
			[]any{"2026-08-12", retainedFrom, "Asia/Shanghai", "2026-08-14"},
			[]any{"2026-05-01", "2026-08-12"},
			[]any{time.Date(2026, 8, 11, 16, 0, 0, 0, time.UTC), todayStart, "Asia/Shanghai"},
			publishRows("2026-08-12", "2026-08-14", "2026-08-12"),
			"2026-08-12",
		)
	}
	expectGroupRollupUnlock(mock)

	require.NoError(t, repo.SyncGroupUsageRollups(context.Background(), todayStart))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDashboardAggregationRepositorySyncGroupUsageRollupsPublishKeepsUnmarkedInvalidation(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db, mock := newSQLMock(t)
	repo := newDashboardAggregationRepositoryWithSQL(db)
	todayStart := time.Date(2026, 8, 13, 16, 0, 0, 0, time.UTC)
	retainedFrom := time.Date(2026, 5, 1, 3, 0, 0, 0, time.UTC)

	expectGroupRollupPrecheck(mock, "2026-08-13", "Asia/Shanghai", true)
	expectGroupRollupLock(mock, true)
	// 计算期间水位被后退到 08-10 而没有记脏：发布不越过 08-10。
	expectGroupRollupRound(mock,
		groupRollupBeginRows("2026-08-13", retainedFrom, "Asia/Shanghai", groupRollupEpoch, nil),
		nil, time.Time{},
		[]any{"2026-08-13", retainedFrom, "Asia/Shanghai", "2026-08-14"},
		[]any{"2026-05-01", "2026-08-13"},
		[]any{time.Date(2026, 8, 12, 16, 0, 0, 0, time.UTC), todayStart, "Asia/Shanghai"},
		publishRows("2026-08-10", "2026-08-14", nil),
		"2026-08-10",
	)
	expectGroupRollupRound(mock,
		groupRollupBeginRows("2026-08-10", retainedFrom, "Asia/Shanghai", groupRollupEpoch, nil),
		nil, time.Time{},
		[]any{"2026-08-10", retainedFrom, "Asia/Shanghai", "2026-08-14"},
		[]any{"2026-05-01", "2026-08-10"},
		[]any{time.Date(2026, 8, 9, 16, 0, 0, 0, time.UTC), todayStart, "Asia/Shanghai"},
		publishRows("2026-08-10", "2026-08-14", nil),
		"2026-08-14",
	)
	expectGroupRollupUnlock(mock)

	require.NoError(t, repo.SyncGroupUsageRollups(context.Background(), todayStart))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDashboardAggregationRepositorySyncGroupUsageRollupsRebuildsWhenTimezoneChanges(t *testing.T) {
	useGroupUsageRepositoryTestTimezone(t, "America/New_York")
	db, mock := newSQLMock(t)
	repo := newDashboardAggregationRepositoryWithSQL(db)
	todayStart := time.Date(2026, 3, 9, 4, 0, 0, 0, time.UTC)
	retainedFrom := time.Date(2026, 3, 1, 5, 0, 0, 0, time.UTC)

	expectGroupRollupPrecheck(mock, "2026-03-09", "Asia/Shanghai", true)
	expectGroupRollupLock(mock, true)
	expectGroupRollupRound(mock,
		groupRollupBeginRows("2026-03-09", groupRollupEpoch, "Asia/Shanghai", groupRollupEpoch, nil),
		sqlmock.NewRows([]string{"min"}).AddRow(retainedFrom), groupRollupEpoch,
		[]any{"2026-03-01", retainedFrom, "America/New_York", "2026-03-09"},
		[]any{"2026-03-01", "2026-03-01"},
		[]any{retainedFrom, todayStart, "America/New_York"},
		publishRows("2026-03-01", "2026-03-09", nil),
		"2026-03-09",
	)
	expectGroupRollupUnlock(mock)

	require.NoError(t, repo.SyncGroupUsageRollups(context.Background(), todayStart))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDashboardAggregationRepositorySyncGroupUsageRollupsFullRebuildExcludesExpiredRows(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db, mock := newSQLMock(t)
	repo := newDashboardAggregationRepositoryWithSQL(db)
	todayStart := time.Date(2026, 8, 13, 16, 0, 0, 0, time.UTC)
	// 保留下界不在 Asia/Shanghai 的日界上（例如在其他时区下推进）：重建只计入下界之后的记录。
	expiredBefore := time.Date(2026, 5, 1, 18, 0, 0, 0, time.UTC)
	earliestRetained := time.Date(2026, 5, 1, 19, 0, 0, 0, time.UTC)

	expectGroupRollupPrecheck(mock, "1970-01-01", "Asia/Shanghai", true)
	expectGroupRollupLock(mock, true)
	expectGroupRollupRound(mock,
		groupRollupBeginRows("1970-01-01", groupRollupEpoch, "Asia/Shanghai", expiredBefore, nil),
		sqlmock.NewRows([]string{"min"}).AddRow(earliestRetained), expiredBefore,
		[]any{"2026-05-02", earliestRetained, "Asia/Shanghai", "2026-08-14"},
		[]any{"2026-05-02", "2026-05-02"},
		[]any{expiredBefore, todayStart, "Asia/Shanghai"},
		publishRows("2026-05-02", "2026-08-14", nil),
		"2026-08-14",
	)
	expectGroupRollupUnlock(mock)

	require.NoError(t, repo.SyncGroupUsageRollups(context.Background(), todayStart))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDashboardAggregationRepositorySyncGroupUsageRollupsKeepsRetainedFromAtExpiredFloor(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db, mock := newSQLMock(t)
	repo := newDashboardAggregationRepositoryWithSQL(db)
	todayStart := time.Date(2026, 8, 13, 16, 0, 0, 0, time.UTC)
	staleRetainedFrom := time.Date(2026, 5, 1, 3, 0, 0, 0, time.UTC)
	expiredBefore := time.Date(2026, 5, 14, 16, 0, 0, 0, time.UTC)

	expectGroupRollupPrecheck(mock, "2026-08-13", "Asia/Shanghai", true)
	expectGroupRollupLock(mock, true)
	// retained_from 早于保留下界（例如被其他版本的同步改写）：登记与清理都以保留下界为起点。
	expectGroupRollupRound(mock,
		groupRollupBeginRows("2026-08-13", staleRetainedFrom, "Asia/Shanghai", expiredBefore, nil),
		nil, time.Time{},
		[]any{"2026-08-13", expiredBefore, "Asia/Shanghai", "2026-08-14"},
		[]any{"2026-05-15", "2026-08-13"},
		[]any{time.Date(2026, 8, 12, 16, 0, 0, 0, time.UTC), todayStart, "Asia/Shanghai"},
		publishRows("2026-08-13", "2026-08-14", nil),
		"2026-08-14",
	)
	expectGroupRollupUnlock(mock)

	require.NoError(t, repo.SyncGroupUsageRollups(context.Background(), todayStart))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDashboardAggregationRepositorySyncGroupUsageRollupsClearsStaleBuildMarkWhenPublished(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db, mock := newSQLMock(t)
	repo := newDashboardAggregationRepositoryWithSQL(db)
	todayStart := time.Date(2026, 8, 13, 16, 0, 0, 0, time.UTC)

	expectGroupRollupPrecheck(mock, "2026-08-14", "Asia/Shanghai", false)
	expectGroupRollupLock(mock, true)
	expectGroupBuildStart(mock, groupRollupBeginRows("2026-08-14", groupRollupEpoch, "Asia/Shanghai", groupRollupEpoch, "2026-08-14"), groupRollupEpoch, "Asia/Shanghai")
	mock.ExpectExec(`(?s)UPDATE usage_group_rollup_state\s+SET building_until = NULL`).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	expectGroupRollupUnlock(mock)

	require.NoError(t, repo.SyncGroupUsageRollups(context.Background(), todayStart))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDashboardAggregationRepositorySyncGroupUsageRollupsRejectsFutureWatermark(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db, mock := newSQLMock(t)
	repo := newDashboardAggregationRepositoryWithSQL(db)
	todayStart := time.Date(2026, 8, 13, 16, 0, 0, 0, time.UTC)

	expectGroupRollupPrecheck(mock, "2026-08-15", "Asia/Shanghai", true)
	expectGroupRollupLock(mock, true)
	expectGroupBuildStart(mock, groupRollupBeginRows("2026-08-15", groupRollupEpoch, "Asia/Shanghai", groupRollupEpoch, nil), groupRollupEpoch, "Asia/Shanghai")
	mock.ExpectRollback()
	expectGroupRollupUnlock(mock)

	err := repo.SyncGroupUsageRollups(context.Background(), todayStart)
	require.ErrorContains(t, err, "未来")
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDashboardAggregationRepositorySyncGroupUsageRollupsAbortsWhenBuildMarkReplaced(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db, mock := newSQLMock(t)
	repo := newDashboardAggregationRepositoryWithSQL(db)
	todayStart := time.Date(2026, 8, 13, 16, 0, 0, 0, time.UTC)
	retainedFrom := time.Date(2026, 5, 1, 3, 0, 0, 0, time.UTC)

	expectGroupRollupPrecheck(mock, "2026-08-13", "Asia/Shanghai", true)
	expectGroupRollupLock(mock, true)
	expectGroupBuildStart(mock, groupRollupBeginRows("2026-08-13", retainedFrom, "Asia/Shanghai", groupRollupEpoch, nil), groupRollupEpoch, "Asia/Shanghai")
	expectGroupSafeEnd(mock, nil)
	mock.ExpectExec(groupRollupRegisterExec).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	mock.ExpectBegin()
	mock.ExpectExec(`LOCK TABLE ONLY usage_logs IN ACCESS SHARE MODE`).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery(groupRollupBuildQuery).
		WillReturnRows(sqlmock.NewRows([]string{"building_until", "timezone_name"}).AddRow(nil, "Asia/Shanghai"))
	mock.ExpectRollback()
	expectGroupRollupUnlock(mock)

	err := repo.SyncGroupUsageRollups(context.Background(), todayStart)
	require.ErrorIs(t, err, errGroupUsageRollupBuildPreempted)
	require.NoError(t, mock.ExpectationsWereMet())
}

func expectDashboardRecomputeStart(mock sqlmock.Sqlmock) {
	mock.ExpectBegin()
	mock.ExpectExec(`LOCK TABLE ONLY usage_logs IN ACCESS SHARE MODE`).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery(`SELECT id FROM usage_group_rollup_state.*FOR UPDATE`).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(1))
	expectGroupRepairControl(mock, groupRollupEpoch, "Asia/Shanghai")
	mock.ExpectQuery(`(?s)SELECT day_start.*state = 'quarantine'`).
		WithArgs("Asia/Shanghai", sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"day_start", "state"}))
}

func TestDashboardAggregationRepositoryRecomputeRangeInvalidatesGroupRollupsBeforeDashboardRebuild(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db, mock := newSQLMock(t)
	repo := newDashboardAggregationRepositoryWithSQL(db)
	start := time.Date(2026, 8, 1, 3, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)

	expectDashboardRecomputeStart(mock)
	mock.ExpectExec(groupRollupInvalidateSQL).
		WithArgs(start, "Asia/Shanghai").
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(`DELETE FROM usage_group_daily_rollups.*bucket_date >= .*SELECT closed_before`).
		WithArgs("2026-08-01", "2026-08-02").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`DELETE FROM usage_dashboard_hourly`).
		WillReturnError(sql.ErrConnDone)
	mock.ExpectRollback()

	err := repo.RecomputeRange(context.Background(), start, end)
	require.ErrorIs(t, err, sql.ErrConnDone)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDashboardAggregationRepositoryRecomputeRangeLeavesGroupRollupRebuildToSync(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db, mock := newSQLMock(t)
	repo := newDashboardAggregationRepositoryWithSQL(db)
	start := time.Date(2026, 8, 1, 3, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)

	expectDashboardRecomputeStart(mock)
	mock.ExpectExec(groupRollupInvalidateSQL).
		WithArgs(start, "Asia/Shanghai").
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(`DELETE FROM usage_group_daily_rollups.*bucket_date >= .*SELECT closed_before`).
		WithArgs("2026-08-01", "2026-08-02").
		WillReturnResult(sqlmock.NewResult(0, 1))
	for _, query := range []string{
		`DELETE FROM usage_dashboard_hourly WHERE`,
		`DELETE FROM usage_dashboard_hourly_users WHERE`,
		`DELETE FROM usage_dashboard_daily WHERE`,
		`DELETE FROM usage_dashboard_daily_users WHERE`,
		`INSERT INTO usage_dashboard_hourly_users`,
		`INSERT INTO usage_dashboard_daily_users`,
		`INSERT INTO usage_dashboard_hourly`,
		`INSERT INTO usage_dashboard_daily`,
	} {
		mock.ExpectExec(query).WillReturnResult(sqlmock.NewResult(0, 1))
	}
	mock.ExpectCommit()

	require.NoError(t, repo.RecomputeRange(context.Background(), start, end))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDashboardAggregationRepositoryRecomputeRangeStopsWhenInvalidationFails(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db, mock := newSQLMock(t)
	repo := newDashboardAggregationRepositoryWithSQL(db)
	start := time.Date(2026, 8, 1, 3, 0, 0, 0, time.UTC)

	expectDashboardRecomputeStart(mock)
	mock.ExpectExec(groupRollupInvalidateSQL).
		WithArgs(start, "Asia/Shanghai").
		WillReturnError(sql.ErrConnDone)
	mock.ExpectRollback()

	err := repo.RecomputeRange(context.Background(), start, start.Add(time.Hour))
	require.ErrorIs(t, err, sql.ErrConnDone)
	require.NoError(t, mock.ExpectationsWereMet())
}

func expectRepairAdvance(mock sqlmock.Sqlmock, cutoff time.Time, zone string) {
	expectGroupRepairControl(mock, groupRollupEpoch, zone)
	mock.ExpectExec(`UPDATE usage_stats_repair_control`).WithArgs(cutoff).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`UPDATE usage_stats_repair_days`).WithArgs(cutoff).WillReturnResult(sqlmock.NewResult(0, 1))
}

func expectRetentionBatch(mock sqlmock.Sqlmock, cutoff time.Time, zone string, count int) {
	mock.ExpectBegin()
	mock.ExpectExec(`LOCK TABLE ONLY usage_logs IN ROW EXCLUSIVE MODE`).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery(`SELECT id FROM usage_group_rollup_state.*FOR UPDATE`).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(1))
	expectRepairAdvance(mock, cutoff, zone)
	query := mock.ExpectQuery(`(?s)SELECT tableoid, ctid.*WHERE created_at < [$]1.*ORDER BY created_at ASC, id ASC.*DELETE FROM usage_logs.*WHERE [(]tableoid, ctid[)] IN.*RETURNING created_at.*INSERT INTO usage_dashboard_retained_days.*SELECT COUNT.*FROM deleted`).
		WithArgs(cutoff, usageLogsCleanupBatchSize, zone)
	if count < 0 {
		query.WillReturnError(sql.ErrConnDone)
		mock.ExpectRollback()
		return
	}
	query.WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(count))
	if count == 0 {
		mock.ExpectRollback()
	} else {
		mock.ExpectCommit()
	}
}

func expectPartitionCheck(mock sqlmock.Sqlmock, name string, cutoff time.Time, retained any) {
	mock.ExpectBegin()
	mock.ExpectExec(`SET LOCAL lock_timeout = '3000ms'`).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(`LOCK TABLE ONLY usage_logs IN ACCESS EXCLUSIVE MODE`).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(`LOCK TABLE "` + name + `" IN ACCESS EXCLUSIVE MODE`).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery(`SELECT expired_before FROM usage_group_rollup_state.*FOR UPDATE`).
		WillReturnRows(sqlmock.NewRows([]string{"expired_before"}).AddRow(cutoff))
	mock.ExpectQuery(`SELECT MIN[(]created_at[)] FROM "` + name + `" WHERE created_at >= [$]1`).
		WithArgs(cutoff).
		WillReturnRows(sqlmock.NewRows([]string{"min"}).AddRow(retained))
}

func TestDashboardAggregationRepositoryCleanupUsageLogsExpiresWholeDaysBeforeDeleting(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db, mock := newSQLMock(t)
	repo := newDashboardAggregationRepositoryWithSQL(db)
	// 2026-07-01 13:00 +08 对齐到 2026-07-01 00:00 +08。
	cutoff := time.Date(2026, 7, 1, 5, 0, 0, 0, time.UTC)
	alignedCutoff := time.Date(2026, 6, 30, 16, 0, 0, 0, time.UTC)
	fixedNow := time.Date(2026, 8, 14, 8, 0, 0, 0, time.UTC)
	repo.clock = func() time.Time { return fixedNow }

	mock.ExpectExec(groupRollupExpireExec).
		WithArgs(alignedCutoff, "Asia/Shanghai").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`SELECT EXISTS`).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	expectRetentionBatch(mock, alignedCutoff, "Asia/Shanghai", usageLogsCleanupBatchSize)
	expectRetentionBatch(mock, alignedCutoff, "Asia/Shanghai", 3)
	expectGroupRollupPrecheck(mock, service.GroupUsageDate(service.GroupUsageTodayStart(fixedNow)), "Asia/Shanghai", true)

	require.NoError(t, repo.CleanupUsageLogs(context.Background(), cutoff))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDashboardAggregationRepositoryCleanupUsageLogsPartitionedPreservesRetainedRows(t *testing.T) {
	useGroupUsageRepositoryTestTimezone(t, "UTC")
	db, mock := newSQLMock(t)
	repo := newDashboardAggregationRepositoryWithSQL(db)
	cutoff := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	fixedNow := time.Date(2026, 9, 29, 8, 0, 0, 0, time.UTC)
	repo.clock = func() time.Time { return fixedNow }
	// 6 月分区建于 UTC-5 会话时区，上界是 07-01 05:00 UTC，包含保留下界之后的记录。
	retainedInJunePartition := time.Date(2026, 7, 1, 3, 0, 0, 0, time.UTC)

	mock.ExpectExec(groupRollupExpireExec).
		WithArgs(cutoff, "UTC").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`SELECT EXISTS`).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectQuery(`SELECT c.relname`).
		WillReturnRows(sqlmock.NewRows([]string{"relname"}).
			AddRow("usage_logs_202606").
			AddRow("usage_logs_invalid").
			AddRow("usage_logs_202604").
			AddRow("usage_logs_202607"))

	// 4 月分区全部早于保留下界：直接删除。
	expectPartitionCheck(mock, "usage_logs_202604", cutoff, nil)
	expectRepairAdvance(mock, cutoff, "UTC")
	mock.ExpectExec(`DROP TABLE IF EXISTS "usage_logs_202604"`).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectCommit()
	// 六月分区仍含保留期内记录，不得 DROP，由后续按行清理剪除过期行。
	expectPartitionCheck(mock, "usage_logs_202606", cutoff, retainedInJunePartition)
	mock.ExpectRollback()
	expectRetentionBatch(mock, cutoff, "UTC", 1)
	expectGroupRollupPrecheck(mock, service.GroupUsageDate(service.GroupUsageTodayStart(fixedNow)), "UTC", true)

	require.NoError(t, repo.CleanupUsageLogs(context.Background(), cutoff))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDashboardAggregationRepositoryCleanupUsageLogsStopsWhenExpireFails(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db, mock := newSQLMock(t)
	repo := newDashboardAggregationRepositoryWithSQL(db)
	cutoff := time.Date(2026, 6, 30, 16, 0, 0, 0, time.UTC)

	mock.ExpectExec(groupRollupExpireExec).
		WithArgs(cutoff, "Asia/Shanghai").
		WillReturnError(sql.ErrConnDone)

	err := repo.CleanupUsageLogs(context.Background(), cutoff)
	require.ErrorIs(t, err, sql.ErrConnDone)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDashboardAggregationRepositoryCleanupUsageLogsBatchFailureStopsWithoutSync(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db, mock := newSQLMock(t)
	repo := newDashboardAggregationRepositoryWithSQL(db)
	cutoff := time.Date(2026, 6, 30, 16, 0, 0, 0, time.UTC)

	mock.ExpectExec(groupRollupExpireExec).
		WithArgs(cutoff, "Asia/Shanghai").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`SELECT EXISTS`).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	expectRetentionBatch(mock, cutoff, "Asia/Shanghai", -1)

	err := repo.CleanupUsageLogs(context.Background(), cutoff)
	require.ErrorIs(t, err, sql.ErrConnDone)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDashboardAggregationRepositoryCleanupUsageLogsSkipsPartitionWhenDropLockTimesOut(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db, mock := newSQLMock(t)
	repo := newDashboardAggregationRepositoryWithSQL(db)
	cutoff := time.Date(2026, 7, 17, 16, 0, 0, 0, time.UTC)
	fixedNow := time.Date(2026, 8, 14, 8, 0, 0, 0, time.UTC)
	repo.clock = func() time.Time { return fixedNow }

	mock.ExpectExec(groupRollupExpireExec).
		WithArgs(cutoff, "Asia/Shanghai").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`SELECT EXISTS`).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectQuery(`SELECT c.relname`).
		WillReturnRows(sqlmock.NewRows([]string{"relname"}).AddRow("usage_logs_202604"))
	mock.ExpectBegin()
	mock.ExpectExec(`SET LOCAL lock_timeout`).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(`LOCK TABLE ONLY usage_logs IN ACCESS EXCLUSIVE MODE`).
		WillReturnError(&pq.Error{Code: "55P03", Message: "canceling statement due to lock timeout"})
	mock.ExpectRollback()
	// 分区保留，其中的过期记录由按行删除清理。
	expectRetentionBatch(mock, cutoff, "Asia/Shanghai", 5)
	expectGroupRollupPrecheck(mock, service.GroupUsageDate(service.GroupUsageTodayStart(fixedNow)), "Asia/Shanghai", true)

	require.NoError(t, repo.CleanupUsageLogs(context.Background(), cutoff))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDashboardAggregationRepositoryCleanupUsageLogsPartitionFailureRollsBackAndStops(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db, mock := newSQLMock(t)
	repo := newDashboardAggregationRepositoryWithSQL(db)
	cutoff := time.Date(2026, 7, 17, 16, 0, 0, 0, time.UTC)
	dropErr := errors.New("drop partition failed")

	mock.ExpectExec(groupRollupExpireExec).
		WithArgs(cutoff, "Asia/Shanghai").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`SELECT EXISTS`).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectQuery(`SELECT c.relname`).
		WillReturnRows(sqlmock.NewRows([]string{"relname"}).
			AddRow("usage_logs_202606").
			AddRow("usage_logs_202604"))
	expectPartitionCheck(mock, "usage_logs_202604", cutoff, nil)
	expectRepairAdvance(mock, cutoff, "Asia/Shanghai")
	mock.ExpectExec(`DROP TABLE IF EXISTS "usage_logs_202604"`).
		WillReturnError(dropErr)
	mock.ExpectRollback()

	err := repo.CleanupUsageLogs(context.Background(), cutoff)
	require.ErrorIs(t, err, dropErr)
	require.NoError(t, mock.ExpectationsWereMet())
}

// P1-7：raw_safe_from 落在当天中途（迁移时刻）时，最早可重算日为下一天；
// 当天因明细不完整必须隔离，不得 DELETE/重建当天桶。
func TestDashboardAggregationRepositorySyncGroupUsageRollupsSafeFromMiddayStartsNextDay(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db, mock := newSQLMock(t)
	repo := newDashboardAggregationRepositoryWithSQL(db)
	todayStart := time.Date(2026, 8, 13, 16, 0, 0, 0, time.UTC) // 2026-08-14 00:00+08
	rawSafeFrom := time.Date(2026, 8, 9, 22, 0, 0, 0, time.UTC) // 2026-08-10 06:00+08（当天中途）
	closedBefore := "2026-08-09"

	expectGroupRollupPrecheck(mock, closedBefore, "Asia/Shanghai", true)
	expectGroupRollupLock(mock, true)
	expectGroupBuildStart(mock, groupRollupBeginRows(closedBefore, groupRollupEpoch, "Asia/Shanghai", groupRollupEpoch, nil), rawSafeFrom, "Asia/Shanghai")
	// 08-10（raw_safe_from 所在日）不完整 → 持久隔离
	// gap 隔离起点是已发布水位 closedBefore 的本地零点（08-09 00:00+08 = 08-08 16:00 UTC）
	closedTime := time.Date(2026, 8, 8, 16, 0, 0, 0, time.UTC)
	// gap [closedTime, rebuildStart) 含 08-09、08-10 两日，均持久隔离
	mock.ExpectExec(`INSERT INTO usage_stats_repair_days`).
		WithArgs("Asia/Shanghai", closedTime, closedTime.AddDate(0, 0, 1), "raw_history_incomplete").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`INSERT INTO usage_stats_repair_days`).
		WithArgs("Asia/Shanghai", closedTime.AddDate(0, 0, 1), closedTime.AddDate(0, 0, 2), "raw_history_incomplete").
		WillReturnResult(sqlmock.NewResult(0, 1))
	// The newly quarantined gap starts at closedBefore. No bucket or watermark
	// may be changed, even though raw data after 08-11 is complete.
	mock.ExpectCommit()
	expectGroupRollupUnlock(mock)

	require.NoError(t, repo.SyncGroupUsageRollups(context.Background(), todayStart))
	require.NoError(t, mock.ExpectationsWereMet(), "raw_safe_from 当天中途→重建从下一天起，当天隔离不 DELETE")
}

// P1-16：sync 后水位不得越过未证实完整的隔离日——mid-range quarantine 日
// 使 watermark 只推进到该日之前；DELETE/重建不覆盖隔离日。
func TestDashboardAggregationRepositorySyncGroupUsageRollupsStopsAtQuarantinedDay(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db, mock := newSQLMock(t)
	repo := newDashboardAggregationRepositoryWithSQL(db)
	todayStart := time.Date(2026, 8, 13, 16, 0, 0, 0, time.UTC) // 2026-08-14 00:00+08
	closedBefore := "2026-08-09"
	quarantineDay := time.Date(2026, 8, 12, 16, 0, 0, 0, time.UTC) // 2026-08-13 00:00+08 隔离
	rebuildStart := time.Date(2026, 8, 8, 16, 0, 0, 0, time.UTC)   // Parse("2026-08-09") 本地零点

	expectGroupRollupPrecheck(mock, closedBefore, "Asia/Shanghai", true)
	expectGroupRollupLock(mock, true)
	expectGroupBuildStart(mock, groupRollupBeginRows(closedBefore, groupRollupEpoch, "Asia/Shanghai", groupRollupEpoch, nil), groupRollupEpoch, "Asia/Shanghai")
	mock.ExpectQuery(`SELECT MIN[(]day_start[)] FROM usage_stats_repair_days.*state = 'quarantine'`).
		WithArgs(rebuildStart, todayStart).
		WillReturnRows(sqlmock.NewRows([]string{"min"}).AddRow(quarantineDay))
	mock.ExpectExec(groupRollupRegisterExec).
		WithArgs(closedBefore, groupRollupEpoch, "Asia/Shanghai", "2026-08-13").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	mock.ExpectBegin()
	mock.ExpectExec(`LOCK TABLE ONLY usage_logs IN ACCESS SHARE MODE`).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery(groupRollupBuildQuery).
		WillReturnRows(sqlmock.NewRows([]string{"building_until", "timezone_name"}).AddRow("2026-08-13", "Asia/Shanghai"))
	mock.ExpectExec(`DELETE FROM usage_group_daily_rollups.*bucket_date >= [$]2::date AND bucket_date < [$]3::date`).
		WithArgs("1970-01-01", closedBefore, "2026-08-13").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`INSERT INTO usage_group_daily_rollups`).
		WithArgs(rebuildStart, quarantineDay, "Asia/Shanghai", closedBefore).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	mock.ExpectBegin()
	mock.ExpectQuery(groupRollupPublishQuery).WillReturnRows(publishRows(closedBefore, "2026-08-13", nil))
	expectGroupRepairControl(mock, groupRollupEpoch, "Asia/Shanghai")
	expectGroupSafeEnd(mock, nil)
	mock.ExpectExec(groupRollupPublishExec).WithArgs("2026-08-13").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	expectGroupRollupUnlock(mock)

	require.NoError(t, repo.SyncGroupUsageRollups(context.Background(), todayStart))
	require.NoError(t, mock.ExpectationsWereMet(), "水位不越过未证实完整的隔离日")
}

func TestGroupUsageRollupRefusesTimezoneChangeWithoutFullHistory(t *testing.T) {
	useGroupUsageRepositoryTestTimezone(t, "America/New_York")
	db, mock := newSQLMock(t)
	repo := newDashboardAggregationRepositoryWithSQL(db)
	today := time.Date(2026, 3, 9, 4, 0, 0, 0, time.UTC)
	expectGroupRollupPrecheck(mock, "2026-03-09", "Asia/Shanghai", true)
	expectGroupRollupLock(mock, true)
	expectGroupBuildStart(mock, groupRollupBeginRows("2026-03-09", groupRollupEpoch, "Asia/Shanghai", groupRollupEpoch, nil), today.Add(-time.Hour), "America/New_York")
	mock.ExpectRollback()
	expectGroupRollupUnlock(mock)

	require.ErrorContains(t, repo.SyncGroupUsageRollups(context.Background(), today), "timezone mismatch")
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestGroupUsageRollupRechecksQuarantineBeforePublishing(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db, mock := newSQLMock(t)
	ctx := context.Background()
	plan := &groupUsageRollupBuildPlan{
		startDate:    "2026-08-11",
		targetDate:   "2026-08-14",
		rowsFrom:     time.Date(2026, 8, 10, 16, 0, 0, 0, time.UTC),
		rowsBefore:   time.Date(2026, 8, 13, 16, 0, 0, 0, time.UTC),
		timezoneName: "Asia/Shanghai",
	}
	mock.ExpectBegin()
	mock.ExpectQuery(groupRollupPublishQuery).WillReturnRows(publishRows(plan.startDate, plan.targetDate, nil))
	expectGroupRepairControl(mock, groupRollupEpoch, plan.timezoneName)
	expectGroupSafeEnd(mock, time.Date(2026, 8, 11, 16, 0, 0, 0, time.UTC))
	mock.ExpectExec(groupRollupPublishExec).WithArgs("2026-08-12").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	dirty, err := publishGroupUsageRollups(ctx, tx, plan)
	require.NoError(t, err)
	require.False(t, dirty)
	require.NoError(t, tx.Commit())
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestUsageStatsRepair_RetentionUsesFirstInstantAfterMidnightGap(t *testing.T) {
	useGroupUsageRepositoryTestTimezone(t, "America/Santiago")
	db, mock := newSQLMock(t)
	// 当地 2026-09-06 00:00 跳到 01:00，首个有效时刻为 04:00 UTC。
	cutoff := time.Date(2026, 9, 6, 4, 0, 0, 0, time.UTC)
	expectRetentionBatch(mock, cutoff, "America/Santiago", 1)
	count, err := cleanupUsageLogsBatchWithRollupInvalidation(context.Background(), db, cutoff)
	require.NoError(t, err)
	require.Equal(t, int64(1), count)
	require.NoError(t, mock.ExpectationsWereMet())
}

func setGroupUsageRollupTestTimezone(t *testing.T) {
	t.Helper()
	useGroupUsageRepositoryTestTimezone(t, "Asia/Shanghai")
}
