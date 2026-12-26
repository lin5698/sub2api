package service

import (
	"context"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	AffiliateGuardPending  = "pending"
	AffiliateGuardFrozen   = "frozen"
	AffiliateGuardReleased = "released"
	AffiliateGuardRejected = "rejected"
	AffiliateGuardRetry    = "retry"
	AffiliateGuardSkipped  = "skipped"
)

var (
	ErrAffiliateReviewUnavailable = infraerrors.ServiceUnavailable("AFFILIATE_REVIEW_UNAVAILABLE", "affiliate reviews unavailable")
	ErrAffiliateReviewNotFound    = infraerrors.NotFound("AFFILIATE_REVIEW_NOT_FOUND", "affiliate review not found")
	ErrAffiliateReviewConflict    = infraerrors.Conflict("AFFILIATE_REVIEW_CONFLICT", "affiliate review state changed; refresh before deciding")
	ErrAffiliateReviewInvalid     = infraerrors.BadRequest("INVALID_AFFILIATE_REVIEW", "invalid affiliate review parameters")
)

// AffiliateGuardAccrual is the original commission before applying the lifetime
// per-invitee cap. A source ID identifies the funding event, never a payer.
type AffiliateGuardAccrual struct {
	InviterID, InviteeID int64
	Amount               float64
	FreezeHours          int
	OccurredAt           time.Time // funding time; retries must not restart the freeze
	SourceKind, SourceID string
	SourceOrderID        *int64
	PerInviteeCap        float64
}

type AffiliateGuardResult struct {
	ID     int64
	Amount float64
	Status string
}

type AffiliateReviewFilter struct {
	Page, PageSize int
	Status         string
	InviterID      int64
}

type AffiliateReview struct {
	ID             int64                    `json:"id"`
	InviterID      int64                    `json:"inviter_id"`
	InviteeID      int64                    `json:"invitee_id"`
	SourceKind     string                   `json:"source_kind"`
	SourceOrderID  *int64                   `json:"source_order_id,omitempty"`
	Amount         float64                  `json:"amount"`
	WithheldAmount float64                  `json:"withheld_amount,omitempty"`
	ReversedAmount float64                  `json:"reversed_amount,omitempty"`
	Status         string                   `json:"status"`
	Reason         string                   `json:"reason"`
	CreatedAt      time.Time                `json:"created_at"`
	FrozenUntil    *time.Time               `json:"frozen_until,omitempty"`
	ReviewedAt     *time.Time               `json:"reviewed_at,omitempty"`
	ReviewedBy     *int64                   `json:"reviewed_by,omitempty"`
	ReviewNote     string                   `json:"review_note"`
	ReleasedAt     *time.Time               `json:"released_at,omitempty"`
	Evidence       *AffiliateReviewEvidence `json:"evidence,omitempty"`
}

// AffiliateReviewEvidence is an admin-only snapshot at the decision point.
// Its schema deliberately excludes identifiers of devices and other invitees.
// Budget pointers distinguish an explicit zero from an inapplicable limit.
type AffiliateReviewEvidence struct {
	Version        int        `json:"version"`
	Mode           string     `json:"mode"`
	WindowDays     int        `json:"window_days"`
	EvaluatedAt    time.Time  `json:"evaluated_at"`
	InviterLoginAt *time.Time `json:"inviter_login_at,omitempty"`
	InviteeLoginAt *time.Time `json:"invitee_login_at,omitempty"`
	RefundedPeers  int64      `json:"refunded_peers,omitempty"`
	LastRefundAt   *time.Time `json:"last_refund_at,omitempty"`
	InviterUsed7d  *float64   `json:"inviter_used_7d,omitempty"`
	InviterLimit7d *float64   `json:"inviter_limit_7d,omitempty"`
	SiteUsed24h    *float64   `json:"site_used_24h,omitempty"`
	SiteLimit24h   *float64   `json:"site_limit_24h,omitempty"`
}

type AffiliateReviewSummary struct {
	PendingAmount float64 `json:"pending_amount"`
	PendingCount  int64   `json:"pending_count"`
	RetryAmount   float64 `json:"retry_amount"`
	RetryCount    int64   `json:"retry_count"`
}

// Optional so existing custom repositories keep their legacy accrual contract.
type AffiliateGuardRepository interface {
	AccrueAffiliateGuard(context.Context, AffiliateGuardAccrual) (*AffiliateGuardResult, error)
	ReconcileAffiliateOrder(context.Context, int64) error
	RetryGuardedQuota(context.Context, int) error
	ListAffiliateReviews(context.Context, AffiliateReviewFilter) ([]AffiliateReview, int64, error)
	ListAffiliateSources(ctx context.Context, page, pageSize int) ([]AffiliateSourceEvent, int64, error)
	DecideAffiliateReview(ctx context.Context, id, actorID int64, approve bool, reason string) (*AffiliateReview, error)
	GetAffiliateReviewSummary(context.Context, int64) (*AffiliateReviewSummary, error)
}

func (s *AffiliateService) guardRepository() AffiliateGuardRepository {
	if s == nil {
		return nil
	}
	repo, _ := s.repo.(AffiliateGuardRepository)
	return repo
}

func (s *AffiliateService) AccrueGuardedQuota(ctx context.Context, request AffiliateGuardAccrual) (*AffiliateGuardResult, error) {
	if s == nil || s.repo == nil {
		return nil, ErrAffiliateReviewUnavailable
	}
	if request.InviterID <= 0 || request.InviteeID <= 0 || request.InviterID == request.InviteeID || request.Amount <= 0 || math.IsNaN(request.Amount) || math.IsInf(request.Amount, 0) || request.FreezeHours < 0 || request.PerInviteeCap < 0 || math.IsNaN(request.PerInviteeCap) || math.IsInf(request.PerInviteeCap, 0) {
		return nil, ErrAffiliateReviewInvalid
	}
	if repo := s.guardRepository(); repo != nil {
		return repo.AccrueAffiliateGuard(ctx, request)
	}
	return AccrueLegacyAffiliateQuota(ctx, s.repo, request)
}

// AccrueLegacyAffiliateQuota retains the old cap and freeze behavior when the
// policy is off; no new review fields or outstanding reservations are needed.
func AccrueLegacyAffiliateQuota(ctx context.Context, repo AffiliateRepository, req AffiliateGuardAccrual) (*AffiliateGuardResult, error) {
	if req.PerInviteeCap > 0 {
		existing, err := repo.GetAccruedRebateFromInvitee(ctx, req.InviterID, req.InviteeID)
		if err != nil {
			return nil, err
		}
		req.Amount = roundTo(min(req.Amount, req.PerInviteeCap-existing), 8)
	}
	if req.Amount <= 0 {
		return &AffiliateGuardResult{Status: AffiliateGuardSkipped}, nil
	}
	applied, err := repo.AccrueQuota(ctx, req.InviterID, req.InviteeID, req.Amount, req.FreezeHours, req.SourceOrderID)
	if err != nil {
		return nil, err
	}
	if !applied {
		return &AffiliateGuardResult{Status: AffiliateGuardSkipped}, nil
	}
	return &AffiliateGuardResult{Status: "applied", Amount: req.Amount}, nil
}

func (s *AffiliateService) ReconcileAffiliateOrder(ctx context.Context, orderID int64) error {
	if orderID <= 0 {
		return ErrAffiliateReviewInvalid
	}
	if repo := s.guardRepository(); repo != nil {
		return repo.ReconcileAffiliateOrder(ctx, orderID)
	}
	return nil
}

func (s *AffiliateService) RetryGuardedQuota(ctx context.Context, limit int) error {
	if limit <= 0 {
		return ErrAffiliateReviewInvalid
	}
	if repo := s.guardRepository(); repo != nil {
		return repo.RetryGuardedQuota(ctx, min(limit, 1000))
	}
	return nil
}

func (s *AffiliateService) AdminListAffiliateReviews(ctx context.Context, filter AffiliateReviewFilter) ([]AffiliateReview, int64, error) {
	switch filter.Status {
	case "", AffiliateGuardPending, AffiliateGuardFrozen, AffiliateGuardReleased, AffiliateGuardRejected, AffiliateGuardRetry:
	default:
		return nil, 0, ErrAffiliateReviewInvalid
	}
	if filter.InviterID < 0 {
		return nil, 0, ErrAffiliateReviewInvalid
	}
	if filter.Page < 1 {
		filter.Page = 1
	}
	if filter.PageSize < 1 {
		filter.PageSize = 20
	}
	filter.PageSize = min(filter.PageSize, 100)
	if filter.Page > math.MaxInt/filter.PageSize {
		return nil, 0, ErrAffiliateReviewInvalid
	}
	repo := s.guardRepository()
	if repo == nil {
		return nil, 0, ErrAffiliateReviewUnavailable
	}
	return repo.ListAffiliateReviews(ctx, filter)
}

func (s *AffiliateService) AdminDecideAffiliateReview(ctx context.Context, id, actorID int64, approve bool, reason string) (*AffiliateReview, error) {
	reason = strings.TrimSpace(reason)
	if id <= 0 || actorID <= 0 || reason == "" || !utf8.ValidString(reason) || utf8.RuneCountInString(reason) > 500 {
		return nil, ErrAffiliateReviewInvalid
	}
	repo := s.guardRepository()
	if repo == nil {
		return nil, ErrAffiliateReviewUnavailable
	}
	return repo.DecideAffiliateReview(ctx, id, actorID, approve, reason)
}

func (s *AffiliateService) GetAffiliateReviewSummary(ctx context.Context, inviterID int64) (*AffiliateReviewSummary, error) {
	if inviterID <= 0 {
		return nil, ErrAffiliateReviewInvalid
	}
	repo := s.guardRepository()
	if repo == nil {
		return nil, ErrAffiliateReviewUnavailable
	}
	return repo.GetAffiliateReviewSummary(ctx, inviterID)
}
