package service

import (
	"context"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var (
	ErrUpstreamBalanceChanged     = infraerrors.Conflict("UPSTREAM_BALANCE_CHANGED", "The balance settings or account changed. Reload and try again.")
	ErrUpstreamBalanceUnavailable = infraerrors.ServiceUnavailable("UPSTREAM_BALANCE_UNAVAILABLE", "Upstream balance service is unavailable")
)

// UpstreamBalanceSettings is a write-only payload. The separate New API token
// must never be embedded in the account DTO, even in a masked form.
type UpstreamBalanceSettings struct {
	Template        string  `json:"template"`
	Threshold       float64 `json:"threshold"`
	IntervalMinutes int     `json:"interval_minutes"`
	Version         int64   `json:"version"`
	UserID          int64   `json:"user_id,omitempty"`
	AccessToken     string  `json:"access_token,omitempty"`
	ExpectedSource  string  `json:"expected_source,omitempty"`
	TargetRevision  string  `json:"target_revision,omitempty"`
}

type UpstreamBalanceReading struct {
	Kind      string     `json:"kind"`
	Amount    *float64   `json:"amount"`
	Limit     *float64   `json:"limit,omitempty"`
	Unit      string     `json:"unit"`
	Window    string     `json:"window,omitempty"`
	ResetAt   *time.Time `json:"reset_at,omitempty"`
	Unlimited bool       `json:"unlimited,omitempty"`
}

// Config and Snapshot never leave the service/repository boundary. Binding
// identifies the saved account target. SourceKey identifies a shared query.
type UpstreamBalanceConfig struct {
	AccountID, Version, UserID                   int64
	Template, SourceKey, Binding, EncryptedToken string
	Threshold                                    float64
	IntervalMinutes                              int
}

type UpstreamBalanceSnapshot struct {
	SourceKey          string
	Reading            *UpstreamBalanceReading
	CheckedAt          time.Time
	SuccessAt, RetryAt *time.Time
	ErrorCode          string
}

type UpstreamBalanceRepository interface {
	Configs(ctx context.Context, accountIDs []int64) (map[int64]UpstreamBalanceConfig, error)
	Snapshots(ctx context.Context, keys []string) (map[string]UpstreamBalanceSnapshot, error)
	SaveConfig(ctx context.Context, cfg UpstreamBalanceConfig, expectedVersion int64) error
	SaveSnapshot(ctx context.Context, accountID, version int64, snapshot UpstreamBalanceSnapshot) error
	ClaimDue(ctx context.Context, now time.Time, limit int) ([]int64, error)
}

type UpstreamBalanceProbeError struct {
	Code       string
	RetryAfter time.Duration
}

func (e *UpstreamBalanceProbeError) Error() string { return e.Code }

type UpstreamBalanceItem struct {
	AccountID       int64                   `json:"account_id"`
	Name            string                  `json:"name"`
	Platform        string                  `json:"platform"`
	AccountType     string                  `json:"account_type"`
	Source          string                  `json:"source"`
	TargetRevision  string                  `json:"target_revision,omitempty"`
	SourceID        int64                   `json:"source_id"`
	Shared          int                     `json:"shared"`
	Templates       []string                `json:"templates"`
	Template        string                  `json:"template"`
	Threshold       float64                 `json:"threshold"`
	IntervalMinutes int                     `json:"interval_minutes"`
	Version         int64                   `json:"version"`
	HasAccessToken  bool                    `json:"has_access_token"`
	UserID          int64                   `json:"user_id,omitempty"`
	State           string                  `json:"state"`
	Reading         *UpstreamBalanceReading `json:"reading,omitempty"`
	CheckedAt       *time.Time              `json:"checked_at,omitempty"`
	SuccessAt       *time.Time              `json:"success_at,omitempty"`
	RetryAt         *time.Time              `json:"retry_at,omitempty"`
	ErrorCode       string                  `json:"error_code,omitempty"`
}

type UpstreamBalanceList struct {
	Items         []UpstreamBalanceItem `json:"items"`
	WalletTotal   *float64              `json:"wallet_total"`
	WalletCount   int                   `json:"wallet_count"`
	ExcludedCount int                   `json:"excluded_count"`
}

type UpstreamBalanceBatch struct {
	Queried int `json:"queried"`
	Updated int `json:"updated"`
	Failed  int `json:"failed"`
	Skipped int `json:"skipped"`
}

const UpstreamBalanceBatchLimit = 12

type upstreamBalanceFilterKey struct{}

// The presence of a filter matters even if the matching set is empty.
func WithUpstreamBalanceAccountIDs(ctx context.Context, ids []int64) context.Context {
	return context.WithValue(ctx, upstreamBalanceFilterKey{}, ids)
}

func UpstreamBalanceAccountIDs(ctx context.Context) ([]int64, bool) {
	ids, ok := ctx.Value(upstreamBalanceFilterKey{}).([]int64)
	return ids, ok
}
