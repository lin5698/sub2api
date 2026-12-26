package repository

import (
	"context"
	"errors"
	"fmt"

	"entgo.io/ent/dialect"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
)

// All three exits (lazy thaw, transfer and offline withdrawal) recheck the
// same rows under the same inviter lock as new accruals and manual approvals.
func thawFrozenQuotaTx(ctx context.Context, client *dbent.Client, userID int64) (float64, error) {
	if client.Driver().Dialect() != dialect.Postgres {
		return thawLegacyAffiliateQuota(ctx, client, userID, true)
	}
	if err := lockAffiliateInviter(ctx, client, userID); err != nil {
		if errors.Is(err, service.ErrAffiliateProfileNotFound) {
			return 0, nil
		}
		return 0, err
	}
	p, policyErr := affiliatePolicy(ctx, client)
	var thawed decimal.Decimal
	legacy := policyErr == nil && p.Mode == "off"
	if legacy {
		amount, err := thawLegacyAffiliateQuota(ctx, client, userID, false)
		if err != nil {
			return 0, err
		}
		thawed = decimal.NewFromFloat(amount)
	}
	// Avoid scanning settled rewards separately on every detail page. The join
	// still catches a refund missed by a callback before any payout can proceed.
	rows, err := client.QueryContext(ctx, `SELECT l.id FROM user_affiliate_ledger l
        LEFT JOIN payment_orders o ON o.id=l.source_order_id
        WHERE l.user_id=$1 AND (
          (l.guard_status IS NULL AND (NOT $2 OR l.source_order_id IS NOT NULL) AND l.action='accrue' AND l.frozen_until<=clock_timestamp())
          OR (l.guard_status IS NULL AND l.action='accrue' AND l.frozen_until IS NULL AND
             (o.status IN ('REFUND_REQUESTED','REFUNDING','REFUND_PENDING') OR
              (o.status IN ('REFUNDED','PARTIALLY_REFUNDED') AND EXISTS(
                SELECT 1 FROM payment_audit_logs a WHERE a.order_id=o.id::text AND a.action='AFFILIATE_REFUND_QUEUED'))))
          OR l.guard_status='retry'
          OR (l.guard_status='frozen' AND (l.guard_frozen_until<=clock_timestamp() OR o.status IN ('REFUNDED','PARTIALLY_REFUNDED')))
          OR (l.guard_status='released' AND (l.guard_withheld>0 OR (l.guard_source_kind='payment' AND
              (o.id IS NULL OR o.status NOT IN ('COMPLETED','REFUND_FAILED')))))
        ) ORDER BY l.id`, userID, legacy)
	if err != nil {
		return 0, fmt.Errorf("load affiliate settlement queue: %w", err)
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	for _, id := range ids {
		c, err := getAffiliateCandidate(ctx, client, id)
		if err != nil {
			return 0, err
		}
		if c.SourceOrderID != nil && c.SourceKind == "legacy" {
			verified, err := verifyLegacyAffiliateOrder(ctx, client, c)
			if err != nil {
				return 0, err
			}
			if !verified {
				continue
			}
			c.SourceKind = "payment"
			c.mode = "legacy"
		}
		released := c.wasReleased()
		if err = settleAffiliateCandidate(ctx, client, c, p, policyErr, nil); err != nil {
			return 0, err
		}
		if !released && c.wasReleased() {
			thawed = thawed.Add(c.amount)
		}
	}
	return thawed.InexactFloat64(), nil
}
