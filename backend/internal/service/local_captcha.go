package service

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/mail"
	"regexp"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/localcaptcha"
)

const (
	localChallengeTTL  = 3 * time.Minute
	localProofTTL      = 2 * time.Minute
	localAssistanceTTL = 15 * time.Minute
)

var (
	ErrLocalCaptchaInvalid     = infraerrors.BadRequest("LOCAL_CAPTCHA_INVALID", "Verification failed. Please try a new challenge.")
	ErrLocalCaptchaExpired     = infraerrors.Conflict("LOCAL_CAPTCHA_EXPIRED", "Verification has expired. Please start again.")
	ErrLocalCaptchaLimit       = infraerrors.TooManyRequests("LOCAL_CAPTCHA_LIMIT", "Too many verification requests. Please try again later.")
	ErrLocalCaptchaUnavailable = infraerrors.ServiceUnavailable("LOCAL_CAPTCHA_UNAVAILABLE", "Local verification is temporarily unavailable.")
	localIDPattern             = regexp.MustCompile(`^[0-9a-f]{32}$`)
	localLanguagePattern       = regexp.MustCompile(`^[A-Za-z]{2,8}([-_][A-Za-z0-9]{1,8}){0,4}$`)
)

func (s *AuthService) SetLocalCaptchaStore(store LocalCaptchaStore) { s.localCaptcha = store }

func localCaptchaID() string {
	var id [16]byte
	_, _ = rand.Read(id[:]) // crypto/rand.Read always fills the buffer or terminates.
	return hex.EncodeToString(id[:])
}

// The signing key and each kind of storage key use separate domains. No
// bearer proof, email address, IP or raw browser cookie is a Redis key.
func (s *AuthService) localDigest(purpose string, parts ...string) string {
	mac := hmac.New(sha256.New, []byte(s.cfg.JWT.Secret))
	_, _ = mac.Write([]byte("colink/local-captcha/v1/" + purpose + "\x00" + strings.Join(parts, "\x00")))
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *AuthService) LocalCaptchaCookieKey() []byte {
	if s == nil || s.cfg == nil || s.cfg.JWT.Secret == "" {
		return nil
	}
	return []byte(s.localDigest("cookie"))
}

func (s *AuthService) localConfig(ctx context.Context) (CaptchaProviderConfig, error) {
	if s == nil || s.settingService == nil || s.localCaptcha == nil || len(s.LocalCaptchaCookieKey()) == 0 {
		return CaptchaProviderConfig{}, ErrLocalCaptchaUnavailable
	}
	cfg, err := s.settingService.GetCaptchaProviderConfig(ctx)
	if err != nil {
		return cfg, ErrLocalCaptchaUnavailable.WithCause(err)
	}
	if !cfg.LocalCaptchaEnabled {
		return cfg, ErrLocalCaptchaUnavailable
	}
	if cfg.TurnstileEnabled || cfg.Aliyun.Enabled || cfg.Tencent.Enabled {
		return cfg, ErrCaptchaProviderConflict
	}
	return cfg, nil
}

type localCaptchaSession struct {
	action, target, binding string
	scope                   LocalCaptchaScope
	mode                    string
	replay                  bool
}

func (s *AuthService) localSession(scope LocalCaptchaScope, action, target string, cfg CaptchaProviderConfig) (localCaptchaSession, error) {
	if s.localCaptcha == nil || s.cfg == nil || s.cfg.JWT.Secret == "" {
		return localCaptchaSession{}, ErrLocalCaptchaUnavailable
	}
	if scope.Browser == "" {
		return localCaptchaSession{}, ErrLocalCaptchaExpired
	}
	target = strings.ToLower(strings.TrimSpace(target))
	switch action {
	case CaptchaPasskeyLogin:
		if target != "" {
			return localCaptchaSession{}, ErrLocalCaptchaInvalid
		}
	case CaptchaOAuthStart:
		if normalizeOAuthSignupSource(target) == "email" {
			return localCaptchaSession{}, ErrLocalCaptchaInvalid
		}
	case CaptchaLogin, CaptchaRegister, CaptchaSendCode, CaptchaForgotPassword, CaptchaOAuthSendCode, CaptchaOAuthRegister:
		addr, err := mail.ParseAddress(target)
		if err != nil || len(target) > 254 || addr.Address != target {
			return localCaptchaSession{}, ErrLocalCaptchaInvalid
		}
	default:
		return localCaptchaSession{}, ErrLocalCaptchaInvalid
	}
	return localCaptchaSession{action: action, target: target, binding: s.localDigest("binding", action, target, scope.Browser, cfg.LocalCaptchaMode), scope: scope, mode: cfg.LocalCaptchaMode, replay: cfg.LocalCaptchaReplayEnabled}, nil
}

func (a localCaptchaSession) record(kind, status, reason string) LocalCaptchaRecord {
	target := a.target
	if strings.Contains(target, "@") {
		target = MaskEmail(target)
	}
	return LocalCaptchaRecord{ID: localCaptchaID(), CreatedAt: time.Now().UTC(), Action: a.action, Kind: kind, Status: status, Mode: a.mode, MaskedTarget: target, Reason: reason}
}

// Reporting must not turn a successfully solved puzzle into a failure. The
// challenge, proof, limits and manual queue themselves always fail closed.
func (s *AuthService) recordLocalCaptcha(ctx context.Context, rec LocalCaptchaRecord) {
	if err := s.localCaptcha.SaveRecord(ctx, rec); err != nil {
		slog.Warn("local captcha event could not be stored", "status", rec.Status, "error", err)
	}
}

func (s *AuthService) issueLocalProof(ctx context.Context, a localCaptchaSession) (*LocalCaptchaResult, error) {
	token := localCaptchaID()
	if err := s.localCaptcha.Put(ctx, s.localDigest("proof", a.binding, token), "1", localProofTTL); err != nil {
		return nil, ErrLocalCaptchaUnavailable.WithCause(err)
	}
	return &LocalCaptchaResult{Token: token, ExpiresIn: int(localProofTTL / time.Second)}, nil
}

type localCaptchaState struct {
	Solution    localcaptcha.Solution
	Started     time.Time
	Environment *LocalCaptchaEnvironment
	Replay      bool
}

func (s *AuthService) NewLocalCaptchaChallenge(ctx context.Context, scope LocalCaptchaScope, req LocalCaptchaRequest) (*LocalCaptchaResult, error) {
	switch req.Kind {
	case localcaptcha.KindSlide, localcaptcha.KindClick, localcaptcha.KindRotate:
	default:
		return nil, ErrLocalCaptchaInvalid
	}
	a, err := s.startLocalCaptcha(ctx, scope, req, "challenge")
	if err != nil {
		return nil, err
	}
	trusted, err := s.localTrusted(ctx, a)
	if err != nil {
		return nil, err
	}
	if trusted {
		out, err := s.issueLocalProof(ctx, a)
		if err == nil {
			s.recordLocalCaptcha(ctx, a.record("trusted", "passed", "trusted"))
		}
		return out, err
	}
	puzzle, solution, err := localcaptcha.Generate(req.Kind)
	if err != nil {
		s.recordLocalCaptcha(ctx, a.record(req.Kind, "error", "service_error"))
		return nil, ErrLocalCaptchaUnavailable.WithCause(err)
	}
	state := localCaptchaState{Solution: solution, Started: time.Now().UTC(), Environment: localEnvironment(req.Environment), Replay: a.replay}
	data, err := json.Marshal(state)
	if err != nil {
		return nil, ErrLocalCaptchaUnavailable.WithCause(err)
	}
	id := localCaptchaID()
	if err = s.localCaptcha.Put(ctx, s.localDigest("challenge", a.binding, id), string(data), localChallengeTTL); err != nil {
		return nil, ErrLocalCaptchaUnavailable.WithCause(err)
	}
	return &LocalCaptchaResult{Puzzle: &puzzle, ID: id, ExpiresIn: int(localChallengeTTL / time.Second)}, nil
}
