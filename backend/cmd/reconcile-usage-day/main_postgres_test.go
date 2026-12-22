//go:build unit

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// Exercise the command's JSON handoff end to end against the real migrations.
func TestReconciliationCLIWithPostgres(t *testing.T) {
	dsn := os.Getenv("REVIEW29_PG_DSN")
	if dsn == "" && os.Getenv("REVIEW29_PG_REQUIRED") != "1" {
		t.Skip("set REVIEW29_PG_DSN to a disposable PostgreSQL instance")
	}
	require.True(t, strings.Contains(dsn, "host=127.0.0.1"), "set REVIEW29_PG_DSN to a disposable loopback PostgreSQL instance")
	admin, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer admin.Close()
	dbName := fmt.Sprintf("reconcile_cli_%d", time.Now().UnixNano())
	_, err = admin.Exec("CREATE DATABASE " + dbName)
	require.NoError(t, err)
	defer func() { _, err := admin.Exec("DROP DATABASE " + dbName); require.NoError(t, err) }()
	db, err := sql.Open("postgres", dsn+" dbname="+dbName+" timezone=Asia/Shanghai")
	require.NoError(t, err)
	defer db.Close()
	ctx := context.Background()
	require.NoError(t, repository.ApplyMigrations(ctx, db))
	_, err = db.Exec(`INSERT INTO users(id,email,password_hash,balance) VALUES(91,'example@example.invalid','fixture',12.34);
        INSERT INTO groups(id,name) VALUES(91,'test');
        INSERT INTO accounts(id,name,platform,type) VALUES(91,'test','openai','apikey');
        INSERT INTO api_keys(id,user_id,key,name,group_id) VALUES(91,91,'fixture','test',91);
        UPDATE usage_stats_repair_control SET raw_safe_from='2025-12-15 00:00+08',timezone_name='Asia/Shanghai';
        UPDATE usage_group_rollup_state SET closed_before='2025-12-20',timezone_name='Asia/Shanghai';
        INSERT INTO usage_logs(user_id,api_key_id,account_id,group_id,model,request_id,input_tokens,total_cost,actual_cost,created_at)
            VALUES(91,91,91,91,'fixture','zero_charge',7,0.2,0,'2025-12-20 20:01+08');
        UPDATE usage_stats_repair_days SET state='quarantine',reason_code='billing_usage_gap' WHERE day_start='2025-12-20 00:00+08'`)
	require.NoError(t, err)
	runCommand := func(mode string, flags ...string) repository.UsageDayReport {
		t.Helper()
		args := append([]string{mode, "--date", "2025-12-20", "--timezone", "Asia/Shanghai"}, flags...)
		opt, err := parseArgs(args)
		require.NoError(t, err)
		var out bytes.Buffer
		require.NoError(t, run(ctx, db, opt, &out))
		require.NotContains(t, out.String(), "zero_charge")
		var report repository.UsageDayReport
		require.NoError(t, json.Unmarshal(out.Bytes(), &report))
		require.Nil(t, report.Plan)
		return report
	}
	dir := t.TempDir()
	template := filepath.Join(dir, "initial.json")
	audit := runCommand("audit", "--output", template)
	require.Equal(t, 1, audit.MissingDedup)
	plan, err := readPlan(template)
	require.NoError(t, err)
	require.Len(t, plan.Decisions, 1)
	decision := &plan.Decisions[0]
	require.Equal(t, "unresolved", decision.Resolution)
	evidence := []byte(`{"request_id":"zero_charge","api_key_id":91,"resolution":"confirm_log","source_ref":"verified/receipt/91"}`)
	decision.Resolution = "confirm_log"
	decision.EvidencePath = filepath.Join(dir, "receipt.json")
	decision.EvidenceSHA256 = fmt.Sprintf("%x", sha256.Sum256(evidence))
	require.NoError(t, os.WriteFile(decision.EvidencePath, evidence, 0600))
	reviewed := filepath.Join(dir, "reviewed.json")
	require.NoError(t, writeTemplate(reviewed, plan))
	preview := runCommand("preview", "--plan", reviewed)
	require.Regexp(t, "^[0-9a-f]{64}$", preview.Fingerprint)
	require.Equal(t, audit.Generation, preview.Generation)
	require.Equal(t, audit.Current, *preview.Projected)
	stale, err := parseArgs([]string{"apply", "--date", "2025-12-20", "--timezone", "Asia/Shanghai", "--plan", reviewed, "--execute", "--operator", "test", "--expected-fingerprint", strings.Repeat("0", 64)})
	require.NoError(t, err)
	require.Error(t, run(ctx, db, stale, &bytes.Buffer{}))
	var events int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM usage_stats_repair_audit").Scan(&events))
	require.Zero(t, events)
	applied := runCommand("apply", "--plan", reviewed, "--expected-fingerprint", preview.Fingerprint, "--operator", "test", "--execute")
	require.Positive(t, applied.AuditID)
	require.Greater(t, applied.ControlGeneration, preview.ControlGeneration)
	// The recovered day is clean, but one millisecond of untrusted history
	// elsewhere in a requested verification window must still fail the command.
	incomplete, err := parseArgs([]string{"verify", "--date", "2025-12-20", "--timezone", "Asia/Shanghai", "--start-time", "2025-12-14T23:59:59.999+08:00", "--end-time", "2025-12-20T15:05:08.276+08:00"})
	require.NoError(t, err)
	require.ErrorIs(t, run(ctx, db, incomplete, &bytes.Buffer{}), service.ErrUsageStatsIncomplete)
	verified := runCommand("verify", "--start-time", "2025-12-20T15:05:08.276+08:00", "--end-time", "2025-12-21T15:05:08.276+08:00")
	require.Equal(t, "clean", verified.State)
	require.Equal(t, verified.Generation, verified.AppliedGeneration)
	require.Equal(t, int64(7), verified.Current.Tokens)
	require.NotNil(t, verified.VerifiedTotals)
	require.Equal(t, "2025-12-20", verified.VerifiedTotals.EndDate)
	undone := runCommand("rollback", "--audit-id", strconv.FormatInt(applied.AuditID, 10), "--operator", "test", "--execute")
	require.Equal(t, "quarantine", undone.State)
	require.Equal(t, "billing_usage_gap", undone.Reason)
	require.Greater(t, undone.ControlGeneration, applied.ControlGeneration)
	var balanceUnchanged bool
	require.NoError(t, db.QueryRow("SELECT balance=12.34 FROM users WHERE id=91").Scan(&balanceUnchanged))
	require.True(t, balanceUnchanged)
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM usage_stats_repair_audit WHERE operator_name='test'").Scan(&events))
	require.Equal(t, 2, events)
}
