package service

import (
	"context"
	"strings"
)

// LocalCaptchaAttempt is private to one auth handler invocation. The gate
// stamps it only after consuming an authentic proof, never from request JSON.
type LocalCaptchaAttempt struct {
	Scope      LocalCaptchaScope
	Action     string
	Target     string
	sendKey    string
	confirmKey string
}

type captchaRegistrationKey struct{}

func (p CaptchaProof) RegistrationContext(ctx context.Context) context.Context {
	if p.Local != nil && p.Local.confirmKey != "" {
		return context.WithValue(ctx, captchaRegistrationKey{}, p.Local.confirmKey)
	}
	return ctx
}

func (s *AuthService) consumeLocalProof(ctx context.Context, p CaptchaProof, cfg CaptchaProviderConfig, emailFlow bool) error {
	if p.Local == nil {
		return ErrLocalCaptchaExpired
	}
	a, err := s.localSession(p.Local.Scope, p.Local.Action, p.Local.Target, cfg)
	if err != nil {
		return err
	}
	token := strings.TrimSpace(p.TurnstileToken)
	if token == "" && ((emailFlow && a.action == CaptchaRegister) || a.action == CaptchaOAuthRegister) {
		// Check availability now; only a successful email-code check spends it.
		key := s.localDigest("email-flow", a.binding)
		value, err := s.localCaptcha.Get(ctx, key)
		if err != nil {
			return ErrLocalCaptchaUnavailable.WithCause(err)
		}
		if value != "1" {
			return ErrLocalCaptchaExpired
		}
		p.Local.confirmKey = key
		return nil
	}
	if !localIDPattern.MatchString(token) {
		return ErrLocalCaptchaExpired
	}
	value, err := s.localCaptcha.Take(ctx, s.localDigest("proof", a.binding, token))
	if err != nil {
		return ErrLocalCaptchaUnavailable.WithCause(err)
	}
	if value != "1" {
		return ErrLocalCaptchaExpired
	}
	switch a.action {
	case CaptchaSendCode, CaptchaOAuthSendCode, CaptchaForgotPassword:
		if err = s.localMailBudget(ctx, a); err != nil {
			return err
		}
		if a.action != CaptchaForgotPassword {
			next := CaptchaRegister
			if a.action == CaptchaOAuthSendCode {
				next = CaptchaOAuthRegister
			}
			reg, err := s.localSession(p.Local.Scope, next, a.target, cfg)
			if err != nil {
				return err
			}
			p.Local.sendKey = s.localDigest("email-flow", reg.binding)
		}
	}
	return nil
}

// ConfirmLocalCodeSent runs only after successful enqueue/delivery. It grants
// no identity or device exemption; the email code is still mandatory.
func (s *AuthService) ConfirmLocalCodeSent(ctx context.Context, p CaptchaProof) error {
	if p.Local == nil || p.Local.sendKey == "" {
		return nil
	}
	if err := s.localCaptcha.Put(ctx, p.Local.sendKey, "1", verifyCodeTTL); err != nil {
		return ErrLocalCaptchaUnavailable.WithCause(err)
	}
	p.Local.sendKey = ""
	return nil
}

func (s *AuthService) finishLocalRegistration(ctx context.Context, emailVerified bool) error {
	key, _ := ctx.Value(captchaRegistrationKey{}).(string)
	if key == "" {
		return nil
	}
	if !emailVerified {
		return ErrLocalCaptchaExpired
	}
	value, err := s.localCaptcha.Take(ctx, key)
	if err != nil {
		return ErrLocalCaptchaUnavailable.WithCause(err)
	}
	if value != "1" {
		return ErrLocalCaptchaExpired
	}
	return nil
}
