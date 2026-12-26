//go:build unit

package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestGuardBrowserSignedIdentitySurvivesNetworkChange(t *testing.T) {
	cfg := &config.Config{}
	cfg.JWT.Secret = "unit-test-key"
	store := &oauthCaptchaSettingRepo{values: map[string]string{}}
	h := &AuthHandler{cfg: cfg, settingSvc: service.NewSettingService(store, cfg)}
	router := gin.New()
	var current *service.GuardContext
	router.GET("/api/v1/auth/device-context", h.GuardBrowser, func(c *gin.Context) {
		current = service.GuardFromContext(c.Request.Context())
		h.DeviceContext(c)
	})
	run := func(ip string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		current = nil
		req := httptest.NewRequest("GET", "https://example.test/api/v1/auth/device-context", nil)
		req.RemoteAddr = ip
		for _, cookie := range cookies {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
		return rec
	}
	ip1, ip2 := "192.0.2.10:1234", "198.51.100.1:2212"
	disabled := run(ip1)
	require.Equal(t, 200, disabled.Code)
	require.Nil(t, current)
	require.Empty(t, disabled.Result().Cookies())
	require.Contains(t, disabled.Body.String(), `"enabled":false`)
	p := service.DefaultGuardPolicy()
	p.Mode = "enforce"
	data, err := json.Marshal(p)
	require.NoError(t, err)
	store.values[service.SettingKeyInviteGuardPolicy] = string(data)
	first := run(ip1)
	require.Equal(t, 200, first.Code)
	require.NotNil(t, current)
	require.Empty(t, current.DeviceHash)
	device, flow := current.CandidateDeviceHash, current.FlowHash
	require.NotEmpty(t, device)
	require.NotEmpty(t, flow)
	cookies := first.Result().Cookies()
	require.Len(t, cookies, 2)
	for _, c := range cookies {
		require.True(t, c.HttpOnly && c.Secure)
		require.Equal(t, http.SameSiteLaxMode, c.SameSite)
		require.Equal(t, "/api/v1/auth", c.Path)
		require.NotContains(t, c.Value, device)
		require.NotContains(t, c.Value, flow)
		require.NotContains(t, first.Body.String(), c.Value)
	}
	next := run(ip2, cookies...)
	require.Equal(t, 200, next.Code)
	require.Empty(t, next.Result().Cookies())
	require.Equal(t, device, current.DeviceHash)
	require.Equal(t, flow, current.FlowHash)
	require.Empty(t, current.CandidateDeviceHash)
	other := run(ip1).Result().Cookies()
	require.NotEqual(t, device, current.CandidateDeviceHash)
	recombined := run(ip1, cookies[0], other[1])
	require.Equal(t, device, current.DeviceHash)
	require.NotEqual(t, flow, current.FlowHash)
	require.Len(t, recombined.Result().Cookies(), 1)
	cookies[0].Value += "x"
	invalid := run(ip1, cookies...)
	require.Empty(t, current.DeviceHash)
	require.NotEqual(t, device, current.CandidateDeviceHash)
	require.NotEqual(t, flow, current.FlowHash)
	require.Len(t, invalid.Result().Cookies(), 2)
	store.values[service.SettingKeyInviteGuardPolicy] = "{}"
	require.Equal(t, 503, run(ip2).Code)
	require.Nil(t, current)
}

func TestGuardCookieRenewalAndExpiry(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	request := func(at time.Time, cookie *http.Cookie) (string, bool, *http.Cookie) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest("GET", "https://example.test/api/v1/auth/device-review", nil)
		if cookie != nil {
			c.Request.AddCookie(cookie)
		}
		digest, valid := guardCookie(c, []byte("unit-test"), guardFlowCookie, "browser", guardFlowLifetime, at)
		issued := rec.Result().Cookies()
		require.Len(t, issued, 1)
		return digest, valid, issued[0]
	}
	original, valid, cookie := request(now, nil)
	require.False(t, valid)
	renewed, valid, second := request(now.Add(guardFlowLifetime/2), cookie)
	require.True(t, valid)
	require.Equal(t, original, renewed)
	require.NotEqual(t, cookie.Value, second.Value)
	expired, valid, _ := request(now.Add(guardFlowLifetime), cookie)
	require.False(t, valid)
	require.NotEqual(t, original, expired)
}
