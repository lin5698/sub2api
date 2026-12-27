//go:build unit

package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/localcaptcha"
	"github.com/stretchr/testify/require"
)

// Capture only the state that would normally go to Redis; never add a
// test-only answer field to the public puzzle or a production bypass.
type captchaFlowStore struct {
	LocalCaptchaStore
	values  map[string]string
	last    string
	records []LocalCaptchaRecord
	failure error
}

func (f *captchaFlowStore) Allow(context.Context, []LocalCaptchaLimit) (bool, error) {
	return f.failure == nil, f.failure
}
func (f *captchaFlowStore) Put(_ context.Context, key, value string, _ time.Duration) error {
	if f.failure != nil {
		return f.failure
	}
	f.values[key] = value
	f.last = value
	return nil
}
func (f *captchaFlowStore) Get(_ context.Context, key string) (string, error) {
	return f.values[key], f.failure
}
func (f *captchaFlowStore) Take(ctx context.Context, key string) (string, error) {
	v, err := f.Get(ctx, key)
	if err == nil {
		delete(f.values, key)
	}
	return v, err
}
func (f *captchaFlowStore) SaveRecord(_ context.Context, rec LocalCaptchaRecord) error {
	f.records = append(f.records, rec)
	return f.failure
}

func localFlowFixture(settings map[string]string) (*AuthService, *captchaFlowStore) {
	settings[SettingKeyRegistrationEnabled] = "true"
	settings[SettingKeyLocalCaptchaEnabled] = "true"
	svc := newAuthService(&userRepoStub{exists: true}, settings, &emailCacheStub{data: &VerificationCodeData{Code: "123456"}}, nil)
	store := &captchaFlowStore{values: make(map[string]string)}
	svc.SetLocalCaptchaStore(store)
	return svc, store
}

func localFlowSolve(t *testing.T, svc *AuthService, store *captchaFlowStore, scope LocalCaptchaScope, req LocalCaptchaRequest) CaptchaProof {
	t.Helper()
	ctx := context.Background()
	puzzle, err := svc.NewLocalCaptchaChallenge(ctx, scope, req)
	require.NoError(t, err)
	require.NotEmpty(t, puzzle.ID)
	require.Empty(t, puzzle.Token)
	var state localCaptchaState
	require.NoError(t, json.Unmarshal([]byte(store.last), &state))
	req.ID = puzzle.ID
	req.Answer = localcaptcha.Answer{X: state.Solution.X, Angle: state.Solution.Angle, Points: state.Solution.Points}
	req.Input = "keyboard"
	req.Trace = []LocalCaptchaPoint{{X: 30, Y: 12, T: 25}, {X: 34, Y: 12, T: 70}}
	scope.Network = "changed"
	proof, err := svc.SolveLocalCaptcha(ctx, scope, req)
	require.NoError(t, err)
	require.NotEmpty(t, proof.Token)
	_, err = svc.SolveLocalCaptcha(ctx, scope, req)
	require.ErrorIs(t, err, ErrLocalCaptchaExpired)
	return CaptchaProof{TurnstileToken: proof.Token, Local: &LocalCaptchaAttempt{Scope: scope, Target: req.Target, Action: req.Action}}
}

func TestLocalCaptchaProofScopeAndReplay(t *testing.T) {
	ctx := context.Background()
	for _, kind := range []string{"slide", "click", "rotate"} {
		t.Run(kind, func(t *testing.T) {
			settings := map[string]string{}
			svc, store := localFlowFixture(settings)
			scope := LocalCaptchaScope{Browser: "browser-a", Network: "network-a"}
			req := LocalCaptchaRequest{Action: CaptchaLogin, Target: "owner@example.test", Kind: kind, Environment: &LocalCaptchaEnvironment{Platform: "mobile"}}
			p := localFlowSolve(t, svc, store, scope, req)
			require.Len(t, store.records, 1)
			rec := store.records[0]
			require.Equal(t, "passed", rec.Status)
			require.Equal(t, 2, rec.Moves)
			require.Empty(t, rec.Trace)
			require.Equal(t, map[string]bool{"platform": true}, rec.Checks)
			for k, v := range store.values {
				for _, raw := range []string{req.Target, scope.Browser, p.TurnstileToken} {
					require.NotContains(t, k+v, raw)
				}
			}
			for _, bad := range []LocalCaptchaAttempt{{Scope: scope, Action: CaptchaRegister, Target: req.Target}, {Scope: scope, Action: CaptchaLogin, Target: "other@example.test"}, {Scope: LocalCaptchaScope{Browser: "browser-b"}, Action: CaptchaLogin, Target: req.Target}} {
				require.ErrorIs(t, svc.VerifyCaptcha(ctx, CaptchaProof{Local: &bad, TurnstileToken: p.TurnstileToken}, ""), ErrLocalCaptchaExpired)
			}
			p.Local.Target = strings.ToUpper(req.Target)
			require.NoError(t, svc.VerifyCaptcha(ctx, p, ""))
			require.ErrorIs(t, svc.VerifyCaptcha(ctx, p, ""), ErrLocalCaptchaExpired)
			// Passing a puzzle alone does not make the browser familiar.
			fresh, err := svc.NewLocalCaptchaChallenge(ctx, scope, req)
			require.NoError(t, err)
			require.NotNil(t, fresh.Puzzle)
			svc.RememberLocalLogin(ctx, scope, req.Target)
			trusted, err := svc.NewLocalCaptchaChallenge(ctx, scope, req)
			require.NoError(t, err)
			require.NotEmpty(t, trusted.Token)
			require.Nil(t, trusted.Puzzle)
			settings[SettingKeyLocalCaptchaMode] = LocalCaptchaModeAlways
			oldProof := CaptchaProof{TurnstileToken: trusted.Token, Local: p.Local}
			require.ErrorIs(t, svc.VerifyCaptcha(ctx, oldProof, ""), ErrLocalCaptchaExpired, "always mode must not accept a prior adaptive exemption")
			settings[SettingKeyLocalCaptchaReplayEnabled] = "true"
			localFlowSolve(t, svc, store, scope, req)
			require.Len(t, store.records[len(store.records)-1].Trace, 2)
		})
	}
}

func TestLocalCaptchaEmailFlowRequiresSuccessAndEmailVerification(t *testing.T) {
	ctx := context.Background()
	for _, oauth := range []bool{false, true} {
		send, register := CaptchaSendCode, CaptchaRegister
		settings := map[string]string{SettingKeyEmailVerifyEnabled: "true"}
		if oauth {
			send, register = CaptchaOAuthSendCode, CaptchaOAuthRegister
			settings[SettingKeyEmailVerifyEnabled] = "false"
		}
		t.Run(register, func(t *testing.T) {
			svc, store := localFlowFixture(settings)
			scope := LocalCaptchaScope{Browser: "browser"}
			const email = "owner@example.test"
			p := localFlowSolve(t, svc, store, scope, LocalCaptchaRequest{Action: send, Target: email, Kind: "slide"})
			require.NoError(t, svc.VerifyCaptcha(ctx, p, ""))
			submit := func(browser LocalCaptchaScope, target, code string) error {
				proof := CaptchaProof{Local: &LocalCaptchaAttempt{Scope: browser, Target: target, Action: register}}
				if oauth {
					if err := svc.VerifyCaptcha(ctx, proof, ""); err != nil {
						return err
					}
					_, _, err := svc.RegisterOAuthEmailAccount(proof.RegistrationContext(ctx), target, "password", code, "", "github")
					return err
				}
				if err := svc.VerifyCaptchaForRegister(ctx, proof, "", code); err != nil {
					return err
				}
				_, _, err := svc.RegisterWithVerification(proof.RegistrationContext(ctx), target, "password", code, "", "", "")
				return err
			}
			require.ErrorIs(t, submit(scope, email, "123456"), ErrLocalCaptchaExpired, "an unconfirmed send must not authorize registration")
			require.NoError(t, svc.ConfirmLocalCodeSent(ctx, p))
			require.ErrorIs(t, submit(scope, "other@example.test", "123456"), ErrLocalCaptchaExpired)
			require.ErrorIs(t, submit(LocalCaptchaScope{Browser: "another"}, email, "123456"), ErrLocalCaptchaExpired)
			require.ErrorIs(t, submit(scope, email, "000000"), ErrInvalidVerifyCode)
			// The existing-user fixture stops registration just after the valid code.
			require.ErrorIs(t, submit(scope, email, "123456"), ErrEmailExists)
			require.ErrorIs(t, submit(scope, email, "123456"), ErrLocalCaptchaExpired)
		})
	}
}

func TestLocalCaptchaFailureDoesNotAuthorizeOrReportWrongAnswer(t *testing.T) {
	svc, store := localFlowFixture(map[string]string{})
	ctx := context.Background()
	scope := LocalCaptchaScope{Browser: "browser"}
	req := LocalCaptchaRequest{Kind: "slide", Action: CaptchaPasskeyLogin}
	out, err := svc.NewLocalCaptchaChallenge(ctx, scope, req)
	require.NoError(t, err)
	require.NotEmpty(t, out.Token)
	p := CaptchaProof{TurnstileToken: out.Token, Local: &LocalCaptchaAttempt{Scope: scope, Action: CaptchaPasskeyLogin}}
	store.failure = context.DeadlineExceeded
	require.ErrorIs(t, svc.VerifyActionCaptchaIfEnabled(ctx, p, ""), ErrLocalCaptchaUnavailable)
	_, err = svc.NewLocalCaptchaChallenge(ctx, scope, req)
	require.ErrorIs(t, err, ErrLocalCaptchaUnavailable)
	require.Len(t, store.records, 1)
	store.failure = nil
	require.NoError(t, svc.VerifyActionCaptchaIfEnabled(ctx, p, ""))
	require.ErrorIs(t, svc.VerifyActionCaptchaIfEnabled(ctx, p, ""), ErrLocalCaptchaExpired)
}
