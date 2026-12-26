package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"entgo.io/ent/dialect"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/paymentauditlog"
	"github.com/Wei-Shaw/sub2api/ent/paymentorder"
)

const (
	affiliateRebateQueued     = "AFFILIATE_REBATE_QUEUED"
	affiliateRefundQueued     = "AFFILIATE_REFUND_QUEUED"
	affiliateRefundReconciled = "AFFILIATE_REFUND_RECONCILED"
	affiliateEventBatch       = 20

	// Safe, stable reason codes for administrator reconciliation. No provider
	// errors, user-supplied values, or guessed amounts enter this field.
	AffiliateSourceHistoricalSettingsChanged = "historical_settings_changed"
	AffiliateSourceHistoricalTermsChanged    = "historical_terms_changed"
)

// A source is queued in the same transaction as the balance credit/order.
// A complete quote never needs re-pricing after a configuration change. On a
// failed lookup, persist any known settings so a retry cannot raise the rate.
type affiliateSourceSnapshot struct {
	UserID               int64
	BaseAmount           float64
	OccurredAt           time.Time
	Settings             map[string]string      `json:",omitempty"`
	Quote                *AffiliateGuardAccrual `json:",omitempty"`
	Status               string                 `json:",omitempty"`
	ReconciliationReason string                 `json:"reconciliation_reason,omitempty"`
}

func (s *AffiliateService) prepareAffiliateSource(ctx context.Context, kind string, userID int64, amount float64) *affiliateSourceSnapshot {
	source := &affiliateSourceSnapshot{UserID: userID, BaseAmount: amount, OccurredAt: time.Now()}
	lookupCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	settings, err := s.affiliateSourceSettings(lookupCtx)
	if err == nil {
		source.Settings = settings
		err = source.quote(lookupCtx, s, kind)
	}
	if err != nil {
		slog.Warn("affiliate quote deferred", "kind", kind, "user_id", userID, "error", err)
	}
	return source
}

func (src *affiliateSourceSnapshot) quote(ctx context.Context, svc *AffiliateService, kind string) error {
	req := AffiliateGuardAccrual{SourceKind: kind}
	status, err := svc.quoteInviteRebate(ctx, src.UserID, src.BaseAmount, &req, src.Settings, src.OccurredAt)
	if err != nil {
		return err
	}
	src.Quote, src.Status, src.Settings = &req, status, nil
	return nil
}

// The caller holds the funding row lock. Historical APPLIED/SKIPPED records
// are terminal, including pre-rollout baseline rows.
func queueAffiliateEvent(ctx context.Context, client *dbent.Client, key, action string, source *affiliateSourceSnapshot) (bool, error) {
	actions := []string{affiliateRebateQueued, "AFFILIATE_REBATE_APPLIED", "AFFILIATE_REBATE_SKIPPED", "AFFILIATE_REBATE_PENDING", "AFFILIATE_REBATE_REJECTED"}
	if action == affiliateRefundQueued {
		actions = []string{affiliateRefundQueued, affiliateRefundReconciled}
	}
	exists, err := client.PaymentAuditLog.Query().Where(paymentauditlog.OrderIDEQ(key), paymentauditlog.ActionIn(actions...)).Exist(ctx)
	if err != nil || exists {
		return false, err
	}
	detail, err := json.Marshal(source)
	if err != nil {
		return false, err
	}
	err = client.PaymentAuditLog.Create().SetOrderID(key).SetAction(action).SetDetail(string(detail)).SetOperator("system").Exec(ctx)
	return err == nil, err
}

func (s *AffiliateService) tryAffiliateEvent(ctx context.Context, client *dbent.Client, key, action string) {
	workCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := s.processAffiliateEvent(workCtx, client, key, action); err != nil {
		slog.Warn("affiliate event deferred", "source", key, "action", action, "error", err)
	}
}

func affiliateSourceChanged(ctx context.Context, client *dbent.Client, query string, args ...any) (bool, error) {
	rows, err := client.QueryContext(ctx, query, args...)
	if err != nil {
		return false, err
	}
	changed := rows.Next()
	if err := rows.Close(); err != nil {
		return false, err
	}
	return changed, rows.Err()
}

// Finish an incomplete quote outside the ledger transaction. A successful
// retry must fix the quote even if the subsequent ledger write also fails.
func (s *AffiliateService) loadAffiliateSnapshot(ctx context.Context, client *dbent.Client, query *dbent.PaymentAuditLogQuery, kind string) (*affiliateSourceSnapshot, error) {
	event, err := query.Only(ctx)
	if dbent.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var src affiliateSourceSnapshot
	if err := json.Unmarshal([]byte(event.Detail), &src); err != nil {
		return nil, err
	}
	if src.UserID <= 0 || src.BaseAmount <= 0 || src.OccurredAt.IsZero() {
		return nil, errors.New("invalid affiliate funding snapshot")
	}
	if src.ReconciliationReason != "" {
		return nil, nil // a new quote cannot recover the missing historical terms
	}
	if src.Quote != nil {
		return &src, nil
	}
	// A reconciliation marker must preserve the evidence from funding, never
	// replace it with a just-read setting or a synthetic zero-rate quote.
	original := src
	if src.Settings == nil {
		src.Settings, err = s.affiliateSourceSettings(ctx)
		if err != nil {
			return nil, err
		}
		if client.Driver().Dialect() == dialect.Postgres {
			changed, err := affiliateSourceChanged(ctx, client, `SELECT 1 FROM affiliate_source_setting_changes
				WHERE changed_at > $1 AND ($2 OR setting_key <> $3) LIMIT 1`, src.OccurredAt, kind == "admin_credit", SettingKeyAffiliateAdminRechargeEnabled)
			if err != nil {
				return nil, err
			}
			if changed {
				original.ReconciliationReason = AffiliateSourceHistoricalSettingsChanged
				return saveAffiliateSnapshot(ctx, client, event, original)
			}
		}
	}
	if err := src.quote(ctx, s, kind); err != nil {
		return nil, err
	}
	// A new zero rate or a removed invitation can make the current quote look
	// ineligible. Check those changes before persisting a terminal skip too.
	if client.Driver().Dialect() == dialect.Postgres {
		changed, err := affiliateSourceChanged(ctx, client, `SELECT 1 FROM user_affiliates
			WHERE user_id IN ($1,$2) AND guard_terms_changed_at > $3 LIMIT 1`, src.UserID, src.Quote.InviterID, src.OccurredAt)
		if err != nil {
			return nil, err
		}
		if changed {
			original.ReconciliationReason = AffiliateSourceHistoricalTermsChanged
			return saveAffiliateSnapshot(ctx, client, event, original)
		}
	}
	return saveAffiliateSnapshot(ctx, client, event, src)
}

func saveAffiliateSnapshot(ctx context.Context, client *dbent.Client, event *dbent.PaymentAuditLog, src affiliateSourceSnapshot) (*affiliateSourceSnapshot, error) {
	raw, err := json.Marshal(src)
	if err != nil {
		return nil, err
	}
	n, err := client.PaymentAuditLog.Update().Where(paymentauditlog.IDEQ(event.ID), paymentauditlog.ActionEQ(event.Action), paymentauditlog.DetailEQ(event.Detail)).SetDetail(string(raw)).Save(ctx)
	if err != nil || n != 1 {
		return nil, err // another worker completed or cancelled this event
	}
	if src.ReconciliationReason != "" {
		return nil, fmt.Errorf("affiliate reconciliation required: %s", src.ReconciliationReason)
	}
	return &src, nil
}

func parseAffiliateSourceKey(key string) (string, int64, error) {
	kind, ref, scoped := strings.Cut(key, ":")
	if !scoped {
		kind, ref = "payment", key
	} else if kind != "redeem" && kind != "admin_credit" {
		return "", 0, errors.New("unknown affiliate source")
	}
	id, err := strconv.ParseInt(ref, 10, 64)
	if err != nil || id <= 0 || strconv.FormatInt(id, 10) != ref {
		return "", 0, errors.New("invalid affiliate source ID")
	}
	return kind, id, nil
}

func (s *AffiliateService) processAffiliateEvent(ctx context.Context, client *dbent.Client, key, action string) error {
	kind, id, err := parseAffiliateSourceKey(key)
	if err != nil {
		return err
	}
	lookup := func(c *dbent.Client) *dbent.PaymentAuditLogQuery {
		return c.PaymentAuditLog.Query().Where(paymentauditlog.OrderIDEQ(key), paymentauditlog.ActionEQ(action))
	}
	var src *affiliateSourceSnapshot
	if action == affiliateRebateQueued {
		src, err = s.loadAffiliateSnapshot(ctx, client, lookup(client), kind)
		if err != nil || src == nil {
			return err
		}
	}
	tx, err := client.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	ctx = dbent.NewTxContext(ctx, tx)
	var order *dbent.PaymentOrder
	if kind == "payment" {
		query := tx.PaymentOrder.Query().Where(paymentorder.IDEQ(id))
		if client.Driver().Dialect() == dialect.Postgres {
			query.ForUpdate()
		}
		order, err = query.Only(ctx)
		if err != nil {
			return err
		}
	}
	q := lookup(tx.Client())
	if client.Driver().Dialect() == dialect.Postgres {
		q.ForUpdate()
	}
	event, err := q.Only(ctx)
	if dbent.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var finalAction string
	var detail []byte
	switch action {
	case affiliateRefundQueued:
		if order == nil {
			return errors.New("missing affiliate refund order")
		}
		if err := s.ReconcileAffiliateOrder(ctx, id); err != nil {
			return err
		}
		finalAction = affiliateRefundReconciled
	case affiliateRebateQueued:
		req := *src.Quote
		req.SourceID = strconv.FormatInt(id, 10)
		req.OccurredAt = src.OccurredAt
		if req.SourceKind != kind || (src.Status == "" && req.InviteeID != src.UserID) {
			return errors.New("inconsistent affiliate funding snapshot")
		}
		if order != nil {
			if order.UserID != src.UserID || affiliateRebateBaseAmount(order) != src.BaseAmount {
				return errors.New("affiliate order funding changed")
			}
			req.SourceOrderID = &order.ID
			switch order.Status {
			case OrderStatusRefunded:
				src.Status = AffiliateGuardRejected
			case OrderStatusCompleted, OrderStatusRefundFailed, OrderStatusPartiallyRefunded:
			default:
				return nil // refund in flight
			}
		}
		result := &AffiliateGuardResult{Status: src.Status}
		if src.Status == "" {
			result, err = s.AccrueGuardedQuota(ctx, req)
			if err != nil {
				return err
			}
		}
		switch result.Status {
		case "applied", AffiliateGuardReleased:
			finalAction = "AFFILIATE_REBATE_APPLIED"
		case AffiliateGuardPending, AffiliateGuardFrozen, AffiliateGuardRetry:
			finalAction = "AFFILIATE_REBATE_PENDING"
		case AffiliateGuardRejected:
			finalAction = "AFFILIATE_REBATE_REJECTED"
		case AffiliateGuardSkipped:
			finalAction = "AFFILIATE_REBATE_SKIPPED"
		default:
			return fmt.Errorf("unknown affiliate state: %q", result.Status)
		}
		detail, err = json.Marshal(map[string]any{"baseAmount": src.BaseAmount, "rebateAmount": result.Amount, "status": result.Status, "reviewID": result.ID})
		if err != nil {
			return err
		}
	default:
		return errors.New("unknown affiliate payment event")
	}
	updated, err := tx.PaymentAuditLog.Update().Where(paymentauditlog.IDEQ(event.ID), paymentauditlog.ActionEQ(action)).SetAction(finalAction).SetDetail(string(detail)).Save(ctx)
	if err != nil {
		return err
	}
	if updated != 1 {
		return errors.New("lost affiliate event claim")
	}
	return tx.Commit()
}

// Advance the cursor even on failure: a permanently unavailable order must
// not starve all later orders. When caught up, revisit any earlier failures.
func (s *PaymentOrderExpiryService) retryAffiliatePaymentEvents(ctx context.Context) error {
	svc := s.paymentSvc
	if svc == nil || svc.affiliateService == nil || svc.entClient == nil {
		return nil
	}
	events, err := svc.entClient.PaymentAuditLog.Query().Where(
		paymentauditlog.ActionIn(affiliateRebateQueued, affiliateRefundQueued),
		paymentauditlog.Not(paymentauditlog.DetailContains(`"reconciliation_reason"`)),
		paymentauditlog.IDGT(s.affiliateCursor),
	).Order(dbent.Asc(paymentauditlog.FieldID)).Limit(affiliateEventBatch).All(ctx)
	if err != nil {
		return err
	}
	for _, event := range events {
		if err := ctx.Err(); err != nil {
			return err
		}
		s.affiliateCursor = event.ID
		svc.affiliateService.tryAffiliateEvent(ctx, svc.entClient, event.OrderID, event.Action)
	}
	if len(events) < affiliateEventBatch {
		s.affiliateCursor = 0
	}
	return nil
}
