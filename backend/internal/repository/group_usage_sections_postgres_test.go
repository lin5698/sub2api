//go:build unit

package repository

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLocalGroupUsageCivilDaysPostgres(t *testing.T) {
	useGroupUsageRepositoryTestTimezone(t, "America/New_York")
	db := review29DB(t)
	review29Exec(t, db, "INSERT INTO groups VALUES (7)")
	repo := newUsageLogRepositoryWithSQL(nil, db)
	for _, date := range []string{"2026-03-08", "2026-11-01"} {
		start, err := service.ParseGroupUsageDate(date)
		require.NoError(t, err)
		next := start.AddDate(0, 0, 1)
		review29Exec(t, db, "DELETE FROM usage_logs")
		_, err = db.Exec(`INSERT INTO usage_logs(group_id,created_at,actual_cost) VALUES
			(7,$1,1),(7,$2,3),(7,$3,9)`, start.Add(-time.Millisecond), next.Add(-time.Millisecond), next)
		require.NoError(t, err)
		rows, err := repo.GetAllGroupUsageSummary(usagestats.WithLocalUsage(context.Background()), start)
		require.NoError(t, err)
		require.Len(t, rows, 1)
		assert.Equal(t, float64(3), rows[0].TodayCost, date)
		assert.Equal(t, float64(1), rows[0].YesterdayCost, date)
		assert.Equal(t, float64(4), rows[0].TotalCost, date)
	}
}

func TestGroupUsageSectionsPostgres(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db := review29DB(t)
	today := service.GroupUsageTodayStart(time.Now())
	yesterday := service.GroupUsageYesterdayStart(today)
	earlier := service.GroupUsageYesterdayStart(yesterday)
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := db.Exec(query, args...)
		require.NoError(t, err)
	}
	exec("INSERT INTO groups VALUES (7), (8)")
	exec("UPDATE usage_stats_repair_control SET raw_safe_from=$1", earlier)
	exec(`INSERT INTO usage_logs(group_id,created_at,actual_cost) VALUES
		(7,$1,11),(7,$2,5),(7,$3,3)`, earlier, yesterday, today)
	exec("UPDATE usage_group_rollup_state SET closed_before=$1", service.GroupUsageDate(earlier))
	svc := service.NewDashboardService(NewUsageLogRepository(nil, db), nil, nil, nil)
	router := gin.New()
	router.GET("/groups/usage-summary", admin.NewGroupHandler(nil, svc, nil).GetUsageSummary)
	fetch := func(query string, status int) string {
		t.Helper()
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/groups/usage-summary"+query, nil))
		require.Equal(t, status, rec.Code, rec.Body.String())
		if status == http.StatusServiceUnavailable {
			require.Contains(t, rec.Body.String(), service.UsageStatsIncompleteReason)
			var failed struct {
				Details *usagestats.UsageStatsCoverage
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &failed))
			require.NotNil(t, failed.Details)
			require.NotEmpty(t, failed.Details.Excluded)
			require.Equal(t, "Asia/Shanghai", failed.Details.Timezone)
			return failed.Details.Excluded[0].Reason
		}
		var body struct{ Data json.RawMessage }
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		return string(body.Data)
	}

	const sections = "?sections=true"
	const complete = `[{"group_id":7,"today_cost":3,"yesterday_cost":5,"total_cost":19},
		{"group_id":8,"today_cost":0,"yesterday_cost":0,"total_cost":0}]`
	require.JSONEq(t, complete, fetch("", http.StatusOK))
	require.JSONEq(t, complete, fetch(sections, http.StatusOK))

	// A gap before yesterday blocks only the cumulative amount.
	exec("UPDATE usage_stats_repair_days SET state='quarantine',reason_code='billing_usage_gap' WHERE day_start=$1", earlier)
	require.Equal(t, "billing_usage_gap", fetch("", http.StatusServiceUnavailable))
	require.JSONEq(t, `[{"group_id":7,"today_cost":3,"yesterday_cost":5,"total_cost":null},
		{"group_id":8,"today_cost":0,"yesterday_cost":0,"total_cost":null}]`, fetch(sections, http.StatusOK))

	// An unmarked raw gap at midday yesterday must hide the whole raw day.
	exec("UPDATE usage_stats_repair_control SET raw_safe_from=$1", yesterday.Add(time.Hour))
	require.JSONEq(t, `[{"group_id":7,"today_cost":3,"yesterday_cost":null,"total_cost":null},
		{"group_id":8,"today_cost":0,"yesterday_cost":null,"total_cost":null}]`, fetch(sections, http.StatusOK))

	// A published day is still usable when its raw history has expired.
	exec("INSERT INTO usage_group_daily_rollups(bucket_date,group_id,actual_cost) VALUES($1,7,17)", service.GroupUsageDate(yesterday))
	exec("UPDATE usage_group_rollup_state SET closed_before=$1", service.GroupUsageDate(today))
	exec("UPDATE usage_stats_repair_days SET state='quarantine' WHERE day_start=$1", today)
	require.JSONEq(t, `[{"group_id":7,"today_cost":null,"yesterday_cost":17,"total_cost":null},
		{"group_id":8,"today_cost":null,"yesterday_cost":0,"total_cost":null}]`, fetch(sections, http.StatusOK))

	exec("UPDATE usage_stats_repair_days SET state='quarantine' WHERE day_start=$1", yesterday)
	fetch(sections, http.StatusServiceUnavailable)
	// Local reference amounts read all recorded costs, never a stale published bucket.
	require.JSONEq(t, complete, fetch(sections+"&usage_basis=local", http.StatusOK))
	require.JSONEq(t, complete, fetch("?usage_basis=local", http.StatusOK))
	exec("UPDATE usage_stats_repair_days SET state='dirty' WHERE day_start=$1", today)
	require.JSONEq(t, `[{"group_id":7,"today_cost":3,"yesterday_cost":null,"total_cost":null},
		{"group_id":8,"today_cost":0,"yesterday_cost":null,"total_cost":null}]`, fetch(sections, http.StatusOK))
	fetch("", http.StatusServiceUnavailable)
	// A stale bucket below the retained boundary must not become visible
	// just because an unrelated quarantine narrowed the query to one day.
	exec("UPDATE usage_stats_repair_days SET state='dirty' WHERE day_start=$1", yesterday)
	exec("UPDATE usage_group_rollup_state SET retained_from=$1", today)
	exec("UPDATE usage_stats_repair_days SET state='quarantine' WHERE day_start=$1", today)
	fetch(sections, http.StatusServiceUnavailable)
	exec("UPDATE usage_stats_repair_days SET state='dirty' WHERE day_start=$1", today)
	exec("UPDATE usage_group_rollup_state SET expired_before=$1", today)
	require.JSONEq(t, `[{"group_id":7,"today_cost":3,"yesterday_cost":null,"total_cost":3},
		{"group_id":8,"today_cost":0,"yesterday_cost":null,"total_cost":0}]`, fetch(sections, http.StatusOK))

	exec("DELETE FROM usage_stats_repair_control")
	require.Equal(t, "control_missing", fetch(sections, http.StatusServiceUnavailable))
}
