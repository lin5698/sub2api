package service

import (
	"context"
	"time"
)

// LocalCaptchaStore only receives random IDs and server-derived digest keys.
// A missing/consumed value is ("", nil); backend failures must remain errors.
type LocalCaptchaStore interface {
	Allow(ctx context.Context, limits []LocalCaptchaLimit) (bool, error)
	Put(ctx context.Context, key, value string, ttl time.Duration) error
	Get(ctx context.Context, key string) (string, error)
	Take(ctx context.Context, key string) (string, error)
	// A decision is valid for one pending, unexpired request only. Record and
	// index updates must be atomic, retaining the original expiration.
	SaveRecord(ctx context.Context, record LocalCaptchaRecord) error
	Records(ctx context.Context, status string, page, size int) ([]LocalCaptchaRecord, int64, error)
	Decide(ctx context.Context, id string, approve bool, reviewer int64, reason string) (bool, error)
	// Claim checks browser/action/target binding and returns pending, rejected,
	// approved (only once), or an empty status when missing/expired/mismatched.
	// An approved claim atomically saves a single-use proof before consuming the binding.
	Claim(ctx context.Context, id, binding, proofKey string, proofTTL time.Duration) (status string, remaining time.Duration, err error)
}

type LocalCaptchaLimit struct {
	Key    string
	Max    int
	Window time.Duration
}

type LocalCaptchaRecord struct {
	ID           string                   `json:"id"`
	CreatedAt    time.Time                `json:"created_at"`
	ExpiresAt    *time.Time               `json:"expires_at,omitempty"`
	Action       string                   `json:"action"`
	Kind         string                   `json:"kind"`
	Status       string                   `json:"status"`
	Mode         string                   `json:"mode"`
	MaskedTarget string                   `json:"masked_target,omitempty"`
	Reason       string                   `json:"reason"`
	Input        string                   `json:"input,omitempty"`
	ElapsedMS    int64                    `json:"elapsed_ms"`
	Moves        int                      `json:"moves"`
	Trace        []LocalCaptchaPoint      `json:"trace,omitempty"`
	Environment  *LocalCaptchaEnvironment `json:"environment,omitempty"`
	Checks       map[string]bool          `json:"checks,omitempty"`
	ReviewedBy   int64                    `json:"reviewed_by,omitempty"`
	ReviewNote   string                   `json:"review_note,omitempty"`
	Binding      string                   `json:"-"`
}

type LocalCaptchaPoint struct {
	X int `json:"x"`
	Y int `json:"y"`
	T int `json:"t"`
}

type LocalCaptchaEnvironment struct {
	Platform       string `json:"platform"`
	Language       string `json:"language"`
	MaxTouchPoints *int   `json:"max_touch_points,omitempty"`
	TimezoneOffset *int   `json:"timezone_offset,omitempty"`
}
