//go:build unit

package repository

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	_ "github.com/Wei-Shaw/sub2api/ent/runtime"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAffiliatePayoutPostgres(t *testing.T) {
	dsn := os.Getenv("GUARD_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("set GUARD_TEST_PG_DSN to a disposable local PostgreSQL instance")
	}
	require.True(t, strings.HasPrefix(dsn, "host=/") || strings.HasPrefix(dsn, "host=127.0.0.1 "))
	admin, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer admin.Close()
	name := fmt.Sprintf("guard_payout_%d", time.Now().UnixNano())
	_, err = admin.Exec("CREATE DATABASE " + name)
	require.NoError(t, err)
	defer func() { _, err := admin.Exec("DROP DATABASE " + name); require.NoError(t, err) }()
	db, err := sql.Open("postgres", dsn+" dbname="+name)
	require.NoError(t, err)
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	require.NoError(t, ApplyMigrations(ctx, db))
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	repo := NewAffiliateRepository(client, db)
	svc := service.NewAffiliateService(repo, nil, nil, nil)
	exec := func(q string) { t.Helper(); _, err := db.ExecContext(ctx, q); require.NoError(t, err) }
	exec(`INSERT INTO users(id,email,password_hash) SELECT n,n::text || '@example.test','test' FROM generate_series(1,10) n;
 INSERT INTO user_affiliates(user_id,aff_code,aff_quota,aff_history_quota)
 SELECT id,id::text,CASE WHEN id=5 THEN 0 ELSE 10 END,CASE WHEN id=5 THEN 0 ELSE 10 END FROM users;`)
	check := func(t *testing.T, user int, quota, balance float64, paid int) {
		t.Helper()
		var q, b float64
		var n int
		require.NoError(t, db.QueryRowContext(ctx, `SELECT aff_quota,balance,(SELECT count(*) FROM user_affiliate_ledger WHERE user_id=$1 AND action='withdraw')
     FROM user_affiliates a JOIN users u ON a.user_id=u.id WHERE user_id=$1`, user).Scan(&q, &b, &n))
		require.Equal(t, quota, q)
		require.Equal(t, balance, b)
		require.Equal(t, paid, n)
	}
	t.Run("repeat reservation and receipt do not debit twice", func(t *testing.T) {
		var wg sync.WaitGroup
		var recorded [2]*service.AffiliatePayout
		var errs [2]error
		for i := range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				recorded[i], errs[i] = svc.AdminReserveAffiliatePayout(ctx, 1, 9, 6.125, "withdraw-1")
			}()
		}
		wg.Wait()
		require.NoError(t, errs[0])
		require.NoError(t, errs[1])
		require.Equal(t, recorded[0].ID, recorded[1].ID)
		require.NotEqual(t, recorded[0].Replayed, recorded[1].Replayed)
		id := recorded[0].ID
		_, err := svc.AdminReserveAffiliatePayout(ctx, 1, 9, 1, "withdraw-1")
		require.ErrorIs(t, err, service.ErrIdempotencyKeyConflict)
		_, err = svc.AdminReserveAffiliatePayout(ctx, 1, 9, 1, "withdraw-2")
		require.ErrorIs(t, err, service.ErrAffiliatePayoutConflict)
		_, err = svc.AdminWithdrawQuota(ctx, 1, 1, "old-register")
		require.ErrorIs(t, err, service.ErrAffiliatePayoutConflict)
		items, err := svc.AdminListAffiliatePayouts(ctx, 1)
		require.NoError(t, err)
		require.Len(t, items, 1)
		require.Equal(t, id, items[0].ID)
		require.False(t, items[0].PayoutBlocked)
		check(t, 1, 3.875, 0, 0)
		transferred, _, err := repo.TransferQuotaToBalance(ctx, 1)
		require.NoError(t, err)
		require.Equal(t, 3.875, transferred)
		_, err = svc.AdminDecideAffiliatePayout(ctx, 2, id, 10, "paid")
		require.ErrorIs(t, err, service.ErrAffiliatePayoutNotFound)
		paid, err := svc.AdminDecideAffiliatePayout(ctx, 1, id, 10, "paid")
		require.NoError(t, err)
		require.Equal(t, "paid", paid.Status)
		require.Equal(t, int64(9), paid.CreatedBy)
		require.Equal(t, int64(10), *paid.DecidedBy)
		again, err := svc.AdminDecideAffiliatePayout(ctx, 1, id, 10, "paid")
		require.NoError(t, err)
		require.True(t, again.Replayed)
		_, err = svc.AdminDecideAffiliatePayout(ctx, 1, id, 10, "cancelled")
		require.ErrorIs(t, err, service.ErrAffiliatePayoutConflict)
		receipt, err := svc.AdminWithdrawQuota(ctx, 1, 6.125, "withdraw-1")
		require.NoError(t, err)
		require.True(t, receipt.Replayed)
		require.Equal(t, id, receipt.LedgerID)
		items, err = svc.AdminListAffiliatePayouts(ctx, 1)
		require.NoError(t, err)
		require.Empty(t, items)
		check(t, 1, 0, 3.875, 1)
	})
	t.Run("legacy registrations keep their keys and cancelled holds cannot be reused", func(t *testing.T) {
		receipt, err := svc.AdminWithdrawQuota(ctx, 4, 1, "prior-withdrawal")
		require.NoError(t, err)
		_, err = svc.AdminReserveAffiliatePayout(ctx, 4, 9, 1, "prior-withdrawal")
		require.ErrorIs(t, err, service.ErrIdempotencyKeyConflict)
		hold, err := svc.AdminReserveAffiliatePayout(ctx, 4, 9, 3, "hold-to-cancel")
		require.NoError(t, err)
		replay, err := svc.AdminWithdrawQuota(ctx, 4, 1, "prior-withdrawal")
		require.NoError(t, err)
		require.Equal(t, receipt.LedgerID, replay.LedgerID)
		require.True(t, replay.Replayed)
		_, err = svc.AdminDecideAffiliatePayout(ctx, 4, hold.ID, 9, "cancelled")
		require.NoError(t, err)
		_, err = svc.AdminWithdrawQuota(ctx, 4, 3, "hold-to-cancel")
		require.ErrorIs(t, err, service.ErrIdempotencyKeyConflict)
		check(t, 4, 9, 0, 1)
	})
	t.Run("only one concurrent final decision can succeed", func(t *testing.T) {
		hold, err := svc.AdminReserveAffiliatePayout(ctx, 2, 9, 7, "race-decision")
		require.NoError(t, err)
		var wg sync.WaitGroup
		var errs [2]error
		for i, decision := range []string{"paid", "cancelled"} {
			wg.Add(1)
			go func() { defer wg.Done(); _, errs[i] = svc.AdminDecideAffiliatePayout(ctx, 2, hold.ID, 9, decision) }()
		}
		wg.Wait()
		if errs[0] == nil {
			require.ErrorIs(t, errs[1], service.ErrAffiliatePayoutConflict)
			check(t, 2, 3, 0, 1)
		} else {
			require.ErrorIs(t, errs[0], service.ErrAffiliatePayoutConflict)
			require.NoError(t, errs[1])
			check(t, 2, 10, 0, 0)
		}
	})
	t.Run("reservation and simultaneous transfer share one balance", func(t *testing.T) {
		var wg sync.WaitGroup
		var reserveErr, transferErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, reserveErr = svc.AdminReserveAffiliatePayout(ctx, 3, 9, 10, "race-transfer")
		}()
		go func() { defer wg.Done(); _, _, transferErr = repo.TransferQuotaToBalance(ctx, 3) }()
		wg.Wait()
		if reserveErr == nil {
			require.ErrorIs(t, transferErr, service.ErrAffiliateQuotaEmpty)
			check(t, 3, 0, 0, 0)
		} else {
			require.ErrorIs(t, reserveErr, service.ErrAffiliateQuotaInsufficient)
			require.NoError(t, transferErr)
			check(t, 3, 0, 10, 0)
		}
	})
	t.Run("refund after reservation blocks payment and cancellation restores net quota only", func(t *testing.T) {
		exec(`UPDATE user_affiliates SET inviter_id=5 WHERE user_id=6;
      INSERT INTO payment_orders(id,user_id,amount,pay_amount,expires_at,status,out_trade_no) VALUES(6,6,100,100,now(),'COMPLETED','guard-payout-test')`)
		order := int64(6)
		_, err := svc.AccrueGuardedQuota(ctx, service.AffiliateGuardAccrual{InviterID: 5, InviteeID: 6, Amount: 10, SourceOrderID: &order})
		require.NoError(t, err)
		hold, err := svc.AdminReserveAffiliatePayout(ctx, 5, 9, 9, "refund")
		require.NoError(t, err)
		exec(`UPDATE payment_orders SET status='PARTIALLY_REFUNDED',refund_amount=50,refund_at=now() WHERE id=6`)
		_, err = svc.AdminDecideAffiliatePayout(ctx, 5, hold.ID, 10, "paid")
		require.ErrorIs(t, err, service.ErrAffiliatePayoutBlocked)
		check(t, 5, -4, 0, 0)
		items, err := svc.AdminListAffiliatePayouts(ctx, 5)
		require.NoError(t, err)
		require.Len(t, items, 1)
		require.True(t, items[0].PayoutBlocked)
		for i := range 2 {
			cancelled, err := svc.AdminDecideAffiliatePayout(ctx, 5, hold.ID, 10, "cancelled")
			require.NoError(t, err)
			require.Equal(t, i == 1, cancelled.Replayed)
		}
		replay, err := svc.AdminReserveAffiliatePayout(ctx, 5, 9, 9, "refund")
		require.NoError(t, err)
		require.True(t, replay.Replayed)
		require.Equal(t, "cancelled", replay.Status)
		check(t, 5, 5, 0, 0)
	})
}
