//go:build unit

package repository

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/stretchr/testify/require"
)

func TestReview29ReconcileUsageDay(t *testing.T) {
	db := review29MigratedDB(t)
	ctx := context.Background()
	var auditTable string
	require.NoError(t, db.QueryRow(`SELECT 'usage_stats_repair_audit'::regclass::text`).Scan(&auditTable))
	day := time.Date(2026, 8, 12, 0, 0, 0, 0, timezone.Location())
	review29Exec(t, db, `INSERT INTO users(id,email,password_hash,balance) VALUES(42,'test@example.invalid','fixture',12.34);
    INSERT INTO groups(id,name) VALUES(42,'group');
    INSERT INTO accounts(id,name,platform,type) VALUES(42,'test','openai','apikey');
    INSERT INTO api_keys(id,user_id,key,name,group_id) VALUES(42,42,'fixture','test',42);
    UPDATE usage_stats_repair_control SET raw_safe_from='2026-08-10 00:00+08', timezone_name='Asia/Shanghai';
    UPDATE usage_group_rollup_state SET closed_before='2026-08-12',retained_from='2026-08-13 00:00+08',timezone_name='Asia/Shanghai';
    INSERT INTO usage_logs (user_id,api_key_id,account_id,group_id,request_id,model,created_at,input_tokens,total_cost,actual_cost) VALUES
     (42,42,42,42,'zero','fixture','2026-08-12 10:00+08',11,0.9,0),
     (42,42,42,42,'matched','fixture','2026-08-12 23:59:59+08',10,0.2,0.1),
     (42,42,42,42,'later','fixture','2026-08-13 00:00+08',1,0.5,0.3);
    INSERT INTO usage_billing_dedup(request_id,api_key_id,created_at,request_fingerprint) VALUES
     ('restore',42,'2026-08-12 09:00+08','r'),('matched',42,'2026-08-13 00:00+08','m');
    INSERT INTO usage_billing_dedup_archive(request_id,api_key_id,created_at,request_fingerprint) VALUES
     ('retry',42,'2026-08-12 20:00+08','o'),('later',42,'2026-08-12 23:59:59+08','l');
    INSERT INTO usage_dashboard_daily(bucket_date,total_requests) VALUES('2026-08-12',90);
    INSERT INTO usage_group_daily_rollups(bucket_date,group_id,actual_cost) VALUES('2026-08-12',42,4.4);
    UPDATE usage_stats_repair_days SET state='quarantine', reason_code='billing_usage_gap' WHERE day_start='2026-08-12 00:00+08'`)
	repo := newUsageLogRepositoryWithSQL(nil, db)
	require.Error(t, repo.CheckUsageStatsAvailable(ctx, day, day.AddDate(0, 0, 1)))
	report, err := ReconcileUsageDay(ctx, db, day, UsageDayRequest{Mode: "audit"})
	require.NoError(t, err)
	require.Equal(t, 2, report.MissingLogs)
	require.Equal(t, 1, report.MissingDedup)
	require.Len(t, report.Plan.Decisions, 3)
	require.Equal(t, []string{"restore", "retry", "zero"}, []string{report.Plan.Decisions[0].RequestID, report.Plan.Decisions[1].RequestID, report.Plan.Decisions[2].RequestID})
	require.Equal(t, "0.0000000000", report.Plan.Decisions[2].ActualCost)
	require.Equal(t, UsageDayTotals{2, 21, "1.1000000000", "0.1000000000", "1.1000000000"}, report.Current)
	require.Equal(t, UsageDayDifferences{Hours: 2, Days: 1, HourlyUsers: 2, DailyUsers: 1, Groups: 1}, report.Differences)
	require.Equal(t, "quarantine", report.State)
	require.Equal(t, "billing_usage_gap", report.Reason)

	require.Len(t, report.Quarantines, 1)
	for _, reason := range []string{"raw_history_incomplete", "dashboard_accepted_existing"} {
		_, err = db.Exec(`UPDATE usage_stats_repair_days SET reason_code=$1 WHERE state='quarantine'`, reason)
		require.NoError(t, err)
		_, err = ReconcileUsageDay(ctx, db, day, UsageDayRequest{Mode: "audit"})
		require.ErrorContains(t, err, "billing_usage_gap")
	}
	review29Exec(t, db, `UPDATE usage_stats_repair_days SET reason_code='billing_usage_gap' WHERE state='quarantine'`)
	_, err = ReconcileUsageDay(ctx, db, day.UTC(), UsageDayRequest{Mode: "audit"})
	require.ErrorContains(t, err, "start of a day")
	plan := report.Plan
	preview := UsageDayRequest{Mode: "preview", Plan: plan}
	_, err = ReconcileUsageDay(ctx, db, day, preview)
	require.ErrorContains(t, err, "resolution")
	dir := t.TempDir()
	var original json.RawMessage
	require.NoError(t, db.QueryRow(`SELECT (to_jsonb(l)-'id') || jsonb_build_object(
 'request_id','restore','created_at','2026-08-12T09:00:00+08:00', 'input_tokens',19,
 'actual_cost',0.0000000001,'total_cost',0.2500000001, 'account_rate_multiplier',1.25, 'is_probe',true)
 FROM usage_logs l WHERE request_id='matched'`).Scan(&original))
	for i, resolution := range []string{"restore_log", "no_usage", "confirm_log"} {
		d := &plan.Decisions[i]
		reviewUsageDecision(t, d, dir, resolution, original)
	}
	for _, tc := range []struct {
		name   string
		change func(*UsageDayPlan)
	}{
		{"partial", func(p *UsageDayPlan) { p.Decisions = p.Decisions[:2] }},
		{"duplicate", func(p *UsageDayPlan) { p.Decisions[1] = p.Decisions[0] }},
		{"unattributed", func(p *UsageDayPlan) { p.Decisions[0].RequestID = "" }},
		{"wrong generation", func(p *UsageDayPlan) { p.Generation++ }},
		{"different day", func(p *UsageDayPlan) { p.Date = "2026-08-11" }},
		{"wrong digest", func(p *UsageDayPlan) { p.Decisions[2].EvidenceSHA256 = p.Decisions[1].EvidenceSHA256 }},
		{"other request evidence", func(p *UsageDayPlan) {
			p.Decisions[2].EvidencePath = p.Decisions[1].EvidencePath
			p.Decisions[2].EvidenceSHA256 = p.Decisions[1].EvidenceSHA256
		}},
		{"tampered amount", func(p *UsageDayPlan) { p.Decisions[2].ActualCost = "12.34" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			copyPlan := *plan
			copyPlan.Decisions = append([]UsageDayDecision(nil), plan.Decisions...)
			tc.change(&copyPlan)
			_, err := ReconcileUsageDay(ctx, db, day, UsageDayRequest{Mode: "preview", Plan: &copyPlan})
			require.Error(t, err)
		})
	}
	for _, tc := range []struct{ name, expr string }{
		{"identity", "item || '{\"user_id\":123}'"},
		{"foreign key", "item || '{\"api_key_id\":123}'"},
		{"mismatched request", "item || '{\"request_id\":\"wrong\"}'"},
		{"untrusted id", "item || '{\"id\":999}'"},
		{"missing actual", "item - 'actual_cost'"},
		{"missing account multiplier", "item - 'account_rate_multiplier'"},
		{"missing group", "item - 'group_id'"},
		{"negative token", "item || '{\"input_tokens\":-9}'"},
		{"rounding", "item || '{\"actual_cost\":0.1234567890123}'"},
		{"next day", "item || '{\"created_at\":\"2026-08-13T00:00:00+08:00\"}'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			copyPlan := *plan
			copyPlan.Decisions = append([]UsageDayDecision(nil), plan.Decisions...)
			d := &copyPlan.Decisions[0]
			var payload []byte
			require.NoError(t, db.QueryRow(`SELECT jsonb_build_object('source_ref','fixture','request_id','restore','api_key_id',42,'resolution','restore_log','log',`+tc.expr+`) FROM (SELECT $1::jsonb AS item) raw`, string(original)).Scan(&payload))
			d.EvidencePath = filepath.Join(dir, "invalid.json")
			d.EvidenceSHA256 = fmt.Sprintf("%x", sha256.Sum256(payload))
			require.NoError(t, os.WriteFile(d.EvidencePath, payload, 0600))
			_, err := ReconcileUsageDay(ctx, db, day, UsageDayRequest{Mode: "preview", Plan: &copyPlan})
			require.Error(t, err)
		})
	}
	projected, err := ReconcileUsageDay(ctx, db, day, preview)
	require.NoError(t, err)
	require.Len(t, projected.Fingerprint, 64)
	require.Equal(t, UsageDayTotals{3, 40, "1.3500000001", "0.1000000001", "1.4125000001"}, *projected.Projected)
	require.Equal(t, report.Current, projected.Current)
	require.Equal(t, &UsageDayDifferences{Hours: 3, Days: 1, HourlyUsers: 3, DailyUsers: 1, Groups: 1}, projected.ProjectedDifferences)
	var count int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM usage_stats_repair_audit`).Scan(&count))
	require.Zero(t, count)
	require.Error(t, repo.CheckUsageStatsAvailable(ctx, day, day.AddDate(0, 0, 1)))

	apply := UsageDayRequest{Mode: "apply", Plan: plan, ExpectedFingerprint: projected.Fingerprint, Operator: "fixture-reviewer", Execute: true}
	for _, change := range []func(*UsageDayRequest){
		func(r *UsageDayRequest) { r.Execute = false }, func(r *UsageDayRequest) { r.Operator = "  " }, func(r *UsageDayRequest) { r.ExpectedFingerprint = "bad" },
	} {
		bad := apply
		change(&bad)
		_, err = ReconcileUsageDay(ctx, db, day, bad)
		require.Error(t, err)
	}
	// Dedup changes alone do not bump the day generation. They still invalidate a preview.

	blocker, err := db.Begin()
	require.NoError(t, err)
	defer blocker.Rollback()
	_, err = blocker.Exec(`INSERT INTO usage_billing_dedup(request_id,api_key_id,created_at,request_fingerprint) VALUES ('new',42,'2026-08-12 19:00+08','n')`)
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() { _, err := ReconcileUsageDay(ctx, db, day, apply); done <- err }()
	require.Eventually(t, func() bool {
		var waiting bool
		err := db.QueryRow(`SELECT EXISTS(SELECT FROM pg_locks WHERE relation='usage_billing_dedup'::regclass AND NOT granted AND mode='ShareLock')`).Scan(&waiting)
		return err == nil && waiting
	}, 5*time.Second, 10*time.Millisecond)
	require.NoError(t, blocker.Commit())
	require.ErrorContains(t, <-done, "exact audited differences")
	review29Exec(t, db, `DELETE FROM usage_billing_dedup WHERE request_id='new'`)
	// Reusing a key with different charge evidence also invalidates a preview.
	review29Exec(t, db, `UPDATE usage_billing_dedup SET request_fingerprint='different' WHERE request_id='restore'`)
	_, err = ReconcileUsageDay(ctx, db, day, apply)
	require.ErrorContains(t, err, "exact audited differences")
	review29Exec(t, db, `UPDATE usage_billing_dedup SET request_fingerprint='r' WHERE request_id='restore'`)
	review29Exec(t, db, `UPDATE usage_group_rollup_state SET building_until='2026-08-14'`)
	_, err = ReconcileUsageDay(ctx, db, day, apply)
	require.ErrorContains(t, err, "group rollup")
	review29Exec(t, db, `UPDATE usage_group_rollup_state SET building_until=NULL`)
	// Fail after restoration and recomputation. No partial detail, bucket or audit may escape.
	review29Exec(t, db, `ALTER TABLE usage_group_daily_rollups ADD CONSTRAINT reject_rebuild CHECK(actual_cost=4.4)`)
	_, err = ReconcileUsageDay(ctx, db, day, apply)
	require.ErrorContains(t, err, "reject_rebuild")
	review29Exec(t, db, `ALTER TABLE usage_group_daily_rollups DROP CONSTRAINT reject_rebuild`)
	unchanged, err := ReconcileUsageDay(ctx, db, day, preview)
	require.NoError(t, err)
	require.Equal(t, projected, unchanged)
	published, err := ReconcileUsageDay(ctx, db, day, apply)
	require.NoError(t, err)
	require.Positive(t, published.AuditID)
	require.Equal(t, "clean", published.State)
	require.Equal(t, "reconciled_billing_usage_gap", published.Reason)
	require.Equal(t, published.Generation, published.AppliedGeneration)
	require.Greater(t, published.Generation, report.Generation)
	require.Equal(t, report.ControlGeneration+1, published.ControlGeneration)
	require.Equal(t, UsageDayDifferences{}, published.Differences)
	require.Equal(t, *projected.Projected, published.Current)
	sections, err := repo.GetGroupUsageSections(ctx, day.AddDate(0, 0, 1))
	require.NoError(t, err)
	var yesterday *float64
	for _, section := range sections {
		if section.GroupID == 42 {
			yesterday = section.YesterdayCost
		}
	}
	require.NotNil(t, yesterday)
	require.InDelta(t, 0.1000000001, *yesterday, 1e-12)
	require.NoError(t, repo.CheckUsageStatsAvailable(ctx, day, day.AddDate(0, 0, 1)))
	var ok bool
	require.NoError(t, db.QueryRow(`SELECT (SELECT balance=12.34 FROM users WHERE id=42)
  AND (SELECT actual_cost=0 FROM usage_logs WHERE request_id='zero')
  AND (SELECT raw_safe_from='2026-08-10 00:00+08' FROM usage_stats_repair_control)
  AND (SELECT closed_before='2026-08-13' FROM usage_group_rollup_state)
  AND (SELECT COUNT(*)=0 FROM billing_usage_entries)
  AND (SELECT COUNT(*)=1 FROM usage_stats_repair_audit WHERE operation='apply' AND operator_name='fixture-reviewer'
    AND cardinality(restored_ids)=1 AND jsonb_array_length(plan->'decisions')=3 AND prior_reason_code='billing_usage_gap')`).Scan(&ok))
	require.True(t, ok)
	_, err = ReconcileUsageDay(ctx, db, day, apply)
	require.Error(t, err)
	verify := UsageDayRequest{Mode: "verify", WindowStart: day.Add(-72 * time.Hour), WindowEnd: day.Add(26 * time.Hour)}
	_, err = ReconcileUsageDay(ctx, db, day, verify)
	require.ErrorContains(t, err, "dashboard window")
	verify.WindowStart = day.Add(15*time.Hour + 5*time.Minute + 8*time.Second + 276*time.Millisecond)
	verify.WindowEnd = verify.WindowStart.Add(24 * time.Hour)
	verified, err := ReconcileUsageDay(ctx, db, day, verify)
	require.NoError(t, err)
	require.Equal(t, published.AuditID, verified.AuditID)
	require.NotNil(t, verified.VerifiedTotals)
	require.Equal(t, "2026-08-12", verified.VerifiedTotals.EndDate)
	require.Equal(t, &UsageDayTotals{2, 11, "0.7000000000", "0.4000000000", "0.7000000000"}, verified.WindowTotals)
	review29Exec(t, db, `UPDATE usage_dashboard_daily_users SET user_id=99 WHERE bucket_date='2026-08-12'`)
	_, err = ReconcileUsageDay(ctx, db, day, verify)
	require.ErrorContains(t, err, "aggregate")
	review29Exec(t, db, `UPDATE usage_dashboard_daily_users SET user_id=42 WHERE bucket_date='2026-08-12'`)
	rollback := UsageDayRequest{Mode: "rollback", Execute: true, Operator: "fixture-reviewer", AuditID: published.AuditID}
	bad := rollback
	bad.AuditID++
	_, err = ReconcileUsageDay(ctx, db, day, bad)
	require.Error(t, err)
	review29Exec(t, db, `INSERT INTO billing_usage_entries(usage_log_id,user_id,api_key_id,billing_type) SELECT id,42,42,0 FROM usage_logs WHERE request_id='restore'`)
	_, err = ReconcileUsageDay(ctx, db, day, rollback)
	require.ErrorContains(t, err, "billing")
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM billing_usage_entries`).Scan(&count))
	require.Equal(t, 1, count)
	review29Exec(t, db, `DELETE FROM billing_usage_entries`)
	reverted, err := ReconcileUsageDay(ctx, db, day, rollback)
	require.NoError(t, err)
	require.Equal(t, report.Current, reverted.Current)
	require.Equal(t, report.Differences, reverted.Differences)
	require.Equal(t, report.State, reverted.State)
	require.Equal(t, report.Reason, reverted.Reason)
	require.Equal(t, report.AppliedGeneration, reverted.AppliedGeneration)
	require.Greater(t, reverted.Generation, published.Generation)
	require.Equal(t, published.ControlGeneration+1, reverted.ControlGeneration)
	require.Error(t, repo.CheckUsageStatsAvailable(ctx, day, day.AddDate(0, 0, 1)))
	require.NoError(t, db.QueryRow(`SELECT (SELECT total_requests=90 FROM usage_dashboard_daily WHERE bucket_date='2026-08-12')
 AND (SELECT actual_cost=4.4 FROM usage_group_daily_rollups WHERE bucket_date='2026-08-12' AND group_id=42)
 AND (SELECT closed_before='2026-08-12' AND retained_from='2026-08-13 00:00+08' FROM usage_group_rollup_state)
 AND (SELECT COUNT(*)=1 FROM usage_stats_repair_audit WHERE operation='rollback' AND reverses_id=$1)`, published.AuditID).Scan(&ok))
	require.True(t, ok)
	_, err = ReconcileUsageDay(ctx, db, day, rollback)
	require.Error(t, err)
	_, err = ReconcileUsageDay(ctx, db, day, apply)
	require.ErrorContains(t, err, "generation")

	// An evidence-only publication must advance the generation too. A subsequent
	// mutation of this day makes even its most recent audit ineligible for reversal.
	plan.Generation = reverted.Generation
	d := &plan.Decisions[0]
	d.Resolution = "no_usage"
	raw := []byte(`{"source_ref":"fixture/duplicate","request_id":"restore","api_key_id":42,"resolution":"no_usage"}`)
	d.EvidenceSHA256 = fmt.Sprintf("%x", sha256.Sum256(raw))
	require.NoError(t, os.WriteFile(d.EvidencePath, raw, 0600))
	approved, err := ReconcileUsageDay(ctx, db, day, preview)
	require.NoError(t, err)
	apply.ExpectedFingerprint = approved.Fingerprint
	noInsert, err := ReconcileUsageDay(ctx, db, day, apply)
	require.NoError(t, err)
	require.Equal(t, report.Current, noInsert.Current)
	require.Equal(t, reverted.Generation+1, noInsert.Generation)
	rollback.AuditID = noInsert.AuditID
	review29Exec(t, db, `UPDATE usage_logs SET input_tokens=input_tokens+1 WHERE request_id='matched'`)
	_, err = ReconcileUsageDay(ctx, db, day, rollback)
	require.ErrorContains(t, err, "current reconciliation publication")
	require.NoError(t, db.QueryRow(`SELECT input_tokens FROM usage_logs WHERE request_id='matched'`).Scan(&count))
	require.Equal(t, 11, count)
}

func TestReconcileFullyPairedUsageDay(t *testing.T) {
	db := review29MigratedDB(t)
	ctx := context.Background()
	day := time.Date(2026, 8, 12, 0, 0, 0, 0, timezone.Location())
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET raw_safe_from='2026-08-11 00:00+08',timezone_name='Asia/Shanghai';
 UPDATE usage_group_rollup_state SET closed_before='2026-08-12',timezone_name='Asia/Shanghai';
 INSERT INTO users(id,email,password_hash) VALUES(42,'test@example.invalid','fixture');
 INSERT INTO accounts(id,name,platform,type) VALUES(42,'test','openai','apikey');
 INSERT INTO api_keys(id,user_id,key,name) VALUES(42,42,'fixture','test');
 INSERT INTO usage_logs(user_id,api_key_id,account_id,request_id,model,created_at,input_tokens,actual_cost)
 VALUES(42,42,42,'paired','fixture','2026-08-12 09:00+08',7,0.1);
 INSERT INTO usage_billing_dedup_archive(request_id,api_key_id,created_at,request_fingerprint)
 VALUES('paired',42,'2026-08-12 09:00+08','p');
 UPDATE usage_stats_repair_days SET state='quarantine',reason_code='billing_usage_gap' WHERE day_start='2026-08-12 00:00+08'`)
	require.NoError(t, NewUsageStatsRepairQueue(db).RebuildBillingUsageDay(ctx))
	audit, err := ReconcileUsageDay(ctx, db, day, UsageDayRequest{Mode: "audit"})
	require.NoError(t, err)
	require.Equal(t, "quarantine", audit.State)
	require.Equal(t, []UsageDayDecision{}, audit.Plan.Decisions)
	require.Equal(t, UsageDayDifferences{}, audit.Differences)
	nullPlan := *audit.Plan
	require.NoError(t, json.Unmarshal([]byte(`{"decisions":null}`), &nullPlan))
	_, err = ReconcileUsageDay(ctx, db, day, UsageDayRequest{Mode: "preview", Plan: &nullPlan})
	require.ErrorContains(t, err, "reconciliation plan")
	preview, err := ReconcileUsageDay(ctx, db, day, UsageDayRequest{Mode: "preview", Plan: audit.Plan})
	require.NoError(t, err)
	require.Equal(t, audit.Current, *preview.Projected)
	apply := UsageDayRequest{Mode: "apply", Plan: audit.Plan, ExpectedFingerprint: preview.Fingerprint, Execute: true, Operator: "fixture"}
	// A new unmatched key does not advance the usage generation. Apply must still reject the empty plan.
	review29Exec(t, db, `INSERT INTO usage_billing_dedup(request_id,api_key_id,created_at,request_fingerprint)
 VALUES('unmatched',42,'2026-08-12 12:00+08','u')`)
	_, err = ReconcileUsageDay(ctx, db, day, UsageDayRequest{Mode: "preview", Plan: audit.Plan})
	require.ErrorContains(t, err, "exact audited differences")
	_, err = ReconcileUsageDay(ctx, db, day, apply)
	require.ErrorContains(t, err, "exact audited differences")
	review29Exec(t, db, `DELETE FROM usage_billing_dedup WHERE request_id='unmatched'`)
	published, err := ReconcileUsageDay(ctx, db, day, apply)
	require.NoError(t, err)
	verified, err := ReconcileUsageDay(ctx, db, day, UsageDayRequest{Mode: "verify", WindowStart: day, WindowEnd: day.AddDate(0, 0, 1)})
	require.NoError(t, err)
	require.Equal(t, "clean", verified.State)
	require.Equal(t, verified.Generation, verified.AppliedGeneration)
	require.Equal(t, audit.Current, *verified.WindowTotals)
	reverted, err := ReconcileUsageDay(ctx, db, day, UsageDayRequest{Mode: "rollback", AuditID: published.AuditID, Execute: true, Operator: "fixture"})
	require.NoError(t, err)
	require.Equal(t, "quarantine", reverted.State)
	require.Equal(t, audit.Current, reverted.Current)
}

func TestReconcileVerifiedEmptyDay(t *testing.T) {
	db := review29MigratedDB(t)
	ctx := context.Background()
	day := time.Date(2026, 8, 12, 0, 0, 0, 0, timezone.Location())
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET raw_safe_from='2026-08-11 00:00+08',timezone_name='Asia/Shanghai';
 UPDATE usage_group_rollup_state SET closed_before='2026-08-12',timezone_name='Asia/Shanghai';
 INSERT INTO usage_stats_repair_days(timezone_name,day_start,day_end,generation,applied_generation,state,reason_code) VALUES
 ('Asia/Shanghai','2026-08-11 00:00+08','2026-08-12 00:00+08',1,1,'clean',''),
 ('Asia/Shanghai','2026-08-12 00:00+08','2026-08-13 00:00+08',1,0,'quarantine','billing_usage_gap'),
 ('Asia/Shanghai','2026-08-13 00:00+08','2026-08-14 00:00+08',1,1,'clean','');
 INSERT INTO usage_dashboard_daily(bucket_date,total_requests) VALUES ('2026-08-11',2),('2026-08-13',1);
 INSERT INTO usage_billing_dedup(request_id,api_key_id,created_at,request_fingerprint) VALUES ('retry',42,'2026-08-12 09:00+08','r')`)
	audit, err := ReconcileUsageDay(ctx, db, day, UsageDayRequest{Mode: "audit"})
	require.NoError(t, err)
	require.Len(t, audit.Plan.Decisions, 1)
	reviewUsageDecision(t, &audit.Plan.Decisions[0], t.TempDir(), "no_usage", nil)
	preview, err := ReconcileUsageDay(ctx, db, day, UsageDayRequest{Mode: "preview", Plan: audit.Plan})
	require.NoError(t, err)
	published, err := ReconcileUsageDay(ctx, db, day, UsageDayRequest{Mode: "apply", Plan: audit.Plan, ExpectedFingerprint: preview.Fingerprint, Execute: true, Operator: "fixture"})
	require.NoError(t, err)
	verified, err := ReconcileUsageDay(ctx, db, day, UsageDayRequest{Mode: "verify"})
	require.NoError(t, err)
	require.Zero(t, verified.Current.Requests)
	require.NotNil(t, verified.VerifiedTotals)
	require.Equal(t, "2026-08-11", verified.VerifiedTotals.StartDate)
	require.Equal(t, "2026-08-13", verified.VerifiedTotals.EndDate)
	require.Equal(t, int64(3), verified.VerifiedTotals.TotalRequests)
	review29Exec(t, db, `DELETE FROM usage_dashboard_daily WHERE bucket_date='2026-08-12'`)
	_, err = ReconcileUsageDay(ctx, db, day, UsageDayRequest{Mode: "verify"})
	require.ErrorContains(t, err, "aggregate")
	review29Exec(t, db, `INSERT INTO usage_dashboard_daily(bucket_date) VALUES ('2026-08-12')`)
	_, err = ReconcileUsageDay(ctx, db, day, UsageDayRequest{Mode: "rollback", AuditID: published.AuditID, Execute: true, Operator: "fixture"})
	require.NoError(t, err)
	var reports int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM usage_dashboard_daily WHERE bucket_date='2026-08-12'`).Scan(&reports))
	require.Zero(t, reports)
}

func reviewUsageDecision(t *testing.T, d *UsageDayDecision, dir, resolution string, original json.RawMessage) {
	t.Helper()
	d.Resolution = resolution
	d.EvidencePath = filepath.Join(dir, d.RequestID+".json")
	evidence := map[string]any{"source_ref": "fixture/" + d.RequestID, "request_id": d.RequestID, "api_key_id": d.APIKeyID, "resolution": resolution}
	if resolution == "restore_log" {
		evidence["log"] = original
	}
	raw, err := json.Marshal(evidence)
	require.NoError(t, err)
	d.EvidenceSHA256 = fmt.Sprintf("%x", sha256.Sum256(raw))
	require.NoError(t, os.WriteFile(d.EvidencePath, raw, 0600))
}

func TestReconcileDayAcrossDST(t *testing.T) {
	for _, tc := range []struct{ zone, start, first, second, end string }{
		{"America/New_York", "2026-11-01T04:00:00Z", "2026-11-01T05:15:00Z", "2026-11-01T06:15:00Z", "2026-11-02T05:00:00Z"},
		{"America/Santiago", "2026-09-06T04:00:00Z", "2026-09-06T04:15:00Z", "2026-09-07T02:15:00Z", "2026-09-07T03:00:00Z"},
	} {
		t.Run(tc.zone, func(t *testing.T) {
			ctx := context.Background()
			db := review29MigratedDB(t)
			useGroupUsageRepositoryTestTimezone(t, tc.zone)
			start, err := time.Parse(time.RFC3339, tc.start)
			require.NoError(t, err)
			day := start.In(timezone.Location())
			review29Exec(t, db, fmt.Sprintf(`UPDATE usage_stats_repair_control SET raw_safe_from='%s',timezone_name='%s';
 UPDATE usage_group_rollup_state SET timezone_name='%s';
 INSERT INTO users(id,email,password_hash) VALUES(42,'test@example.invalid','fixture');
 INSERT INTO accounts(id,name,platform,type) VALUES(42,'test','openai','apikey');
 INSERT INTO api_keys(id,user_id,key,name) VALUES(42,42,'fixture','test');
 INSERT INTO usage_logs(user_id,api_key_id,account_id,request_id,model,created_at,input_tokens) VALUES
 (42,42,42,'first','m','%s',11),(42,42,42,'second','m','%s',22),(42,42,42,'next','m','%s',99);
 UPDATE usage_stats_repair_days SET state='quarantine',reason_code='billing_usage_gap' WHERE day_start='%s'`, tc.start, tc.zone, tc.zone, tc.first, tc.second, tc.end, tc.start))
			audit, err := ReconcileUsageDay(ctx, db, day, UsageDayRequest{Mode: "audit"})
			require.NoError(t, err)
			require.Equal(t, int64(33), audit.Current.Tokens)
			require.Equal(t, int64(2), audit.Differences.Hours)
			require.Equal(t, int64(2), audit.Differences.HourlyUsers)
			dir := t.TempDir()
			for i := range audit.Plan.Decisions {
				reviewUsageDecision(t, &audit.Plan.Decisions[i], dir, "confirm_log", nil)
			}
			preview, err := ReconcileUsageDay(ctx, db, day, UsageDayRequest{Mode: "preview", Plan: audit.Plan})
			require.NoError(t, err)
			published, err := ReconcileUsageDay(ctx, db, day, UsageDayRequest{Mode: "apply", Plan: audit.Plan, ExpectedFingerprint: preview.Fingerprint, Execute: true, Operator: "fixture"})
			require.NoError(t, err)
			var hours int
			require.NoError(t, db.QueryRow(`SELECT count(*) FROM usage_dashboard_hourly JOIN usage_dashboard_hourly_users USING(bucket_start) WHERE total_requests=1 AND active_users=1`).Scan(&hours))
			require.Equal(t, 2, hours)
			_, err = ReconcileUsageDay(ctx, db, day, UsageDayRequest{Mode: "verify"})
			require.NoError(t, err)
			_, err = ReconcileUsageDay(ctx, db, day, UsageDayRequest{Mode: "rollback", AuditID: published.AuditID, Execute: true, Operator: "fixture"})
			require.NoError(t, err)
		})
	}
}
