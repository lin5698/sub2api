//go:build unit

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/pquerna/otp/totp"
	"github.com/stretchr/testify/require"
)

type deviceLoginRepo struct {
	service.UserRepository
	checked []int64
}

func (r *deviceLoginRepo) GuardDeviceLogin(_ context.Context, user *service.User) error {
	r.checked = append(r.checked, user.ID)
	return service.ErrDeviceReviewPending.WithMetadata(map[string]string{"review_ref": strings.Repeat("ab", 32)})
}

func deviceLoginContext() context.Context {
	policy := service.DefaultGuardPolicy()
	policy.Mode = "enforce"
	maxAccounts := 1
	policy.LoginLimit = &maxAccounts
	return service.WithGuardContext(context.Background(), &service.GuardContext{
		Policy: policy, DeviceHash: strings.Repeat("a", 64), FlowHash: strings.Repeat("b", 64),
	})
}

func deviceLoginRequest(t *testing.T, handler gin.HandlerFunc, body map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	payload, err := json.Marshal(body)
	require.NoError(t, err)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(deviceLoginContext(), http.MethodPost, "/api/v1/auth/login", strings.NewReader(string(payload)))
	c.Request.Header.Set("Content-Type", "application/json")
	handler(c)
	return w
}

func TestAuthDeviceGuardBlocksLoginOnlyAfterFinalFactor(t *testing.T) {
	for _, tc := range []struct {
		name                string
		twoFactor, fallback bool
	}{
		{name: "password"},
		{name: "access_token_fallback", fallback: true},
		{name: "totp", twoFactor: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			secret := "JBSWY3DPEHPK3PXP"
			user := &service.User{ID: 91, Email: "owner@example.org", Role: service.RoleUser, Status: service.StatusActive, TotpEnabled: tc.twoFactor, TotpSecretEncrypted: &secret}
			repo := &deviceLoginRepo{UserRepository: &userHandlerRepoStub{user: user}}
			cfg := &config.Config{JWT: config.JWTConfig{Secret: "test-secret", ExpireHour: 1, RefreshTokenExpireDays: 7}}
			settings := service.NewSettingService(&oauthPendingFlowSettingRepoStub{values: map[string]string{service.SettingKeyTotpEnabled: boolSettingValue(tc.twoFactor)}}, cfg)
			cache := &oauthPendingFlowRefreshTokenCacheStub{}
			var refresh service.RefreshTokenCache = cache
			if tc.fallback {
				refresh = nil
			}
			auth := service.NewAuthService(nil, repo, nil, refresh, cfg, settings, nil, nil, nil, nil, nil, nil, nil)
			password, err := auth.HashPassword("secret-123")
			require.NoError(t, err)
			user.PasswordHash = password
			h := &AuthHandler{authService: auth, settingSvc: settings, userService: service.NewUserService(repo, nil, nil, nil)}
			if tc.twoFactor {
				h.totpService = service.NewTotpService(repo, oauthPendingFlowTotpEncryptorStub{}, &oauthPendingFlowTotpCacheStub{}, settings, nil, nil)
			}
			w := deviceLoginRequest(t, h.Login, map[string]string{"email": user.Email, "password": "secret-123"})
			if tc.twoFactor {
				require.Equal(t, http.StatusOK, w.Code, w.Body.String())
				require.Empty(t, repo.checked)
				require.Empty(t, cache.stored)
				payload := decodeJSONResponseData(t, w)
				require.Equal(t, true, payload["requires_2fa"])
				code, err := totp.GenerateCode(secret, time.Now().UTC())
				require.NoError(t, err)
				w = deviceLoginRequest(t, h.Login2FA, map[string]string{"temp_token": payload["temp_token"].(string), "totp_code": code})
			}
			require.Equal(t, http.StatusForbidden, w.Code)
			require.Contains(t, w.Body.String(), "DEVICE_REVIEW_PENDING")
			require.Contains(t, w.Body.String(), strings.Repeat("ab", 32))
			require.NotContains(t, w.Body.String(), "access_token")
			require.NotContains(t, w.Body.String(), "refresh_token")
			require.Equal(t, []int64{user.ID}, repo.checked)
			if !tc.fallback {
				require.Len(t, cache.stored, 1)
			}
			require.Equal(t, cache.stored, cache.revoked)
		})
	}
}

func TestAuthDeviceGuardDenialStopsOIDCFastPath(t *testing.T) {
	h, client := newOAuthPendingFlowTestHandlerWithDependencies(t, oauthPendingFlowTestHandlerOptions{
		settingValues: map[string]string{
			service.SettingKeyAuthSourceDefaultOIDCBalance:          "8",
			service.SettingKeyAuthSourceDefaultOIDCGrantOnFirstBind: "true",
		},
	})
	t.Cleanup(func() { _ = client.Close() })
	ctx := deviceLoginContext()
	user, err := client.User.Create().SetEmail("oidc@example.org").SetUsername("owner").
		SetPasswordHash("hash").SetRole(service.RoleUser).SetStatus(service.StatusActive).Save(ctx)
	require.NoError(t, err)
	repo := &deviceLoginRepo{UserRepository: &oauthPendingFlowUserRepo{client: client}}
	cache := &oauthPendingFlowRefreshTokenCacheStub{}
	cfg := &config.Config{JWT: config.JWTConfig{Secret: "test-secret", ExpireHour: 1, RefreshTokenExpireDays: 7}}
	h.authService = service.NewAuthService(client, repo, nil, cache, cfg, h.settingSvc, nil, nil, nil, nil, nil, nil, nil)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/auth/oauth/oidc/callback", nil)
	identity := service.PendingAuthIdentityKey{ProviderType: "oidc", ProviderKey: "https://issuer.example.org", ProviderSubject: "owner"}
	handled := h.tryOIDCVerifiedEmailFastPath(c, "/auth/oidc/callback", "/dashboard", identity, user.Email, user.Username, nil)
	require.True(t, handled, "a device denial must not retry through the registration flow")
	require.Equal(t, http.StatusFound, w.Code)
	location := w.Header().Get("Location")
	require.Contains(t, location, "error=DEVICE_REVIEW_PENDING")
	require.Contains(t, location, "review_ref="+strings.Repeat("ab", 32))
	require.NotContains(t, location, "access_token=")
	require.NotContains(t, location, "refresh_token=")
	require.Equal(t, []int64{user.ID}, repo.checked)
	require.Empty(t, cache.stored, "authorization must precede binding and credential issuance")
	require.Equal(t, cache.stored, cache.revoked)
	after, err := client.User.Get(ctx, user.ID)
	require.NoError(t, err)
	require.Nil(t, after.LastLoginAt)
	require.Zero(t, client.AuthIdentity.Query().CountX(ctx), "a pending login must not bind an identity")
	require.Equal(t, user.Balance, after.Balance)
	require.Zero(t, countProviderGrantRecords(t, client, user.ID, "oidc", "first_bind"))
}

func TestAuthDeviceGuardPendingLoginDoesNotBindOrConsume(t *testing.T) {
	for _, path := range []string{"password_bind", "totp_bind", "exchange", "provider_login"} {
		t.Run(path, func(t *testing.T) {
			h, client := newOAuthPendingFlowTestHandlerWithDependencies(t, oauthPendingFlowTestHandlerOptions{
				settingValues: map[string]string{
					service.SettingKeyTotpEnabled:                           "true",
					service.SettingKeyAuthSourceDefaultOIDCBalance:          "8",
					service.SettingKeyAuthSourceDefaultOIDCGrantOnFirstBind: "true",
				},
				totpCache: &oauthPendingFlowTotpCacheStub{}, totpEncryptor: oauthPendingFlowTotpEncryptorStub{},
			})
			t.Cleanup(func() { _ = client.Close() })
			ctx := deviceLoginContext()
			repo := &deviceLoginRepo{UserRepository: &oauthPendingFlowUserRepo{client: client}}
			cache := &oauthPendingFlowRefreshTokenCacheStub{}
			cfg := &config.Config{JWT: config.JWTConfig{Secret: "test-secret", ExpireHour: 1, RefreshTokenExpireDays: 7}}
			h.authService = service.NewAuthService(client, repo, nil, cache, cfg, h.settingSvc, nil, nil, nil, nil, nil, nil, nil)
			hash, err := h.authService.HashPassword("secret-123")
			require.NoError(t, err)
			const secret = "JBSWY3DPEHPK3PXP"
			u := client.User.Create().SetEmail("pending@example.org").SetPasswordHash(hash).SetRole(service.RoleUser).
				SetStatus(service.StatusActive).SetTotpEnabled(path == "totp_bind").SetTotpSecretEncrypted(secret).SaveX(ctx)
			session := client.PendingAuthSession.Create().SetSessionToken("pending-login").SetIntent(oauthIntentLogin).
				SetProviderType("oidc").SetProviderKey("https://issuer.example").SetProviderSubject("owner").
				SetTargetUserID(u.ID).SetResolvedEmail(u.Email).SetBrowserSessionKey("pending-browser").
				SetLocalFlowState(map[string]any{"completion_response": map[string]any{"redirect": "/dashboard"}}).
				SetUpstreamIdentityClaims(map[string]any{"suggested_display_name": "New Name"}).SetExpiresAt(time.Now().Add(time.Minute)).SaveX(ctx)
			if path == "provider_login" {
				pair, _, err := h.authService.LoginOrRegisterOAuthWithBinding(ctx, u.Email, "New Name", "", "", "", "oidc", func(ctx context.Context, id int64) error {
					return applyPendingOAuthAdoptionAndConsumeSession(ctx, client, h.authService, h.userService, session, nil, id)
				})
				require.ErrorIs(t, err, service.ErrDeviceReviewPending)
				require.Nil(t, pair)
			} else {
				body := `{"email":"pending@example.org","password":"secret-123","adopt_display_name":true,"adopt_avatar":false}`
				w := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(w)
				c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/auth/oauth/oidc/bind-login", strings.NewReader(body))
				c.Request.Header.Set("Content-Type", "application/json")
				c.Request.AddCookie(encodedCookie(oauthPendingSessionCookieName, session.SessionToken))
				c.Request.AddCookie(encodedCookie(oauthPendingBrowserCookieName, session.BrowserSessionKey))
				if path == "exchange" {
					h.ExchangePendingOAuthCompletion(c)
				} else {
					h.BindOIDCOAuthLogin(c)
				}
				if path == "totp_bind" {
					require.Empty(t, repo.checked)
					temp := decodeJSONResponseData(t, w)["temp_token"].(string)
					code, err := totp.GenerateCode(secret, time.Now().UTC())
					require.NoError(t, err)
					w = deviceLoginRequest(t, h.Login2FA, map[string]string{"temp_token": temp, "totp_code": code})
				}
				require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
				require.Contains(t, w.Body.String(), "DEVICE_REVIEW_PENDING")
				require.NotContains(t, w.Body.String(), "access_token")
			}
			require.Equal(t, []int64{u.ID}, repo.checked)
			require.Equal(t, cache.stored, cache.revoked)
			require.Nil(t, client.PendingAuthSession.GetX(ctx, session.ID).ConsumedAt)
			require.Zero(t, client.AuthIdentity.Query().CountX(ctx))
			after := client.User.GetX(ctx, u.ID)
			require.Equal(t, u.Balance, after.Balance)
			require.Equal(t, u.Username, after.Username)
			require.Nil(t, after.LastLoginAt)
			require.Zero(t, countProviderGrantRecords(t, client, u.ID, "oidc", "first_bind"))
		})
	}
}

func TestAuthDeviceGuardOAuthRedirectWhitelistsReviewRef(t *testing.T) {
	ref := strings.Repeat("019b", 16)
	for _, tc := range []struct {
		name   string
		reason string
		ref    string
		want   string
	}{
		{"pending", "DEVICE_REVIEW_PENDING", ref, ref},
		{"rejected", "DEVICE_REVIEW_REJECTED", ref, ref},
		{"unexpected_metadata", "DEVICE_REGISTER_LIMIT", ref, ""},
		{"internal_identifier", "DEVICE_REVIEW_PENDING", "12345", ""},
		{"invalid_case", "DEVICE_REVIEW_PENDING", strings.ToUpper(ref), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodGet, "/oauth/callback", nil)
			err := infraerrors.Forbidden(tc.reason, "device approval required").WithMetadata(map[string]string{
				"review_ref": tc.ref, "access_token": "secret", "refresh_token": "secret", "user_id": "12345",
			})
			redirectOAuthLoginError(c, "/auth/callback", err)
			location, parseErr := url.Parse(w.Header().Get("Location"))
			require.NoError(t, parseErr)
			require.Empty(t, location.RawQuery)
			fragment, parseErr := url.ParseQuery(location.Fragment)
			require.NoError(t, parseErr)
			want := url.Values{"error": {tc.reason}, "error_message": {err.Message}}
			if tc.want != "" {
				want.Set("review_ref", tc.want)
			}
			require.Equal(t, want, fragment)
		})
	}
}

func TestOAuthRegistrationBindingFailureRollsBackNewAccount(t *testing.T) {
	for _, path := range []string{"verified_email", "pending_registration", "existing_user"} {
		t.Run(path, func(t *testing.T) {
			ctx := context.Background()
			cache := &oauthPendingFlowRefreshTokenCacheStub{}
			affiliate := newOAuthEmailAffiliateRepoStub(map[string]int64{"AFF123": 2002})
			h, client := newOAuthPendingFlowTestHandlerWithDependencies(t, oauthPendingFlowTestHandlerOptions{
				refreshCache: cache, invitationEnabled: true,
				settingValues: map[string]string{service.SettingKeyAffiliateEnabled: "true"},
				affiliateFactory: func(_ *dbent.Client, settings *service.SettingService) *service.AffiliateService {
					return service.NewAffiliateService(affiliate, settings, nil, nil)
				},
			})
			t.Cleanup(func() { _ = client.Close() })
			const email = "auth-rollback@example.org"
			var existing *dbent.User
			if path == "existing_user" {
				existing = client.User.Create().SetEmail(email).SetUsername("original").SetPasswordHash("hash").
					SetBalance(8).SetStatus(service.StatusActive).SaveX(ctx)
			}
			invitation := client.RedeemCode.Create().SetCode("INV-ROLLBACK").SetType(service.RedeemTypeInvitation).
				SetStatus(service.StatusUnused).SetValue(0).SaveX(ctx)
			bindFailed := errors.New("identity write rejected")
			called := false
			client.AuthIdentity.Use(func(next dbent.Mutator) dbent.Mutator {
				return dbent.MutateFunc(func(ctx context.Context, m dbent.Mutation) (dbent.Value, error) {
					called = true
					if existing == nil {
						tx := dbent.TxFromContext(ctx)
						require.NotNil(t, tx)
						user := tx.Client().User.Query().OnlyX(ctx)
						used := tx.Client().RedeemCode.GetX(ctx, invitation.ID)
						require.Equal(t, &user.ID, used.UsedBy)
					}
					return nil, bindFailed
				})
			})
			if path == "pending_registration" {
				session := client.PendingAuthSession.Create().SetSessionToken("oauth-fail-session").SetIntent(oauthIntentLogin).
					SetProviderType("linuxdo").SetProviderKey("linuxdo").SetProviderSubject("oauth-new-user").
					SetResolvedEmail(email).SetBrowserSessionKey("oauth-fail-browser").
					SetUpstreamIdentityClaims(map[string]any{"username": "new"}).SetExpiresAt(time.Now().Add(time.Minute)).SaveX(ctx)
				w := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(w)
				c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/auth/oauth/linuxdo/complete-registration",
					strings.NewReader(`{"invitation_code":"INV-ROLLBACK","aff_code":"AFF123"}`))
				c.Request.Header.Set("Content-Type", "application/json")
				c.Request.AddCookie(encodedCookie(oauthPendingSessionCookieName, session.SessionToken))
				c.Request.AddCookie(encodedCookie(oauthPendingBrowserCookieName, session.BrowserSessionKey))
				h.CompleteLinuxDoOAuthRegistration(c)
				require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
				require.Contains(t, w.Body.String(), "PENDING_AUTH_BIND_APPLY_FAILED")
				require.Nil(t, client.PendingAuthSession.GetX(ctx, session.ID).ConsumedAt)
			} else {
				pair, _, err := h.authService.LoginOrRegisterVerifiedEmailOAuthWithInvitation(ctx, service.EmailOAuthIdentityInput{
					ProviderType: "oidc", ProviderSubject: "new-subject", Email: email, EmailVerified: true,
				}, invitation.Code, "AFF123")
				require.ErrorIs(t, err, bindFailed)
				require.Nil(t, pair)
			}
			require.True(t, called)
			require.Empty(t, cache.stored)
			require.Empty(t, affiliate.ensureUserIDs)
			require.Empty(t, affiliate.bindCalls)
			require.Zero(t, client.AuthIdentity.Query().CountX(ctx))
			require.Nil(t, client.RedeemCode.GetX(ctx, invitation.ID).UsedBy)
			if existing == nil {
				require.Zero(t, client.User.Query().CountX(ctx))
			} else {
				user := client.User.GetX(ctx, existing.ID)
				require.Equal(t, "original", user.Username)
				require.Equal(t, 8.0, user.Balance)
			}
		})
	}
}
