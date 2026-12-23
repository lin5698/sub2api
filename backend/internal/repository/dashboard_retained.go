package repository

import (
	"context"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/lib/pq"
)

// dashboardHistory is a reference for the unfiltered admin cards only. Report
// dates are not evidence of billing completeness. Check each report against
// its own surviving source rows before excluding those rows from the totals.
type dashboardHistory struct {
	start                        time.Time
	excludedDates                []string
	days, requests, duration     int64
	input, output, created, read int64
	cost, actual, account        float64
}

// Retention of daily, hourly and raw records is independent. Use a completed
// daily report before raw coverage only if its active user index and retained
// hourly metrics agree. Never pick the larger of two conflicting totals.
// A partial first day must also match the surviving suffix hour by hour. Only
// its first hour may have a missing prefix. With no corroborating full hour,
// keep the logs. All reads share the caller's repeatable-read snapshot.
func (r *usageLogRepository) retainedDashboardHistory(ctx context.Context, today, now time.Time) (dashboardHistory, error) {
	const query = `
    WITH reports AS (
        SELECT d.*, d.bucket_date::timestamp AT TIME ZONE $3 AS day_start,
            (d.bucket_date+1)::timestamp AT TIME ZONE $3 AS day_end
        FROM usage_dashboard_daily d
        JOIN usage_stats_repair_control c ON c.id=1 AND c.timezone_name=$3
        WHERE (d.bucket_date+1)::timestamp AT TIME ZONE $3 <= LEAST($2::timestamptz, c.raw_safe_from, d.computed_at)
            AND d.total_requests >= d.active_users AND d.active_users > 0
            AND d.active_users = (SELECT COUNT(*) FROM usage_dashboard_daily_users u WHERE u.bucket_date=d.bucket_date)
    ), eligible AS (
        SELECT d.*, (SELECT MIN(l.created_at) FROM usage_logs l
                WHERE l.created_at >= d.day_start AND l.created_at < d.day_end) AS first_at,
            marker.bucket_date IS NOT NULL AS expiring
        FROM reports d
        LEFT JOIN usage_dashboard_retained_days marker ON marker.bucket_date=d.bucket_date
        CROSS JOIN LATERAL (
            SELECT COUNT(*) AS hours, SUM(total_requests) n, SUM(input_tokens) i, SUM(output_tokens) o,
                SUM(cache_creation_tokens) w, SUM(cache_read_tokens) r, SUM(total_duration_ms) ms,
                SUM(total_cost) cost, SUM(actual_cost) actual, SUM(account_cost) account
            FROM usage_dashboard_hourly WHERE bucket_start >= d.day_start AND bucket_start < d.day_end
        ) h
        -- Hourly retention can stop partway through its oldest day. Only
        -- accept a proper subset there. Hourly account costs are rounded
        -- independently to 10 decimals, once per non-empty bucket.
        WHERE ((d.total_requests,d.input_tokens,d.output_tokens,d.cache_creation_tokens,d.cache_read_tokens,
                    d.total_duration_ms,d.total_cost,d.actual_cost) = (h.n,h.i,h.o,h.w,h.r,h.ms,h.cost,h.actual)
                AND ABS(d.account_cost-h.account) <= (h.hours / 2) * 0.0000000001
            OR (d.day_start < COALESCE((SELECT MIN(bucket_start) FROM usage_dashboard_hourly),$2)
                AND (h.hours=0 OR (h.n < d.total_requests AND h.i<=d.input_tokens AND h.o<=d.output_tokens
                    AND h.w<=d.cache_creation_tokens AND h.r<=d.cache_read_tokens AND h.ms<=d.total_duration_ms
                    AND h.cost<=d.total_cost AND h.actual<=d.actual_cost AND h.account<=d.account_cost + (h.hours / 2) * 0.0000000001))))
        -- A scheduled expiry marker is valid only for the exact report and
        -- queue generation. Later inserts or manual deletes invalidate it.
        AND (marker.bucket_date IS NULL OR (marker.timezone_name=$3 AND marker.computed_at=d.computed_at
            AND EXISTS (SELECT FROM usage_stats_repair_days q WHERE q.timezone_name=$3
                AND q.day_start=d.day_start AND q.day_end=d.day_end AND q.generation=marker.generation
                AND q.state='quarantine' AND q.reason_code IN ('raw_history_incomplete','billing_usage_gap'))))
        AND NOT EXISTS (SELECT FROM usage_stats_repair_days q WHERE q.day_start < d.day_end AND q.day_end > d.day_start
            AND (q.timezone_name <> $3 OR q.day_start <> d.day_start OR q.day_end <> d.day_end
                OR (marker.bucket_date IS NULL AND (q.state<>'clean' OR q.applied_generation<>q.generation))))
    ), surviving AS (
        SELECT (l.created_at AT TIME ZONE $3)::date AS bucket_date,
            date_trunc('hour',l.created_at,$3) AS bucket_start, COUNT(*) n,
            SUM(l.input_tokens) i, SUM(l.output_tokens) o, SUM(l.cache_creation_tokens) w, SUM(l.cache_read_tokens) r,
            COALESCE(SUM(l.duration_ms),0) ms, SUM(l.total_cost) cost, SUM(l.actual_cost) actual,
            ROUND(SUM(COALESCE(l.account_stats_cost,l.total_cost)*COALESCE(l.account_rate_multiplier,1)),10) account
        FROM usage_logs l JOIN eligible d ON l.created_at >= d.day_start AND l.created_at < d.day_end
        GROUP BY 1,2
    ), suffix AS (
        SELECT (h.bucket_start AT TIME ZONE $3)::date AS bucket_date, h.bucket_start,
            h.total_requests n, h.input_tokens i, h.output_tokens o,
            h.cache_creation_tokens w, h.cache_read_tokens r, h.total_duration_ms ms,
            h.total_cost cost, h.actual_cost actual, h.account_cost account
        FROM usage_dashboard_hourly h
    ), retained AS (
        SELECT d.*
        FROM eligible d
        LEFT JOIN LATERAL (
            SELECT COALESCE(SUM(s.n),0) AS requests,
                BOOL_OR(s.bucket_start > date_trunc('hour',d.first_at,$3)) AS has_later_hour
            FROM surviving s WHERE s.bucket_date=d.bucket_date
        ) raw ON TRUE
        WHERE d.first_at IS NULL OR d.expiring OR (
            d.total_requests > raw.requests
            AND raw.has_later_hour
            AND NOT EXISTS (
                SELECT FROM surviving s FULL JOIN suffix h USING (bucket_date,bucket_start)
                WHERE COALESCE(s.bucket_date,h.bucket_date)=d.bucket_date
                    AND COALESCE(s.bucket_start,h.bucket_start) >= date_trunc('hour',d.first_at,$3)
                    AND COALESCE(s.bucket_start,h.bucket_start) < d.day_end
                    AND (s.bucket_start IS NULL OR h.bucket_start IS NULL OR NOT (
                        (s.n,s.i,s.o,s.w,s.r,s.ms,s.cost,s.actual,s.account) =
                            (h.n,h.i,h.o,h.w,h.r,h.ms,h.cost,h.actual,h.account)
                        OR (s.bucket_start=date_trunc('hour',d.first_at,$3) AND s.n<h.n AND s.i<=h.i
                            AND s.o<=h.o AND s.w<=h.w AND s.r<=h.r AND s.ms<=h.ms
                            AND s.cost<=h.cost AND s.actual<=h.actual AND s.account<=h.account)
                    ))
            )
        )
    )
    SELECT LEAST(MIN(day_start), (SELECT MIN(created_at) FROM usage_logs WHERE created_at < $1), $1::timestamptz),
        COALESCE(array_agg(bucket_date::text ORDER BY bucket_date) FILTER (WHERE first_at IS NOT NULL), ARRAY[]::text[]),
        COUNT(*), COALESCE(SUM(total_requests),0), COALESCE(SUM(total_duration_ms),0),
        COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0), COALESCE(SUM(cache_creation_tokens),0), COALESCE(SUM(cache_read_tokens),0),
        COALESCE(SUM(total_cost),0), COALESCE(SUM(actual_cost),0), COALESCE(SUM(account_cost),0)
    FROM retained`
	var h dashboardHistory
	err := scanSingleRow(ctx, r.sql, query, []any{now, today, timezone.Name()},
		&h.start, pq.Array(&h.excludedDates), &h.days, &h.requests, &h.duration, &h.input, &h.output, &h.created, &h.read, &h.cost, &h.actual, &h.account)
	return h, err
}
