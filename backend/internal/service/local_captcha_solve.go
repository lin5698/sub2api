package service

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/localcaptcha"
)

// Optional telemetry is never evidence of identity. Discard invalid or
// unsupported values instead of making them a condition for verification.
func localEnvironment(e *LocalCaptchaEnvironment) *LocalCaptchaEnvironment {
	if e == nil {
		return nil
	}
	v := *e
	if v.Platform != "desktop" && v.Platform != "mobile" {
		v.Platform = "unknown"
	}
	if !localLanguagePattern.MatchString(v.Language) {
		v.Language = ""
	}
	if v.MaxTouchPoints != nil && (*v.MaxTouchPoints < 0 || *v.MaxTouchPoints > 64) {
		v.MaxTouchPoints = nil
	}
	if v.TimezoneOffset != nil && (*v.TimezoneOffset < -840 || *v.TimezoneOffset > 840) {
		v.TimezoneOffset = nil
	}
	return &v
}

func localChecks(first, last *LocalCaptchaEnvironment) map[string]bool {
	if first == nil || last == nil {
		return nil
	}
	checks := make(map[string]bool, 4)
	if first.TimezoneOffset != nil && last.TimezoneOffset != nil {
		checks["timezone"] = *first.TimezoneOffset == *last.TimezoneOffset
	}
	if first.MaxTouchPoints != nil && last.MaxTouchPoints != nil {
		checks["touch"] = *first.MaxTouchPoints == *last.MaxTouchPoints
	}
	if first.Platform != "unknown" && last.Platform != "unknown" {
		checks["platform"] = first.Platform == last.Platform
	}
	if first.Language != "" && last.Language != "" {
		checks["language"] = strings.EqualFold(first.Language, last.Language)
	}
	return checks
}

func localTrace(points []LocalCaptchaPoint) []LocalCaptchaPoint {
	if len(points) > 64 {
		return nil
	}
	last := 0
	for _, p := range points {
		if p.X < 0 || p.X > localcaptcha.Width || p.Y < 0 || p.Y > localcaptcha.Height || p.T < last || p.T > int(localChallengeTTL.Milliseconds()) {
			return nil
		}
		last = p.T
	}
	return points
}

func (s *AuthService) SolveLocalCaptcha(ctx context.Context, scope LocalCaptchaScope, req LocalCaptchaRequest) (*LocalCaptchaResult, error) {
	a, err := s.startLocalCaptcha(ctx, scope, req, "verify")
	if err != nil {
		return nil, err
	}
	raw, err := s.localCaptcha.Take(ctx, s.localDigest("challenge", a.binding, req.ID))
	if err != nil {
		return nil, ErrLocalCaptchaUnavailable.WithCause(err)
	}
	if raw == "" {
		return nil, ErrLocalCaptchaExpired
	}
	var state localCaptchaState
	if err = json.Unmarshal([]byte(raw), &state); err != nil {
		return nil, ErrLocalCaptchaUnavailable.WithCause(err)
	}
	rec := a.record(state.Solution.Kind, "failed", "incorrect")
	if elapsed := time.Since(state.Started); elapsed > 0 {
		rec.ElapsedMS = elapsed.Milliseconds()
	}
	if rec.ElapsedMS >= localChallengeTTL.Milliseconds() {
		rec.Status, rec.Reason = "expired", "expired"
		s.recordLocalCaptcha(ctx, rec)
		return nil, ErrLocalCaptchaExpired
	}
	switch req.Input {
	case "pointer", "touch", "mixed", "keyboard":
		rec.Input = req.Input
	default:
		rec.Input = "unknown"
	}
	rec.Environment = localEnvironment(req.Environment)
	rec.Checks = localChecks(state.Environment, rec.Environment)
	trace := localTrace(req.Trace)
	rec.Moves = len(trace)
	if a.replay && state.Replay {
		rec.Trace = trace
	}
	if !localcaptcha.Check(state.Solution, req.Answer) {
		s.recordLocalCaptcha(ctx, rec)
		return nil, ErrLocalCaptchaInvalid
	}
	out, err := s.issueLocalProof(ctx, a)
	if err != nil {
		rec.Status, rec.Reason = "error", "service_error"
	} else {
		rec.Status, rec.Reason = "passed", "correct"
	}
	s.recordLocalCaptcha(ctx, rec)
	return out, err
}
