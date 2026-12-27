package service

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"
)

func (s *AuthService) RequestLocalCaptchaAssistance(ctx context.Context, scope LocalCaptchaScope, req LocalCaptchaRequest) (*LocalCaptchaResult, error) {
	a, err := s.startLocalCaptcha(ctx, scope, req, "assist")
	if err != nil {
		return nil, err
	}
	rec := a.record("assist", "pending", "assistance")
	deadline := rec.CreatedAt.Add(localAssistanceTTL)
	rec.ExpiresAt = &deadline
	rec.Binding = a.binding
	if err = s.localCaptcha.SaveRecord(ctx, rec); err != nil {
		return nil, ErrLocalCaptchaUnavailable.WithCause(err)
	}
	return &LocalCaptchaResult{ID: rec.ID, ExpiresIn: int(localAssistanceTTL / time.Second)}, nil
}

func (s *AuthService) ClaimLocalCaptchaAssistance(ctx context.Context, scope LocalCaptchaScope, req LocalCaptchaRequest) (*LocalCaptchaResult, error) {
	a, err := s.startLocalCaptcha(ctx, scope, req, "claim")
	if err != nil {
		return nil, err
	}
	token := localCaptchaID()
	status, ttl, err := s.localCaptcha.Claim(ctx, req.ID, a.binding, s.localDigest("proof", a.binding, token), localProofTTL)
	if err != nil {
		return nil, ErrLocalCaptchaUnavailable.WithCause(err)
	}
	if ttl <= 0 {
		return nil, ErrLocalCaptchaExpired
	}
	switch status {
	case "approved":
		return &LocalCaptchaResult{Status: status, Token: token, ExpiresIn: int(localProofTTL / time.Second)}, nil
	case "pending", "rejected":
		return &LocalCaptchaResult{Status: status, ExpiresIn: int((ttl + time.Second - 1) / time.Second)}, nil
	default:
		return nil, ErrLocalCaptchaExpired
	}
}

func (s *AuthService) ListLocalCaptchaRecords(ctx context.Context, status string, page, size int) ([]LocalCaptchaRecord, int64, error) {
	if s == nil || s.localCaptcha == nil {
		return nil, 0, ErrLocalCaptchaUnavailable
	}
	switch status {
	case "", "passed", "failed", "expired", "limited", "pending", "approved", "rejected", "error":
	default:
		return nil, 0, ErrLocalCaptchaInvalid
	}
	if page < 1 || page > 10000 || size < 1 || size > 100 {
		return nil, 0, ErrLocalCaptchaInvalid
	}
	records, total, err := s.localCaptcha.Records(ctx, status, page, size)
	if err != nil {
		return nil, 0, ErrLocalCaptchaUnavailable.WithCause(err)
	}
	return records, total, nil
}

func (s *AuthService) DecideLocalCaptcha(ctx context.Context, id string, approve bool, reviewer int64, reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	if !localIDPattern.MatchString(id) || reviewer <= 0 || reason == "" || utf8.RuneCountInString(reason) > 500 || strings.ContainsRune(reason, 0) {
		return "", ErrLocalCaptchaInvalid
	}
	if _, err := s.localConfig(ctx); err != nil {
		return "", err
	}
	ok, err := s.localCaptcha.Decide(ctx, id, approve, reviewer, reason)
	if err != nil {
		return "", ErrLocalCaptchaUnavailable.WithCause(err)
	}
	if !ok {
		return "", ErrLocalCaptchaExpired
	}
	if approve {
		return "approved", nil
	}
	return "rejected", nil
}
