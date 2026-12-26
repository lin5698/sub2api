//go:build unit

package service

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/paymentauditlog"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/stretchr/testify/require"
)

type failingAffiliateSourceRepo struct {
	*paymentFulfillmentAffiliateRepoStub
	lookupErr error
}

func (r *failingAffiliateSourceRepo) EnsureUserAffiliate(ctx context.Context, id int64) (*AffiliateSummary, error) {
	if r.lookupErr != nil {
		return nil, r.lookupErr
	}
	return r.paymentFulfillmentAffiliateRepoStub.EnsureUserAffiliate(ctx, id)
}

func TestAffiliateSourceFailureDoesNotFailCompletedSubscription(t *testing.T) {
	ctx := context.Background()
	client := newPaymentConfigServiceTestClient(t)
	ensurePaymentAuditOrderActionUniqueIndex(t, ctx, client)
	order := createPaymentFulfillmentSubscriptionOrder(t, ctx, client, OrderStatusPaid, time.Now())
	inviter := int64(9001)
	repo := &failingAffiliateSourceRepo{
		paymentFulfillmentAffiliateRepoStub: &paymentFulfillmentAffiliateRepoStub{
			inviteeSummary: &AffiliateSummary{UserID: order.UserID, InviterID: &inviter, CreatedAt: time.Now()},
			inviterSummary: &AffiliateSummary{UserID: inviter},
		},
		lookupErr: errors.New("temporary affiliate lookup failure"),
	}
	settingSvc := NewSettingService(&paymentFulfillmentSettingRepoStub{values: map[string]string{
		SettingKeyAffiliateEnabled: "true", SettingKeyAffiliateRebateRate: "15",
	}}, nil)
	subs := newSubscriptionUserSubRepoStub()
	groups := &subscriptionGroupRepoStub{group: &Group{ID: 7, Status: payment.EntityStatusActive, SubscriptionType: SubscriptionTypeSubscription}}
	svc := &PaymentService{
		entClient: client, groupRepo: groups,
		subscriptionSvc:  NewSubscriptionService(groups, subs, nil, nil, nil),
		affiliateService: NewAffiliateService(repo, settingSvc, nil, nil),
	}
	require.NoError(t, svc.ExecuteSubscriptionFulfillment(ctx, order.ID))
	stored, err := client.PaymentOrder.Get(ctx, order.ID)
	require.NoError(t, err)
	require.Equal(t, OrderStatusCompleted, stored.Status)
	require.Len(t, repo.accrueCalls, 0)
	queued, err := client.PaymentAuditLog.Query().Where(paymentauditlog.OrderIDEQ(strconv.FormatInt(order.ID, 10)), paymentauditlog.ActionEQ("AFFILIATE_REBATE_QUEUED")).Count(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, queued)
	repo.lookupErr = nil
	sweep := NewPaymentOrderExpiryService(svc, time.Minute)
	require.NoError(t, sweep.retryAffiliatePaymentEvents(ctx))
	require.NoError(t, sweep.retryAffiliatePaymentEvents(ctx))
	require.Len(t, repo.accrueCalls, 1)
	require.Equal(t, 1, subs.createCalls)
	require.True(t, svc.hasAuditLog(ctx, order.ID, "AFFILIATE_REBATE_APPLIED"))
	require.False(t, svc.hasAuditLog(ctx, order.ID, "AFFILIATE_REBATE_QUEUED"))
}

type guardedSourceRepo struct {
	*paymentFulfillmentAffiliateRepoStub
	AffiliateGuardRepository
	requests     []AffiliateGuardAccrual
	result       AffiliateGuardResult
	accrueErr    error
	reconcileErr error
	reconciled   []int64
}

type unavailableSourceSettings struct {
	*paymentFulfillmentSettingRepoStub
}

func (r *unavailableSourceSettings) GetMultiple(context.Context, []string) (map[string]string, error) {
	return nil, errors.New("commission settings unavailable")
}

func TestAffiliateSourceRefundDuringSettingsOutageNeverCredits(t *testing.T) {
	ctx := context.Background()
	client := newPaymentConfigServiceTestClient(t)
	ensurePaymentAuditOrderActionUniqueIndex(t, ctx, client)
	order := createPaymentFulfillmentSubscriptionOrder(t, ctx, client, OrderStatusPaid, time.Now())
	affiliate, repo := newGuardedSourceService(order.UserID)
	affiliate.settingService = NewSettingService(&unavailableSourceSettings{}, nil)
	groups := &subscriptionGroupRepoStub{group: &Group{ID: 7, Status: payment.EntityStatusActive, SubscriptionType: SubscriptionTypeSubscription}}
	svc := &PaymentService{entClient: client, groupRepo: groups, affiliateService: affiliate,
		subscriptionSvc: NewSubscriptionService(groups, newSubscriptionUserSubRepoStub(), nil, nil, nil)}
	require.NoError(t, svc.ExecuteSubscriptionFulfillment(ctx, order.ID))
	require.True(t, svc.hasAuditLog(ctx, order.ID, "AFFILIATE_REBATE_QUEUED"))
	require.False(t, svc.hasAuditLog(ctx, order.ID, "AFFILIATE_REBATE_SKIPPED"))
	order, err := client.PaymentOrder.UpdateOneID(order.ID).SetStatus(OrderStatusRefundPending).SetRefundAmount(order.Amount).Save(ctx)
	require.NoError(t, err)
	sweep := NewPaymentOrderExpiryService(svc, time.Minute)
	require.NoError(t, sweep.retryAffiliatePaymentEvents(ctx))
	require.True(t, svc.hasAuditLog(ctx, order.ID, "AFFILIATE_REBATE_QUEUED"))
	require.Empty(t, repo.requests)
	result, err := svc.finalizePendingRefundSuccess(ctx, &RefundPlan{OrderID: order.ID, Order: order, RefundAmount: order.Amount, deductionHeld: true})
	require.NoError(t, err)
	require.True(t, result.Success)
	require.NoError(t, sweep.retryAffiliatePaymentEvents(ctx))
	require.Empty(t, repo.requests)
	require.True(t, svc.hasAuditLog(ctx, order.ID, "AFFILIATE_REBATE_REJECTED"))
	require.False(t, svc.hasAuditLog(ctx, order.ID, "AFFILIATE_REBATE_QUEUED"))
}

func (r *guardedSourceRepo) AccrueAffiliateGuard(_ context.Context, req AffiliateGuardAccrual) (*AffiliateGuardResult, error) {
	r.requests = append(r.requests, req)
	if r.accrueErr != nil {
		return nil, r.accrueErr
	}
	return &r.result, nil
}

func (r *guardedSourceRepo) ReconcileAffiliateOrder(ctx context.Context, id int64) error {
	if dbent.TxFromContext(ctx) == nil {
		return errors.New("missing order transaction")
	}
	r.reconciled = append(r.reconciled, id)
	return r.reconcileErr
}

func newGuardedSourceService(userID int64) (*AffiliateService, *guardedSourceRepo) {
	inviter := int64(9001)
	repo := &guardedSourceRepo{
		paymentFulfillmentAffiliateRepoStub: &paymentFulfillmentAffiliateRepoStub{
			inviteeSummary: &AffiliateSummary{UserID: userID, InviterID: &inviter, CreatedAt: time.Now()},
			inviterSummary: &AffiliateSummary{UserID: inviter},
		},
		result: AffiliateGuardResult{ID: 99, Status: AffiliateGuardPending},
	}
	settings := NewSettingService(&paymentFulfillmentSettingRepoStub{values: map[string]string{
		SettingKeyAffiliateEnabled: "true", SettingKeyAffiliateRebateRate: "15",
		SettingKeyAffiliateAdminRechargeEnabled: "true",
		SettingKeyAffiliateRebateFreezeHours:    "4", SettingKeyAffiliateRebatePerInviteeCap: "2",
	}}, nil)
	return NewAffiliateService(repo, settings, nil, nil), repo
}

func TestAffiliateSourcePaymentIsNotAlsoRedeemOrSkipped(t *testing.T) {
	ctx := context.Background()
	client := newPaymentConfigServiceTestClient(t)
	ensurePaymentAuditOrderActionUniqueIndex(t, ctx, client)
	order := createPaymentFulfillmentSubscriptionOrder(t, ctx, client, OrderStatusPaid, time.Now())
	order, err := client.PaymentOrder.UpdateOneID(order.ID).SetOrderType(payment.OrderTypeBalance).
		SetBonusAmount(20).ClearPlanID().ClearSubscriptionGroupID().ClearSubscriptionDays().Save(ctx)
	require.NoError(t, err)
	affiliate, repo := newGuardedSourceService(order.UserID)
	user := &mockUserRepo{getByIDUser: &User{ID: order.UserID}}
	var credited float64
	user.updateBalanceFn = func(_ context.Context, _ int64, amount float64) error { credited += amount; return nil }
	redeem := NewRedeemService(&paymentFulfillmentRedeemRepo{}, user, nil, &paymentFulfillmentRedeemCacheStub{}, nil, client, nil, affiliate)
	svc := &PaymentService{entClient: client, userRepo: user, redeemService: redeem, affiliateService: affiliate}
	require.NoError(t, svc.ExecuteBalanceFulfillment(ctx, order.ID))
	require.NoError(t, svc.ExecuteBalanceFulfillment(ctx, order.ID))
	require.Equal(t, 80.0, credited)
	require.Len(t, repo.requests, 1)
	req := repo.requests[0]
	require.Equal(t, "payment", req.SourceKind)
	require.Equal(t, strconv.FormatInt(order.ID, 10), req.SourceID)
	require.Equal(t, &order.ID, req.SourceOrderID)
	require.Equal(t, 9.0, req.Amount, "use only the 60 paid credits, before atomic cap reservation")
	require.Equal(t, 2.0, req.PerInviteeCap)
	require.Equal(t, 4, req.FreezeHours)
	require.True(t, svc.hasAuditLog(ctx, order.ID, "AFFILIATE_REBATE_PENDING"))
	require.False(t, svc.hasAuditLog(ctx, order.ID, "AFFILIATE_REBATE_SKIPPED"))
	require.False(t, svc.hasAuditLog(ctx, order.ID, "AFFILIATE_REBATE_APPLIED"))
}

func TestAffiliateSourceRetryRetainsQuoteBeforeRateAndFreezeChanges(t *testing.T) {
	ctx := context.Background()
	client := newPaymentConfigServiceTestClient(t)
	ensurePaymentAuditOrderActionUniqueIndex(t, ctx, client)
	order := createPaymentFulfillmentSubscriptionOrder(t, ctx, client, OrderStatusPaid, time.Now())
	affiliate, repo := newGuardedSourceService(order.UserID)
	repo.accrueErr = errors.New("ledger temporarily unavailable")
	groups := &subscriptionGroupRepoStub{group: &Group{ID: 7, Status: payment.EntityStatusActive, SubscriptionType: SubscriptionTypeSubscription}}
	svc := &PaymentService{entClient: client, groupRepo: groups, affiliateService: affiliate,
		subscriptionSvc: NewSubscriptionService(groups, newSubscriptionUserSubRepoStub(), nil, nil, nil)}
	require.NoError(t, svc.ExecuteSubscriptionFulfillment(ctx, order.ID))
	require.True(t, svc.hasAuditLog(ctx, order.ID, affiliateRebateQueued))
	require.Len(t, repo.requests, 1)
	require.Equal(t, 12.0, repo.requests[0].Amount)
	require.False(t, repo.requests[0].OccurredAt.IsZero())
	settings := affiliate.settingService.settingRepo.(*paymentFulfillmentSettingRepoStub).values
	settings[SettingKeyAffiliateRebateRate] = "60"
	settings[SettingKeyAffiliateRebateFreezeHours] = "0"
	settings[SettingKeyAffiliateRebatePerInviteeCap] = "0"
	newRate := 75.0
	repo.inviterSummary.AffRebateRatePercent = &newRate
	repo.accrueErr = nil
	sweep := NewPaymentOrderExpiryService(svc, time.Minute)
	require.NoError(t, sweep.retryAffiliatePaymentEvents(ctx))
	require.NoError(t, sweep.retryAffiliatePaymentEvents(ctx))
	require.Len(t, repo.requests, 2)
	require.Equal(t, repo.requests[0], repo.requests[1])
	require.True(t, svc.hasAuditLog(ctx, order.ID, "AFFILIATE_REBATE_PENDING"))
}

func TestAffiliateSourceNonPaymentRetriesOnlyCommissionAfterSettingsOutage(t *testing.T) {
	ctx := context.Background()
	client := newPaymentConfigServiceTestClient(t)
	ensurePaymentAuditOrderActionUniqueIndex(t, ctx, client)
	userID := int64(42)
	affiliate, repo := newGuardedSourceService(userID)
	healthySettings := affiliate.settingService
	affiliate.settingService = NewSettingService(&unavailableSourceSettings{}, nil)
	user := &mockUserRepo{getByIDUser: &User{ID: userID}}
	var redeemed float64
	user.updateBalanceFn = func(_ context.Context, _ int64, amount float64) error { redeemed += amount; return nil }
	code := &RedeemCode{ID: 500, Code: "ADMIN-SUCCESS", Type: RedeemTypeBalance, Value: 20, Status: StatusUnused}
	redeemRepo := &paymentFulfillmentRedeemRepo{paymentOrderLifecycleRedeemRepo: paymentOrderLifecycleRedeemRepo{codesByCode: map[string]*RedeemCode{code.Code: code}}}
	redeem := NewRedeemService(redeemRepo, user, nil, &paymentFulfillmentRedeemCacheStub{}, nil, client, nil, affiliate)
	_, err := redeem.RedeemForAdminFulfillment(ctx, userID, code.Code)
	require.NoError(t, err)
	adjustments := &balanceRedeemRepoStub{}
	balances := &balanceUserRepoStub{userRepoStub: &userRepoStub{user: &User{ID: userID, Balance: 10}}}
	admin := &adminServiceImpl{entClient: client, userRepo: balances, redeemCodeRepo: adjustments, affiliateService: affiliate}
	credited, err := admin.UpdateUserBalance(ctx, userID, 20, "add", "manual credit")
	require.NoError(t, err)
	require.Equal(t, 30.0, credited.Balance)
	require.Empty(t, repo.requests)
	queued, err := client.PaymentAuditLog.Query().Where(paymentauditlog.ActionEQ(affiliateRebateQueued)).All(ctx)
	require.NoError(t, err)
	require.Len(t, queued, 2)
	require.ElementsMatch(t, []string{"redeem:500", "admin_credit:500"}, []string{queued[0].OrderID, queued[1].OrderID})
	for _, event := range queued {
		require.NotContains(t, event.Detail, code.Code)
		require.NotContains(t, event.Detail, adjustments.created[0].Code)
	}
	affiliate.settingService = healthySettings
	sweep := NewPaymentOrderExpiryService(&PaymentService{entClient: client, affiliateService: affiliate}, time.Minute)
	require.NoError(t, sweep.retryAffiliatePaymentEvents(ctx))
	require.NoError(t, sweep.retryAffiliatePaymentEvents(ctx))
	require.Equal(t, 20.0, redeemed)
	require.Len(t, redeemRepo.useCalls, 1)
	require.Len(t, balances.changes, 1)
	require.Len(t, adjustments.created, 1)
	require.Len(t, repo.requests, 2)
	for i, kind := range []string{"redeem", "admin_credit"} {
		require.Equal(t, kind, repo.requests[i].SourceKind)
		require.Equal(t, "500", repo.requests[i].SourceID)
		require.Equal(t, 3.0, repo.requests[i].Amount)
		require.Nil(t, repo.requests[i].SourceOrderID)
	}
}

func TestAffiliateSourceRefundRetryDoesNotRepeatRefund(t *testing.T) {
	for _, pending := range []bool{false, true} {
		t.Run("pending="+strconv.FormatBool(pending), func(t *testing.T) {
			ctx := context.Background()
			client := newPaymentConfigServiceTestClient(t)
			ensurePaymentAuditOrderActionUniqueIndex(t, ctx, client)
			status, wantStatus, amount := OrderStatusRefunding, OrderStatusPartiallyRefunded, 40.0
			if pending {
				status, wantStatus, amount = OrderStatusRefundPending, OrderStatusRefunded, 80
			}
			order := createPaymentFulfillmentSubscriptionOrder(t, ctx, client, status, time.Now())
			affiliate, repo := newGuardedSourceService(order.UserID)
			repo.reconcileErr = errors.New("ledger unavailable")
			svc := &PaymentService{entClient: client, affiliateService: affiliate}
			plan := &RefundPlan{OrderID: order.ID, Order: order, RefundAmount: amount, Reason: "confirmed refund", deductionHeld: true}
			var result *RefundResult
			var err error
			if pending {
				result, err = svc.finalizePendingRefundSuccess(ctx, plan)
			} else {
				result, err = svc.finishRefund(ctx, plan, &payment.RefundResponse{Status: payment.ProviderStatusSuccess})
			}
			require.NoError(t, err)
			require.True(t, result.Success)
			stored, err := client.PaymentOrder.Get(ctx, order.ID)
			require.NoError(t, err)
			require.Equal(t, wantStatus, stored.Status)
			require.True(t, svc.hasAuditLog(ctx, order.ID, "AFFILIATE_REFUND_QUEUED"))
			repo.reconcileErr = nil
			sweep := NewPaymentOrderExpiryService(svc, time.Minute)
			require.NoError(t, sweep.retryAffiliatePaymentEvents(ctx))
			require.NoError(t, sweep.retryAffiliatePaymentEvents(ctx))
			require.Equal(t, []int64{order.ID, order.ID}, repo.reconciled)
			require.True(t, svc.hasAuditLog(ctx, order.ID, "AFFILIATE_REFUND_RECONCILED"))
			require.True(t, svc.hasAuditLog(ctx, order.ID, "REFUND_SUCCESS"))
		})
	}
}
