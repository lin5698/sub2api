package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
)

// The transaction may belong to the payment service. Keep a temporary failure
// in optional risk data from aborting the transaction or releasing a reward.
func affiliateGuardRead(ctx context.Context, client *dbent.Client, read func() error) error {
	if _, err := client.ExecContext(ctx, "SAVEPOINT affiliate_guard_read"); err != nil {
		return err
	}
	err := read()
	if err != nil {
		if _, rollbackErr := client.ExecContext(ctx, "ROLLBACK TO SAVEPOINT affiliate_guard_read"); rollbackErr != nil {
			return errors.Join(err, rollbackErr)
		}
	}
	_, releaseErr := client.ExecContext(ctx, "RELEASE SAVEPOINT affiliate_guard_read")
	return errors.Join(err, releaseErr)
}

func affiliatePolicy(ctx context.Context, client *dbent.Client) (service.GuardPolicy, error) {
	var policy service.GuardPolicy
	err := affiliateGuardRead(ctx, client, func() error {
		var err error
		policy, err = service.LoadGuardPolicy(ctx, client)
		return err
	})
	return policy, err
}

// Only settled orders determine the net commission. A refund request may already
// set refund_amount; until settlement that field is not a confirmed reversal.
func affiliateOrderAmount(ctx context.Context, client *dbent.Client, c *affiliateCandidate) (decimal.Decimal, bool, error) {
	if c.SourceOrderID == nil {
		return c.original, c.SourceKind != "payment", nil
	}
	var buyer int64
	var status string
	var paid, refunded decimal.Decimal
	// A callback can already hold the order lock before taking the inviter
	// lock. A payout must defer the reward instead of waiting in reverse order.
	err := affiliateGuardRow(ctx, client, `SELECT user_id,status,amount,COALESCE(refund_amount,0)
        FROM payment_orders WHERE id=$1 FOR SHARE NOWAIT`, []any{*c.SourceOrderID}, &buyer, &status, &paid, &refunded)
	if errors.Is(err, sql.ErrNoRows) {
		return decimal.Zero, false, nil
	}
	if err != nil {
		return decimal.Zero, false, err
	}
	if buyer != c.InviteeID || !paid.IsPositive() {
		return decimal.Zero, false, nil
	}
	switch status {
	case service.OrderStatusCompleted, service.OrderStatusRefundFailed:
		return c.original, true, nil
	case service.OrderStatusRefunded:
		return decimal.Zero, true, nil
	case service.OrderStatusPartiallyRefunded:
		if !refunded.IsPositive() || refunded.GreaterThan(paid) {
			return decimal.Zero, false, nil
		}
		return c.original.Mul(paid.Sub(refunded)).DivRound(paid, 8), true, nil
	default:
		return decimal.Zero, false, nil
	}
}

// Approved and frozen commissions reserve the per-invitee cap. Unreviewed
// candidates do not. A lower cap or a refund cannot inflate an earlier award.
func affiliateCappedAmount(ctx context.Context, client *dbent.Client, c *affiliateCandidate, amount decimal.Decimal) (decimal.Decimal, error) {
	amount = decimal.Min(amount, c.amount)
	var cap decimal.Decimal
	err := affiliateGuardRow(ctx, client, `SELECT value::numeric FROM settings WHERE key=$1`, []any{service.SettingKeyAffiliateRebatePerInviteeCap}, &cap)
	if errors.Is(err, sql.ErrNoRows) {
		cap = c.cap
	} else if err != nil {
		return decimal.Zero, err
	}
	if cap.IsNegative() {
		return decimal.Zero, errors.New("negative affiliate invitee cap")
	}
	// Zero means unlimited. An outage followed by a more generous setting
	// must not enlarge the limit captured for the original source event.
	if c.cap.IsPositive() && (cap.IsZero() || c.cap.LessThan(cap)) {
		cap = c.cap
	}
	if cap.IsZero() {
		return amount, nil
	}
	var used decimal.Decimal
	err = affiliateGuardRow(ctx, client, `SELECT COALESCE(SUM(amount),0) FROM user_affiliate_ledger
        WHERE user_id=$1 AND source_user_id=$2 AND id<>$3 AND action IN ('accrue','reversal')`,
		[]any{c.InviterID, c.InviteeID, c.ID}, &used)
	if err != nil {
		return decimal.Zero, err
	}
	return decimal.Min(amount, cap.Sub(used).Round(8)), nil
}

func affiliateFirstReview(ctx context.Context, client *dbent.Client, c *affiliateCandidate) (bool, error) {
	var trusted bool
	err := affiliateGuardRow(ctx, client, `SELECT EXISTS (
        SELECT 1 FROM user_affiliate_ledger l LEFT JOIN payment_orders o ON o.id=l.source_order_id
        WHERE l.user_id=$1 AND l.id<>$2 AND l.action='accrue' AND l.amount>0 AND l.guard_reversed=0
          AND ((l.guard_reviewed_at IS NOT NULL AND l.guard_status IN ('released','frozen'))
               OR (l.guard_status IS NULL AND l.frozen_until IS NULL AND o.status='COMPLETED'))
          AND ((l.source_order_id IS NULL AND l.guard_source_kind IN ('admin_credit','redeem'))
               OR (o.status='COMPLETED' AND o.user_id=l.source_user_id AND COALESCE(o.refund_amount,0)=0))
        )`, []any{c.InviterID, c.ID}, &trusted)
	return !trusted, err
}

// The inviter row is already locked. For the site limit acquire a transaction
// lock before a separate SELECT, giving READ COMMITTED a fresh snapshot. Never
// count frozen amounts or manual releases toward an automatic release budget.
func affiliateReleaseLimits(ctx context.Context, client *dbent.Client, c *affiliateCandidate, p service.GuardPolicy, amount decimal.Decimal, evidence *service.AffiliateReviewEvidence) ([]string, error) {
	var reasons []string
	if p.SiteLimit24h != nil {
		if _, err := client.ExecContext(ctx, `SELECT pg_advisory_xact_lock(1891961452, 271)`); err != nil {
			return nil, err
		}
	}
	if p.InviterLimit7d != nil {
		var total decimal.Decimal
		err := affiliateGuardRow(ctx, client, `SELECT COALESCE(SUM(amount),0) FROM user_affiliate_ledger
             WHERE user_id=$1 AND guard_reviewed_at IS NULL AND guard_released_at>statement_timestamp()-INTERVAL '168 hours'`, []any{c.InviterID}, &total)
		if err != nil {
			return nil, err
		}
		if total.Add(amount).GreaterThan(decimal.NewFromFloat(*p.InviterLimit7d)) {
			evidence.InviterUsed7d = new(total.InexactFloat64())
			evidence.InviterLimit7d = p.InviterLimit7d
			reasons = append(reasons, "inviter_limit")
		}
	}
	if p.SiteLimit24h != nil {
		var total decimal.Decimal
		err := affiliateGuardRow(ctx, client, `SELECT COALESCE(SUM(amount),0) FROM user_affiliate_ledger
             WHERE guard_reviewed_at IS NULL AND guard_released_at>statement_timestamp()-INTERVAL '24 hours'`, nil, &total)
		if err != nil {
			return nil, err
		}
		if total.Add(amount).GreaterThan(decimal.NewFromFloat(*p.SiteLimit24h)) {
			evidence.SiteUsed24h = new(total.InexactFloat64())
			evidence.SiteLimit24h = p.SiteLimit24h
			reasons = append(reasons, "site_limit")
		}
	}
	return reasons, nil
}

// All callers hold the inviter and ledger row locks. Only this function moves
// a candidate between pending, ordinary frozen and available balances.
func settleAffiliateCandidate(ctx context.Context, client *dbent.Client, c *affiliateCandidate, p service.GuardPolicy, policyErr error, decision *affiliateDecision) error {
	if c.Status == service.AffiliateGuardRejected {
		return nil
	}
	old := *c
	var now time.Time
	if err := affiliateGuardRow(ctx, client, "SELECT clock_timestamp()", nil, &now); err != nil {
		return err
	}
	save := func(status, reason string) error {
		// Retain the risk finding alongside the final decision. A reviewer
		// should still see why the reward was held after a rejection/refund.
		if status == service.AffiliateGuardRejected && (old.Status == service.AffiliateGuardPending || old.ReviewedAt != nil || old.Evidence != nil) && old.Reason != "" && reason != old.Reason {
			reason = old.Reason + "," + reason
		}
		c.Status, c.Reason = status, reason
		return saveAffiliateCandidate(ctx, client, old, c)
	}
	if decision != nil && !decision.approve {
		c.ReviewedBy, c.ReviewedAt, c.ReviewNote, c.approved = &decision.actorID, &now, decision.note, &decision.approve
		return save(service.AffiliateGuardRejected, "manual_rejection")
	}
	var amount decimal.Decimal
	var settled bool
	orderErr := affiliateGuardRead(ctx, client, func() error {
		var err error
		amount, settled, err = affiliateOrderAmount(ctx, client, c)
		return err
	})
	if c.wasReleased() {
		// An unsettled refund temporarily reserves this commission. Successful
		// refunds reverse only the new difference; failure restores the hold.
		c.withheld = decimal.Zero
		if c.mode == "legacy" && orderErr != nil {
			return orderErr
		}
		if orderErr != nil || !settled {
			c.withheld = c.amount.Sub(c.reversed)
		} else if reversal := c.amount.Sub(amount); reversal.GreaterThan(c.reversed) {
			c.reversed = reversal
		}
		if c.reversed.Equal(old.reversed) && c.withheld.Equal(old.withheld) {
			return nil
		}
		if c.reversed.Equal(c.amount) {
			return save(service.AffiliateGuardRejected, "refunded")
		}
		return save(c.Status, c.Reason)
	}
	deferPayment := func(reason string) error {
		if decision != nil {
			return service.ErrAffiliateReviewUnavailable
		}
		// Human review must survive technical outages and retries.
		if old.Status == service.AffiliateGuardPending {
			return nil
		}
		if old.Evidence != nil {
			reason = old.Reason
		}
		return save(service.AffiliateGuardRetry, reason)
	}
	if orderErr != nil {
		return deferPayment("risk_unavailable")
	}
	if !settled {
		return deferPayment("order_unsettled")
	}
	if !amount.IsPositive() {
		return save(service.AffiliateGuardRejected, "refunded")
	}
	if policyErr != nil {
		return deferPayment("risk_unavailable")
	}
	if c.InviteeID <= 0 || c.InviteeID == c.InviterID {
		return save(service.AffiliateGuardRejected, "invalid_relation")
	}
	if c.Status != service.AffiliateGuardPending && c.ReviewedAt == nil {
		c.mode = p.Mode
	}
	if p.Mode == "enforce" && ((c.SourceKind == "redeem" && !p.AllowRedeem) || (c.SourceKind == "admin_credit" && !p.AllowAdminCredit)) {
		return save(service.AffiliateGuardRejected, "source_disabled")
	}
	mature := c.FrozenUntil == nil || !c.FrozenUntil.After(now)
	approved := decision != nil || c.approved != nil && *c.approved
	var reasons []string
	err := affiliateGuardRead(ctx, client, func() error {
		var err error
		amount, err = affiliateCappedAmount(ctx, client, c, amount)
		if err != nil || !amount.IsPositive() || approved || c.Status == service.AffiliateGuardPending {
			return err
		}
		reasons, err = affiliateReviewReasons(ctx, client, c, p, amount, mature, now)
		return err
	})
	if err != nil {
		return deferPayment("risk_unavailable")
	}
	if !amount.IsPositive() {
		return save(service.AffiliateGuardRejected, "cap_exhausted")
	}
	c.amount = amount
	if c.Status == service.AffiliateGuardPending && decision == nil {
		if amount.Equal(old.amount) {
			return nil
		}
		return save(c.Status, c.Reason)
	}
	if decision != nil {
		c.ReviewedBy, c.ReviewedAt, c.ReviewNote, c.approved = &decision.actorID, &now, decision.note, &decision.approve
	}
	if !approved {
		if len(reasons) > 0 || c.Evidence == nil {
			c.Reason = strings.Join(reasons, ",")
		}
		if p.Mode == "enforce" && len(reasons) > 0 {
			return save(service.AffiliateGuardPending, c.Reason)
		}
	}
	if !mature {
		return save(service.AffiliateGuardFrozen, c.Reason)
	}
	// The site lock may have waited. Record the actual release instant, not
	// the start of the transaction or the timestamp of the source payment.
	var released time.Time
	if err := affiliateGuardRow(ctx, client, "SELECT clock_timestamp()", nil, &released); err != nil {
		return fmt.Errorf("timestamp affiliate release: %w", err)
	}
	c.ReleasedAt = &released
	return save(service.AffiliateGuardReleased, c.Reason)
}

func affiliateReviewReasons(ctx context.Context, client *dbent.Client, c *affiliateCandidate, p service.GuardPolicy, amount decimal.Decimal, mature bool, now time.Time) ([]string, error) {
	if p.Mode == "off" {
		return nil, nil
	}
	evidence := &service.AffiliateReviewEvidence{Version: 1, Mode: p.Mode, WindowDays: p.WindowDays, EvaluatedAt: now}
	var reasons []string
	if c.key == "" && c.SourceOrderID == nil {
		reasons = append(reasons, "source_missing")
	}
	if (c.SourceKind == "redeem" && !p.AllowRedeem) || (c.SourceKind == "admin_credit" && !p.AllowAdminCredit) {
		reasons = append(reasons, "source_disabled")
	}
	if p.ReviewFirst {
		first, err := affiliateFirstReview(ctx, client, c)
		if err != nil {
			return nil, err
		}
		if first {
			reasons = append(reasons, "first_review")
		}
	}
	if p.ReviewSharedDevice || p.ReviewRefundCluster {
		signals, err := service.AffiliateGuardSignals(ctx, client, p, c.InviterID, c.InviteeID, evidence)
		if err != nil {
			return nil, err
		}
		reasons = append(reasons, signals...)
	}
	if mature {
		exceeded, err := affiliateReleaseLimits(ctx, client, c, p, amount, evidence)
		if err != nil {
			return nil, err
		}
		reasons = append(reasons, exceeded...)
	}
	if len(reasons) > 0 {
		c.Evidence = evidence
	}
	return reasons, nil
}
