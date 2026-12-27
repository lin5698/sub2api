//go:build unit

package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestLocalCaptchaSettingsRoundTrip(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{})
	invalidations := 0
	h.settingService.SetOnUpdateCallback(func() { invalidations++ })
	check := func(rec *httptest.ResponseRecorder, enabled bool, mode string, replay bool) {
		t.Helper()
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var result struct{ Data map[string]any }
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
		require.Equal(t, enabled, result.Data["local_captcha_enabled"])
		require.Equal(t, mode, result.Data["local_captcha_mode"])
		require.Equal(t, replay, result.Data["local_captcha_replay_enabled"])
		cfg, err := h.settingService.GetCaptchaProviderConfig(context.Background())
		require.NoError(t, err)
		require.Equal(t, enabled, cfg.LocalCaptchaEnabled)
		require.Equal(t, mode, cfg.LocalCaptchaMode)
		require.Equal(t, replay, cfg.LocalCaptchaReplayEnabled)
	}
	get := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings", nil)
		h.GetSettings(c)
		return rec
	}
	check(get(), false, "adaptive", false)
	check(doUpdateSettings(t, h, map[string]any{
		"local_captcha_enabled":        true,
		"local_captcha_mode":           "always",
		"local_captcha_replay_enabled": true,
	}, nil), true, "always", true)
	require.Positive(t, invalidations)
	check(get(), true, "always", true)
	check(doUpdateSettings(t, h, map[string]any{"site_name": "Example"}, nil), true, "always", true)
	for _, key := range []string{"local_captcha_enabled", "local_captcha_mode", "local_captcha_replay_enabled"} {
		require.NotContains(t, repo.lastUpdates, key)
	}
	check(doUpdateSettings(t, h, map[string]any{"local_captcha_replay_enabled": false}, nil), true, "always", false)
	check(doUpdateSettings(t, h, map[string]any{"local_captcha_mode": "adaptive"}, nil), true, "adaptive", false)
	check(doUpdateSettings(t, h, map[string]any{"local_captcha_enabled": false}, nil), false, "adaptive", false)
}

func TestLocalCaptchaSettingsAuditOnlyReportsChangedKeys(t *testing.T) {
	before := &service.SystemSettings{LocalCaptchaMode: "adaptive"}
	after := &service.SystemSettings{LocalCaptchaEnabled: true, LocalCaptchaMode: "always", LocalCaptchaReplayEnabled: true}
	require.ElementsMatch(t, []string{"local_captcha_enabled", "local_captcha_mode", "local_captcha_replay_enabled"},
		diffSettings(before, after, nil, nil, UpdateSettingsRequest{}))
	require.Empty(t, diffSettings(after, after, nil, nil, UpdateSettingsRequest{}))
}

func TestLocalCaptchaSettingsRejectConflictingPartialUpdates(t *testing.T) {
	for _, other := range []string{"turnstile_enabled", "tencent_captcha_enabled", "aliyun_captcha_enabled"} {
		t.Run(other, func(t *testing.T) {
			for _, pair := range [][2]string{{other, "local_captcha_enabled"}, {"local_captcha_enabled", other}} {
				h, repo := newStepUpSwitchTestHandler(t, map[string]string{pair[0]: "true"})
				rec := doUpdateSettings(t, h, map[string]any{pair[1]: true}, nil)
				require.Equal(t, http.StatusBadRequest, rec.Code)
				require.Contains(t, rec.Body.String(), "cannot be enabled at the same time")
				require.Nil(t, repo.lastUpdates)
			}
			h, repo := newStepUpSwitchTestHandler(t, map[string]string{other: "true"})
			rec := doUpdateSettings(t, h, map[string]any{other: false, "local_captcha_enabled": true}, nil)
			require.Equal(t, http.StatusOK, rec.Code)
			require.Equal(t, "true", repo.values["local_captcha_enabled"])
			require.Equal(t, "false", repo.values[other])
		})
	}
}

func TestLocalCaptchaSettingsSwitchBackToConfiguredProvider(t *testing.T) {
	for _, other := range []string{"turnstile_enabled", "tencent_captcha_enabled", "aliyun_captcha_enabled"} {
		t.Run(other, func(t *testing.T) {
			h, repo := newStepUpSwitchTestHandler(t, map[string]string{
				"local_captcha_enabled": "true", "local_captcha_mode": "always",
				"turnstile_site_key": "site", "turnstile_secret_key": "saved-turnstile-secret",
				"tencent_captcha_app_id": "123456", "tencent_captcha_app_secret_key": "saved-app-secret",
				"tencent_captcha_cloud_secret_id": "saved-id", "tencent_captcha_cloud_secret_key": "saved-cloud-secret",
				"aliyun_captcha_access_key_id": "id", "aliyun_captcha_access_key_secret": "saved-aliyun-secret",
				"aliyun_captcha_scene_id": "scene", "aliyun_captcha_prefix": "prefix",
			})
			rec := doUpdateSettings(t, h, map[string]any{"local_captcha_enabled": false, other: true}, nil)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.Equal(t, "true", repo.values[other])
			require.Equal(t, "false", repo.values["local_captcha_enabled"])
			require.Equal(t, "always", repo.values["local_captcha_mode"])
			require.NotContains(t, rec.Body.String(), "saved-")
		})
	}
}

func TestLocalCaptchaSettingsRejectInvalidValues(t *testing.T) {
	for _, body := range []map[string]any{
		{"local_captcha_mode": "sometimes"}, {"local_captcha_mode": ""}, {"local_captcha_mode": nil},
		{"local_captcha_enabled": nil}, {"local_captcha_replay_enabled": nil},
	} {
		h, repo := newStepUpSwitchTestHandler(t, map[string]string{"local_captcha_enabled": "true", "local_captcha_mode": "always"})
		rec := doUpdateSettings(t, h, body, nil)
		require.Equal(t, http.StatusBadRequest, rec.Code, "body=%v", body)
		require.Nil(t, repo.lastUpdates)
	}
}

func TestLocalCaptchaSettingsSwitchRejectsClearedTurnstileSiteKey(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{
		"local_captcha_enabled": "true", "turnstile_site_key": "site", "turnstile_secret_key": "saved-secret",
	})
	rec := doUpdateSettings(t, h, map[string]any{
		"local_captcha_enabled": false, "turnstile_enabled": true, "turnstile_site_key": "",
	}, nil)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Contains(t, rec.Body.String(), "Turnstile Site Key is required")
	require.Nil(t, repo.lastUpdates)
}
