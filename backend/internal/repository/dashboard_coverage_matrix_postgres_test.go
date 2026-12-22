//go:build unit

package repository

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Replay the incident's rolling and calendar requests against real migrations,
// then publish and reverse synthetic evidence using the operational entry point.
func TestDashboardCoverageIncidentPostgres(t *testing.T) {
	ctx := context.Background()
	db := review29MigratedDB(t)
	review29Exec(t, db, `INSERT INTO users (id,email,password_hash,balance,created_at) VALUES (42,'fixture@example.invalid','fixture',12.34,'2026-11-15 00:00+08');
 INSERT INTO accounts (id,name,platform,type) VALUES (42,'test','openai','apikey');
 INSERT INTO groups (id,name) VALUES (42,'test');
 INSERT INTO api_keys (id,user_id,key,name,group_id,created_at) VALUES (42,42,'fixture42','test',42,'2026-11-15 00:00+08');
 UPDATE usage_stats_repair_control SET raw_safe_from='2026-12-15 00:00+08',timezone_name='Asia/Shanghai' WHERE id=1;
 INSERT INTO usage_logs (user_id,api_key_id,account_id,group_id,model,request_id,input_tokens,total_cost,actual_cost,created_at)
 SELECT 42,42,42,42,'fixture','dec'||d,CASE WHEN d=21 THEN 12 ELSE 10 END,0.2,0.1,('2026-12-'||d||' 11:00+08')::timestamptz FROM generate_series(15,21) AS d;
 INSERT INTO usage_logs (user_id,api_key_id,account_id,group_id,model,request_id,input_tokens,total_cost,actual_cost,created_at)
 VALUES (42,42,42,42,'fixture','evening',10,0.2,0.1,'2026-12-20 21:00+08');
 INSERT INTO usage_billing_dedup (request_id,api_key_id,created_at,request_fingerprint)
 SELECT request_id,api_key_id,created_at,request_id FROM usage_logs;`)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	repo := newUsageLogRepositoryWithSQL(client, db)
	agg := NewDashboardAggregationRepository(db)
	day := time.Date(2026, 12, 20, 0, 0, 0, 0, timezone.Location())
	cutoff := time.Date(2026, 12, 21, 15, 5, 8, 276000000, timezone.Location())
	require.NoError(t, agg.AggregateRange(ctx, day.AddDate(0, 0, -5), day.AddDate(0, 0, 2)))
	review29Exec(t, db, `UPDATE usage_stats_repair_days SET state='clean',applied_generation=generation WHERE day_start<'2026-12-21 00:00+08'`)
	h := admin.NewDashboardHandler(service.NewDashboardService(repo, agg, nil, nil), nil)
	usage := admin.NewUsageHandler(service.NewUsageService(repo, nil, nil, nil), nil, nil, nil)
	router := gin.New()
	router.GET("/snapshot-v2", h.GetSnapshotV2)
	router.GET("/users-trend", h.GetUserUsageTrend)
	router.GET("/users-ranking", h.GetUserSpendingRanking)
	router.GET("/trend", h.GetUsageTrend)
	router.GET("/models", h.GetModelStats)
	router.GET("/groups", h.GetGroupStats)
	router.GET("/api-keys-trend", h.GetAPIKeyUsageTrend)
	router.GET("/user-breakdown", h.GetUserBreakdown)
	router.GET("/stats", h.GetStats)
	router.GET("/usage/stats", usage.Stats)
	router.GET("/usage", usage.List)
	type point struct {
		Requests, Tokens int64
		TotalTokens      int64   `json:"total_tokens"`
		ActualCost       float64 `json:"actual_cost"`
	}
	type result struct {
		Start                                 string `json:"start_time"`
		End                                   string `json:"end_time"`
		Trend, Models, Groups, Ranking, Users []point
		Basis                                 string  `json:"usage_basis"`
		TotalTokens                           int64   `json:"total_tokens"`
		Actual                                float64 `json:"total_actual_cost"`
		UsersTrend                            []point `json:"users_trend"`
		Stats                                 *usagestats.DashboardStats
		Coverage                              *usagestats.UsageStatsCoverage `json:"usage_coverage"`
		Unavailable                           []string                       `json:"unavailable_sections"`
		TotalRequests                         int64                          `json:"total_requests"`
		Total                                 int64
		Items                                 []json.RawMessage
	}
	get := func(t *testing.T, path, q string, status int) result {
		t.Helper()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path+"?timezone=Asia%2FShanghai&"+q, nil))
		require.Equal(t, status, w.Code, "%s %s", path, w.Body.String())
		var body struct {
			Code    int
			Reason  string
			Details *usagestats.UsageStatsCoverage
			Data    result
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		if status == 503 {
			require.Equal(t, 503, body.Code)
			require.Equal(t, service.UsageStatsIncompleteReason, body.Reason)
			require.NotNil(t, body.Details, path)
			require.NotEmpty(t, body.Details.Excluded)
			body.Data.Coverage = body.Details
		}
		return body.Data
	}
	const calendar = "start_date=2026-12-20&end_date=2026-12-20&granularity=hour&include_stats=false"
	const window = "start_time=2026-12-20T07:05:08.276Z&end_time=2026-12-21T07:05:08.276Z&granularity=hour"
	const week = "start_time=2026-12-14T07:05:08.276Z&end_time=2026-12-21T07:05:08.276Z&granularity=day"
	sumRequests := func(points []point) int64 {
		var n int64
		for _, p := range points {
			n += p.Requests
		}
		return n
	}
	checkSnapshot := func(t *testing.T, q string, gaps int, requests int64) result {
		t.Helper()
		data := get(t, "/snapshot-v2", q, 200)
		require.NotNil(t, data.Coverage)
		require.Len(t, data.Coverage.Excluded, gaps)
		require.Equal(t, requests, sumRequests(data.Trend))
		if gaps == 0 {
			require.Empty(t, data.Unavailable)
			require.Equal(t, requests, sumRequests(data.Models))
		} else {
			require.Empty(t, data.Models)
			if len(data.Coverage.Covered) == 0 {
				require.ElementsMatch(t, []string{"trend", "models"}, data.Unavailable)
			} else {
				require.Equal(t, []string{"models"}, data.Unavailable)
			}
		}
		return data
	}
	// In the local view, every series is computed from recorded rows in the
	// requested window, even if all or part of that window is quarantined.
	checkLocal := func(t *testing.T, query string, gaps int, want int64) {
		t.Helper()
		q := query + "&usage_basis=local"
		snapshot := get(t, "/snapshot-v2", q+"&include_users_trend=true&include_group_stats=true", 200)
		require.NotNil(t, snapshot.Coverage)
		require.Len(t, snapshot.Coverage.Excluded, gaps)
		require.Empty(t, snapshot.Unavailable)
		require.Equal(t, "local", snapshot.Coverage.Basis)
		require.Equal(t, "local", snapshot.Basis)
		var requests, tokens int64
		var cost float64
		require.NoError(t, db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(input_tokens+output_tokens+cache_creation_tokens+cache_read_tokens),0), COALESCE(SUM(actual_cost),0)
 FROM usage_logs WHERE created_at >= $1 AND created_at < $2`, snapshot.Start, snapshot.End).Scan(&requests, &tokens, &cost))
		require.Equal(t, want, requests)
		check := func(name string, rows []point) {
			t.Helper()
			require.Equal(t, requests, sumRequests(rows), name)
			var count int64
			var actual float64
			for _, row := range rows {
				count += row.Tokens + row.TotalTokens
				actual += row.ActualCost
			}
			require.Equal(t, tokens, count, name)
			if name != "/api-keys-trend" {
				require.InDelta(t, cost, actual, 1e-10, name)
			}
		}
		check("trend", snapshot.Trend)
		check("models", snapshot.Models)
		check("groups", snapshot.Groups)
		check("users", snapshot.UsersTrend)
		check("actual_cost", get(t, "/users-trend", q+"&limit=12&metric=actual_cost", 200).Trend)
		for _, path := range []string{"/trend", "/users-trend", "/api-keys-trend", "/models", "/groups", "/users-ranking", "/user-breakdown", "/usage/stats"} {
			data := get(t, path, q, 200)
			require.Equal(t, "local", data.Basis, path)
			require.Equal(t, snapshot.Coverage, data.Coverage, path)
			switch path {
			case "/models":
				check(path, data.Models)
			case "/groups":
				check(path, data.Groups)
			case "/users-ranking":
				check(path, data.Ranking)
			case "/user-breakdown":
				check(path, data.Users)
			case "/usage/stats":
				require.Equal(t, requests, data.TotalRequests)
				require.Equal(t, tokens, data.TotalTokens)
				require.InDelta(t, cost, data.Actual, 1e-10)
			default:
				check(path, data.Trend)
			}
		}
	}
	// Warm a calendar cache before either side of the discrepancy exists.
	checkSnapshot(t, calendar, 0, 2)
	require.Equal(t, int64(2), get(t, "/usage/stats", calendar, 200).TotalRequests)
	for _, tc := range []struct {
		name       string
		start, end time.Time
		gaps       int
		requests   int64
	}{
		{"control_same_24h_without_gap", cutoff.Add(-24 * time.Hour), cutoff, 0, 2},
		{"screenshot_24h", cutoff.Add(-24 * time.Hour), cutoff, 1, 1},
		{"today", day.Add(24 * time.Hour), cutoff, 0, 1},
		{"yesterday", day, day.Add(24 * time.Hour), 1, 0},
		{"Dec_19", day.Add(-24 * time.Hour), day, 0, 1},
		{"after_last_known_mismatch", day.Add(22*time.Hour + 10*time.Minute), cutoff, 1, 1},
		{"last_1ms_of_Dec_20", day.Add(24*time.Hour - time.Millisecond), day.Add(48*time.Hour - time.Millisecond), 1, 1},
		{"exact_end_of_quarantine", day.Add(24 * time.Hour), day.Add(48 * time.Hour), 0, 1},
		{"7_days", cutoff.Add(-168 * time.Hour), cutoff, 2, 6},
	} {
		if tc.name == "screenshot_24h" {
			review29Exec(t, db, `INSERT INTO usage_logs (user_id,api_key_id,account_id,group_id,model,request_id,input_tokens,total_cost,actual_cost,created_at)
 SELECT 42,42,42,42,'fixture','zero-'||i,1,0.01,0,'2026-12-20 21:00+08' FROM generate_series(1,70) i;
 INSERT INTO usage_billing_dedup(request_id,api_key_id,created_at,request_fingerprint)
 SELECT 'unmatched-'||i,42,'2026-12-20 21:00+08',i::text FROM generate_series(1,276) i;
 UPDATE usage_group_rollup_state SET closed_before='2026-12-20',retained_from='2026-12-15 00:00+08',timezone_name='Asia/Shanghai';
 UPDATE usage_stats_repair_days SET state='quarantine',reason_code='billing_usage_gap',generation=generation+1 WHERE day_start='2026-12-20 00:00+08'`)
		}
		t.Run(tc.name, func(t *testing.T) {
			q := url.Values{"start_time": {tc.start.UTC().Format(time.RFC3339Nano)}, "end_time": {tc.end.UTC().Format(time.RFC3339Nano)}, "granularity": {"hour"}, "include_stats": {"true"}}
			data := checkSnapshot(t, q.Encode(), tc.gaps, tc.requests)
			require.Equal(t, q.Get("start_time"), data.Start)
			require.Equal(t, q.Get("end_time"), data.End)
			require.NotNil(t, data.Stats)
			if tc.name != "control_same_24h_without_gap" {
				require.False(t, data.Stats.UsageAvailability.Total)
				require.NotNil(t, data.Stats.VerifiedTotals)
				require.Equal(t, "2026-12-15", data.Stats.VerifiedTotals.StartDate)
				require.Equal(t, "2026-12-19", data.Stats.VerifiedTotals.EndDate)
			}
			if tc.gaps > 0 {
				gap := data.Coverage.Excluded[tc.gaps-1]
				require.Equal(t, "billing_usage_gap", gap.Reason)
				require.Equal(t, "2026-12-20", gap.Date)
				require.True(t, gap.End.Equal(day.AddDate(0, 0, 1)))
				if tc.name == "last_1ms_of_Dec_20" {
					require.Equal(t, time.Millisecond, gap.End.Sub(gap.Start))
				}
			}
			for _, ep := range []string{"/users-trend", "/users-ranking", "/trend", "/models"} {
				status := 200
				if tc.gaps > 0 && (ep != "/trend" || len(data.Coverage.Covered) == 0) {
					status = 503
				}
				single := get(t, ep, q.Encode(), status)
				if status == 503 || ep == "/trend" {
					require.Equal(t, data.Coverage, single.Coverage, ep)
				}
				if status == 200 {
					series := single.Trend
					switch ep {
					case "/users-ranking":
						series = single.Ranking
					case "/models":
						series = single.Models
					case "/trend":
						require.Equal(t, data.Trend, single.Trend)
					}
					require.Equal(t, tc.requests, sumRequests(series), ep)
				}
			}
		})
	}
	for _, tc := range []struct {
		name, query string
		gaps        int
		requests    int64
	}{
		{"calendar_today", "start_date=2026-12-21&end_date=2026-12-21&granularity=hour", 0, 1},
		{"calendar_19", "start_date=2026-12-19&end_date=2026-12-19&granularity=hour", 0, 1},
		{"calendar_20", "start_date=2026-12-20&end_date=2026-12-20&granularity=hour", 1, 0},
		{"rolling_again", "start_time=2026-12-20T07:05:08.276Z&end_time=2026-12-21T07:05:08.276Z&granularity=hour", 1, 1},
		{"rolling_by_day", "start_time=2026-12-20T07:05:08.276Z&end_time=2026-12-21T07:05:08.276Z&granularity=day", 1, 1},
		{"earlier_than_raw_safe_from_only", "start_time=2026-12-14T07:05:08.276Z&end_time=2026-12-19T07:05:08.276Z&granularity=day", 1, 5},
		{"rolling_7d_after_retention", "start_time=2026-12-15T16:00:00Z&end_time=2026-12-22T16:00:00Z&granularity=day", 1, 5},
		{"seven_days_final_ms", "start_time=2026-12-20T15:59:59.999Z&end_time=2026-12-27T15:59:59.999Z&granularity=day", 1, 1},
		{"seven_days_excludes_gap", "start_time=2026-12-20T16:00:00Z&end_time=2026-12-27T16:00:00Z&granularity=day", 0, 1},
		{"known_gap_end_only", "start_time=2026-12-20T14:10:00Z&end_time=2026-12-20T16:00:00Z&granularity=hour", 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := checkSnapshot(t, tc.query+"&include_stats=false", tc.gaps, tc.requests)
			require.Nil(t, data.Stats)
		})
	}
	t.Run("all_local_windows", func(t *testing.T) {
		checkLocal(t, window, 1, 72)
		checkLocal(t, "start_time=2026-12-20T07:05:08.276Z&end_time=2026-12-21T07:05:08.276Z&granularity=day", 1, 72)
		checkLocal(t, "start_date=2026-12-20&end_date=2026-12-20&granularity=hour", 1, 72)
		checkLocal(t, "start_time=2026-12-20T16:00:00Z&end_time=2026-12-21T07:05:08.276Z&granularity=hour", 0, 1)
		checkLocal(t, "start_date=2026-12-19&end_date=2026-12-19&granularity=hour", 0, 1)
		checkLocal(t, week, 2, 78)
		checkLocal(t, "start_date=2026-12-01&end_date=2026-12-21&granularity=day", 2, 78)
		checkLocal(t, "start_time=2026-12-20T15:59:59.999Z&end_time=2026-12-21T15:59:59.999Z&granularity=hour", 1, 1)
		checkLocal(t, "start_date=2026-12-21&end_date=2026-12-21&granularity=hour", 0, 1)
		cards := get(t, "/stats", "usage_basis=local", 200)
		require.Equal(t, "local", cards.Basis)
		require.Equal(t, int64(78), cards.TotalRequests)
		// A complete rolling window after midnight must not narrow the all-time cards.
		afterMidnight := checkSnapshot(t, "start_time=2026-12-20T17:30:37.543Z&end_time=2026-12-21T17:30:37.543Z&granularity=hour&include_stats=true&usage_basis=local", 0, 1)
		require.NotNil(t, afterMidnight.Stats)
		require.Equal(t, "local", afterMidnight.Stats.UsageBasis)
		require.False(t, afterMidnight.Stats.UsageAvailability.Total)
		require.Equal(t, cards.TotalRequests, afterMidnight.Stats.TotalRequests)
		require.Equal(t, int64(152), afterMidnight.Stats.TotalTokens)
		require.Equal(t, int64(12), afterMidnight.Trend[0].TotalTokens)
		for dimension, label := range map[string]string{"inbound": "unknown", "upstream": "unknown", "path": "unknown -> unknown"} {
			q := window + "&usage_basis=local&endpoint_type=" + dimension + "&endpoint=" + url.QueryEscape(label)
			assert.Equal(t, int64(72), sumRequests(get(t, "/user-breakdown", q, 200).Users), dimension)
		}
		get(t, "/usage", window+"&usage_basis=local&require_complete=true", 503)
	})
	require.Error(t, agg.RecomputeRange(ctx, day, day.AddDate(0, 0, 1)))
	require.ErrorIs(t, agg.AggregateRange(ctx, day, cutoff), service.ErrUsageStatsIncomplete)
	get(t, "/usage/stats", calendar, 503)
	for _, ep := range []string{"/groups", "/usage/stats", "/usage"} {
		details := get(t, ep, window+"&require_complete=true", 503).Coverage
		require.Equal(t, "billing_usage_gap", details.Excluded[0].Reason)
	}
	// A stale billing flag must not exclude a day whose statistics were
	// validated directly against the system's own records by the worker.
	queue := NewUsageStatsRepairQueue(db)
	require.NoError(t, queue.RebuildBillingUsageDay(ctx))
	checked := get(t, "/snapshot-v2", window+"&usage_basis=local", 200)
	require.Empty(t, checked.Coverage.Excluded)
	require.NotNil(t, checked.Coverage.BillingReviewUntil)
	require.True(t, checked.Coverage.BillingReviewUntil.Equal(day.AddDate(0, 0, 1)))
	checkLocal(t, window, 0, 72)
	checkLocal(t, week, 1, 78)
	checkSnapshot(t, window, 1, 1)
	get(t, "/usage", window+"&usage_basis=local&require_complete=true", 503)
	require.NoError(t, queue.RebuildBillingUsageDay(ctx))
	var rebuilds int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM usage_stats_repair_audit WHERE operation='rebuild'`).Scan(&rebuilds))
	require.Equal(t, 1, rebuilds)
	audit, err := ReconcileUsageDay(ctx, db, day, UsageDayRequest{Mode: "audit"})
	require.NoError(t, err)
	require.Equal(t, UsageDayDifferences{}, audit.Differences)
	require.Equal(t, 276, audit.MissingLogs)
	require.Equal(t, 70, audit.MissingDedup)
	// These decisions are test data only. One original log can be recovered;
	// all 70 confirmed zero-actual-cost rows must still count towards usage.
	var source json.RawMessage
	require.NoError(t, db.QueryRow(`SELECT (to_jsonb(l)-'id') || jsonb_build_object('request_id','unmatched-1')
 FROM usage_logs l WHERE request_id='evening'`).Scan(&source))
	dir := t.TempDir()
	for i := range audit.Plan.Decisions {
		d := &audit.Plan.Decisions[i]
		resolution := "no_usage"
		if d.RequestID == "unmatched-1" {
			resolution = "restore_log"
		} else if d.Kind == "missing_dedup" {
			resolution = "confirm_log"
		}
		reviewUsageDecision(t, d, dir, resolution, source)
	}
	preview, err := ReconcileUsageDay(ctx, db, day, UsageDayRequest{Mode: "preview", Plan: audit.Plan})
	require.NoError(t, err)
	require.Equal(t, &UsageDayTotals{73, 100, "1.3000000000", "0.3000000000", "1.3000000000"}, preview.Projected)
	published, err := ReconcileUsageDay(ctx, db, day, UsageDayRequest{Mode: "apply", Plan: audit.Plan, ExpectedFingerprint: preview.Fingerprint, Operator: "fixture", Execute: true})
	require.NoError(t, err)
	require.Equal(t, published.Generation, published.AppliedGeneration)
	require.Equal(t, "clean", published.State)
	verified, err := ReconcileUsageDay(ctx, db, day, UsageDayRequest{Mode: "verify", WindowStart: cutoff.Add(-24 * time.Hour), WindowEnd: cutoff})
	require.NoError(t, err)
	require.Equal(t, &UsageDayTotals{73, 102, "1.3000000000", "0.3000000000", "1.3000000000"}, verified.WindowTotals)
	require.NotNil(t, verified.VerifiedTotals)
	require.Equal(t, "2026-12-15", verified.VerifiedTotals.StartDate)
	require.Equal(t, "2026-12-20", verified.VerifiedTotals.EndDate)
	require.Equal(t, int64(78), verified.VerifiedTotals.TotalRequests)
	checkLocal(t, window, 0, 73)
	full := get(t, "/snapshot-v2", window+"&include_users_trend=true&include_group_stats=true", 200)
	require.Empty(t, full.Coverage.Excluded)
	require.Empty(t, full.Unavailable)
	for _, rows := range [][]point{full.Trend, full.Models, full.Groups, full.UsersTrend,
		get(t, "/trend", window, 200).Trend, get(t, "/models", window, 200).Models,
		get(t, "/groups", window, 200).Groups, get(t, "/users-trend", window, 200).Trend,
		get(t, "/users-trend", window+"&metric=actual_cost", 200).Trend, get(t, "/users-ranking", window, 200).Ranking} {
		require.Equal(t, int64(73), sumRequests(rows))
		var tokens int64
		var actual float64
		for _, row := range rows {
			tokens += row.Tokens + row.TotalTokens
			actual += row.ActualCost
		}
		require.Equal(t, int64(102), tokens)
		require.InDelta(t, 0.3, actual, 1e-10)
	}
	require.Equal(t, int64(73), get(t, "/usage/stats", window, 200).TotalRequests)
	export := get(t, "/usage", window+"&require_complete=true&exact_total=true&page_size=50&page=2", 200)
	require.Equal(t, int64(73), export.Total)
	require.Len(t, export.Items, 23)
	checkSnapshot(t, calendar, 0, 73)
	require.Equal(t, int64(73), get(t, "/usage/stats", calendar, 200).TotalRequests)
	retained := checkSnapshot(t, week, 1, 79)
	require.Equal(t, "raw_history_incomplete", retained.Coverage.Excluded[0].Reason)
	checkSnapshot(t, "start_time=2026-12-14T16:00:00Z&end_time=2026-12-21T16:00:00Z&granularity=day", 0, 79)
	require.NoError(t, agg.AggregateRange(ctx, day, day.AddDate(0, 0, 1)))
	claims, err := NewUsageStatsRepairQueue(db).ClaimDue(ctx, "fixture", 10, time.Minute)
	require.NoError(t, err)
	for _, claim := range claims {
		require.False(t, claim.DayStart.Equal(day))
	}
	// A later invalidation of another day must survive rollback.
	review29Exec(t, db, `UPDATE usage_logs SET actual_cost=0.15 WHERE request_id='dec19'`)
	reversed, err := ReconcileUsageDay(ctx, db, day, UsageDayRequest{Mode: "rollback", AuditID: published.AuditID, Operator: "fixture", Execute: true})
	require.NoError(t, err)
	require.Equal(t, audit.Current, reversed.Current)
	require.Equal(t, "billing_usage_gap", reversed.Reason)
	// The next worker pass must preserve the explicit rollback for this generation.
	require.NoError(t, queue.RebuildBillingUsageDay(ctx))
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM usage_stats_repair_audit WHERE operation='rebuild'`).Scan(&rebuilds))
	require.Equal(t, 1, rebuilds)
	checkSnapshot(t, calendar, 1, 0)
	get(t, "/usage/stats", calendar, 503)
	checkSnapshot(t, window, 1, 1)
	var intact bool
	require.NoError(t, db.QueryRow(`SELECT (SELECT balance=12.34 FROM users WHERE id=42)
  AND (SELECT raw_safe_from='2026-12-15 00:00+08' FROM usage_stats_repair_control)
  AND (SELECT closed_before='2026-12-19' FROM usage_group_rollup_state)
  AND (SELECT COUNT(*)=70 FROM usage_logs WHERE actual_cost=0 AND total_cost>0)`).Scan(&intact))
	require.True(t, intact)
	checkLocal(t, window, 1, 72)
	// The recorded rows before the administrative trust boundary still exist.
	review29Exec(t, db, `INSERT INTO usage_logs (user_id,api_key_id,account_id,group_id,model,request_id,input_tokens,total_cost,actual_cost,created_at)
 VALUES (42,42,42,42,'fixture','older',44,2,1,'2026-12-10 09:00+08')`)
	checkLocal(t, "start_date=2026-12-10&end_date=2026-12-10&granularity=day", 1, 1)
	checkLocal(t, "start_date=2026-12-01&end_date=2026-12-01&granularity=hour", 1, 0)

	// Two requests share a client-facing name and upstream model with
	// other requests. The chart dimension must not replace the page filter.
	review29Exec(t, db, `UPDATE usage_logs SET requested_model='alias',
		billing_mode=CASE WHEN request_id='evening' THEN 'image' ELSE 'token' END,
		upstream_model_mismatch=(request_id='evening') WHERE request_id IN ('evening','dec21')`)
	for _, tc := range []struct {
		filter string
		want   int64
	}{
		{"model=alias", 2},
		{"billing_mode=image", 1},
		{"model=alias&billing_mode=token", 1},
		{"model=alias&upstream_model_mismatch=true", 1},
	} {
		t.Run("filters/"+tc.filter, func(t *testing.T) {
			params := window + "&usage_basis=local&include_stats=false&include_group_stats=true&include_users_trend=true&" + tc.filter
			snapshot := get(t, "/snapshot-v2", params, 200)
			summary := get(t, "/usage/stats", params, 200)
			require.Equal(t, tc.want, summary.TotalRequests)
			list := get(t, "/usage", params+"&exact_total=true", 200)
			require.Equal(t, tc.want, list.Total)
			require.Len(t, list.Items, int(tc.want))
			for name, series := range map[string][]point{
				"snapshot users": snapshot.UsersTrend,
				"users":          get(t, "/users-trend", params+"&metric=actual_cost", 200).Trend,
				"keys":           get(t, "/api-keys-trend", params, 200).Trend,
			} {
				assert.Equal(t, tc.want, sumRequests(series), name)
				var tokens int64
				for _, row := range series {
					tokens += row.Tokens
				}
				assert.Equal(t, summary.TotalTokens, tokens, name)
			}
			breakdown := strings.Replace(params, "&model=alias", "&requested_model=alias", 1)
			for name, rows := range map[string][]point{
				"snapshot trend": snapshot.Trend, "snapshot models": snapshot.Models, "snapshot groups": snapshot.Groups,
				"trend":    get(t, "/trend", params, 200).Trend,
				"models":   get(t, "/models", params, 200).Models,
				"upstream": get(t, "/models", params+"&model_source=upstream", 200).Models,
				"mapping":  get(t, "/models", params+"&model_source=mapping", 200).Models,
				"groups":   get(t, "/groups", params, 200).Groups,
				"users":    get(t, "/user-breakdown", breakdown+"&model_source=upstream&model=fixture", 200).Users,
			} {
				var tokens int64
				var actual float64
				for _, row := range rows {
					tokens += row.TotalTokens
					actual += row.ActualCost
				}
				assert.Equal(t, tc.want, sumRequests(rows), name)
				assert.Equal(t, summary.TotalTokens, tokens, name)
				assert.InDelta(t, summary.Actual, actual, 1e-10, name)
			}
		})
	}
}
