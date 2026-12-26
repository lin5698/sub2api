package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

var _ service.AffiliatePayoutRepository = (*affiliateRepository)(nil)

// The caller has locked the inviter through thawFrozenQuotaTx. A legacy
// one-step withdrawal cannot duplicate an outstanding offline payment.
func checkAffiliatePayoutAvailable(ctx context.Context, client *dbent.Client, userID int64) error {
	var pending bool
	if err := affiliateGuardRow(ctx, client, `SELECT EXISTS(SELECT 1 FROM user_affiliate_ledger
     WHERE user_id=$1 AND action='payout_reserved')`, []any{userID}, &pending); err != nil {
		return err
	}
	if pending {
		return service.ErrAffiliatePayoutConflict
	}
	return nil
}

const payoutSelect = `SELECT l.id,l.user_id,l.amount,
    CASE l.action WHEN 'payout_reserved' THEN 'reserved' WHEN 'withdraw' THEN 'paid'
                  WHEN 'payout_cancelled' THEN 'cancelled' END,
    l.payout_created_by,l.payout_reserved_at,l.payout_decided_by,l.payout_decided_at,
    (l.action='payout_reserved' AND (a.aff_quota<0 OR u.deleted_at IS NOT NULL))
    FROM user_affiliate_ledger l JOIN user_affiliates a ON a.user_id=l.user_id
    JOIN users u ON u.id=l.user_id
    WHERE l.payout_reserved_at IS NOT NULL AND `

func readPayout(ctx context.Context, client *dbent.Client, condition string, args ...any) (*service.AffiliatePayout, error) {
	var p service.AffiliatePayout
	err := affiliateGuardRow(ctx, client, payoutSelect+condition, args, &p.ID, &p.UserID, &p.Amount, &p.Status, &p.CreatedBy, &p.CreatedAt, &p.DecidedBy, &p.DecidedAt, &p.PayoutBlocked)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrAffiliatePayoutNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read affiliate payout: %w", err)
	}
	return &p, nil
}

func (r *affiliateRepository) ListAffiliatePayouts(ctx context.Context, userID int64) ([]service.AffiliatePayout, error) {
	items := []service.AffiliatePayout{}
	err := r.withTx(ctx, func(ctx context.Context, client *dbent.Client) error {
		if _, err := thawFrozenQuotaTx(ctx, client, userID); err != nil {
			return err
		}
		p, err := readPayout(ctx, client, `l.user_id=$1 AND l.action='payout_reserved'`, userID)
		if errors.Is(err, service.ErrAffiliatePayoutNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		items = append(items, *p)
		return nil
	})
	return items, err
}

func (r *affiliateRepository) ReserveAffiliatePayout(ctx context.Context, userID, actorID int64, amount float64, operationID string) (*service.AffiliatePayout, error) {
	var result *service.AffiliatePayout
	var denied error
	err := r.withTx(ctx, func(ctx context.Context, client *dbent.Client) error {
		// Same lock order as the legacy withdrawal: operation ID first, then inviter.
		id, claimed, err := claimAffiliateWithdrawLedger(ctx, client, userID, amount, operationID)
		if err != nil {
			return err
		}
		if _, err = thawFrozenQuotaTx(ctx, client, userID); err != nil {
			return err
		}
		if !claimed {
			result, err = readPayout(ctx, client, `l.operation_id=$1 AND l.user_id=$2 AND l.amount=$3`, operationID, userID, amount)
			if errors.Is(err, service.ErrAffiliatePayoutNotFound) {
				var exists bool
				if err := affiliateGuardRow(ctx, client, `SELECT EXISTS(SELECT 1 FROM user_affiliate_ledger WHERE operation_id=$1)`, []any{operationID}, &exists); err != nil {
					return err
				}
				if !exists {
					return service.ErrAffiliateQuotaInsufficient
				}
				return service.ErrIdempotencyKeyConflict
			}
			if err != nil {
				return err
			}
			result.Replayed = true
			return nil
		}
		// Keep any refund reconciliation even when the reservation itself is denied.
		releaseClaim := func(reason error) error {
			denied = reason
			_, err := client.ExecContext(ctx, `DELETE FROM user_affiliate_ledger WHERE id=$1 AND action='withdraw'`, id)
			return err
		}
		if err = checkAffiliatePayoutAvailable(ctx, client, userID); err != nil {
			if errors.Is(err, service.ErrAffiliatePayoutConflict) {
				return releaseClaim(err)
			}
			return err
		}
		res, err := client.ExecContext(ctx, `UPDATE user_affiliates SET aff_quota=aff_quota-$1,updated_at=clock_timestamp()
      WHERE user_id=$2 AND aff_quota>=$1 AND EXISTS(SELECT 1 FROM users WHERE id=$2 AND deleted_at IS NULL)`, amount, userID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return releaseClaim(service.ErrAffiliateQuotaInsufficient)
		}
		_, err = client.ExecContext(ctx, `UPDATE user_affiliate_ledger SET action='payout_reserved',payout_created_by=$2,
     payout_reserved_at=clock_timestamp(),updated_at=clock_timestamp() WHERE id=$1`, id, actorID)
		if err != nil {
			return err
		}
		result, err = readPayout(ctx, client, "l.id=$1", id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, denied
}

func (r *affiliateRepository) DecideAffiliatePayout(ctx context.Context, userID, id, actorID int64, decision string) (*service.AffiliatePayout, error) {
	var result *service.AffiliatePayout
	var denied error
	err := r.withTx(ctx, func(ctx context.Context, client *dbent.Client) error {
		if _, err := thawFrozenQuotaTx(ctx, client, userID); err != nil {
			return err
		}
		p, err := readPayout(ctx, client, `l.id=$1 AND l.user_id=$2 FOR UPDATE OF l`, id, userID)
		if err != nil {
			return err
		}
		if p.Status != service.AffiliatePayoutReserved {
			if p.Status != decision {
				return service.ErrAffiliatePayoutConflict
			}
			p.Replayed = true
			result = p
			return nil
		}
		action := "withdraw"
		switch decision {
		case service.AffiliatePayoutCancelled:
			action = "payout_cancelled"
			// Use the exact ledger amount, not a value round-tripped through the UI.
			_, err = client.ExecContext(ctx, `UPDATE user_affiliates a SET aff_quota=a.aff_quota+l.amount,updated_at=clock_timestamp()
      FROM user_affiliate_ledger l WHERE l.id=$1 AND a.user_id=l.user_id`, id)
			if err != nil {
				return err
			}
		case service.AffiliatePayoutPaid:
			if p.PayoutBlocked {
				denied = service.ErrAffiliatePayoutBlocked
				return nil
			}
		default:
			return service.ErrAffiliatePayoutInvalid
		}
		// The money left available quota on reservation. Confirmation only records
		// a withdrawal and its current snapshot; it must never debit quota again.
		_, err = client.ExecContext(ctx, `UPDATE user_affiliate_ledger l SET action=$2,payout_decided_by=$3,
     payout_decided_at=statement_timestamp(),updated_at=statement_timestamp(),
     created_at=CASE WHEN $2::varchar='withdraw' THEN statement_timestamp() ELSE l.created_at END,
     balance_after=u.balance,aff_quota_after=a.aff_quota,aff_frozen_quota_after=a.aff_frozen_quota,
     aff_history_quota_after=a.aff_history_quota FROM user_affiliates a JOIN users u ON u.id=a.user_id
     WHERE l.id=$1 AND a.user_id=l.user_id`, id, action, actorID)
		if err != nil {
			return err
		}
		result, err = readPayout(ctx, client, "l.id=$1", id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, denied
}
