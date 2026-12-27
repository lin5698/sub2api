package service

import (
	"context"
	"log/slog"
	"strings"
	"time"
)

// A network is only one dimension of the budget and never part of a proof.
// A puzzle refresh or a change of kind uses exactly the same counters.
func (s *AuthService) startLocalCaptcha(ctx context.Context, scope LocalCaptchaScope, req LocalCaptchaRequest, step string) (localCaptchaSession, error) {
	cfg, err := s.localConfig(ctx)
	if err != nil {
		return localCaptchaSession{}, err
	}
	a, err := s.localSession(scope, req.Action, req.Target, cfg)
	if err != nil {
		return a, err
	}
	if step == "verify" || step == "claim" {
		if !localIDPattern.MatchString(req.ID) {
			return a, ErrLocalCaptchaInvalid
		}
	}
	var limits []LocalCaptchaLimit
	add := func(dimension, value string, max int, window time.Duration) {
		limits = append(limits, LocalCaptchaLimit{Key: s.localDigest("budget", step, dimension, value, window.String()), Max: max, Window: window})
	}
	// Polling is intentionally separate; it cannot exhaust a user's challenge budget.
	switch step {
	case "claim":
		add("browser", scope.Browser, 45, time.Minute)
		add("network", scope.Network, 900, time.Minute)
		add("global", "", 6000, time.Minute)
	case "assist":
		add("browser", scope.Browser, 4, localAssistanceTTL)
		add("network", scope.Network, 60, localAssistanceTTL)
		add("global", "", 200, localAssistanceTTL)
		if strings.Contains(a.target, "@") {
			add("recipient", NormalizeEmailForAliasDedup(a.target), 6, localAssistanceTTL)
		}
	default:
		add("browser", scope.Browser, 12, time.Minute)
		add("browser", scope.Browser, 60, time.Hour)
		add("network", scope.Network, 180, time.Minute)
		add("action", a.action, 1200, time.Minute)
		add("global", "", 2400, time.Minute)
		// Issuing puzzles for someone else's email must not lock them out of
		// login. The login endpoint already counts actual failed credentials.
		if a.action != CaptchaLogin && strings.Contains(a.target, "@") {
			add("recipient", NormalizeEmailForAliasDedup(a.target), 24, time.Minute)
		}
	}
	allowed, err := s.localCaptcha.Allow(ctx, limits)
	if err != nil {
		return a, ErrLocalCaptchaUnavailable.WithCause(err)
	}
	if !allowed {
		if step == "challenge" || step == "assist" {
			kind := req.Kind
			if step == "assist" {
				kind = "assist"
			}
			s.recordLocalCaptcha(ctx, a.record(kind, "limited", "rate_limited"))
		}
		return a, ErrLocalCaptchaLimit
	}
	return a, nil
}

// Shared across all email-delivery actions, regardless of provider flow,
// IP rotation or the number of browsers. Applied after a valid proof only.
func (s *AuthService) localMailBudget(ctx context.Context, a localCaptchaSession) error {
	recipient := NormalizeEmailForAliasDedup(a.target)
	limits := []LocalCaptchaLimit{
		{s.localDigest("mail-recipient-minute", recipient), 3, time.Minute},
		{s.localDigest("mail-recipient-hour", recipient), 10, time.Hour},
		{s.localDigest("mail-browser-hour", a.scope.Browser), 15, time.Hour},
		{s.localDigest("mail-global-minute"), 300, time.Minute},
		{s.localDigest("mail-global-hour"), 3000, time.Hour},
	}
	allowed, err := s.localCaptcha.Allow(ctx, limits)
	if err != nil {
		return ErrLocalCaptchaUnavailable.WithCause(err)
	}
	if !allowed {
		return ErrLocalCaptchaLimit
	}
	return nil
}

func (s *AuthService) localTrusted(ctx context.Context, a localCaptchaSession) (bool, error) {
	if a.mode != LocalCaptchaModeAdaptive {
		return false, nil
	}
	// The assertion still requires a user-verified device credential.
	if a.action == CaptchaPasskeyLogin {
		return true, nil
	}
	if a.action != CaptchaLogin {
		return false, nil
	}
	value, err := s.localCaptcha.Get(ctx, s.localDigest("familiar", a.binding))
	if err != nil {
		return false, ErrLocalCaptchaUnavailable.WithCause(err)
	}
	return value == "1", nil
}

// RememberLocalLogin is called only after every identity and device check.
// Not remembering a browser simply causes another puzzle at the next login.
func (s *AuthService) RememberLocalLogin(ctx context.Context, scope LocalCaptchaScope, email string) {
	if scope.Browser == "" {
		return
	}
	cfg, err := s.localConfig(ctx)
	if err != nil || cfg.LocalCaptchaMode != LocalCaptchaModeAdaptive {
		return
	}
	a, err := s.localSession(scope, CaptchaLogin, email, cfg)
	if err != nil {
		return
	}
	if err = s.localCaptcha.Put(ctx, s.localDigest("familiar", a.binding), "1", 7*24*time.Hour); err != nil {
		slog.Warn("could not remember browser for adaptive verification", "error", err)
	}
}
