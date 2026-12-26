//go:build unit

package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/paymentauditlog"
	_ "github.com/Wei-Shaw/sub2api/ent/runtime"
	_ "github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

// Only PostgreSQL runs the terms-change trigger and the historical quote checks.
func TestAffiliateSourcePostgres(t *testing.T) {
	dsn := os.Getenv("GUARD_LEDGER_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("set GUARD_LEDGER_TEST_PG_DSN to a local disposable PostgreSQL database")
	}
	require.True(t, strings.HasPrefix(dsn, "host=/") || strings.HasPrefix(dsn, "host=127.0.0.1 "))
	admin, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer admin.Close()
	schema := fmt.Sprintf("affiliate_sources_%d", time.Now().UnixNano())
	_, err = admin.Exec("CREATE SCHEMA " + schema)
	require.NoError(t, err)
	defer func() { _, err := admin.Exec("DROP SCHEMA " + schema + " CASCADE"); require.NoError(t, err) }()
	db, err := sql.Open("postgres", dsn+" search_path="+schema)
	require.NoError(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	exec := func(t *testing.T, statement string) {
		t.Helper()
		_, err := db.ExecContext(ctx, statement)
		require.NoError(t, err)
	}
	exec(t, `CREATE TABLE settings(id bigserial PRIMARY KEY, key text UNIQUE, value text, updated_at timestamptz DEFAULT now());
	      CREATE TABLE user_affiliates(user_id bigint PRIMARY KEY, inviter_id bigint, aff_quota numeric DEFAULT 0,
	                                   aff_rebate_rate_percent numeric, updated_at timestamptz DEFAULT now())`)
	for _, migration := range []string{"093_payment_audit_logs", "274_affiliate_source_terms", "276_affiliate_source_setting_changes"} {
		data, err := os.ReadFile("../../migrations/" + migration + ".sql")
		require.NoError(t, err)
		exec(t, string(data))
	}
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	for _, tc := range []struct{ name, mutation, wantReason string }{
		{"quota movement", "UPDATE user_affiliates SET aff_quota=1, updated_at=clock_timestamp() WHERE user_id=9001", ""},
		{"new exclusive rate", "UPDATE user_affiliates SET aff_rebate_rate_percent=60 WHERE user_id=9001", "historical_terms_changed"},
		{"exclusive rate reduced to zero", "UPDATE user_affiliates SET aff_rebate_rate_percent=0 WHERE user_id=9001", "historical_terms_changed"},
		{"inviter no longer bound", "UPDATE user_affiliates SET inviter_id=NULL WHERE user_id=2", "historical_terms_changed"},
		{"bulk save unchanged", "INSERT INTO settings(key,value) VALUES ('affiliate_rebate_rate','15') ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=clock_timestamp()", ""},
		{"new global rate", "UPDATE settings SET value='60',updated_at=clock_timestamp() WHERE key='affiliate_rebate_rate'", "historical_settings_changed"},
		{"global rate removed", "DELETE FROM settings WHERE key='affiliate_rebate_rate'", "historical_settings_changed"},
		{"new freeze period", "INSERT INTO settings(key,value) VALUES ('affiliate_rebate_freeze_hours','12')", "historical_settings_changed"},
		{"admin credit toggle unrelated to redeem", "INSERT INTO settings(key,value) VALUES ('affiliate_admin_recharge_enabled','true')", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exec(t, `TRUNCATE user_affiliates,settings,payment_audit_logs,affiliate_source_setting_changes;
			      INSERT INTO settings(key,value) VALUES ('affiliate_rebate_rate','15');
			      INSERT INTO user_affiliates(user_id,inviter_id) VALUES(9001,NULL),(2,9001)`)
			affiliate, ledger := newGuardedSourceService(2)
			healthy := affiliate.settingService
			affiliate.settingService = NewSettingService(&unavailableSourceSettings{}, nil)
			src := affiliate.prepareAffiliateSource(ctx, "redeem", 2, 20)
			require.Nil(t, src.Quote)
			queued, err := queueAffiliateEvent(ctx, client, "redeem:123", affiliateRebateQueued, src)
			require.NoError(t, err)
			require.True(t, queued)
			exec(t, tc.mutation)
			// The retry must see the new terms, including a zero rate or a removed
			// binding, just as a lookup against the production repository would.
			require.NoError(t, db.QueryRowContext(ctx, "SELECT inviter_id FROM user_affiliates WHERE user_id=2").Scan(&ledger.inviteeSummary.InviterID))
			require.NoError(t, db.QueryRowContext(ctx, "SELECT aff_rebate_rate_percent FROM user_affiliates WHERE user_id=9001").Scan(&ledger.inviterSummary.AffRebateRatePercent))
			affiliate.settingService = healthy
			err = affiliate.processAffiliateEvent(ctx, client, "redeem:123", affiliateRebateQueued)
			event, queryErr := client.PaymentAuditLog.Query().Where(paymentauditlog.OrderIDEQ("redeem:123")).Only(ctx)
			require.NoError(t, queryErr)
			if tc.wantReason != "" {
				require.Error(t, err)
				var details map[string]any
				require.NoError(t, json.Unmarshal([]byte(event.Detail), &details))
				require.Equal(t, tc.wantReason, details["reconciliation_reason"])
				require.NotContains(t, details, "Quote")
				require.NotContains(t, details, "Settings")
				require.NoError(t, affiliate.processAffiliateEvent(ctx, client, "redeem:123", affiliateRebateQueued))
				sweep := NewPaymentOrderExpiryService(&PaymentService{entClient: client, affiliateService: affiliate}, time.Minute)
				require.NoError(t, sweep.retryAffiliatePaymentEvents(ctx))
				retained, err := client.PaymentAuditLog.Get(ctx, event.ID)
				require.NoError(t, err)
				require.Equal(t, event.Detail, retained.Detail)
				require.Empty(t, ledger.requests)
				require.Equal(t, affiliateRebateQueued, retained.Action)
				return
			}
			require.NoError(t, err)
			require.Equal(t, "AFFILIATE_REBATE_PENDING", event.Action)
			require.Len(t, ledger.requests, 1)
			require.Equal(t, 3.0, ledger.requests[0].Amount)
			require.True(t, src.OccurredAt.Equal(ledger.requests[0].OccurredAt))
		})
	}
}
