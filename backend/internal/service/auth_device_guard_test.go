//go:build unit

package service

import (
	"context"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

type deviceSignupRepo struct {
	*userRepoStub
	verified []bool
}

func (r *deviceSignupRepo) CreateWithEmailAliasGuard(ctx context.Context, user *User) error {
	r.verified = append(r.verified, DeviceGuardVerified(ctx))
	return r.userRepoStub.CreateWithEmailAliasGuard(ctx, user)
}

func TestAuthDeviceGuardRequiresVerifiedCodeNotJustSuppliedCode(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run("email_verification_"+strconv.FormatBool(enabled), func(t *testing.T) {
			repo := &deviceSignupRepo{userRepoStub: &userRepoStub{nextID: 28}}
			cache := &emailCacheStub{data: &VerificationCodeData{Code: "123456"}}
			auth := newAuthService(repo.userRepoStub, map[string]string{
				SettingKeyRegistrationEnabled: "true",
				SettingKeyEmailVerifyEnabled:  strconv.FormatBool(enabled),
			}, cache, nil)
			auth.userRepo = repo
			ctx := WithGuardContext(context.Background(), &GuardContext{Policy: GuardPolicy{Mode: "enforce"}})
			_, _, err := auth.RegisterWithVerification(ctx, "new@example.org", "password", "123456", "", "", "")
			require.NoError(t, err)
			require.Equal(t, []bool{enabled}, repo.verified)
		})
	}
}

func TestAuthDeviceGuardRegistrationErrorsReachCaller(t *testing.T) {
	denied := ErrDeviceRegisterLimit
	for _, tc := range []struct {
		name     string
		register func(context.Context, *AuthService) error
	}{
		{"password", func(ctx context.Context, auth *AuthService) error {
			_, _, err := auth.Register(ctx, "new@example.org", "password")
			return err
		}},
		{"third_party", func(ctx context.Context, auth *AuthService) error {
			_, _, err := auth.LoginOrRegisterOAuthWithTokenPair(ctx, "new@example.org", "new", "", "", "oidc")
			return err
		}},
		{"verified_email", func(ctx context.Context, auth *AuthService) error {
			_, _, err := auth.RegisterVerifiedOAuthEmailAccount(ctx, "new@example.org", "password", "", "google")
			return err
		}},
		{"pending_email", func(ctx context.Context, auth *AuthService) error {
			_, _, err := auth.RegisterOAuthEmailAccount(ctx, "new@example.org", "password", "123456", "", "oidc")
			return err
		}},
		{"automatic_email", func(ctx context.Context, auth *AuthService) error {
			_, _, err := auth.createEmailOAuthUser(ctx, "new@example.org", "new", "github", "", "", nil)
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &userRepoStub{createErr: denied}
			cache := &emailCacheStub{data: &VerificationCodeData{Code: "123456"}}
			auth := newAuthService(repo, map[string]string{SettingKeyRegistrationEnabled: "true"}, cache, nil)
			auth.refreshTokenCache = &refreshTokenCacheStub{}
			require.ErrorIs(t, tc.register(context.Background(), auth), denied)
			require.Empty(t, repo.created)
		})
	}
}
