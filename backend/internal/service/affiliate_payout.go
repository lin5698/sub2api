package service

import (
	"context"
	"math"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var (
	ErrAffiliatePayoutConflict = infraerrors.Conflict("AFFILIATE_PAYOUT_CONFLICT", "offline payout has changed or is already reserved; refresh before continuing")
	ErrAffiliatePayoutBlocked  = infraerrors.Conflict("AFFILIATE_PAYOUT_BLOCKED", "commission no longer covers this reservation; do not pay")
	ErrAffiliatePayoutNotFound = infraerrors.NotFound("AFFILIATE_PAYOUT_NOT_FOUND", "offline payout not found")
	ErrAffiliatePayoutInvalid  = infraerrors.BadRequest("AFFILIATE_PAYOUT_INVALID", "invalid offline payout request")
)

const (
	AffiliatePayoutReserved  = "reserved"
	AffiliatePayoutPaid      = "paid"
	AffiliatePayoutCancelled = "cancelled"
)

type AffiliatePayout struct {
	ID            int64      `json:"id"`
	UserID        int64      `json:"user_id"`
	Amount        float64    `json:"amount"`
	Status        string     `json:"status"`
	CreatedBy     int64      `json:"created_by"`
	CreatedAt     time.Time  `json:"created_at"`
	DecidedBy     *int64     `json:"decided_by,omitempty"`
	DecidedAt     *time.Time `json:"decided_at,omitempty"`
	PayoutBlocked bool       `json:"payout_blocked"`
	Replayed      bool       `json:"-"`
}

type AffiliatePayoutRepository interface {
	ListAffiliatePayouts(ctx context.Context, userID int64) ([]AffiliatePayout, error)
	ReserveAffiliatePayout(ctx context.Context, userID, actorID int64, amount float64, operationID string) (*AffiliatePayout, error)
	DecideAffiliatePayout(ctx context.Context, userID, id, actorID int64, decision string) (*AffiliatePayout, error)
}

func (s *AffiliateService) payoutRepository() (AffiliatePayoutRepository, error) {
	if s != nil {
		if repo, ok := s.repo.(AffiliatePayoutRepository); ok {
			return repo, nil
		}
	}
	return nil, ErrAffiliateReviewUnavailable
}

func (s *AffiliateService) AdminListAffiliatePayouts(ctx context.Context, userID int64) ([]AffiliatePayout, error) {
	if userID <= 0 {
		return nil, ErrAffiliatePayoutInvalid
	}
	repo, err := s.payoutRepository()
	if err != nil {
		return nil, err
	}
	return repo.ListAffiliatePayouts(ctx, userID)
}

func (s *AffiliateService) AdminReserveAffiliatePayout(ctx context.Context, userID, actorID int64, amount float64, key string) (*AffiliatePayout, error) {
	if userID <= 0 || actorID <= 0 {
		return nil, ErrAffiliatePayoutInvalid
	}
	key, err := NormalizeIdempotencyKey(key)
	if err != nil {
		return nil, err
	}
	if key == "" {
		return nil, ErrIdempotencyKeyRequired
	}
	if math.IsNaN(amount) || amount <= 0 || amount >= 1e12 || roundTo(amount, 8) != amount {
		return nil, ErrAffiliateWithdrawAmountInvalid
	}
	repo, err := s.payoutRepository()
	if err != nil {
		return nil, err
	}
	// Share the key namespace with historical direct registrations, so a retry
	// through the other endpoint cannot deduct a second withdrawal.
	return repo.ReserveAffiliatePayout(ctx, userID, actorID, amount, affiliateWithdrawOperationID(key))
}

func (s *AffiliateService) AdminDecideAffiliatePayout(ctx context.Context, userID, id, actorID int64, decision string) (*AffiliatePayout, error) {
	if userID <= 0 || id <= 0 || actorID <= 0 || (decision != AffiliatePayoutPaid && decision != AffiliatePayoutCancelled) {
		return nil, ErrAffiliatePayoutInvalid
	}
	repo, err := s.payoutRepository()
	if err != nil {
		return nil, err
	}
	return repo.DecideAffiliatePayout(ctx, userID, id, actorID, decision)
}
