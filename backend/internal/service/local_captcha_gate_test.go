//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLocalCaptchaCannotSkipGateWithEmailCodeOrActionStart(t *testing.T) {
	ctx := context.Background()
	svc := newAuthServiceForCaptchaTest(map[string]string{SettingKeyLocalCaptchaEnabled: "true", SettingKeyEmailVerifyEnabled: "true"}, false, nil, nil)
	require.Error(t, svc.VerifyCaptchaForRegister(ctx, CaptchaProof{}, "", "123456"))
	require.Error(t, svc.VerifyCaptcha(ctx, CaptchaProof{}, ""))
	require.Error(t, svc.VerifyActionCaptchaIfEnabled(ctx, CaptchaProof{}, ""))
}

func TestLocalCaptchaConflictIncludesLocalProvider(t *testing.T) {
	settings := tencentCaptchaSettings()
	settings[SettingKeyLocalCaptchaEnabled] = "true"
	svc := newAuthServiceForCaptchaTest(settings, false, nil, nil)
	require.ErrorIs(t, svc.VerifyCaptcha(context.Background(), CaptchaProof{}, ""), ErrCaptchaProviderConflict)
	require.ErrorIs(t, svc.VerifyActionCaptchaIfEnabled(context.Background(), CaptchaProof{}, ""), ErrCaptchaProviderConflict)
}
