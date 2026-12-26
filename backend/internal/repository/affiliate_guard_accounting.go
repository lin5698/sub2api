package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
)

// Legacy releases have no trustworthy release timestamp. Keep it NULL rather
// than inventing one and consuming a present-day automatic release budget.
func (c affiliateCandidate) wasReleased() bool {
	return c.Status == service.AffiliateGuardReleased || c.ReleasedAt != nil || c.reversed.IsPositive()
}

// Calculate the difference between the old and new positions. After a payout a
// reversal may leave a negative commission balance; it offsets future rewards
// and never debits the user's independently purchased balance.
func (c affiliateCandidate) balances() (available, frozen, history decimal.Decimal) {
	if c.wasReleased() {
		net := c.amount.Sub(c.reversed)
		return net.Sub(c.withheld), c.withheld, net
	}
	if c.Status == service.AffiliateGuardFrozen {
		return decimal.Zero, c.amount, c.amount
	}
	return decimal.Zero, decimal.Zero, decimal.Zero
}

func saveAffiliateCandidate(ctx context.Context, client *dbent.Client, old affiliateCandidate, c *affiliateCandidate) error {
	var evidence *string
	if c.Evidence != nil && c.Evidence != old.Evidence {
		raw, err := json.Marshal(c.Evidence)
		if err != nil {
			return fmt.Errorf("encode affiliate review evidence: %w", err)
		}
		evidence = new(string(raw))
	}
	wasAvailable, wasFrozen, wasHistory := old.balances()
	available, frozen, history := c.balances()
	if !available.Equal(wasAvailable) || !frozen.Equal(wasFrozen) || !history.Equal(wasHistory) {
		_, err := client.ExecContext(ctx, `UPDATE user_affiliates SET aff_quota=aff_quota+$1,
            aff_frozen_quota=aff_frozen_quota+$2,aff_history_quota=aff_history_quota+$3,
            updated_at=clock_timestamp() WHERE user_id=$4`,
			available.Sub(wasAvailable), frozen.Sub(wasFrozen), history.Sub(wasHistory), c.InviterID)
		if err != nil {
			return fmt.Errorf("apply affiliate balance change: %w", err)
		}
	}
	if c.reversed.GreaterThan(old.reversed) {
		_, err := client.ExecContext(ctx, `INSERT INTO user_affiliate_ledger
            (user_id,source_user_id,source_order_id,action,amount,guard_reason)
            VALUES($1,$2,$3,'reversal',$4,'refunded')`, c.InviterID, nullableInt64Arg(&c.InviteeID), c.SourceOrderID, old.reversed.Sub(c.reversed))
		if err != nil {
			return fmt.Errorf("record affiliate reversal: %w", err)
		}
	}
	c.action = "guard_candidate"
	if c.Status == service.AffiliateGuardFrozen || c.wasReleased() {
		c.action = "accrue"
	}
	_, err := client.ExecContext(ctx, `UPDATE user_affiliate_ledger SET action=$2,amount=$3,
        guard_status=$4,guard_reason=NULLIF($5,''),guard_reversed=$6,guard_withheld=$7,
        guard_released_at=$8,guard_reviewed_at=$9,guard_reviewed_by=$10,guard_review_note=NULLIF($11,''),
        guard_approved=$12,guard_policy_mode=$13,guard_frozen_until=$14,frozen_until=NULL,
        guard_original_amount=COALESCE(guard_original_amount,$15),guard_source_kind=$16,
        guard_evidence=COALESCE($17::jsonb,guard_evidence),updated_at=clock_timestamp()
        WHERE id=$1`, c.ID, c.action, c.amount, c.Status, c.Reason, c.reversed, c.withheld, c.ReleasedAt, c.ReviewedAt, c.ReviewedBy, c.ReviewNote, c.approved, c.mode, c.FrozenUntil, c.original, c.SourceKind, evidence)
	if err != nil {
		return fmt.Errorf("save affiliate decision: %w", err)
	}
	c.setReviewAmounts()
	var auditKey string
	if c.SourceOrderID != nil {
		auditKey = strconv.FormatInt(*c.SourceOrderID, 10)
	} else if c.key != "" && (c.SourceKind == "redeem" || c.SourceKind == "admin_credit") {
		auditKey = c.SourceKind + ":" + c.key
	}
	if auditKey != "" && (c.Status == service.AffiliateGuardReleased || c.Status == service.AffiliateGuardRejected) {
		action := "AFFILIATE_REBATE_APPLIED"
		if c.Status == service.AffiliateGuardRejected {
			action = "AFFILIATE_REBATE_REJECTED"
		}
		_, err = client.ExecContext(ctx, `UPDATE payment_audit_logs SET action=$2,
            detail=(COALESCE(NULLIF(detail,''),'{}')::jsonb||jsonb_build_object('rebateAmount',$3::numeric,'reviewID',$4::bigint,'status',$5::text))::text
            WHERE order_id=$1 AND action='AFFILIATE_REBATE_PENDING'`, auditKey, action, c.Amount, c.ID, c.Status)
		if err != nil {
			return fmt.Errorf("settle affiliate payment audit: %w", err)
		}
	}
	return nil
}
