package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
)

var (
	ErrDeviceReviewPending     = infraerrors.Forbidden("DEVICE_REVIEW_PENDING", "device review pending")
	ErrDeviceReviewRejected    = infraerrors.Forbidden("DEVICE_REVIEW_REJECTED", "device review rejected")
	ErrDeviceRegisterLimit     = infraerrors.Forbidden("DEVICE_REGISTER_LIMIT", "device registration limit reached")
	ErrDeviceIdentityRequired  = infraerrors.Forbidden("DEVICE_IDENTITY_REQUIRED", "verify your identity and enable browser cookies to continue")
	ErrDeviceReviewUnavailable = infraerrors.ServiceUnavailable("DEVICE_REVIEW_UNAVAILABLE", "device review temporarily unavailable")
	ErrDeviceReviewNotFound    = infraerrors.NotFound("DEVICE_REVIEW_NOT_FOUND", "device review not found")
	ErrDeviceReviewConflict    = infraerrors.Conflict("DEVICE_REVIEW_CONFLICT", "device review is no longer pending")
)

func IsDeviceGuardError(err error) bool { return strings.HasPrefix(infraerrors.Reason(err), "DEVICE_") }

type deviceVerifiedKey struct{}
type deviceRollbackKey struct{}

// Only a server-verified email or a successful provider callback can open a
// registration review. Client-supplied email addresses alone are insufficient.
func WithDeviceGuardVerified(ctx context.Context) context.Context {
	return context.WithValue(ctx, deviceVerifiedKey{}, true)
}

func DeviceGuardVerified(ctx context.Context) bool {
	verified, _ := ctx.Value(deviceVerifiedKey{}).(bool)
	return verified
}

func WithDeviceGuardRollback(ctx context.Context) context.Context {
	return context.WithValue(ctx, deviceRollbackKey{}, true)
}

func DeviceGuardRollback(ctx context.Context) bool {
	rollback, _ := ctx.Value(deviceRollbackKey{}).(bool)
	return rollback
}

// MarkDeviceRegistration is called only after the transaction has committed.
// Registration already counted the automatic login and consumed any exception.
func (g *GuardContext) MarkDeviceRegistration(userID int64) {
	atomic.StoreInt64(&g.deviceRegistrationID, userID)
}

type deviceGuardLoginRepository interface {
	GuardDeviceLogin(context.Context, *User) error
}

// IssueOAuthLogin runs after the final identity check. A login that also
// binds an identity must not grant benefits, consume its pending browser
// session or use up a one-time exception unless the entire login succeeds.
// Password + TOTP binding retains the password flow's access-only fallback.
func (s *AuthService) IssueOAuthLogin(ctx context.Context, user *User, bind func(context.Context, int64) error, allowAccessOnly bool) (*TokenPair, error) {
	var tx *dbent.Tx
	if g := GuardFromContext(ctx); bind != nil && g != nil && g.Policy.Mode == "enforce" && !user.IsAdmin() {
		if s.entClient == nil {
			return nil, ErrDeviceReviewUnavailable
		}
		var err error
		tx, err = s.entClient.Tx(ctx)
		if err != nil {
			return nil, ErrDeviceReviewUnavailable.WithCause(err)
		}
		defer func() { _ = tx.Rollback() }()
		ctx = dbent.NewTxContext(ctx, tx)
		if err := s.GuardDeviceLogin(ctx, user); err != nil {
			// No other writes have run. Persist the review before returning its ref.
			if errors.Is(err, ErrDeviceReviewPending) {
				if commitErr := tx.Commit(); commitErr != nil {
					return nil, ErrDeviceReviewUnavailable.WithCause(commitErr)
				}
			}
			return nil, err
		}
	}
	if bind != nil {
		if err := bind(ctx, user.ID); err != nil {
			return nil, err
		}
	}
	pair, err := s.GenerateTokenPair(ctx, user, "")
	if err != nil && allowAccessOnly {
		logger.LegacyPrintf("service.auth", "OAuth login falling back to an access token: %v", err)
		var token string
		token, err = s.GenerateToken(ctx, user)
		pair = &TokenPair{AccessToken: token}
	}
	if err != nil {
		return nil, fmt.Errorf("generate token pair: %w", err)
	}
	if tx != nil {
		if err := tx.Commit(); err != nil {
			s.RevokeUndeliveredTokenPair(ctx, pair)
			return nil, ErrDeviceReviewUnavailable.WithCause(err)
		}
	} else if err := s.FinalizeDeviceLogin(ctx, user, pair); err != nil {
		return nil, err
	}
	return pair, nil
}

func (s *AuthService) GuardDeviceLogin(ctx context.Context, user *User) error {
	g := GuardFromContext(ctx)
	if g == nil || g.Policy.Mode == "off" {
		return nil
	}
	if user == nil || user.ID <= 0 {
		return ErrInvalidCredentials
	}
	// At this point the server has already verified the account and its final
	// factor. An operator must still be able to review a full browser's queue.
	if user.IsAdmin() || atomic.LoadInt64(&g.deviceRegistrationID) == user.ID {
		return nil
	}
	repo, ok := s.userRepo.(deviceGuardLoginRepository)
	if !ok {
		return ErrDeviceReviewUnavailable
	}
	err := repo.GuardDeviceLogin(ctx, user)
	if err != nil && g.Policy.Mode == "observe" {
		logger.LegacyPrintf("service.device_guard", "login observation unavailable: %v", err)
		return nil
	}
	return err
}

type DeviceGuardReview struct {
	ID              int64      `json:"id"`
	Action          string     `json:"action"`
	Reason          string     `json:"reason"`
	Status          string     `json:"status"`
	UserID          *int64     `json:"user_id,omitempty"`
	MaskedEmail     string     `json:"masked_email"`
	RegisteredCount int        `json:"registered_count"`
	LoginCount      int        `json:"login_count"`
	CreatedAt       time.Time  `json:"created_at"`
	ExpiresAt       time.Time  `json:"expires_at"`
	ReviewedAt      *time.Time `json:"reviewed_at,omitempty"`
	ReviewedBy      *int64     `json:"reviewed_by,omitempty"`
	ReviewNote      string     `json:"review_note,omitempty"`
}

type deviceGuardReviewRepository interface {
	ListDeviceGuardReviews(context.Context, string, int, int) ([]DeviceGuardReview, int64, error)
	ReviewDeviceGuard(context.Context, int64, int64, bool, string) error
	CurrentDeviceGuardReview(context.Context, string) (*DeviceGuardReview, error)
}

func (s *AuthService) ListDeviceGuardReviews(ctx context.Context, status string, page, pageSize int) ([]DeviceGuardReview, int64, error) {
	repo, ok := s.userRepo.(deviceGuardReviewRepository)
	if !ok {
		return nil, 0, ErrDeviceReviewUnavailable
	}
	switch status {
	case "", "pending", "approved", "rejected", "used", "expired", "observed":
	default:
		return nil, 0, infraerrors.BadRequest("INVALID_REVIEW_STATUS", "invalid review status")
	}
	if page < 1 || page > 10000000 || pageSize < 1 || pageSize > 100 {
		return nil, 0, infraerrors.BadRequest("INVALID_PAGINATION", "invalid pagination")
	}
	return repo.ListDeviceGuardReviews(ctx, status, page, pageSize)
}

func (s *AuthService) ReviewDeviceGuard(ctx context.Context, id, adminID int64, approve bool, note string) error {
	repo, ok := s.userRepo.(deviceGuardReviewRepository)
	if !ok {
		return ErrDeviceReviewUnavailable
	}
	note = strings.TrimSpace(note)
	if id <= 0 || adminID <= 0 || note == "" || utf8.RuneCountInString(note) > 500 || strings.IndexByte(note, 0) >= 0 {
		return infraerrors.BadRequest("INVALID_DEVICE_REVIEW", "invalid device review")
	}
	return repo.ReviewDeviceGuard(ctx, id, adminID, approve, note)
}

func (s *AuthService) CurrentDeviceGuardReview(ctx context.Context, ref string) (*DeviceGuardReview, error) {
	g := GuardFromContext(ctx)
	if g == nil || g.Policy.Mode != "enforce" || g.FlowHash == "" || (g.DeviceHash == "" && g.CandidateDeviceHash == "") {
		return nil, ErrDeviceReviewNotFound
	}
	repo, ok := s.userRepo.(deviceGuardReviewRepository)
	if !ok {
		return nil, ErrDeviceReviewUnavailable
	}
	return repo.CurrentDeviceGuardReview(ctx, ref)
}
