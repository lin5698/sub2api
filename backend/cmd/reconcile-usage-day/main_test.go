package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReconciliationRequiresExplicitWriteApproval(t *testing.T) {
	for _, tc := range []struct{ mode, extra string }{
		{"apply", "--plan decision.json --expected-fingerprint " + strings.Repeat("a", 64)},
		{"rollback", "--audit-id 4"},
	} {
		base := tc.mode + " --date 2026-12-20 --timezone Asia/Shanghai " + tc.extra
		for _, tail := range []string{"", " --operator admin", " --execute", " --execute=false --operator admin"} {
			_, err := parseArgs(strings.Fields(base + tail))
			require.Error(t, err, base+tail)
		}
		got, err := parseArgs(strings.Fields(base + " --execute --operator admin"))
		require.NoError(t, err)
		require.Equal(t, "2026-12-20T00:00:00+08:00", got.day.Format("2006-01-02T15:04:05Z07:00"))
		require.Equal(t, tc.mode, got.Mode)
		require.True(t, got.Execute)
		require.Equal(t, "admin", got.Operator)
	}
}

func TestReconciliationCommandBoundaries(t *testing.T) {
	const date = " --date 2026-12-20 --timezone Asia/Shanghai "
	for _, args := range []string{
		"audit" + date, "preview" + date, "apply" + date + "--plan decision.json --execute --operator admin",
		"apply" + date + "--plan decision.json --execute --operator admin --expected-fingerprint invalid",
		"apply" + date + "--execute --operator admin --expected-fingerprint " + strings.Repeat("0", 64),
		"rollback" + date + "--execute --operator admin --audit-id 0",
		"rollback" + date + "--execute --operator admin --audit-id -1",
		"audit" + date + "--output out.json --execute", "preview" + date + "--plan plan.json --execute", "verify" + date + "--execute", "verify" + date + "trailing",
		"", "restore" + date, "verify --date 2026-12-20", "verify --timezone UTC", "verify --date 2026-12-20 --timezone Local", "verify --date 2026-12-20 --timezone bad/Zone", "verify --date 2026-02-29 --timezone UTC",
	} {
		_, err := parseArgs(strings.Fields(args))
		require.Error(t, err, args)
	}
	for _, args := range []string{"audit" + date + "--output out.json", "preview" + date + "--plan my.json", "verify" + date} {
		opt, err := parseArgs(strings.Fields(args))
		require.NoError(t, err, args)
		require.False(t, opt.Execute)
	}
}

func TestDecisionPlanRemainsPrivateAndCannotOverwrite(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "reviewed.json")
	out := filepath.Join(dir, "template.json")
	require.NoError(t, os.WriteFile(in, []byte("{\"date\":\"2026-12-20\",\"timezone\":\"Asia/Shanghai\",\"generation\":3,\"decisions\":[]}"), 0600))
	plan, err := readPlan(in)
	require.NoError(t, err)
	require.Equal(t, "2026-12-20", plan.Date)
	require.NoError(t, writeTemplate(out, plan))
	fi, err := os.Stat(out)
	require.NoError(t, err)
	require.Zero(t, fi.Mode().Perm()&0077)
	plan.Date = "2026-12-21"
	require.ErrorIs(t, writeTemplate(out, plan), os.ErrExist)
	saved, err := readPlan(out)
	require.NoError(t, err)
	require.Equal(t, "2026-12-20", saved.Date)
}

func TestRejectsAmbiguousDecisionInput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plan.json")
	for _, bad := range []string{"null", "{} {}", "{} trailing", "{\"genration\":3}", "{\"decisions\":[{\"resolve\":\"no_usage\"}]}", ""} {
		require.NoError(t, os.WriteFile(path, []byte(bad), 0600))
		_, err := readPlan(path)
		require.Error(t, err, bad)
	}
}

func TestVerifyRequiresIncreasingExactDashboardWindow(t *testing.T) {
	const check = "verify --date 2026-12-20 --timezone Asia/Shanghai "
	const start = "--start-time 2026-12-20T15:05:08.276+08:00 "
	const end = "--end-time 2026-12-21T15:05:08.276+08:00"
	opt, err := parseArgs(strings.Fields(check + start + end))
	require.NoError(t, err)
	require.False(t, opt.Execute)
	require.Equal(t, "2026-12-20T15:05:08.276+08:00", opt.WindowStart.Format("2006-01-02T15:04:05.000Z07:00"))
	require.Equal(t, "2026-12-21T15:05:08.276+08:00", opt.WindowEnd.Format("2006-01-02T15:04:05.000Z07:00"))
	for _, window := range []string{start, end, start + "--end-time 2026-12-20T15:05:08.276+08:00", start + "--end-time yesterday", start + "--end-time 2026-12-29T00:00:00Z", "--start-time 2026-12-21T00:00:00+08:00 " + end} {
		_, err := parseArgs(strings.Fields(check + window))
		require.Error(t, err, window)
	}
}

func TestVerifyMidnightTransition(t *testing.T) {
	const verify = "verify --date 2026-09-06 --timezone America/Santiago "
	opts, err := parseArgs(strings.Fields(verify + "--start-time 2026-09-07T02:30:00Z --end-time 2026-09-07T03:00:00Z"))
	require.NoError(t, err)
	require.Equal(t, "2026-09-06T01:00:00-03:00", opts.day.Format("2006-01-02T15:04:05Z07:00"))
	_, err = parseArgs(strings.Fields(verify + "--start-time 2026-09-07T03:00:00Z --end-time 2026-09-07T03:30:00Z"))
	require.ErrorContains(t, err, "must overlap")
}
