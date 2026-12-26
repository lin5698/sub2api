package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"entgo.io/ent/dialect"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
)

var _ service.AffiliateGuardRepository = (*affiliateRepository)(nil)

// A non-nil guard_status distinguishes managed accruals from legacy ledger rows.
// Pending (human) and retry (technical) candidates are not booked as an accrual.
const affiliateReviewColumns = `id, user_id, COALESCE(source_user_id, 0),
    COALESCE(guard_source_kind, 'legacy'), source_order_id, amount,
    COALESCE(guard_status, CASE WHEN frozen_until IS NULL THEN 'released' ELSE 'frozen' END), COALESCE(guard_reason, ''), created_at,
    COALESCE(guard_frozen_until, frozen_until), guard_reviewed_at,
    guard_reviewed_by, COALESCE(guard_review_note, ''), guard_released_at,
    COALESCE(guard_original_amount, amount), COALESCE(guard_invitee_cap, 0),
    guard_reversed, guard_withheld, COALESCE(guard_policy_mode,'off'),
    action, COALESCE(guard_source_key, ''), guard_approved, guard_evidence`

type affiliateCandidate struct {
	service.AffiliateReview
	amount, original, cap, reversed, withheld decimal.Decimal
	mode, action, key                         string
	approved                                  *bool
}

func readAffiliateCandidate(rows *sql.Rows) (*affiliateCandidate, error) {
	var c affiliateCandidate
	var evidence []byte
	if err := rows.Scan(&c.ID, &c.InviterID, &c.InviteeID, &c.SourceKind, &c.SourceOrderID, &c.amount,
		&c.Status, &c.Reason, &c.CreatedAt, &c.FrozenUntil, &c.ReviewedAt, &c.ReviewedBy, &c.ReviewNote,
		&c.ReleasedAt, &c.original, &c.cap, &c.reversed, &c.withheld, &c.mode, &c.action, &c.key, &c.approved, &evidence); err != nil {
		return nil, err
	}
	if len(evidence) > 0 {
		if err := json.Unmarshal(evidence, &c.Evidence); err != nil {
			return nil, fmt.Errorf("decode affiliate review evidence: %w", err)
		}
	}
	c.setReviewAmounts()
	return &c, nil
}

// Amount is the net commission, including any temporary hold. A past release
// alone does not mean the whole amount is still available for payout.
func (c *affiliateCandidate) setReviewAmounts() {
	c.Amount = c.amount.Sub(c.reversed).InexactFloat64()
	c.WithheldAmount = c.withheld.InexactFloat64()
	c.ReversedAmount = c.reversed.InexactFloat64()
}

func affiliateGuardRow(ctx context.Context, client *dbent.Client, query string, args []any, dest ...any) error {
	rows, err := client.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return err
		}
		return sql.ErrNoRows
	}
	if err = rows.Scan(dest...); err != nil {
		return err
	}
	return rows.Close()
}

func getAffiliateCandidate(ctx context.Context, client *dbent.Client, id int64) (*affiliateCandidate, error) {
	rows, err := client.QueryContext(ctx, "SELECT "+affiliateReviewColumns+" FROM user_affiliate_ledger WHERE id=$1 FOR UPDATE", id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, service.ErrAffiliateReviewNotFound
	}
	c, err := readAffiliateCandidate(rows)
	if err != nil {
		return nil, err
	}
	return c, rows.Close()
}

func (r *affiliateRepository) ListAffiliateReviews(ctx context.Context, f service.AffiliateReviewFilter) ([]service.AffiliateReview, int64, error) {
	client := clientFromContext(ctx, r.client)
	where := " FROM user_affiliate_ledger WHERE guard_status IS NOT NULL"
	args := []any{}
	if f.Status != "" {
		args = append(args, f.Status)
		where += " AND guard_status=$1"
	}
	if f.InviterID > 0 {
		args = append(args, f.InviterID)
		where += " AND user_id=$" + strconv.Itoa(len(args))
	}
	total, err := queryAffiliateRecordCount(ctx, client, "SELECT COUNT(*)"+where, args...)
	if err != nil {
		return nil, 0, err
	}
	args = append(args, f.PageSize, (f.Page-1)*f.PageSize)
	rows, err := client.QueryContext(ctx, "SELECT "+affiliateReviewColumns+where+fmt.Sprintf(" ORDER BY id DESC LIMIT $%d OFFSET $%d", len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	items := make([]service.AffiliateReview, 0, f.PageSize)
	for rows.Next() {
		entry, err := readAffiliateCandidate(rows)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, entry.AffiliateReview)
	}
	return items, total, rows.Err()
}

func (r *affiliateRepository) GetAffiliateReviewSummary(ctx context.Context, inviterID int64) (*service.AffiliateReviewSummary, error) {
	var summary service.AffiliateReviewSummary
	err := affiliateGuardRow(ctx, clientFromContext(ctx, r.client), `
SELECT COUNT(*) FILTER (WHERE guard_status='pending'),
       COALESCE(SUM(amount) FILTER (WHERE guard_status='pending'),0),
       COUNT(*) FILTER (WHERE guard_status='retry'),
       COALESCE(SUM(amount-guard_reversed) FILTER (WHERE guard_status='retry'),0)
FROM user_affiliate_ledger WHERE user_id=$1 AND guard_status IN ('pending','retry')`,
		[]any{inviterID}, &summary.PendingCount, &summary.PendingAmount, &summary.RetryCount, &summary.RetryAmount)
	if err != nil {
		return nil, err
	}
	return &summary, nil
}

// All funding, approval, reversal and withdrawal flows take the inviter lock
// before inspecting other commissions or reserving the site-wide budget.
func lockAffiliateInviter(ctx context.Context, client *dbent.Client, id int64) error {
	var lockedID int64
	err := affiliateGuardRow(ctx, client, `SELECT user_id FROM user_affiliates WHERE user_id=$1 FOR UPDATE`, []any{id}, &lockedID)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrAffiliateProfileNotFound
	}
	return err
}

func (r *affiliateRepository) AccrueAffiliateGuard(ctx context.Context, req service.AffiliateGuardAccrual) (*service.AffiliateGuardResult, error) {
	if r.client.Driver().Dialect() != dialect.Postgres {
		return service.AccrueLegacyAffiliateQuota(ctx, r, req)
	}
	var result *service.AffiliateGuardResult
	err := r.withTx(ctx, func(txCtx context.Context, client *dbent.Client) error {
		if err := lockAffiliateInviter(txCtx, client, req.InviterID); err != nil {
			return err
		}
		policy, policyErr := affiliatePolicy(txCtx, client)
		if req.SourceOrderID != nil {
			req.SourceKind = "payment"
			req.SourceID = strconv.FormatInt(*req.SourceOrderID, 10)
			// Older accruals have no guard_source_key. Never award an order a
			// second time when it is replayed during an upgrade or rollback.
			var original service.AffiliateGuardResult
			var inviter, invitee int64
			err := affiliateGuardRow(txCtx, client, `SELECT id,user_id,COALESCE(source_user_id,0),amount-guard_reversed,COALESCE(guard_status,'applied')
			    FROM user_affiliate_ledger WHERE source_order_id=$1 AND guard_source_key IS NULL
			    AND (action='accrue' OR guard_status IS NOT NULL) ORDER BY id LIMIT 1`,
				[]any{*req.SourceOrderID}, &original.ID, &inviter, &invitee, &original.Amount, &original.Status)
			if err == nil {
				if inviter != req.InviterID || invitee != req.InviteeID {
					return service.ErrIdempotencyKeyConflict
				}
				result = &original
				return nil
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		if req.SourceKind == "" {
			req.SourceKind = "legacy"
		}
		req.SourceID = strings.TrimSpace(req.SourceID)
		// Stable identities remain unique across mode changes. In particular a
		// callback retried after switching off enforcement cannot bypass review.
		if policyErr == nil && policy.Mode == "off" && req.SourceID == "" {
			var err error
			result, err = service.AccrueLegacyAffiliateQuota(txCtx, r, req)
			return err
		}
		if len(req.SourceID) > 128 || len(req.SourceKind) > 24 {
			return service.ErrAffiliateReviewInvalid
		}
		fundedAt := sql.NullTime{Time: req.OccurredAt, Valid: !req.OccurredAt.IsZero()}
		var id int64
		err := affiliateGuardRow(txCtx, client, `
INSERT INTO user_affiliate_ledger(user_id,source_user_id,source_order_id,action,amount,
    guard_status,guard_source_kind,guard_source_key,guard_original_amount,guard_invitee_cap,guard_frozen_until,guard_policy_mode)
VALUES($1,$2,$3,'guard_candidate',$4,'retry',$5,NULLIF($6,''),$4,$7,
       CASE WHEN $8::integer>0 THEN COALESCE($10::timestamptz,NOW())+make_interval(hours=>$8::integer) END,$9)
ON CONFLICT (guard_source_kind,guard_source_key) WHERE guard_source_key IS NOT NULL DO NOTHING
RETURNING id`, []any{req.InviterID, req.InviteeID, req.SourceOrderID, decimal.NewFromFloat(req.Amount).Round(8), req.SourceKind, req.SourceID, decimal.NewFromFloat(req.PerInviteeCap).Round(8), req.FreezeHours, policy.Mode, fundedAt}, &id)
		if errors.Is(err, sql.ErrNoRows) {
			var inviter, invitee int64
			result = &service.AffiliateGuardResult{}
			err = affiliateGuardRow(txCtx, client, `SELECT id,user_id,COALESCE(source_user_id,0),
                CASE WHEN guard_reason='source_disabled' AND guard_status='rejected' THEN 0 ELSE amount-guard_reversed END,
                CASE WHEN guard_reason='source_disabled' AND guard_status='rejected' THEN 'skipped' ELSE guard_status END
                FROM user_affiliate_ledger WHERE guard_source_kind=$1 AND guard_source_key=$2`,
				[]any{req.SourceKind, req.SourceID}, &result.ID, &inviter, &invitee, &result.Amount, &result.Status)
			if err != nil {
				return err
			}
			if inviter != req.InviterID || invitee != req.InviteeID {
				return service.ErrIdempotencyKeyConflict
			}
			return nil
		}
		if err != nil {
			return fmt.Errorf("reserve affiliate commission: %w", err)
		}
		c, err := getAffiliateCandidate(txCtx, client, id)
		if err != nil {
			return err
		}
		if err = settleAffiliateCandidate(txCtx, client, c, policy, policyErr, nil); err != nil {
			return err
		}
		result = &service.AffiliateGuardResult{ID: c.ID, Amount: c.Amount, Status: c.Status}
		if c.Status == service.AffiliateGuardRejected && c.Reason == "source_disabled" {
			result.Status = service.AffiliateGuardSkipped
			result.Amount = 0
		}
		return nil
	})
	return result, err
}

type affiliateDecision struct {
	actorID int64
	approve bool
	note    string
}

func (r *affiliateRepository) DecideAffiliateReview(ctx context.Context, id, actorID int64, approve bool, note string) (*service.AffiliateReview, error) {
	var out *service.AffiliateReview
	err := r.withTx(ctx, func(txCtx context.Context, client *dbent.Client) error {
		var inviterID int64
		err := affiliateGuardRow(txCtx, client, `SELECT user_id FROM user_affiliate_ledger WHERE id=$1 AND guard_status IS NOT NULL`, []any{id}, &inviterID)
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrAffiliateReviewNotFound
		}
		if err != nil {
			return err
		}
		if err = lockAffiliateInviter(txCtx, client, inviterID); err != nil {
			return err
		}
		c, err := getAffiliateCandidate(txCtx, client, id)
		if err != nil {
			return err
		}
		if c.ReviewedAt != nil {
			if c.ReviewedBy != nil && *c.ReviewedBy == actorID && c.ReviewNote == note && c.approved != nil && *c.approved == approve {
				out = &c.AffiliateReview
				return nil
			}
			return service.ErrAffiliateReviewConflict
		}
		if c.Status != service.AffiliateGuardPending {
			return service.ErrAffiliateReviewConflict
		}
		policy, policyErr := affiliatePolicy(txCtx, client)
		decision := &affiliateDecision{actorID: actorID, approve: approve, note: note}
		if err = settleAffiliateCandidate(txCtx, client, c, policy, policyErr, decision); err != nil {
			return err
		}
		out = &c.AffiliateReview
		return nil
	})
	return out, err
}

func (r *affiliateRepository) ReconcileAffiliateOrder(ctx context.Context, orderID int64) error {
	if r.client.Driver().Dialect() != dialect.Postgres {
		return nil
	}
	return r.withTx(ctx, func(txCtx context.Context, client *dbent.Client) error {
		var id, inviterID int64
		// No backfill: inspect only the order referenced by this event. A
		// pre-upgrade order with ambiguous accruals is not a safe debit target.
		err := affiliateGuardRow(txCtx, client, `SELECT id,user_id FROM user_affiliate_ledger
            WHERE source_order_id=$1 AND (guard_status IS NOT NULL OR action='accrue')
            ORDER BY guard_status IS NULL, id LIMIT 1`, []any{orderID}, &id, &inviterID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err = lockAffiliateInviter(txCtx, client, inviterID); err != nil {
			return err
		}
		c, err := getAffiliateCandidate(txCtx, client, id)
		if err != nil {
			return err
		}
		if c.SourceKind == "legacy" {
			unique, err := verifyLegacyAffiliateOrder(txCtx, client, c)
			if err != nil || !unique {
				return err
			}
			c.SourceKind = "payment"
			c.mode = "legacy"
		}
		policy, policyErr := affiliatePolicy(txCtx, client)
		return settleAffiliateCandidate(txCtx, client, c, policy, policyErr, nil)
	})
}

// The existing ledger identifies both parties. A payment's owner, the current
// invitation relationship and exactly one accrual must all agree. Never infer
// ownership from matching amounts, timestamps or network addresses.
func verifyLegacyAffiliateOrder(ctx context.Context, client *dbent.Client, c *affiliateCandidate) (bool, error) {
	if c.SourceOrderID == nil || c.InviteeID <= 0 || c.InviterID == c.InviteeID {
		return false, nil
	}
	var valid bool
	err := affiliateGuardRow(ctx, client, `SELECT EXISTS(SELECT 1 FROM payment_orders po
        JOIN user_affiliates ua ON ua.user_id=po.user_id
        WHERE po.id=$1 AND po.user_id=$2 AND ua.inviter_id=$3
        AND NOT EXISTS(SELECT 1 FROM user_affiliate_ledger other
            WHERE other.source_order_id=po.id AND other.id<>$4 AND (other.action='accrue' OR other.guard_status IS NOT NULL)))`,
		[]any{*c.SourceOrderID, c.InviteeID, c.InviterID, c.ID}, &valid)
	return valid, err
}

// Retry technical holds and mature frozen rewards in bounded batches. Rotate
// persistently unavailable rows to the back; human reviews are never retried.
func (r *affiliateRepository) RetryGuardedQuota(ctx context.Context, limit int) error {
	if r.client.Driver().Dialect() != dialect.Postgres {
		return nil
	}
	type candidateID struct{ id, inviter int64 }
	rows, err := clientFromContext(ctx, r.client).QueryContext(ctx, `SELECT id,user_id FROM user_affiliate_ledger
        WHERE guard_status='retry' OR (guard_status='frozen' AND guard_frozen_until<=statement_timestamp())
        ORDER BY updated_at,id LIMIT $1`, limit)
	if err != nil {
		return err
	}
	var jobs []candidateID
	for rows.Next() {
		var j candidateID
		if err := rows.Scan(&j.id, &j.inviter); err != nil {
			_ = rows.Close()
			return err
		}
		jobs = append(jobs, j)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	var joined error
	for _, job := range jobs {
		if ctx.Err() != nil {
			return errors.Join(joined, ctx.Err())
		}
		err := r.withTx(ctx, func(txCtx context.Context, client *dbent.Client) error {
			if err := lockAffiliateInviter(txCtx, client, job.inviter); err != nil {
				return err
			}
			c, err := getAffiliateCandidate(txCtx, client, job.id)
			if err != nil {
				return err
			}
			if c.Status != service.AffiliateGuardRetry && c.Status != service.AffiliateGuardFrozen {
				return nil
			}
			policy, policyErr := affiliatePolicy(txCtx, client)
			return settleAffiliateCandidate(txCtx, client, c, policy, policyErr, nil)
		})
		if err != nil {
			joined = errors.Join(joined, fmt.Errorf("retry affiliate ledger %d: %w", job.id, err))
		}
	}
	return joined
}
