//go:build unit

package repository

import (
	"context"
	"database/sql"
	"encoding/json"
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

// PostgreSQL is necessary for advisory locks, unique partial indexes, row
// locks and savepoint recovery. Keep fixtures in a fresh local-only schema.
func TestAffiliateGuardPostgres(t *testing.T) {
	dsn := os.Getenv("GUARD_LEDGER_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("set GUARD_LEDGER_TEST_PG_DSN to a local disposable PostgreSQL database")
	}
	require.True(t, strings.HasPrefix(dsn, "host=/") || strings.HasPrefix(dsn, "host=127.0.0.1 "))
	admin, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer admin.Close()
	schema := fmt.Sprintf("affiliate_guard_%d", time.Now().UnixNano())
	_, err = admin.Exec("CREATE SCHEMA " + schema)
	require.NoError(t, err)
	defer func() { _, dropErr := admin.Exec("DROP SCHEMA " + schema + " CASCADE"); require.NoError(t, dropErr) }()
	db, err := sql.Open("postgres", dsn+" search_path="+schema)
	require.NoError(t, err)
	defer db.Close()
	ctx := context.Background()
	exec := func(q string, args ...any) {
		t.Helper()
		_, err := db.ExecContext(ctx, q, args...)
		require.NoError(t, err)
	}
	exec(`CREATE TABLE users(id bigint PRIMARY KEY, email text DEFAULT '',username text DEFAULT '',balance numeric(20,8) DEFAULT 0,total_recharged numeric(20,8) DEFAULT 0,deleted_at timestamptz,updated_at timestamptz DEFAULT now());
        CREATE TABLE settings(id bigserial PRIMARY KEY,key text UNIQUE,value text,updated_at timestamptz DEFAULT now())`)
	for _, name := range []string{"092_payment_orders", "093_payment_audit_logs", "130_add_user_affiliates", "131_affiliate_rebate_hardening", "132_affiliate_custom_settings", "133_affiliate_rebate_freeze", "134_affiliate_ledger_audit_snapshots", "240_affiliate_ledger_operation_id", "270_device_guard", "271_affiliate_guard", "275_affiliate_review_evidence"} {
		data, err := os.ReadFile("../../migrations/" + name + ".sql")
		require.NoError(t, err)
		exec(string(data))
	}
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	repo := NewAffiliateRepository(client, db)
	svc := service.NewAffiliateService(repo, nil, nil, nil)
	exec(`INSERT INTO users(id) SELECT generate_series(1,100);
          INSERT INTO user_affiliates(user_id,aff_code,inviter_id) SELECT id,id::text,CASE WHEN id%2=0 THEN id-1 END FROM users;
          INSERT INTO payment_orders(id,user_id,amount,pay_amount,status,expires_at)
          SELECT id,id,100,100,'COMPLETED',now() FROM users WHERE id%2=0`)
	policy := func(p service.GuardPolicy) {
		t.Helper()
		data, err := json.Marshal(p)
		require.NoError(t, err)
		exec(`INSERT INTO settings(key,value) VALUES ('invite_guard_policy',$1) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, string(data))
	}
	check := func(id int64, available, frozen, history float64) {
		t.Helper()
		var a, f, h float64
		require.NoError(t, db.QueryRow(`SELECT aff_quota,aff_frozen_quota,aff_history_quota FROM user_affiliates WHERE user_id=$1`, id).Scan(&a, &f, &h))
		require.Equal(t, []float64{available, frozen, history}, []float64{a, f, h})
	}
	payment := func(inviter, order int64, amount float64, freeze int) service.AffiliateGuardAccrual {
		return service.AffiliateGuardAccrual{InviterID: inviter, InviteeID: inviter + 1, Amount: amount, FreezeHours: freeze, SourceOrderID: &order}
	}
	accrue := func(req service.AffiliateGuardAccrual, status string) *service.AffiliateGuardResult {
		t.Helper()
		r, err := svc.AccrueGuardedQuota(ctx, req)
		require.NoError(t, err)
		require.Equal(t, status, r.Status)
		return r
	}
	base := service.GuardPolicy{Mode: "enforce", WindowDays: 30, RegisterAction: "review"}
	t.Run("retry preserves the original funding time for the freeze", func(t *testing.T) {
		policy(base)
		funded := time.Now().Add(-25 * time.Hour).Truncate(time.Microsecond)
		req := payment(95, 96, 7, 24)
		req.OccurredAt = funded
		accrue(req, "released")
		check(95, 7, 0, 7)
		rows, _, err := svc.AdminListAffiliateReviews(ctx, service.AffiliateReviewFilter{InviterID: 95})
		require.NoError(t, err)
		require.Len(t, rows, 1)
		require.NotNil(t, rows[0].FrozenUntil)
		require.True(t, rows[0].FrozenUntil.Equal(funded.Add(24*time.Hour)))
		require.NotNil(t, rows[0].ReleasedAt)
		require.True(t, rows[0].ReleasedAt.After(*rows[0].FrozenUntil))
	})
	t.Run("first review and retries cannot release another payment", func(t *testing.T) {
		p := base
		p.ReviewFirst = true
		policy(p)
		exec(`INSERT INTO payment_orders(id,user_id,amount,pay_amount,status,expires_at) VALUES(102,2,100,100,'COMPLETED',now()),(103,2,100,100,'COMPLETED',now())`)
		first := accrue(payment(1, 2, 10, 24), "pending")
		require.Equal(t, first.ID, accrue(payment(1, 2, 10, 24), "pending").ID)
		second := accrue(payment(1, 102, 4, 0), "pending")
		summary, err := svc.GetAffiliateReviewSummary(ctx, 1)
		require.NoError(t, err)
		require.Equal(t, 14.0, summary.PendingAmount)
		exec(`INSERT INTO payment_audit_logs(order_id,action) VALUES('2','AFFILIATE_REBATE_PENDING')`)
		_, _, err = repo.TransferQuotaToBalance(ctx, 1)
		require.ErrorIs(t, err, service.ErrAffiliateQuotaEmpty)
		_, err = repo.WithdrawQuota(ctx, 1, 1, "same-withdraw")
		require.ErrorIs(t, err, service.ErrAffiliateQuotaInsufficient)
		check(1, 0, 0, 0)
		for range 2 {
			review, err := svc.AdminDecideAffiliateReview(ctx, first.ID, 99, true, "confirmed")
			require.NoError(t, err)
			require.Equal(t, "frozen", review.Status)
		}
		check(1, 0, 10, 10)
		_, err = svc.AdminDecideAffiliateReview(ctx, first.ID, 99, false, "late")
		require.ErrorIs(t, err, service.ErrAffiliateReviewConflict)
		exec(`UPDATE user_affiliate_ledger SET guard_frozen_until=now()-interval '1 hour' WHERE id=$1`, first.ID)
		require.NoError(t, svc.RetryGuardedQuota(ctx, 20))
		check(1, 10, 0, 10)
		var action string
		require.NoError(t, db.QueryRow(`SELECT action FROM payment_audit_logs WHERE order_id='2'`).Scan(&action))
		require.Equal(t, "AFFILIATE_REBATE_APPLIED", action)
		accrue(payment(1, 103, 3, 0), "released")
		check(1, 13, 0, 13)
		policy(service.DefaultGuardPolicy())
		accrue(payment(1, 102, 4, 0), "pending")
		_, err = repo.ThawFrozenQuota(ctx, 1)
		require.NoError(t, err)
		check(1, 13, 0, 13)
		rejected, err := svc.AdminDecideAffiliateReview(ctx, second.ID, 99, false, "self invitation")
		require.NoError(t, err)
		require.Equal(t, "first_review,manual_rejection", rejected.Reason)
		require.Equal(t, "self invitation", rejected.ReviewNote)
		_, err = repo.WithdrawQuota(ctx, 1, 1, "same-withdraw")
		require.NoError(t, err)
		check(1, 12, 0, 13)
	})
	t.Run("cross inviter simultaneous releases share one budget", func(t *testing.T) {
		// Historic releases predate this rolling window, even if the source
		// orders and approval timestamps are recent.
		exec(`UPDATE user_affiliate_ledger SET guard_released_at=now()-interval '8 days' WHERE guard_released_at IS NOT NULL`)
		p := base
		limit := 5.0
		p.SiteLimit24h = &limit
		policy(p)
		start := make(chan struct{})
		var wg sync.WaitGroup
		results := make([]*service.AffiliateGuardResult, 4)
		errs := make([]error, 4)
		for i, who := range []int64{3, 5, 3, 5} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				results[i], errs[i] = svc.AccrueGuardedQuota(ctx, payment(who, who+1, 5, 0))
			}()
		}
		close(start)
		wg.Wait()
		for _, e := range errs {
			require.NoError(t, e)
		}
		require.Equal(t, results[0], results[2])
		require.Equal(t, results[1], results[3])
		require.ElementsMatch(t, []string{"pending", "released"}, []string{results[0].Status, results[1].Status})
		reviews, n, err := svc.AdminListAffiliateReviews(ctx, service.AffiliateReviewFilter{Status: "pending"})
		require.NoError(t, err)
		require.Equal(t, int64(1), n)
		require.Equal(t, "site_limit", reviews[0].Reason)
		require.NotNil(t, reviews[0].Evidence)
		require.Equal(t, &limit, reviews[0].Evidence.SiteLimit24h)
		require.Equal(t, &limit, reviews[0].Evidence.SiteUsed24h)
		require.Nil(t, reviews[0].Evidence.InviterUsed7d)
		_, err = svc.AdminDecideAffiliateReview(ctx, reviews[0].ID, 99, true, "exception")
		require.NoError(t, err)
		check(3, 5, 0, 5)
		check(5, 5, 0, 5)
	})
	t.Run("frozen budget at maturity cannot escape through payout", func(t *testing.T) {
		p := base
		limit := 0.0
		p.InviterLimit7d = &limit
		policy(p)
		r := accrue(payment(7, 8, 5, 1), "frozen")
		check(7, 0, 5, 5)
		exec(`UPDATE user_affiliate_ledger SET guard_frozen_until=now()-interval '1 hour' WHERE id=$1`, r.ID)
		_, err := repo.WithdrawQuota(ctx, 7, 1, "no-premature-cash")
		require.ErrorIs(t, err, service.ErrAffiliateQuotaInsufficient)
		check(7, 0, 0, 0)
		_, _, err = repo.TransferQuotaToBalance(ctx, 7)
		require.ErrorIs(t, err, service.ErrAffiliateQuotaEmpty)
		summary, err := svc.GetAffiliateReviewSummary(ctx, 7)
		require.NoError(t, err)
		require.Equal(t, 5.0, summary.PendingAmount)
		require.NoError(t, svc.RetryGuardedQuota(ctx, 10))
		check(7, 0, 0, 0)
		review, err := svc.AdminDecideAffiliateReview(ctx, r.ID, 99, true, "budget override")
		require.NoError(t, err)
		require.NotNil(t, review.Evidence)
		require.Equal(t, &limit, review.Evidence.InviterLimit7d, "explicit zero is not unlimited")
		require.Equal(t, &limit, review.Evidence.InviterUsed7d)
		check(7, 5, 0, 5)
	})
	t.Run("refund holds reverse only confirmed net and never charge purchased balance", func(t *testing.T) {
		policy(base)
		accrue(payment(9, 10, 20, 0), "released")
		check(9, 20, 0, 20)
		exec(`UPDATE payment_orders SET status='REFUND_REQUESTED',refund_amount=100 WHERE id=10`)
		_, err := repo.WithdrawQuota(ctx, 9, 2, "refund-case")
		require.ErrorIs(t, err, service.ErrAffiliateQuotaInsufficient)
		check(9, 0, 20, 20)
		checkReview := func(net, withheld, reversed float64) {
			t.Helper()
			rows, _, err := svc.AdminListAffiliateReviews(ctx, service.AffiliateReviewFilter{InviterID: 9})
			require.NoError(t, err)
			require.Len(t, rows, 1)
			require.Equal(t, []float64{net, withheld, reversed}, []float64{rows[0].Amount, rows[0].WithheldAmount, rows[0].ReversedAmount})
		}
		checkReview(20, 20, 0)
		exec(`UPDATE payment_orders SET status='REFUND_FAILED' WHERE id=10`)
		require.NoError(t, svc.ReconcileAffiliateOrder(ctx, 10))
		check(9, 20, 0, 20)
		checkReview(20, 0, 0)
		exec(`UPDATE payment_orders SET status='PARTIALLY_REFUNDED',refund_amount=30 WHERE id=10`)
		for range 2 {
			require.NoError(t, svc.ReconcileAffiliateOrder(ctx, 10))
		}
		check(9, 14, 0, 14)
		checkReview(14, 0, 6)
		transferred, _, err := repo.TransferQuotaToBalance(ctx, 9)
		require.NoError(t, err)
		require.Equal(t, 14.0, transferred)
		check(9, 0, 0, 14)
		exec(`UPDATE payment_orders SET status='REFUNDED',refund_amount=100 WHERE id=10`)
		for range 2 {
			require.NoError(t, svc.ReconcileAffiliateOrder(ctx, 10))
		}
		check(9, -14, 0, 0)
		var balance float64
		require.NoError(t, db.QueryRow("SELECT balance FROM users WHERE id=9").Scan(&balance))
		require.Equal(t, 14.0, balance)
		total, err := repo.GetAccruedRebateFromInvitee(ctx, 9, 10)
		require.NoError(t, err)
		require.Zero(t, total)
		var count int
		require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM user_affiliate_ledger WHERE user_id=9 AND action='reversal'").Scan(&count))
		require.Equal(t, 2, count)
	})
	t.Run("review recalculates partial refunds and current cap", func(t *testing.T) {
		p := base
		p.ReviewFirst = true
		policy(p)
		r := accrue(payment(11, 12, 20, 0), "pending")
		exec(`UPDATE payment_orders SET status='PARTIALLY_REFUNDED',refund_amount=70 WHERE id=12`)
		exec(`INSERT INTO settings(key,value) VALUES('affiliate_rebate_per_invitee_cap','5')`)
		review, err := svc.AdminDecideAffiliateReview(ctx, r.ID, 99, true, "partial")
		require.NoError(t, err)
		require.Equal(t, 5.0, review.Amount)
		check(11, 5, 0, 5)
		exec(`DELETE FROM settings WHERE key='affiliate_rebate_per_invitee_cap'`)
		r = accrue(payment(13, 14, 20, 0), "pending")
		exec(`UPDATE payment_orders SET status='REFUNDED',refund_amount=100 WHERE id=14`)
		review, err = svc.AdminDecideAffiliateReview(ctx, r.ID, 99, true, "stale")
		require.NoError(t, err)
		require.Equal(t, "rejected", review.Status)
		check(13, 0, 0, 0)
	})
	t.Run("failed optional reads are retried and observe never blocks a signal", func(t *testing.T) {
		p := base
		p.ReviewSharedDevice = true
		policy(p)
		exec(`ALTER TABLE guard_device_accounts RENAME TO temporary_unavailable`)
		accrue(payment(15, 16, 4, 0), "retry")
		check(15, 0, 0, 0)
		exec(`ALTER TABLE temporary_unavailable RENAME TO guard_device_accounts`)
		for range 2 {
			require.NoError(t, svc.RetryGuardedQuota(ctx, 10))
		}
		check(15, 4, 0, 4)
		exec(`UPDATE settings SET value='malformed' WHERE key='invite_guard_policy'`)
		accrue(payment(17, 18, 4, 0), "retry")
		check(17, 0, 0, 0)
		exec(`INSERT INTO guard_device_accounts(device_hash,user_id,last_login_at) VALUES('a',17,now()),('a',18,now()),('b',19,now()),('b',20,now())`)
		policy(p)
		require.NoError(t, svc.RetryGuardedQuota(ctx, 10))
		check(17, 0, 0, 0)
		items, _, err := svc.AdminListAffiliateReviews(ctx, service.AffiliateReviewFilter{InviterID: 17, Status: "pending"})
		require.NoError(t, err)
		require.Len(t, items, 1)
		require.Equal(t, "shared_device", items[0].Reason)
		snapshot := items[0].Evidence
		require.NotNil(t, snapshot)
		require.Equal(t, "enforce", snapshot.Mode)
		require.Equal(t, 30, snapshot.WindowDays)
		require.NotNil(t, snapshot.InviterLoginAt)
		require.NotNil(t, snapshot.InviteeLoginAt)
		require.False(t, snapshot.EvaluatedAt.Before(*snapshot.InviterLoginAt))
		require.Nil(t, snapshot.LastRefundAt)
		exec(`DELETE FROM guard_device_accounts WHERE user_id IN (17,18)`)
		p.Mode = "observe"
		p.WindowDays = 1
		policy(p)
		decision, err := svc.AdminDecideAffiliateReview(ctx, items[0].ID, 99, true, "verified offline")
		require.NoError(t, err)
		require.Equal(t, snapshot, decision.Evidence)
		exec(`UPDATE payment_orders SET status='REFUNDED',refund_amount=100 WHERE id=18`)
		require.NoError(t, svc.ReconcileAffiliateOrder(ctx, 18))
		after, _, err := svc.AdminListAffiliateReviews(ctx, service.AffiliateReviewFilter{InviterID: 17})
		require.NoError(t, err)
		require.Len(t, after, 1)
		require.Equal(t, snapshot, after[0].Evidence)
		require.Equal(t, "shared_device,refunded", after[0].Reason)
		accrue(payment(19, 20, 4, 0), "released")
		check(19, 4, 0, 4)
		items, _, err = svc.AdminListAffiliateReviews(ctx, service.AffiliateReviewFilter{InviterID: 19, Status: "released"})
		require.NoError(t, err)
		require.Len(t, items, 1)
		require.Equal(t, "shared_device", items[0].Reason)
		require.NotNil(t, items[0].Evidence)
		require.Equal(t, "observe", items[0].Evidence.Mode)
		require.Equal(t, 1, items[0].Evidence.WindowDays)
	})
	t.Run("non-payment sources need permission and independent identities", func(t *testing.T) {
		p := base
		policy(p)
		req := service.AffiliateGuardAccrual{InviterID: 21, InviteeID: 22, Amount: 4, SourceKind: "redeem", SourceID: "1001"}
		accrue(req, "skipped")
		check(21, 0, 0, 0)
		p.AllowRedeem = true
		p.AllowAdminCredit = true
		policy(p)
		req.SourceID = "1002"
		for range 2 {
			accrue(req, "released")
		}
		req.SourceKind = "admin_credit"
		for range 2 {
			accrue(req, "released")
		}
		check(21, 8, 0, 8)
		req.InviterID = 23
		req.InviteeID = 24
		_, err := svc.AccrueGuardedQuota(ctx, req)
		require.ErrorIs(t, err, service.ErrIdempotencyKeyConflict)
		check(23, 0, 0, 0)
	})
	t.Run("legacy replay and pending freeze recheck", func(t *testing.T) {
		policy(base)
		oldID := int64(26)
		ok, err := repo.AccrueQuota(ctx, 25, 26, 6, 1, &oldID)
		require.NoError(t, err)
		require.True(t, ok)
		accrue(payment(25, 26, 6, 0), "applied")
		check(25, 0, 6, 6)
		exec(`UPDATE user_affiliate_ledger SET frozen_until=now()-interval '1 hour' WHERE source_order_id=26`)
		p := base
		zero := 0.0
		p.SiteLimit24h = &zero
		policy(p)
		_, _, err = repo.TransferQuotaToBalance(ctx, 25)
		require.ErrorIs(t, err, service.ErrAffiliateQuotaEmpty)
		check(25, 0, 0, 0)
		accrue(payment(25, 26, 6, 0), "pending")
		check(25, 0, 0, 0)
		p = base
		p.ReviewFirst = true
		policy(p)
		previous := int64(28)
		ok, err = repo.AccrueQuota(ctx, 27, 28, 1, 0, &previous)
		require.NoError(t, err)
		require.True(t, ok)
		exec(`INSERT INTO payment_orders(id,user_id,amount,pay_amount,status,expires_at) VALUES(128,28,100,100,'COMPLETED',now())`)
		accrue(payment(27, 128, 4, 0), "released")
		check(27, 5, 0, 5)
	})
	t.Run("same inviter serializes separate payments at exact limit", func(t *testing.T) {
		p := base
		limit := 0.3
		p.InviterLimit7d = &limit
		policy(p)
		exec(`INSERT INTO payment_orders(id,user_id,amount,pay_amount,status,expires_at) VALUES(130,30,100,100,'COMPLETED',now()),(230,30,100,100,'COMPLETED',now())`)
		accrue(payment(29, 30, 0.1, 0), "released")
		var wg sync.WaitGroup
		errs := make([]error, 2)
		results := make([]*service.AffiliateGuardResult, 2)
		for i, id := range []int64{130, 230} {
			wg.Add(1)
			go func() { defer wg.Done(); results[i], errs[i] = svc.AccrueGuardedQuota(ctx, payment(29, id, 0.2, 0)) }()
		}
		wg.Wait()
		for _, e := range errs {
			require.NoError(t, e)
		}
		require.ElementsMatch(t, []string{"pending", "released"}, []string{results[0].Status, results[1].Status})
		check(29, 0.3, 0, 0.3)
	})
	t.Run("first partial refund under disabled policy remains proportional", func(t *testing.T) {
		policy(service.DefaultGuardPolicy())
		exec(`UPDATE payment_orders SET status='PARTIALLY_REFUNDED',refund_amount=40 WHERE id=32`)
		for range 2 {
			accrue(payment(31, 32, 10, 0), "released")
		}
		check(31, 6, 0, 6)
	})
	t.Run("upgrade only reconciles unambiguous refunded orders", func(t *testing.T) {
		policy(service.DefaultGuardPolicy())
		legacy := func(who, order int64, freeze int) {
			t.Helper()
			ok, err := repo.AccrueQuota(ctx, who, who+1, 8, freeze, &order)
			require.NoError(t, err)
			require.True(t, ok)
		}
		legacy(33, 34, 0)
		legacy(35, 36, 3)
		legacy(37, 38, 0)
		legacy(37, 38, 0)
		legacy(39, 42, 0)
		legacy(43, 44, 0)
		legacy(45, 46, 1)
		exec(`UPDATE payment_orders SET status='REFUNDED',refund_amount=100 WHERE id IN (34,36,38,42,44,46)`)
		for _, id := range []int64{34, 36, 38, 42, 34, 36} {
			require.NoError(t, svc.ReconcileAffiliateOrder(ctx, id))
		}
		check(33, 0, 0, 0)
		check(35, 0, 0, 0)
		check(37, 16, 0, 16)
		check(39, 8, 0, 8)
		check(43, 8, 0, 8)
		var known bool
		require.NoError(t, db.QueryRow(`SELECT guard_released_at IS NOT NULL FROM user_affiliate_ledger WHERE user_id=33 AND action='accrue'`).Scan(&known))
		require.False(t, known, "never invent a legacy release date")
		exec(`UPDATE user_affiliate_ledger SET frozen_until=now()-interval '1 hour' WHERE source_order_id=46`)
		_, err := repo.ThawFrozenQuota(ctx, 45)
		require.NoError(t, err)
		check(45, 0, 0, 0)
	})
	t.Run("admin withdrawal preview rechecks both maturity and refund holds", func(t *testing.T) {
		policy(base)
		r := accrue(payment(47, 48, 12, 24), "frozen")
		exec(`UPDATE user_affiliate_ledger SET guard_frozen_until=now()-interval '1 hour' WHERE id=$1`, r.ID)
		preview, err := svc.AdminGetUserOverview(ctx, 47)
		require.NoError(t, err)
		require.Equal(t, 12.0, preview.AvailableQuota)
		check(47, 12, 0, 12)
		exec(`UPDATE payment_orders SET status='REFUND_PENDING',refund_amount=100 WHERE id=48`)
		preview, err = svc.AdminGetUserOverview(ctx, 47)
		require.NoError(t, err)
		require.Zero(t, preview.AvailableQuota)
		check(47, 0, 12, 12)
		_, err = repo.WithdrawQuota(ctx, 47, 1, "held-in-preview")
		require.ErrorIs(t, err, service.ErrAffiliateQuotaInsufficient)
		exec(`UPDATE payment_orders SET status='REFUND_FAILED' WHERE id=48`)
		preview, err = svc.AdminGetUserOverview(ctx, 47)
		require.NoError(t, err)
		require.Equal(t, 12.0, preview.AvailableQuota)
	})
	t.Run("legacy payout honors active refund and queued settlement only", func(t *testing.T) {
		policy(service.DefaultGuardPolicy())
		for _, id := range []int64{50, 52, 54} {
			ok, err := repo.AccrueQuota(ctx, id-1, id, 8, 0, &id)
			require.NoError(t, err)
			require.True(t, ok)
		}
		exec(`UPDATE payment_orders SET status='REFUND_REQUESTED',refund_amount=100 WHERE id=50`)
		exec(`UPDATE payment_orders SET status='REFUNDED',refund_amount=100 WHERE id IN (52,54)`)
		exec(`INSERT INTO payment_audit_logs(order_id,action) VALUES('52','AFFILIATE_REFUND_QUEUED')`)
		for _, id := range []int64{49, 51, 53} {
			_, err := svc.AdminGetUserOverview(ctx, id)
			require.NoError(t, err)
		}
		check(49, 0, 8, 8)
		check(51, 0, 0, 0)
		check(53, 8, 0, 8)
		exec(`UPDATE payment_orders SET status='REFUND_FAILED' WHERE id=50`)
		_, err := repo.ThawFrozenQuota(ctx, 49)
		require.NoError(t, err)
		check(49, 8, 0, 8)
	})
	t.Run("actual currency is shown only when present on the payment", func(t *testing.T) {
		exec(`ALTER TABLE payment_orders ADD COLUMN provider_snapshot jsonb, ADD COLUMN out_trade_no text`)
		exec(`UPDATE payment_orders SET provider_snapshot='{"currency":"hkd"}' WHERE id=32`)
		items, _, err := svc.AdminListRebateRecords(ctx, service.AffiliateRecordFilter{PageSize: 100})
		require.NoError(t, err)
		var seen bool
		for _, item := range items {
			if item.OrderID != nil && *item.OrderID == 32 {
				seen = true
				require.Equal(t, "HKD", item.Currency)
			} else {
				require.Empty(t, item.Currency)
			}
		}
		require.True(t, seen)
	})
	t.Run("delayed retries retain the stricter single invitee cap", func(t *testing.T) {
		policy(base)
		exec(`INSERT INTO settings(key,value) VALUES ('affiliate_rebate_per_invitee_cap','0')`)
		req := payment(55, 56, 20, 0)
		req.PerInviteeCap = 3
		exec(`UPDATE settings SET value='invalid' WHERE key='invite_guard_policy'`)
		accrue(req, "retry")
		check(55, 0, 0, 0)
		policy(base)
		require.NoError(t, svc.RetryGuardedQuota(ctx, 10))
		check(55, 3, 0, 3)
		exec(`UPDATE settings SET value='2' WHERE key='affiliate_rebate_per_invitee_cap'`)
		req = payment(57, 58, 20, 0)
		req.PerInviteeCap = 8
		accrue(req, "released")
		check(57, 2, 0, 2)
	})
	t.Run("cross IP refund cluster is direct and not transitive", func(t *testing.T) {
		p := base
		p.ReviewRefundCluster = true
		policy(p)
		exec(`DELETE FROM settings WHERE key='affiliate_rebate_per_invitee_cap'`)
		exec(`UPDATE user_affiliates SET inviter_id=59 WHERE user_id IN (62,64,66)`)
		exec(`INSERT INTO guard_device_accounts(device_hash,user_id,last_login_at) VALUES
             ('direct',60,now()),('direct',62,now()),('direct',64,now()),('elsewhere',64,now()),('elsewhere',66,now())`)
		exec(`UPDATE payment_orders SET client_ip='192.0.2.'||id,status='REFUNDED',refund_amount=100,refund_at=now() WHERE id IN (62,64)`)
		exec(`UPDATE payment_orders SET client_ip='203.0.113.1' WHERE id IN (60,66)`)
		accrue(payment(59, 60, 5, 0), "pending")
		req := payment(59, 66, 7, 0)
		req.InviteeID = 66
		accrue(req, "released")
		rows, n, err := svc.AdminListAffiliateReviews(ctx, service.AffiliateReviewFilter{Status: "pending", InviterID: 59})
		require.NoError(t, err)
		require.Equal(t, int64(1), n)
		require.Equal(t, "refund_cluster", rows[0].Reason)
		raw, err := json.Marshal(rows[0])
		require.NoError(t, err)
		require.Contains(t, string(raw), `"refunded_peers":2`)
		require.Contains(t, string(raw), `"last_refund_at"`)
		require.NotContains(t, string(raw), "direct")
		check(59, 7, 0, 7)
	})
	t.Run("redemption and admin events leave pending audit independently", func(t *testing.T) {
		p := base
		p.AllowRedeem = true
		p.AllowAdminCredit = true
		zero := 0.0
		p.InviterLimit7d = &zero
		policy(p)
		for _, kind := range []string{"redeem", "admin_credit"} {
			req := service.AffiliateGuardAccrual{InviterID: 67, InviteeID: 68, Amount: 3, SourceKind: kind, SourceID: "555"}
			r := accrue(req, "pending")
			key := kind + ":555"
			exec(`INSERT INTO payment_audit_logs(order_id,action,detail) VALUES($1,'AFFILIATE_REBATE_PENDING','{"baseAmount":30}')`, key)
			_, err := svc.AdminDecideAffiliateReview(ctx, r.ID, 99, kind == "redeem", "manual review")
			require.NoError(t, err)
			var action string
			var baseAmount int
			require.NoError(t, db.QueryRow(`SELECT action,(detail::jsonb->>'baseAmount')::int FROM payment_audit_logs WHERE order_id=$1`, key).Scan(&action, &baseAmount))
			require.Equal(t, 30, baseAmount)
			if kind == "redeem" {
				require.Equal(t, "AFFILIATE_REBATE_APPLIED", action)
			} else {
				require.Equal(t, "AFFILIATE_REBATE_REJECTED", action)
			}
		}
		check(67, 3, 0, 3)
	})
	t.Run("only manually marked funding sources are listed, without raw keys or guessed amounts", func(t *testing.T) {
		const sample = `{"UserID":70,"OccurredAt":"2026-03-12T01:12:34Z","Settings":{"internal":"private-value"},"BaseAmount":202,"reconciliation_reason": "%s"}`
		mark := func(key, reason string) {
			t.Helper()
			exec(`INSERT INTO payment_audit_logs(order_id,action,detail) VALUES($1,'AFFILIATE_REBATE_QUEUED',$2)`, key, fmt.Sprintf(sample, reason))
		}
		exec(`INSERT INTO payment_audit_logs(order_id,action,detail) VALUES
			('7','PAYMENT_FAILED','not JSON'),('4','AFFILIATE_REBATE_QUEUED','{"UserID":4}'),
			('5','AFFILIATE_REBATE_QUEUED',''),('6','AFFILIATE_REBATE_APPLIED','{"reconciliation_reason":"historical_terms_changed"}')`)
		mark("123", "historical_settings_changed")
		mark("redeem:47", "historical_terms_changed")
		mark("admin_credit:48", "historical_terms_changed")
		mark("raw-code-must-stay-private", "historical_settings_changed")
		mark("124", "internal-error-text")
		items, total, err := svc.AdminListAffiliateSources(ctx, 1, 2)
		require.NoError(t, err)
		require.EqualValues(t, 4, total)
		require.Len(t, items, 2)
		require.Equal(t, "unknown", items[0].SourceKind)
		require.Equal(t, "invalid_source", items[0].Reason)
		require.Zero(t, items[0].UserID)
		require.Equal(t, "admin_credit", items[1].SourceKind)
		require.EqualValues(t, 48, items[1].SourceID)
		require.EqualValues(t, 70, items[1].UserID)
		require.NotNil(t, items[1].OccurredAt)
		require.Equal(t, "2026-03-12T01:12:34Z", items[1].OccurredAt.Format(time.RFC3339))
		raw, err := json.Marshal(items)
		require.NoError(t, err)
		for _, forbidden := range []string{"private-value", "raw-code", "amount", "detail", "settings", "internal-error-text", "quote"} {
			require.NotContains(t, strings.ToLower(string(raw)), forbidden)
		}
		next, n, err := svc.AdminListAffiliateSources(ctx, 2, 2)
		require.NoError(t, err)
		require.Equal(t, total, n)
		require.Len(t, next, 2)
		require.Less(t, next[0].ID, items[1].ID)
		require.Equal(t, "redeem", next[0].SourceKind)
		require.EqualValues(t, 47, next[0].SourceID)
		require.Equal(t, "historical_terms_changed", next[0].Reason)
		require.Equal(t, "payment", next[1].SourceKind)
		require.EqualValues(t, 123, next[1].SourceID)
		require.Equal(t, "historical_settings_changed", next[1].Reason)
	})
}
