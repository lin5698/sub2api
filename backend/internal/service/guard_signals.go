package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
)

// AffiliateGuardSignals deliberately starts with this invitee's successful
// authentication history, not the IP used to call the payment endpoint. Only
// invitees of the same inviter that directly shared a browser are considered.
// A popular referral link or an office network alone is not a risk signal.
func AffiliateGuardSignals(ctx context.Context, client *dbent.Client, policy GuardPolicy, inviterID, inviteeID int64, evidence *AffiliateReviewEvidence) ([]string, error) {
	if policy.Mode == "off" || (!policy.ReviewSharedDevice && !policy.ReviewRefundCluster) {
		return nil, nil
	}
	if client == nil || inviterID <= 0 || inviteeID <= 0 || policy.WindowDays < 1 || policy.WindowDays > 90 || evidence == nil || evidence.EvaluatedAt.IsZero() {
		return nil, errors.New("invalid affiliate guard context")
	}
	now := evidence.EvaluatedAt
	since := now.Add(-time.Duration(policy.WindowDays) * 24 * time.Hour)
	// Two distinct, actually refunded peer accounts on a directly shared device
	// in the last day are stronger evidence than repeated refund attempts by one
	// account. Do not expand transitively across every user of a shared device.
	rows, err := client.QueryContext(ctx, `
 WITH devices AS (
   SELECT device_hash, last_login_at FROM guard_device_accounts
    WHERE user_id=$1 AND last_login_at BETWEEN $3 AND $9
 ), shared AS (
   SELECT a.last_login_at AS inviter_login, d.last_login_at AS invitee_login
     FROM devices d JOIN guard_device_accounts a USING(device_hash)
    WHERE $4::boolean AND a.user_id=$2 AND a.last_login_at BETWEEN $3 AND $9
    ORDER BY LEAST(a.last_login_at,d.last_login_at) DESC, a.last_login_at DESC, d.last_login_at DESC LIMIT 1
 ), cluster AS (
   SELECT count(DISTINCT a.user_id) AS peers, MAX(p.refund_at) AS latest
   FROM devices d JOIN guard_device_accounts a USING(device_hash)
   JOIN user_affiliates u ON u.user_id=a.user_id AND u.inviter_id=$2
   JOIN payment_orders p ON p.user_id=a.user_id
   WHERE $5::boolean AND a.user_id<>$1 AND a.user_id<>$2 AND a.last_login_at BETWEEN $3 AND $9
     AND p.refund_at BETWEEN $6 AND $9 AND p.refund_amount>0 AND p.status IN ($7,$8)
   GROUP BY d.device_hash HAVING count(DISTINCT a.user_id)>=2
   ORDER BY peers DESC, latest DESC LIMIT 1
 )
 SELECT s.inviter_login, s.invitee_login, COALESCE(c.peers,0), c.latest
 FROM (SELECT 1) anchor LEFT JOIN shared s ON TRUE LEFT JOIN cluster c ON TRUE`,
		inviteeID, inviterID, since, policy.ReviewSharedDevice, policy.ReviewRefundCluster, now.Add(-24*time.Hour), OrderStatusRefunded, OrderStatusPartiallyRefunded, now)
	if err != nil {
		return nil, fmt.Errorf("query affiliate guard signals: %w", err)
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, errors.New("missing affiliate guard result")
	}
	if err := rows.Scan(&evidence.InviterLoginAt, &evidence.InviteeLoginAt, &evidence.RefundedPeers, &evidence.LastRefundAt); err != nil {
		return nil, err
	}
	var reasons []string
	if evidence.InviterLoginAt != nil {
		reasons = append(reasons, "shared_device")
	}
	if evidence.RefundedPeers > 0 {
		reasons = append(reasons, "refund_cluster")
	}
	return reasons, rows.Close()
}
