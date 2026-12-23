package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

// getPerformanceStatsAt 获取截至 now 的近 5 分钟 RPM 和 TPM，可选按用户过滤。
func (r *usageLogRepository) getPerformanceStatsAt(ctx context.Context, userID int64, now time.Time) (rpm, tpm int64, err error) {
	filterColumn, filterValue := "", int64(0)
	if userID > 0 {
		filterColumn, filterValue = "user_id", userID
	}
	return r.queryPerformanceStats(ctx, now, filterColumn, filterValue, false)
}

// dashboardPerformanceWindow 是仪表盘 RPM/TPM 的滑动窗口。
const dashboardPerformanceWindow = 5 * time.Minute

// dashboardPerformanceMinCoveredMinutes 是分母下限。与渠道监控 V2 的 covered minutes
// 一致：区间为空时按 1 分钟计，避免除以 0 或把速率放大成噪声。
const dashboardPerformanceMinCoveredMinutes = 1.0

// dashboardPerformanceCoveredMinutes 返回窗口内实际覆盖的分钟数，作为 RPM/TPM 的分母。
//
// coverageStart 是原始 usage_logs 的完整性边界（usage_stats_repair_control.raw_safe_from）：
// 该时刻之前的历史可能已被保留策略清理或尚未验证，不能计入分子，也不应算进分母。
// 与渠道监控 V2 的 channelMonitorV2CoveredMinutes 同口径——分母取「窗口 ∩ 实际覆盖区间」，
// 而不是写死窗口长度：
//   - 边界早于窗口起点（稳态）→ 覆盖时长就是整窗口 5 分钟，结果与旧的写死 /5 逐位一致；
//   - 边界落在窗口内（新库、恢复、保留清理后重新积累）→ 只有后半段有数据，旧实现仍除以 5，
//     速率被系统性低估（4 次请求 / 2 分钟真实覆盖应报 2 RPM，旧实现报 0）。
//
// 零值表示边界未知（控制行缺失，例如迁移 260 尚未执行），此时按整窗口计算，保持旧行为。
func dashboardPerformanceCoveredMinutes(now, coverageStart time.Time) float64 {
	start := now.Add(-dashboardPerformanceWindow)
	if coverageStart.After(start) {
		start = coverageStart
	}
	covered := now.Sub(start).Minutes()
	if covered < dashboardPerformanceMinCoveredMinutes {
		return dashboardPerformanceMinCoveredMinutes
	}
	if covered > dashboardPerformanceWindow.Minutes() {
		return dashboardPerformanceWindow.Minutes()
	}
	return covered
}

// dashboardPerformanceRate 把窗口内的总量折算成每分钟速率。
// 截断（而不是四舍五入）保持旧实现 count/5 的整数语义。
func dashboardPerformanceRate(total int64, minutes float64) int64 {
	if total <= 0 {
		return 0
	}
	return int64(float64(total) / minutes)
}

// queryPerformanceStats 计算滑动窗口内的平均 RPM/TPM。
//
// 分母是窗口内实际覆盖的分钟数（见 dashboardPerformanceCoveredMinutes），不再写死
// 除以 5。filterColumn 只由本文件内的调用方传入常量（user_id / api_key_id），不来自
// 外部输入。
//
// includeCacheTokens 保留两条既有的 token 组成：管理员/用户仪表盘只算 input+output，
// API Key 仪表盘含缓存 token。TPM 是否统一计入缓存见
// project-docs/reviews/2026-11-14-rpm-alignment/ 的分析，本次不改 token 组成。
func (r *usageLogRepository) queryPerformanceStats(ctx context.Context, now time.Time, filterColumn string, filterValue int64, includeCacheTokens bool) (rpm, tpm int64, err error) {
	tokenExpr := "input_tokens + output_tokens"
	if includeCacheTokens {
		tokenExpr = "input_tokens + output_tokens + cache_creation_tokens + cache_read_tokens"
	}
	// 严格模式分子和分母同时截到可信起点。本地明细按完整五分钟计算。
	boundary := "(SELECT raw_safe_from FROM usage_stats_repair_control WHERE id = 1)"
	if usagestats.IsLocalUsage(ctx) {
		boundary = "NULL::timestamptz"
	}
	query := `
		SELECT
			COUNT(*) as request_count,
			COALESCE(SUM(` + tokenExpr + `), 0) as token_count,
			` + boundary + ` as coverage_start
		FROM usage_logs
		WHERE created_at >= GREATEST($1::timestamptz, ` + boundary + `) AND created_at < $2`
	args := []any{now.Add(-dashboardPerformanceWindow), now}
	if filterColumn != "" {
		query += " AND " + filterColumn + " = $3"
		args = append(args, filterValue)
	}

	var requestCount, tokenCount int64
	var coverageStart sql.NullTime
	if err := scanSingleRow(ctx, r.sql, query, args, &requestCount, &tokenCount, &coverageStart); err != nil {
		return 0, 0, err
	}
	minutes := dashboardPerformanceCoveredMinutes(now, coverageStart.Time)
	return dashboardPerformanceRate(requestCount, minutes), dashboardPerformanceRate(tokenCount, minutes), nil
}

// UserStats 用户使用统计
type UserStats struct {
	TotalRequests   int64   `json:"total_requests"`
	TotalTokens     int64   `json:"total_tokens"`
	TotalCost       float64 `json:"total_cost"`
	InputTokens     int64   `json:"input_tokens"`
	OutputTokens    int64   `json:"output_tokens"`
	CacheReadTokens int64   `json:"cache_read_tokens"`
}

func (r *usageLogRepository) GetUserStats(ctx context.Context, userID int64, startTime, endTime time.Time) (*UserStats, error) {
	query := `
		SELECT
			COUNT(*) as total_requests,
			COALESCE(SUM(input_tokens + output_tokens + cache_creation_tokens + cache_read_tokens), 0) as total_tokens,
			COALESCE(SUM(actual_cost), 0) as total_cost,
			COALESCE(SUM(input_tokens), 0) as input_tokens,
			COALESCE(SUM(output_tokens), 0) as output_tokens,
			COALESCE(SUM(cache_read_tokens), 0) as cache_read_tokens
		FROM usage_logs
		WHERE user_id = $1 AND created_at >= $2 AND created_at < $3
	`

	stats := &UserStats{}
	if err := scanSingleRow(
		ctx,
		r.sql,
		query,
		[]any{userID, startTime, endTime},
		&stats.TotalRequests,
		&stats.TotalTokens,
		&stats.TotalCost,
		&stats.InputTokens,
		&stats.OutputTokens,
		&stats.CacheReadTokens,
	); err != nil {
		return nil, err
	}
	return stats, nil
}

// DashboardStats 仪表盘统计
type DashboardStats = usagestats.DashboardStats

func (r *usageLogRepository) GetDashboardStats(ctx context.Context) (*DashboardStats, error) {
	stats := &DashboardStats{}
	now := timezone.Now()
	todayStart := timezone.StartOfDay(now)

	if err := r.fillDashboardEntityStats(ctx, stats, todayStart, now); err != nil {
		return nil, err
	}
	if err := r.fillDashboardUsageStatsAggregated(ctx, stats, todayStart, now); err != nil {
		return nil, err
	}

	return stats, nil
}

func (r *usageLogRepository) GetDashboardStatsWithRange(ctx context.Context, start, end time.Time) (*DashboardStats, error) {
	startUTC := start.UTC()
	endUTC := end.UTC()
	if !endUTC.After(startUTC) {
		return nil, errors.New("统计时间范围无效")
	}

	stats := &DashboardStats{}
	now := timezone.Now()
	todayStart := timezone.StartOfDay(now)

	if err := r.fillDashboardEntityStats(ctx, stats, todayStart, now); err != nil {
		return nil, err
	}
	if err := r.readUsageStatsSnapshot(ctx, func(snapshot *usageLogRepository) error {
		if err := snapshot.setDashboardUsageAvailability(ctx, stats, startUTC, endUTC, todayStart, now, true); err != nil {
			return err
		}
		if err := snapshot.fillDashboardUsageStatsFromUsageLogs(ctx, stats, startUTC, endUTC, todayStart, now, dashboardHistory{}); err != nil {
			return err
		}
		return snapshot.fillDashboardPerformance(ctx, stats, now)
	}); err != nil {
		return nil, err
	}

	return stats, nil
}

func (r *usageLogRepository) fillDashboardEntityStats(ctx context.Context, stats *DashboardStats, todayUTC, now time.Time) error {
	userStatsQuery := `
		SELECT
			COUNT(*) as total_users,
			COUNT(CASE WHEN created_at >= $1 THEN 1 END) as today_new_users
		FROM users
		WHERE deleted_at IS NULL
	`
	if err := scanSingleRow(
		ctx,
		r.sql,
		userStatsQuery,
		[]any{todayUTC},
		&stats.TotalUsers,
		&stats.TodayNewUsers,
	); err != nil {
		return err
	}

	apiKeyStatsQuery := `
		SELECT
			COUNT(*) as total_api_keys,
			COUNT(CASE WHEN status = $1 THEN 1 END) as active_api_keys
		FROM api_keys
		WHERE deleted_at IS NULL
	`
	if err := scanSingleRow(
		ctx,
		r.sql,
		apiKeyStatsQuery,
		[]any{service.StatusActive},
		&stats.TotalAPIKeys,
		&stats.ActiveAPIKeys,
	); err != nil {
		return err
	}

	accountStatsQuery := `
		SELECT
			COUNT(*) as total_accounts,
			COUNT(CASE WHEN status = $1 AND schedulable = true THEN 1 END) as normal_accounts,
			COUNT(CASE WHEN status = $2 THEN 1 END) as error_accounts,
			COUNT(CASE WHEN rate_limited_at IS NOT NULL AND rate_limit_reset_at > $3 THEN 1 END) as ratelimit_accounts,
			COUNT(CASE WHEN overload_until IS NOT NULL AND overload_until > $4 THEN 1 END) as overload_accounts
		FROM accounts
		WHERE deleted_at IS NULL
	`
	if err := scanSingleRow(
		ctx,
		r.sql,
		accountStatsQuery,
		[]any{service.StatusActive, service.StatusError, now, now},
		&stats.TotalAccounts,
		&stats.NormalAccounts,
		&stats.ErrorAccounts,
		&stats.RateLimitAccounts,
		&stats.OverloadAccounts,
	); err != nil {
		return err
	}

	return nil
}

func (r *usageLogRepository) setDashboardUsageAvailability(ctx context.Context, stats *DashboardStats, start, end, today, now time.Time, raw bool) error {
	if usagestats.IsLocalUsage(ctx) {
		stats.UsageBasis = "local"
	}
	a := &usagestats.DashboardUsageAvailability{Reasons: make(map[string]string)}
	hour := now.In(timezone.Location()).Truncate(time.Hour)
	for _, check := range []struct {
		name     string
		from, to time.Time
		raw      bool
		result   *bool
	}{
		{"total", start, end, raw, &a.Total},
		{"today", today, timezone.CalendarDayStart(today, 1), true, &a.Today},
		{"hourly", hour, hour.Add(time.Hour), true, &a.Hourly},
		{"performance", now.Add(-dashboardPerformanceWindow), now, true, &a.Performance},
	} {
		coverage, err := r.UsageStatsCoverage(ctx, check.from, check.to, check.raw)
		if err != nil {
			return err
		}
		stats.UsageGeneration = coverage.Generation
		*check.result = len(coverage.Excluded) == 0
		if len(coverage.Excluded) > 0 {
			a.Reasons[check.name] = coverage.Excluded[0].Reason
		}
	}
	// The retained-history aggregate includes today even before a first insert
	// has created its queue row on the migration day.
	if !raw && a.Total && !a.Today {
		a.Total = false
		a.Reasons["total"] = a.Reasons["today"]
	}
	stats.UsageAvailability = a
	return nil
}

func (r *usageLogRepository) fillDashboardPerformance(ctx context.Context, stats *DashboardStats, now time.Time) error {
	if !stats.UsageAvailability.Performance && stats.UsageBasis != "local" {
		return nil
	}
	rpm, tpm, err := r.getPerformanceStatsAt(ctx, 0, now)
	if err != nil {
		return err
	}
	stats.Rpm, stats.Tpm = rpm, tpm
	return nil
}

func (r *usageLogRepository) fillDashboardUsageStatsAggregated(ctx context.Context, stats *DashboardStats, todayUTC, now time.Time) error {
	return r.readUsageStatsSnapshot(ctx, func(snapshot *usageLogRepository) error {
		start, end := time.Unix(0, 0).UTC(), time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)
		local := usagestats.IsLocalUsage(ctx)
		var history dashboardHistory
		if local {
			var err error
			history, err = snapshot.retainedDashboardHistory(ctx, todayUTC, now)
			if err != nil {
				return err
			}
			start, end = history.start, now
		}
		if err := snapshot.setDashboardUsageAvailability(ctx, stats, start, end, todayUTC, now, local); err != nil {
			return err
		}
		if err := snapshot.fillDashboardUsageStatsAvailable(ctx, stats, todayUTC, now, history); err != nil {
			return err
		}
		return snapshot.fillDashboardPerformance(ctx, stats, now)
	})
}

func (r *usageLogRepository) fillDashboardUsageStatsAvailable(ctx context.Context, stats *DashboardStats, todayUTC, now time.Time, history dashboardHistory) error {
	if !stats.UsageAvailability.Total {
		totals, err := r.verifiedDashboardTotals(ctx, todayUTC)
		if err != nil {
			return err
		}
		stats.VerifiedTotals = totals
	}
	if stats.UsageBasis == "local" {
		return r.fillDashboardUsageStatsFromUsageLogs(ctx, stats, history.start, now, todayUTC, now, history)
	}
	if stats.UsageAvailability.Total {
		totalStatsQuery := `
		SELECT
			COALESCE(SUM(total_requests), 0) as total_requests,
			COALESCE(SUM(input_tokens), 0) as total_input_tokens,
			COALESCE(SUM(output_tokens), 0) as total_output_tokens,
			COALESCE(SUM(cache_creation_tokens), 0) as total_cache_creation_tokens,
			COALESCE(SUM(cache_read_tokens), 0) as total_cache_read_tokens,
			COALESCE(SUM(total_cost), 0) as total_cost,
			COALESCE(SUM(actual_cost), 0) as total_actual_cost,
			COALESCE(SUM(account_cost), 0) as total_account_cost,
			COALESCE(SUM(total_duration_ms), 0) as total_duration_ms
		FROM usage_dashboard_daily
	`
		var totalDurationMs int64
		if err := scanSingleRow(
			ctx,
			r.sql,
			totalStatsQuery,
			nil,
			&stats.TotalRequests,
			&stats.TotalInputTokens,
			&stats.TotalOutputTokens,
			&stats.TotalCacheCreationTokens,
			&stats.TotalCacheReadTokens,
			&stats.TotalCost,
			&stats.TotalActualCost,
			&stats.TotalAccountCost,
			&totalDurationMs,
		); err != nil {
			return err
		}
		stats.TotalTokens = stats.TotalInputTokens + stats.TotalOutputTokens + stats.TotalCacheCreationTokens + stats.TotalCacheReadTokens
		if stats.TotalRequests > 0 {
			stats.AverageDurationMs = float64(totalDurationMs) / float64(stats.TotalRequests)
		}
	}

	if stats.UsageAvailability.Today {
		todayStatsQuery := `
		SELECT
			total_requests as today_requests,
			input_tokens as today_input_tokens,
			output_tokens as today_output_tokens,
			cache_creation_tokens as today_cache_creation_tokens,
			cache_read_tokens as today_cache_read_tokens,
			total_cost as today_cost,
			actual_cost as today_actual_cost,
			account_cost as today_account_cost,
			active_users as active_users
		FROM usage_dashboard_daily
		WHERE bucket_date = $1::date
	`
		if err := scanSingleRow(
			ctx,
			r.sql,
			todayStatsQuery,
			[]any{todayUTC},
			&stats.TodayRequests,
			&stats.TodayInputTokens,
			&stats.TodayOutputTokens,
			&stats.TodayCacheCreationTokens,
			&stats.TodayCacheReadTokens,
			&stats.TodayCost,
			&stats.TodayActualCost,
			&stats.TodayAccountCost,
			&stats.ActiveUsers,
		); err != nil {
			if err != sql.ErrNoRows {
				return err
			}
		}
		stats.TodayTokens = stats.TodayInputTokens + stats.TodayOutputTokens + stats.TodayCacheCreationTokens + stats.TodayCacheReadTokens

	}

	if stats.UsageAvailability.Hourly {
		hourlyActiveQuery := `
		SELECT active_users
		FROM usage_dashboard_hourly
		WHERE bucket_start = $1
	`
		hourStart := now.In(timezone.Location()).Truncate(time.Hour)
		if err := scanSingleRow(ctx, r.sql, hourlyActiveQuery, []any{hourStart}, &stats.HourlyActiveUsers); err != nil {
			if err != sql.ErrNoRows {
				return err
			}
		}

	}

	return nil
}

// Select the latest consecutive run of verified daily reports. A published
// zero-request day counts toward the run. A missing report breaks it.
func (r *usageLogRepository) verifiedDashboardTotals(ctx context.Context, today time.Time) (*usagestats.DashboardVerifiedTotals, error) {
	const query = `
		WITH published AS (
			SELECT d.*, r.state, d.bucket_date + (ROW_NUMBER() OVER (ORDER BY d.bucket_date DESC))::int AS run
			FROM usage_dashboard_daily d
			JOIN usage_stats_repair_control c ON c.id = 1 AND c.timezone_name = $1
			JOIN usage_stats_repair_days r ON r.timezone_name = c.timezone_name
				AND r.day_start = d.bucket_date::timestamp AT TIME ZONE c.timezone_name
				AND r.day_end = (d.bucket_date + 1)::timestamp AT TIME ZONE c.timezone_name
			WHERE d.bucket_date < $2::date AND r.applied_generation = r.generation
				AND ((r.state = 'clean' AND r.day_start >= c.raw_safe_from)
					OR (r.state = 'quarantine' AND r.reason_code = 'dashboard_accepted_existing'
						AND r.day_start < c.raw_safe_from AND c.raw_safe_from < r.day_end))
				AND NOT EXISTS (SELECT 1 FROM usage_stats_repair_days q
					WHERE q.state = 'quarantine' AND q.day_start < r.day_end AND q.day_end > r.day_start
						AND (q.timezone_name, q.day_start) <> (r.timezone_name, r.day_start))
		)
		SELECT TO_CHAR(MIN(bucket_date), 'YYYY-MM-DD'), TO_CHAR(MAX(bucket_date), 'YYYY-MM-DD'),
			COALESCE(TO_CHAR(MIN(bucket_date) FILTER (WHERE state = 'quarantine'), 'YYYY-MM-DD'), ''),
			SUM(total_requests), SUM(input_tokens + output_tokens + cache_creation_tokens + cache_read_tokens),
			SUM(total_cost), SUM(actual_cost), SUM(account_cost),
			COALESCE(SUM(total_duration_ms) / NULLIF(SUM(total_requests), 0), 0)
		FROM published GROUP BY run
		ORDER BY MAX(bucket_date) DESC LIMIT 1`
	totals := &usagestats.DashboardVerifiedTotals{Timezone: timezone.Name()}
	err := scanSingleRow(ctx, r.sql, query, []any{totals.Timezone, service.GroupUsageDate(today)},
		&totals.StartDate, &totals.EndDate, &totals.AcceptedDate, &totals.TotalRequests, &totals.TotalTokens,
		&totals.TotalCost, &totals.TotalActualCost, &totals.TotalAccountCost, &totals.AverageDurationMs)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return totals, nil
}

func (r *usageLogRepository) fillDashboardUsageStatsFromUsageLogs(ctx context.Context, stats *DashboardStats, startUTC, endUTC, todayUTC, now time.Time, history dashboardHistory) error {
	todayEnd := timezone.CalendarDayStart(todayUTC, 1)
	hourStart := now.UTC().Truncate(time.Hour)
	hourEnd := hourStart.Add(time.Hour)
	if stats.UsageBasis == "local" {
		todayEnd, hourEnd = now, now
	}
	combinedStatsQuery := `
		WITH scoped AS (
			SELECT
				created_at,
				input_tokens,
				output_tokens,
				cache_creation_tokens,
				cache_read_tokens,
				total_cost,
				actual_cost,
				COALESCE(account_stats_cost, total_cost) * COALESCE(account_rate_multiplier, 1) AS account_cost,
				COALESCE(duration_ms, 0) AS duration_ms
			FROM usage_logs
			WHERE created_at >= LEAST($1::timestamptz, $3::timestamptz)
				AND created_at < GREATEST($2::timestamptz, $4::timestamptz)
				AND NOT EXISTS (
                    SELECT FROM unnest($5::date[]) AS archived(bucket_date)
                    WHERE created_at >= archived.bucket_date::timestamp AT TIME ZONE $6
                        AND created_at < (archived.bucket_date + 1)::timestamp AT TIME ZONE $6
                )
		)
		SELECT
			COUNT(*) FILTER (WHERE created_at >= $1::timestamptz AND created_at < $2::timestamptz) AS total_requests,
			COALESCE(SUM(input_tokens) FILTER (WHERE created_at >= $1::timestamptz AND created_at < $2::timestamptz), 0) AS total_input_tokens,
			COALESCE(SUM(output_tokens) FILTER (WHERE created_at >= $1::timestamptz AND created_at < $2::timestamptz), 0) AS total_output_tokens,
			COALESCE(SUM(cache_creation_tokens) FILTER (WHERE created_at >= $1::timestamptz AND created_at < $2::timestamptz), 0) AS total_cache_creation_tokens,
			COALESCE(SUM(cache_read_tokens) FILTER (WHERE created_at >= $1::timestamptz AND created_at < $2::timestamptz), 0) AS total_cache_read_tokens,
			COALESCE(SUM(total_cost) FILTER (WHERE created_at >= $1::timestamptz AND created_at < $2::timestamptz), 0) AS total_cost,
			COALESCE(SUM(actual_cost) FILTER (WHERE created_at >= $1::timestamptz AND created_at < $2::timestamptz), 0) AS total_actual_cost,
			COALESCE(SUM(account_cost) FILTER (WHERE created_at >= $1::timestamptz AND created_at < $2::timestamptz), 0) AS total_account_cost,
			COALESCE(SUM(duration_ms) FILTER (WHERE created_at >= $1::timestamptz AND created_at < $2::timestamptz), 0) AS total_duration_ms,
			COUNT(*) FILTER (WHERE created_at >= $3::timestamptz AND created_at < $4::timestamptz) AS today_requests,
			COALESCE(SUM(input_tokens) FILTER (WHERE created_at >= $3::timestamptz AND created_at < $4::timestamptz), 0) AS today_input_tokens,
			COALESCE(SUM(output_tokens) FILTER (WHERE created_at >= $3::timestamptz AND created_at < $4::timestamptz), 0) AS today_output_tokens,
			COALESCE(SUM(cache_creation_tokens) FILTER (WHERE created_at >= $3::timestamptz AND created_at < $4::timestamptz), 0) AS today_cache_creation_tokens,
			COALESCE(SUM(cache_read_tokens) FILTER (WHERE created_at >= $3::timestamptz AND created_at < $4::timestamptz), 0) AS today_cache_read_tokens,
			COALESCE(SUM(total_cost) FILTER (WHERE created_at >= $3::timestamptz AND created_at < $4::timestamptz), 0) AS today_cost,
			COALESCE(SUM(actual_cost) FILTER (WHERE created_at >= $3::timestamptz AND created_at < $4::timestamptz), 0) AS today_actual_cost,
			COALESCE(SUM(account_cost) FILTER (WHERE created_at >= $3::timestamptz AND created_at < $4::timestamptz), 0) AS today_account_cost
		FROM scoped
	`
	var totalDurationMs int64
	if err := scanSingleRow(
		ctx,
		r.sql,
		combinedStatsQuery,
		[]any{startUTC, endUTC, todayUTC, todayEnd, pq.Array(history.excludedDates), timezone.Name()},
		&stats.TotalRequests,
		&stats.TotalInputTokens,
		&stats.TotalOutputTokens,
		&stats.TotalCacheCreationTokens,
		&stats.TotalCacheReadTokens,
		&stats.TotalCost,
		&stats.TotalActualCost,
		&stats.TotalAccountCost,
		&totalDurationMs,
		&stats.TodayRequests,
		&stats.TodayInputTokens,
		&stats.TodayOutputTokens,
		&stats.TodayCacheCreationTokens,
		&stats.TodayCacheReadTokens,
		&stats.TodayCost,
		&stats.TodayActualCost,
		&stats.TodayAccountCost,
	); err != nil {
		return err
	}
	stats.ArchivedDailyDays = history.days
	stats.TotalRequests += history.requests
	stats.TotalInputTokens += history.input
	stats.TotalOutputTokens += history.output
	stats.TotalCacheCreationTokens += history.created
	stats.TotalCacheReadTokens += history.read
	stats.TotalCost += history.cost
	stats.TotalActualCost += history.actual
	stats.TotalAccountCost += history.account
	totalDurationMs += history.duration
	stats.TotalTokens = stats.TotalInputTokens + stats.TotalOutputTokens + stats.TotalCacheCreationTokens + stats.TotalCacheReadTokens
	if stats.TotalRequests > 0 {
		stats.AverageDurationMs = float64(totalDurationMs) / float64(stats.TotalRequests)
	}

	stats.TodayTokens = stats.TodayInputTokens + stats.TodayOutputTokens + stats.TodayCacheCreationTokens + stats.TodayCacheReadTokens

	activeUsersQuery := `
		WITH scoped AS (
			SELECT user_id, created_at
			FROM usage_logs
			WHERE created_at >= LEAST($1::timestamptz, $3::timestamptz)
				AND created_at < GREATEST($2::timestamptz, $4::timestamptz)
		)
		SELECT
			COUNT(DISTINCT CASE WHEN created_at >= $1::timestamptz AND created_at < $2::timestamptz THEN user_id END) AS active_users,
			COUNT(DISTINCT CASE WHEN created_at >= $3::timestamptz AND created_at < $4::timestamptz THEN user_id END) AS hourly_active_users
		FROM scoped
	`
	if err := scanSingleRow(ctx, r.sql, activeUsersQuery, []any{todayUTC, todayEnd, hourStart, hourEnd}, &stats.ActiveUsers, &stats.HourlyActiveUsers); err != nil {
		return err
	}

	return nil
}

// UserDashboardStats 用户仪表盘统计
type UserDashboardStats = usagestats.UserDashboardStats

// PlatformDashboardStats 单平台用量明细
type PlatformDashboardStats = usagestats.PlatformDashboardStats

// GetUserDashboardStats 获取用户专属的仪表盘统计
func (r *usageLogRepository) GetUserDashboardStats(ctx context.Context, userID int64) (*UserDashboardStats, error) {
	var stats *UserDashboardStats
	err := r.readUsageStatsSnapshot(ctx, func(snapshot *usageLogRepository) error {
		var err error
		stats, err = snapshot.userDashboardStats(ctx, userID)
		return err
	})
	return stats, err
}

func (r *usageLogRepository) userDashboardStats(ctx context.Context, userID int64) (*UserDashboardStats, error) {
	// All windows end at NOW(), so only the latest end of a quarantine
	// that has already started can advance the raw history boundary.
	const query = `
		SELECT created_at, NOW(), (
			SELECT GREATEST(raw_safe_from, (
				SELECT MAX(day_end) FROM usage_stats_repair_days d
				WHERE state = 'quarantine' AND day_start < NOW()
				  AND NOT ($3 AND d.timezone_name = $2 AND d.reason_code = 'billing_usage_gap' AND ` + rebuiltUsageDaySQL + `)
			))
			FROM usage_stats_repair_control WHERE id = 1 AND timezone_name = $2
		)
		FROM users WHERE id = $1`
	var created, now time.Time
	var safeFrom sql.NullTime
	local := usagestats.IsLocalUsage(ctx)
	if err := scanSingleRow(ctx, r.sql, query, []any{userID, timezone.Name(), local}, &created, &now, &safeFrom); err != nil {
		return nil, err
	}
	available := func(start time.Time) bool {
		if start.Before(created) {
			start = created
		}
		return safeFrom.Valid && !start.Before(safeFrom.Time)
	}
	today := timezone.StartOfDay(now)
	stats := &UserDashboardStats{UsageAvailability: &usagestats.UserUsageAvailability{
		Total:         safeFrom.Valid && !safeFrom.Time.After(now),
		Today:         available(today),
		Performance:   available(now.Add(-dashboardPerformanceWindow)),
		WalletCost24h: available(now.Add(-24 * time.Hour)),
		WalletCost7d:  available(now.Add(-168 * time.Hour)),
		WalletCost30d: available(now.Add(-720 * time.Hour)),
	}}
	totalStart := safeFrom.Time
	if local {
		stats.UsageBasis = "local"
		stats.UsageAvailability.Total = available(created)
		totalStart = created
	} else if stats.UsageAvailability.Total && created.Before(safeFrom.Time) {
		since := safeFrom.Time.In(timezone.Location())
		stats.SafeSince = &since
	}

	// API Key 统计
	if err := scanSingleRow(
		ctx,
		r.sql,
		"SELECT COUNT(*) FROM api_keys WHERE user_id = $1 AND deleted_at IS NULL",
		[]any{userID},
		&stats.TotalAPIKeys,
	); err != nil {
		return nil, err
	}
	if err := scanSingleRow(
		ctx,
		r.sql,
		"SELECT COUNT(*) FROM api_keys WHERE user_id = $1 AND status = $2 AND deleted_at IS NULL",
		[]any{userID, service.StatusActive},
		&stats.ActiveAPIKeys,
	); err != nil {
		return nil, err
	}
	if !stats.UsageAvailability.Total && stats.UsageBasis != "local" {
		// No verified time remains before NOW() for any of the usage windows.
		return stats, nil
	}

	// 累计 Token 统计
	totalStatsQuery := `
		SELECT
			COUNT(*) as total_requests,
			COALESCE(SUM(input_tokens), 0) as total_input_tokens,
			COALESCE(SUM(output_tokens), 0) as total_output_tokens,
			COALESCE(SUM(cache_creation_tokens), 0) as total_cache_creation_tokens,
			COALESCE(SUM(cache_read_tokens), 0) as total_cache_read_tokens,
			COALESCE(SUM(total_cost), 0) as total_cost,
			COALESCE(SUM(actual_cost), 0) as total_actual_cost,
			COALESCE(AVG(duration_ms), 0) as avg_duration_ms,
			COALESCE(SUM(actual_cost) FILTER (WHERE billing_type = $2 AND created_at >= NOW() - INTERVAL '24 hours'), 0),
			COALESCE(SUM(actual_cost) FILTER (WHERE billing_type = $2 AND created_at >= NOW() - INTERVAL '168 hours'), 0),
			COALESCE(SUM(actual_cost) FILTER (WHERE billing_type = $2 AND created_at >= NOW() - INTERVAL '720 hours'), 0)
		FROM usage_logs
		WHERE user_id = $1 AND created_at >= $3 AND created_at < NOW()
	`
	if err := scanSingleRow(
		ctx,
		r.sql,
		totalStatsQuery,
		[]any{userID, service.BillingTypeBalance, totalStart},
		&stats.TotalRequests,
		&stats.TotalInputTokens,
		&stats.TotalOutputTokens,
		&stats.TotalCacheCreationTokens,
		&stats.TotalCacheReadTokens,
		&stats.TotalCost,
		&stats.TotalActualCost,
		&stats.AverageDurationMs,
		&stats.WalletCost24h,
		&stats.WalletCost7d,
		&stats.WalletCost30d,
	); err != nil {
		return nil, err
	}
	stats.TotalTokens = stats.TotalInputTokens + stats.TotalOutputTokens + stats.TotalCacheCreationTokens + stats.TotalCacheReadTokens

	// 今日 Token 统计
	todayStatsQuery := `
		SELECT
			COUNT(*) as today_requests,
			COALESCE(SUM(input_tokens), 0) as today_input_tokens,
			COALESCE(SUM(output_tokens), 0) as today_output_tokens,
			COALESCE(SUM(cache_creation_tokens), 0) as today_cache_creation_tokens,
			COALESCE(SUM(cache_read_tokens), 0) as today_cache_read_tokens,
			COALESCE(SUM(total_cost), 0) as today_cost,
			COALESCE(SUM(actual_cost), 0) as today_actual_cost
		FROM usage_logs
		WHERE user_id = $1 AND created_at >= $2 AND created_at < NOW()
	`
	if err := scanSingleRow(
		ctx,
		r.sql,
		todayStatsQuery,
		[]any{userID, today},
		&stats.TodayRequests,
		&stats.TodayInputTokens,
		&stats.TodayOutputTokens,
		&stats.TodayCacheCreationTokens,
		&stats.TodayCacheReadTokens,
		&stats.TodayCost,
		&stats.TodayActualCost,
	); err != nil {
		return nil, err
	}
	stats.TodayTokens = stats.TodayInputTokens + stats.TodayOutputTokens + stats.TodayCacheCreationTokens + stats.TodayCacheReadTokens

	// 性能指标：RPM 和 TPM（最近5分钟，仅统计该用户的请求）
	rpm, tpm, err := r.getPerformanceStatsAt(ctx, userID, now)
	if err != nil {
		return nil, err
	}
	stats.Rpm = rpm
	stats.Tpm = tpm

	// 按"有效平台"维度拆分（group.platform 优先，否则 account.platform）。
	// 与 ops 路径口径一致；HAVING 过滤掉无法确定平台的行（避免出现空字符串平台）。
	// 与累计、今日卡片使用相同的明细口径。零实扣不代表没有用量。
	platformQuery := `
		SELECT
			` + usageLogEffectivePlatformExpr + ` as platform,
			COUNT(*) as total_requests,
			COALESCE(SUM(ul.input_tokens + ul.output_tokens + ul.cache_creation_tokens + ul.cache_read_tokens), 0) as total_tokens,
			COALESCE(SUM(ul.actual_cost), 0) as total_actual_cost,
			COUNT(*) FILTER (WHERE ul.created_at >= $2) as today_requests,
			COALESCE(SUM(ul.input_tokens + ul.output_tokens + ul.cache_creation_tokens + ul.cache_read_tokens) FILTER (WHERE ul.created_at >= $2), 0) as today_tokens,
			COALESCE(SUM(ul.actual_cost) FILTER (WHERE ul.created_at >= $2), 0) as today_actual_cost
		FROM usage_logs ul
		LEFT JOIN groups g ON g.id = ul.group_id
		LEFT JOIN accounts a ON a.id = ul.account_id
		WHERE ul.user_id = $1 AND ul.created_at >= $3 AND ul.created_at < NOW()
		GROUP BY ` + usageLogEffectivePlatformExpr + `
		HAVING ` + usageLogEffectivePlatformExpr + ` IS NOT NULL AND ` + usageLogEffectivePlatformExpr + ` <> ''
		ORDER BY total_actual_cost DESC
	`
	rows, err := r.sql.QueryContext(ctx, platformQuery, userID, today, totalStart)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var p PlatformDashboardStats
		if err := rows.Scan(
			&p.Platform,
			&p.TotalRequests,
			&p.TotalTokens,
			&p.TotalActualCost,
			&p.TodayRequests,
			&p.TodayTokens,
			&p.TodayActualCost,
		); err != nil {
			_ = rows.Close()
			return nil, err
		}
		stats.ByPlatform = append(stats.ByPlatform, p)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return stats, nil
}

// getPerformanceStatsByAPIKey 获取指定 API Key 的 RPM 和 TPM（近5分钟平均值）
func (r *usageLogRepository) getPerformanceStatsByAPIKey(ctx context.Context, apiKeyID int64) (rpm, tpm int64, err error) {
	// 与管理员/用户仪表盘共用同一个分母口径；token 组成仍保持本路径既有的含缓存口径。
	return r.queryPerformanceStats(ctx, time.Now(), "api_key_id", apiKeyID, true)
}

// GetAPIKeyDashboardStats 获取指定 API Key 的仪表盘统计（按 api_key_id 过滤）
func (r *usageLogRepository) GetAPIKeyDashboardStats(ctx context.Context, apiKeyID int64) (*UserDashboardStats, error) {
	stats := &UserDashboardStats{}
	today := timezone.Today()

	// API Key 维度不需要统计 key 数量，设为 1
	stats.TotalAPIKeys = 1
	stats.ActiveAPIKeys = 1

	// 累计 Token 统计
	totalStatsQuery := `
		SELECT
			COUNT(*) as total_requests,
			COALESCE(SUM(input_tokens), 0) as total_input_tokens,
			COALESCE(SUM(output_tokens), 0) as total_output_tokens,
			COALESCE(SUM(cache_creation_tokens), 0) as total_cache_creation_tokens,
			COALESCE(SUM(cache_read_tokens), 0) as total_cache_read_tokens,
			COALESCE(SUM(total_cost), 0) as total_cost,
			COALESCE(SUM(actual_cost), 0) as total_actual_cost,
			COALESCE(AVG(duration_ms), 0) as avg_duration_ms
		FROM usage_logs
		WHERE api_key_id = $1
	`
	if err := scanSingleRow(
		ctx,
		r.sql,
		totalStatsQuery,
		[]any{apiKeyID},
		&stats.TotalRequests,
		&stats.TotalInputTokens,
		&stats.TotalOutputTokens,
		&stats.TotalCacheCreationTokens,
		&stats.TotalCacheReadTokens,
		&stats.TotalCost,
		&stats.TotalActualCost,
		&stats.AverageDurationMs,
	); err != nil {
		return nil, err
	}
	stats.TotalTokens = stats.TotalInputTokens + stats.TotalOutputTokens + stats.TotalCacheCreationTokens + stats.TotalCacheReadTokens

	// 今日 Token 统计
	todayStatsQuery := `
		SELECT
			COUNT(*) as today_requests,
			COALESCE(SUM(input_tokens), 0) as today_input_tokens,
			COALESCE(SUM(output_tokens), 0) as today_output_tokens,
			COALESCE(SUM(cache_creation_tokens), 0) as today_cache_creation_tokens,
			COALESCE(SUM(cache_read_tokens), 0) as today_cache_read_tokens,
			COALESCE(SUM(total_cost), 0) as today_cost,
			COALESCE(SUM(actual_cost), 0) as today_actual_cost
		FROM usage_logs
		WHERE api_key_id = $1 AND created_at >= $2
	`
	if err := scanSingleRow(
		ctx,
		r.sql,
		todayStatsQuery,
		[]any{apiKeyID, today},
		&stats.TodayRequests,
		&stats.TodayInputTokens,
		&stats.TodayOutputTokens,
		&stats.TodayCacheCreationTokens,
		&stats.TodayCacheReadTokens,
		&stats.TodayCost,
		&stats.TodayActualCost,
	); err != nil {
		return nil, err
	}
	stats.TodayTokens = stats.TodayInputTokens + stats.TodayOutputTokens + stats.TodayCacheCreationTokens + stats.TodayCacheReadTokens

	// 性能指标：RPM 和 TPM（最近5分钟，按 API Key 过滤）
	rpm, tpm, err := r.getPerformanceStatsByAPIKey(ctx, apiKeyID)
	if err != nil {
		return nil, err
	}
	stats.Rpm = rpm
	stats.Tpm = tpm

	return stats, nil
}
