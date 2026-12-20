//go:build integration

package repository

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// Exercise the production query against the migrated schema, in a rolled-back transaction.
func TestUpstreamAuditLocalSamples(t *testing.T) {
	ctx := context.Background()
	client := testEntTx(t).Client()
	user := mustCreateUser(t, client, &service.User{})
	prefix := fmt.Sprintf("audit-%d-", user.ID)
	group := mustCreateGroup(t, client, &service.Group{Name: "team-" + prefix, RateMultiplier: 1})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID, GroupID: &group.ID})
	var first int64
	for i := 0; i < 13; i++ {
		a := mustCreateAccount(t, client, &service.Account{Name: fmt.Sprintf("%s%02d", prefix, i), Type: service.AccountTypeAPIKey})
		if i == 0 {
			first = a.ID
			mustBindAccountToGroup(t, client, first, group.ID, 1)
		}
	}
	mustCreateAccount(t, client, &service.Account{Name: prefix + "oauth", Type: service.AccountTypeOAuth})
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := client.ExecContext(ctx, query, args...)
		require.NoError(t, err)
	}
	// 51 eligible rows plus newer media, unbilled, non-wallet and zero-cost rows.
	// The duplicate at position 1 falls outside the 50-row sample but still disqualifies 51.
	exec(`INSERT INTO usage_logs(user_id,api_key_id,account_id,request_id,upstream_request_id,model,upstream_model,served_group_id,
   total_cost,account_stats_cost,actual_cost,account_rate_multiplier,billing_mode,billing_type,
   image_output_tokens,video_count,inbound_endpoint,pricing_snapshot,request_type,created_at)
 SELECT $1,$2,$3,'local-'||i, CASE WHEN i IN (1,51) THEN 'dupe' WHEN i=50 THEN NULL ELSE 'up-'||i END,
   'local','remote-'||i,$4,2, CASE WHEN i=48 THEN 1000000.0000000001 END,CASE WHEN i=53 THEN 0 ELSE 0.0000000001 END,
   CASE WHEN i=49 THEN NULL WHEN i=48 THEN 0 ELSE 0.8 END,CASE WHEN i=54 THEN 'image' ELSE 'token' END,
   CASE WHEN i=55 THEN 1 ELSE 0 END,CASE WHEN i=56 THEN 1 ELSE 0 END,CASE WHEN i=57 THEN 1 ELSE 0 END,
   CASE WHEN i=58 THEN '/v1/audio/speech' END,CASE WHEN i=59 THEN '{"media":{}}'::jsonb END,CASE WHEN i=60 THEN 5 ELSE 1 END,
   now()- (61-i)*interval '1 second' FROM generate_series(1,60) AS i`, user.ID, key.ID, first, group.ID)
	exec(`INSERT INTO usage_billing_dedup(request_id,api_key_id,request_fingerprint)
   SELECT request_id,api_key_id,'test' FROM usage_logs WHERE api_key_id=$1 AND request_id NOT IN ('local-49','local-52')`, key.ID)
	exec(`INSERT INTO usage_billing_dedup_archive(request_id,api_key_id,request_fingerprint,created_at)
   VALUES ('local-49',$1,'test',now())`, key.ID)
	audit := service.NewUsageService(nil, nil, client, nil)
	now := time.Now()
	for page, want := range []int{12, 1, 0} {
		rows, total, err := audit.UpstreamAudit(ctx, prefix, page+1, now)
		require.NoError(t, err)
		require.EqualValues(t, 13, total)
		require.Len(t, rows, want)
		if page == 1 {
			require.Equal(t, prefix+"12", rows[0].Name)
		}
	}
	rows, total, err := audit.UpstreamAudit(ctx, group.Name, 1, now)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Len(t, rows, 1)
	require.Equal(t, first, rows[0].ID)
	require.Equal(t, []string{group.Name}, rows[0].Groups)
	samples := rows[0].Samples
	require.Len(t, samples, 50)
	for i, sample := range samples {
		require.Equal(t, fmt.Sprintf("remote-%d", 51-i), sample.Model)
		require.Equal(t, group.Name, sample.Group)
	}
	require.Equal(t, "duplicate", samples[0].IDStatus)
	require.Equal(t, "missing", samples[1].IDStatus)
	require.Nil(t, samples[1].RequestID)
	require.Equal(t, "unique", samples[2].IDStatus)
	require.Nil(t, samples[2].Rate)
	require.NotNil(t, samples[3].Rate)
	require.Equal(t, "0.0000", *samples[3].Rate)
	require.Equal(t, "1000000.0000000001", samples[3].Base)
	require.Equal(t, "0.0000000001", samples[3].Charged)
	require.Equal(t, "2.0000000000", samples[4].Base)
	t.Log("13 accounts: pages 12/1/0; 50 samples from 60 records; hot/archive, duplicates, missing, NULL vs zero and exact decimals checked")
}

func TestUpstreamAuditOverviewPopulation(t *testing.T) {
	ctx := context.Background()
	client := testEntTx(t).Client()
	user := mustCreateUser(t, client, &service.User{})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID})
	otherKey := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID})
	from := time.Date(2097, 5, 1, 0, 0, 0, 0, time.UTC)
	until := from.Add(time.Hour)
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := client.ExecContext(ctx, query, args...)
		require.NoError(t, err)
	}
	// The oldest of 51 requests sits exactly at the lower bound. Account 13
	// only has an archived billing key. Account 14 has since been deleted.
	var first int64
	for i := 1; i <= 14; i++ {
		a := mustCreateAccount(t, client, &service.Account{Name: fmt.Sprintf("overview-%d-%02d", user.ID, i), Type: service.AccountTypeAPIKey})
		if i == 1 {
			first = a.ID
		}
		exec(`INSERT INTO usage_logs(user_id,api_key_id,account_id,request_id,model,total_cost,actual_cost,
			account_rate_multiplier,billing_mode,billing_type,created_at)
			SELECT $1,$2,$3,'row-'||$4::int||'-'||n,'m',1,CASE WHEN $4=1 AND n=0 THEN 7 ELSE 1 END,
				1,'token',0,$5::timestamptz+n*interval '1 second'
			FROM generate_series(0,CASE WHEN $4=1 THEN 50 ELSE 0 END) n`, user.ID, key.ID, a.ID, i, from)
		if i == 14 {
			exec("UPDATE accounts SET deleted_at=$1 WHERE id=$2", until, a.ID)
		}
	}
	oauth := mustCreateAccount(t, client, &service.Account{Name: "overview-oauth", Type: service.AccountTypeOAuth})
	exec(`INSERT INTO usage_logs(user_id,api_key_id,account_id,request_id,model,total_cost,actual_cost,
		account_rate_multiplier,billing_mode,billing_type,image_output_tokens,inbound_endpoint,created_at)
		SELECT $1,$2,CASE WHEN kind='oauth' THEN $3::bigint ELSE $4::bigint END,kind,'m',100,
			CASE WHEN kind='zero' THEN 0 ELSE 100 END,1,CASE WHEN kind='image' THEN 'image' ELSE 'token' END,
			CASE WHEN kind='subscription' THEN 1 ELSE 0 END,CASE WHEN kind='media' THEN 1 ELSE 0 END,
			CASE WHEN kind='audio' THEN '/v1/audio/speech' END,
			CASE kind WHEN 'before' THEN $5::timestamptz-interval '1 microsecond' WHEN 'end' THEN $6::timestamptz ELSE $5 END
		FROM unnest(ARRAY['oauth','zero','image','subscription','media','audio','before','end','unlinked']) kind`,
		user.ID, key.ID, oauth.ID, first, from, until)
	exec(`INSERT INTO usage_billing_dedup(request_id,api_key_id,request_fingerprint,created_at)
		SELECT request_id,api_key_id,'test',created_at FROM usage_logs
		WHERE api_key_id=$1 AND request_id NOT IN ('row-13-0','unlinked')`, key.ID)
	// The same request ID on another API key is both an unmatched key and an
	// unlinked usage row. Neither side should double-count hot/archive overlap.
	exec(`INSERT INTO usage_billing_dedup(request_id,api_key_id,request_fingerprint,created_at)
		VALUES ('unlinked',$1,'test',$2)`, otherKey.ID, from)
	exec(`INSERT INTO usage_billing_dedup_archive(request_id,api_key_id,request_fingerprint,created_at)
		VALUES ('row-13-0',$1,'test',$3),('row-1-0',$1,'test',$3),('unlinked',$2,'test',$3)`, key.ID, otherKey.ID, from)

	audit := service.NewUsageService(nil, nil, client, nil)
	got, err := audit.UpstreamAuditOverview(ctx, &from, until)
	require.NoError(t, err)
	require.Equal(t, &from, got.From)
	require.Equal(t, until, got.Until)
	require.EqualValues(t, 14, got.AccountCount)
	require.EqualValues(t, 64, got.Requests)
	require.EqualValues(t, 64, got.CostRequests)
	require.Equal(t, "70", got.ChargedCredits)
	require.Equal(t, "64", *got.EstimatedCostUSD)
	require.EqualValues(t, 1, got.UnlinkedRequests)
	require.EqualValues(t, 1, got.UnmatchedBillingKeys)
}

func TestUpstreamAuditOverviewPricing(t *testing.T) {
	ctx := context.Background()
	client := testEntTx(t).Client()
	user := mustCreateUser(t, client, &service.User{})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID})
	from := time.Date(2097, 6, 1, 0, 0, 0, 0, time.UTC)
	until := from.Add(time.Hour)
	audit := service.NewUsageService(nil, nil, client, nil)
	buy, sell, conversion := "2.0000000001", "3", "2.5"
	account := func(name string, prices map[string]*string) int64 {
		t.Helper()
		a := mustCreateAccount(t, client, &service.Account{Name: name, Type: service.AccountTypeAPIKey})
		require.NoError(t, audit.SaveUpstreamAuditPrices(ctx, a.ID, prices))
		return a.ID
	}
	paidName := fmt.Sprintf("overview-paid-%d", user.ID)
	paid := account(paidName, map[string]*string{"purchase_price": &buy, "sale_price": &sell, "usd_to_credits": &conversion})
	free := account("overview-free", map[string]*string{"purchase_price": &buy})
	noBuy := account("overview-no-buy", map[string]*string{"usd_to_credits": &conversion})
	noConversion := account("overview-no-conversion", map[string]*string{"purchase_price": &buy})
	_, err := client.ExecContext(ctx, `WITH inserted AS (
		INSERT INTO usage_logs(user_id,api_key_id,account_id,request_id,model,total_cost,account_stats_cost,
			actual_cost,account_rate_multiplier,billing_mode,billing_type,created_at)
		VALUES
			($1,$2,$3,'paid','m',9,4.0000000001,5.0000000001,0.5,'token',0,$7),
			($1,$2,$4,'free','m',9,0,2,0,'token',0,$7),
			($1,$2,$3,'no-rate','m',9,NULL,4,NULL,'token',0,$7),
			($1,$2,$3,'no-base','m',9,0,6,1,'token',0,$7),
			($1,$2,$5,'no-buy','m',1,NULL,8,2,'token',0,$7),
			($1,$2,$6,'no-conversion','m',3,NULL,10,2,'token',0,$7)
		RETURNING request_id,api_key_id,created_at
	) INSERT INTO usage_billing_dedup(request_id,api_key_id,request_fingerprint,created_at)
		SELECT request_id,api_key_id,'test',created_at FROM inserted`, user.ID, key.ID, paid, free, noBuy, noConversion, from)
	require.NoError(t, err)
	rows, _, err := audit.UpstreamAudit(ctx, paidName, 1, until)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, &conversion, rows[0].USDToCredits)
	require.Equal(t, &buy, rows[0].PurchasePrice)

	got, err := audit.UpstreamAuditOverview(ctx, &from, until)
	require.NoError(t, err)
	require.EqualValues(t, 6, got.Requests)
	require.Equal(t, "35.0000000001", got.ChargedCredits)
	require.EqualValues(t, 4, got.CostRequests)
	require.Equal(t, "10.00000000005", *got.EstimatedCostUSD)
	require.EqualValues(t, 1, got.MissingRateRequests)
	require.EqualValues(t, 1, got.MissingBaseRequests)
	require.EqualValues(t, 1, got.MissingPurchaseRequests)
	require.EqualValues(t, 1, got.MissingConversionRequests)
	// Only paid and free contribute to either side of the CNY margin.
	require.True(t, got.HasSalePrice)
	require.EqualValues(t, 2, got.PricedRequests)
	require.Equal(t, "0.00210000000003", *got.EstimatedRevenueCNY)
	require.Equal(t, "0.00100000000007500000000125", *got.EstimatedCostCNY)
	require.Equal(t, "0.00109999999995499999999875", *got.EstimatedProfitCNY)
	require.Equal(t, "52.3809523781", *got.EstimatedMarginPct)

	require.NoError(t, audit.SaveUpstreamAuditPrices(ctx, free, map[string]*string{"purchase_price": nil}))
	got, err = audit.UpstreamAuditOverview(ctx, &from, until)
	require.NoError(t, err)
	require.EqualValues(t, 1, got.PricedRequests)
	require.EqualValues(t, 2, got.MissingPurchaseRequests)
	require.Equal(t, "0.00150000000003", *got.EstimatedRevenueCNY)

	zero := "0"
	require.NoError(t, audit.SaveUpstreamAuditPrices(ctx, paid, map[string]*string{"sale_price": &zero}))
	got, err = audit.UpstreamAuditOverview(ctx, &from, until)
	require.NoError(t, err)
	require.True(t, got.HasSalePrice)
	require.EqualValues(t, 1, got.PricedRequests)
	require.Equal(t, "0", *got.EstimatedRevenueCNY)
	require.Equal(t, "-0.00100000000007500000000125", *got.EstimatedProfitCNY)
	require.Nil(t, got.EstimatedMarginPct)

	require.NoError(t, audit.SaveUpstreamAuditPrices(ctx, paid, map[string]*string{"sale_price": nil}))
	got, err = audit.UpstreamAuditOverview(ctx, &from, until)
	require.NoError(t, err)
	require.False(t, got.HasSalePrice)
	require.Zero(t, got.PricedRequests)
	require.Nil(t, got.EstimatedRevenueCNY)
	require.Nil(t, got.EstimatedCostCNY)
	require.Nil(t, got.EstimatedProfitCNY)
	require.Nil(t, got.EstimatedMarginPct)
	require.Equal(t, "10.00000000005", *got.EstimatedCostUSD)
	require.NoError(t, audit.SaveUpstreamAuditPrices(ctx, paid, map[string]*string{"usd_to_credits": nil}))
	rows, _, err = audit.UpstreamAudit(ctx, paidName, 1, until)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Nil(t, rows[0].USDToCredits)
	require.Nil(t, rows[0].SalePrice)
	require.Equal(t, &buy, rows[0].PurchasePrice)
}

func TestUpstreamAuditOverviewHistory(t *testing.T) {
	ctx := context.Background()
	client := testEntTx(t).Client()
	audit := service.NewUsageService(nil, nil, client, nil)
	from := time.Date(1970, 1, 2, 0, 0, 0, 0, time.UTC)
	until := from.AddDate(0, 0, 1)
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := client.ExecContext(ctx, query, args...)
		require.NoError(t, err)
	}
	overview := func(start *time.Time, end time.Time) *service.UpstreamAuditOverview {
		t.Helper()
		got, err := audit.UpstreamAuditOverview(ctx, start, end)
		require.NoError(t, err)
		return got
	}
	exec(`DELETE FROM usage_stats_repair_days WHERE day_start <= $1`, until)
	exec(`UPDATE usage_stats_repair_control SET timezone_name='UTC', raw_safe_from=$1 WHERE id=1`, from)
	empty := overview(&from, until)
	require.True(t, empty.HistoryVerified)
	require.Zero(t, empty.AccountCount)
	require.Zero(t, empty.Requests)
	require.Equal(t, "0", empty.ChargedCredits)
	require.Nil(t, empty.EstimatedCostUSD)
	require.Nil(t, empty.EstimatedRevenueCNY)
	require.Nil(t, empty.EstimatedCostCNY)
	require.Nil(t, empty.EstimatedProfitCNY)
	require.Nil(t, empty.EstimatedMarginPct)
	before := from.Add(-time.Microsecond)
	require.False(t, overview(&before, until).HistoryVerified)
	require.False(t, overview(nil, until).HistoryVerified)
	exec(`UPDATE usage_stats_repair_control SET raw_safe_from='1970-01-01 00:00:00+00' WHERE id=1`)
	all := overview(nil, until)
	require.Nil(t, all.From)
	require.True(t, all.HistoryVerified)

	// The adjacent quarantined days touch the range without overlapping it.
	exec(`INSERT INTO usage_stats_repair_days(timezone_name,day_start,day_end,generation,state) VALUES
		('UTC',$1::timestamptz-interval '1 day',$1,1,'quarantine'),
		('UTC',$1,$2,1,'dirty'),
		('UTC',$2,$2::timestamptz+interval '1 day',1,'quarantine')`, from, until)
	require.True(t, overview(&from, until).HistoryVerified)
	require.False(t, overview(&before, until).HistoryVerified)
	require.False(t, overview(&from, until.Add(time.Microsecond)).HistoryVerified)
	require.False(t, overview(nil, until).HistoryVerified)
	exec(`UPDATE usage_stats_repair_control SET timezone_name='Asia/Shanghai' WHERE id=1`)
	require.False(t, overview(&from, until).HistoryVerified)
}

func TestUpstreamAuditOverviewMidnightCurrency(t *testing.T) {
	ctx := context.Background()
	client := testEntTx(t).Client()
	audit := service.NewUsageService(nil, nil, client, nil)
	user := mustCreateUser(t, client, &service.User{})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID})
	name := fmt.Sprintf("overview-midnight-%d", user.ID)
	account := mustCreateAccount(t, client, &service.Account{Name: name, Type: service.AccountTypeAPIKey})
	midnight := time.Date(2097, 7, 1, 0, 0, 0, 0, time.UTC)
	before := midnight.Add(-time.Microsecond)
	after := midnight.Add(time.Microsecond)
	_, err := client.ExecContext(ctx, `INSERT INTO usage_logs(user_id,api_key_id,account_id,request_id,model,
		total_cost,actual_cost,account_rate_multiplier,billing_mode,billing_type,pricing_snapshot,created_at) VALUES
		($1,$2,$3,'before-midnight','m',3,5,2,'token',0,'{"currency":"USD"}',$4),
		($1,$2,$3,'at-midnight','m',99,7,2,'token',0,'{"currency":"CNY"}',$5)`,
		user.ID, key.ID, account.ID, before, midnight)
	require.NoError(t, err)
	_, err = client.ExecContext(ctx, `INSERT INTO usage_billing_dedup(request_id,api_key_id,request_fingerprint,created_at)
		VALUES ('before-midnight',$1,'test',$2)`, key.ID, midnight)
	require.NoError(t, err)
	_, err = client.ExecContext(ctx, `INSERT INTO usage_billing_dedup_archive(request_id,api_key_id,request_fingerprint,created_at)
		VALUES ('at-midnight',$1,'test',$2)`, key.ID, before)
	require.NoError(t, err)

	usd, err := audit.UpstreamAuditOverview(ctx, &before, midnight)
	require.NoError(t, err)
	require.EqualValues(t, 1, usd.Requests)
	require.Equal(t, "5", usd.ChargedCredits)
	require.Equal(t, "6", *usd.EstimatedCostUSD)
	require.Zero(t, usd.UnlinkedRequests)
	require.Zero(t, usd.UnmatchedBillingKeys)
	cny, err := audit.UpstreamAuditOverview(ctx, &midnight, after)
	require.NoError(t, err)
	require.EqualValues(t, 1, cny.Requests)
	require.Equal(t, "7", cny.ChargedCredits)
	require.Zero(t, cny.CostRequests)
	require.EqualValues(t, 1, cny.MissingBaseRequests)
	require.Nil(t, cny.EstimatedCostUSD)
	require.Zero(t, cny.UnlinkedRequests)
	require.Zero(t, cny.UnmatchedBillingKeys)
	rows, _, err := audit.UpstreamAudit(ctx, name, 1, after)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Len(t, rows[0].Samples, 2)
	// Keep the existing string-valued sample contract. A zero USD basis
	// indicates that no comparable USD amount was recorded.
	require.Equal(t, "0", rows[0].Samples[0].Base)
	require.Equal(t, "7.0000000000", rows[0].Samples[0].Charged)
}
