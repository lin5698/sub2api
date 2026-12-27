//go:build unit

package repository

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	_ "github.com/Wei-Shaw/sub2api/ent/runtime"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// Only the remote HTTP boundary is simulated. No client or network fallback.
type balanceFlowTransport struct {
	calls      atomic.Int32
	failShared atomic.Bool
}

func (*balanceFlowTransport) Do(*http.Request, string, int64, int) (*http.Response, error) {
	return nil, fmt.Errorf("unexpected balance transport")
}

func (u *balanceFlowTransport) DoWithTLS(req *http.Request, _ string, id int64, _ int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	u.calls.Add(1)
	status := http.StatusOK
	endpoint, credential, user := "https://pool.example/v1/usage", "synthetic-shared", ""
	var body string
	switch id {
	case 1, 2:
		body = `{"mode":"unrestricted","balance":128.60,"unit":"USD"}`
		if u.failShared.Load() {
			status, body = http.StatusGatewayTimeout, `{"error":"synthetic-private-error"}`
		}
	case 3:
		endpoint, credential, user = "https://new.example/api/user/self", "synthetic-management", "12"
		body = `{"success":true,"data":{"id":12,"quota":3140000}}`
	case 4:
		credential, body = "synthetic-cny", `{"mode":"unrestricted","balance":386.50,"unit":"CNY"}`
	case 5:
		credential, body = "synthetic-quota", `{"mode":"quota_limited","quota":{"limit":50,"remaining":22}}`
	case 6:
		credential, body = "synthetic-plan", `{"mode":"unrestricted","subscription":{"daily_limit_usd":100},"remaining":19}`
	default:
		return nil, fmt.Errorf("unexpected query for account %d", id)
	}
	if req.Method != http.MethodGet || req.URL.String() != endpoint || req.Header.Get("Authorization") != "Bearer "+credential || req.Header.Get("New-Api-User") != user {
		return nil, fmt.Errorf("wrong balance request for account %d", id)
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
}

// Run with REVIEW29_PG_DSN pointing to a disposable loopback PostgreSQL server.
func TestUpstreamBalanceFlowPostgres(t *testing.T) {
	db := review29MigratedDB(t)
	ctx := t.Context()
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	accounts := newAccountRepositoryWithSQL(client, db, nil)
	repo := NewUpstreamBalanceRepository(db)
	transport := &balanceFlowTransport{}
	cfg := &config.Config{}
	cfg.Totp.EncryptionKey = strings.Repeat("ab", 32)
	cipher, err := NewAESEncryptor(cfg)
	require.NoError(t, err)
	tester := service.NewAccountTestService(accounts, nil, nil, nil, nil, transport, cfg, nil)
	balances := service.NewUpstreamBalanceService(accounts, repo, tester, cipher)
	review29Exec(t, db, `INSERT INTO accounts (id,name,platform,type,credentials,schedulable,rate_multiplier)
        SELECT id, 'flow-'||id, platform, 'apikey', jsonb_build_object('api_key',token,'base_url',base), id <> 2, 1 + id*0.1
        FROM (VALUES
          (1,'openai','synthetic-shared','https://pool.example'),
          (2,'anthropic','synthetic-shared','https://POOL.example:443/v1/'),
          (3,'openai','synthetic-model','https://new.example/v1'),
          (4,'openai','synthetic-cny','https://pool.example'),
          (5,'openai','synthetic-quota','https://pool.example'),
          (6,'openai','synthetic-plan','https://pool.example')
        ) AS input(id,platform,token,base)`)
	// Check the entire account row, including rates, scheduling and provider flags.
	accountRows := func() string {
		t.Helper()
		var before string
		require.NoError(t, db.QueryRowContext(ctx, `SELECT jsonb_agg(a ORDER BY id)::text FROM accounts a`).Scan(&before))
		return before
	}
	list := func() (*service.UpstreamBalanceList, map[int64]service.UpstreamBalanceItem) {
		t.Helper()
		rows, err := accounts.ListAllWithFilters(ctx, "", "", "", "", 0, "")
		require.NoError(t, err)
		result, err := balances.List(ctx, rows)
		require.NoError(t, err)
		require.Len(t, result.Items, 6)
		items := make(map[int64]service.UpstreamBalanceItem)
		for _, item := range result.Items {
			items[item.AccountID] = item
		}
		raw, err := json.Marshal(result)
		require.NoError(t, err)
		require.NotContains(t, string(raw), "synthetic-", "neither credentials nor upstream errors belong in the response")
		return result, items
	}
	initial, items := list()
	require.Nil(t, initial.WalletTotal)
	for _, item := range items {
		require.Equal(t, "off", item.State)
		require.Zero(t, item.IntervalMinutes)
	}
	ids := []int64{1, 2, 3, 4, 5, 6}
	draft := service.UpstreamBalanceSettings{
		Template: "newapi", AccessToken: "synthetic-management", UserID: 12,
		ExpectedSource: "new.example", TargetRevision: items[3].TargetRevision, Threshold: 10,
	}
	require.NotEmpty(t, draft.TargetRevision)
	assertNoBalanceWrites := func() {
		t.Helper()
		var persisted int
		require.NoError(t, db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM account_upstream_balances)+(SELECT count(*) FROM upstream_balance_snapshots)`).Scan(&persisted))
		require.Zero(t, persisted, "a draft must not write settings or a snapshot")
	}
	// The operator saw the right host, but the tenant path changed while the dialog was open.
	review29Exec(t, db, `UPDATE accounts SET credentials = jsonb_set(credentials, '{base_url}', '"https://new.example/other/v1"') WHERE id = 3`)
	_, changed := list()
	require.Equal(t, draft.ExpectedSource, changed[3].Source)
	require.NotEqual(t, draft.TargetRevision, changed[3].TargetRevision)
	_, err = balances.Test(ctx, 3, draft)
	require.ErrorIs(t, err, service.ErrUpstreamBalanceChanged)
	require.ErrorIs(t, balances.Save(ctx, 3, draft), service.ErrUpstreamBalanceChanged)
	require.Zero(t, transport.calls.Load())
	assertNoBalanceWrites()
	t.Log("same-host path change rejected for test and save without HTTP or persistence")
	review29Exec(t, db, `UPDATE accounts SET credentials = jsonb_set(credentials, '{base_url}', '"https://new.example/v1"') WHERE id = 3`)
	original := accountRows()
	_, items = list()
	draft.TargetRevision = items[3].TargetRevision
	reading, err := balances.Test(ctx, 3, draft)
	require.NoError(t, err)
	require.InDelta(t, 6.28, *reading.Amount, 1e-8)
	assertNoBalanceWrites()
	for _, id := range ids {
		settings := service.UpstreamBalanceSettings{Template: "sub2api", Threshold: 10}
		if id == 2 {
			settings.Threshold = 140
		}
		if id == 3 {
			settings = draft
		}
		require.NoError(t, balances.Save(ctx, id, settings))
	}
	configs, err := repo.Configs(ctx, ids)
	require.NoError(t, err)
	require.NotEmpty(t, configs[3].EncryptedToken)
	require.NotContains(t, configs[3].EncryptedToken, draft.AccessToken)
	due, err := repo.ClaimDue(ctx, time.Now().Add(24*time.Hour), 12)
	require.NoError(t, err)
	require.Empty(t, due)
	initial, items = list()
	require.Nil(t, initial.WalletTotal)
	require.Equal(t, "pending", items[1].State)
	require.True(t, items[3].HasAccessToken)
	require.Equal(t, int32(1), transport.calls.Load(), "list and save only use local state")

	batch, err := balances.Refresh(ctx, ids)
	require.NoError(t, err)
	require.Equal(t, &service.UpstreamBalanceBatch{Queried: 5, Updated: 5, Skipped: 1}, batch)
	require.Equal(t, int32(6), transport.calls.Load())
	ready, items := list()
	require.Equal(t, 3, ready.WalletCount)
	require.InDelta(t, 521.38, *ready.WalletTotal, 1e-8)
	require.Equal(t, 2, items[1].Shared)
	require.Equal(t, items[1].SourceID, items[2].SourceID)
	require.Equal(t, "ok", items[1].State)
	require.Equal(t, "low", items[2].State, "the same wallet has per-account thresholds")
	require.Equal(t, "low", items[3].State)
	require.Equal(t, "key", items[5].Reading.Kind)
	require.Equal(t, "subscription", items[6].Reading.Kind)
	t.Logf("6 accounts, %d distinct queries, %d wallets, combined quota %.2f", batch.Queried, ready.WalletCount, *ready.WalletTotal)
	// A platform filter can omit the original representative of a shared wallet.
	filteredRows, err := accounts.ListAllWithFilters(ctx, "anthropic", "", "", "", 0, "")
	require.NoError(t, err)
	filtered, err := balances.List(ctx, filteredRows)
	require.NoError(t, err)
	require.Len(t, filtered.Items, 1)
	require.Equal(t, int64(2), filtered.Items[0].SourceID)
	require.Equal(t, 1, filtered.Items[0].Shared)
	require.Equal(t, 1, filtered.WalletCount)
	require.InDelta(t, 128.60, *filtered.WalletTotal, 1e-8)
	require.Equal(t, int32(6), transport.calls.Load())
	last := items[1].SuccessAt
	require.NotNil(t, last)
	transport.failShared.Store(true)
	batch, err = balances.Refresh(ctx, []int64{2})
	require.NoError(t, err)
	require.Equal(t, 1, batch.Failed)
	partial, items := list()
	require.InDelta(t, 392.78, *partial.WalletTotal, 1e-8)
	require.Equal(t, 1, partial.ExcludedCount)
	for _, id := range []int64{1, 2} {
		require.Equal(t, "failed", items[id].State)
		require.Equal(t, "timeout", items[id].ErrorCode)
		require.Equal(t, last, items[id].SuccessAt)
		require.InDelta(t, 128.60, *items[id].Reading.Amount, 1e-8)
	}
	t.Logf("one shared timeout, previous 128.60 retained on both accounts and excluded once, total %.2f", *partial.WalletTotal)
	require.NoError(t, balances.Save(ctx, 3, service.UpstreamBalanceSettings{Version: items[3].Version}))
	batch, err = balances.Refresh(ctx, []int64{3})
	require.NoError(t, err)
	require.Equal(t, 1, batch.Skipped)
	require.Equal(t, int32(7), transport.calls.Load())
	disabled, items := list()
	require.InDelta(t, 386.50, *disabled.WalletTotal, 1e-8)
	require.Equal(t, "off", items[3].State)
	require.False(t, items[3].HasAccessToken)
	require.Nil(t, items[3].Reading)
	require.Equal(t, original, accountRows(), "checking balances must never alter account rows")
	t.Log("New API disabled, no extra HTTP call, account rows unchanged")
}
