//go:build unit

package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestGuardPolicyUpdatePreservesExplicitZeroAndRejectsPartialWrites(t *testing.T) {
	repo := newTestSettingRepo()
	settings := service.NewSettingService(repo, nil)
	h := &SettingHandler{settingService: settings}
	router := gin.New()
	router.PUT("/policy", h.UpdateGuardPolicy)
	router.GET("/policy", h.GetGuardPolicy)
	send := func(method string, body []byte) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(method, "/policy", bytes.NewReader(body)))
		return rec
	}
	ctx := context.Background()
	p, err := settings.GetGuardPolicy(ctx)
	require.NoError(t, err)
	require.Equal(t, "off", p.Mode)
	require.Nil(t, p.RegisterLimit)
	require.Nil(t, p.LoginLimit)
	p.Mode = "enforce"
	n, zero := 2, 0.0
	p.RegisterLimit = &n
	p.SiteLimit24h = &zero
	data, err := json.Marshal(p)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, send(http.MethodPut, data).Code)
	get := send(http.MethodGet, nil)
	require.Equal(t, http.StatusOK, get.Code)
	var resp struct{ Data service.GuardPolicy }
	require.NoError(t, json.Unmarshal(get.Body.Bytes(), &resp))
	require.Equal(t, p, resp.Data)
	for _, tc := range []struct {
		key   string
		value any
	}{
		{"mode", "unknown"}, {"window_days", 0}, {"window_days", 91}, {"register_action", "allow"},
		{"register_limit", 0}, {"login_limit", 1.5}, {"review_first", nil}, {"allow_redeem", nil},
		{"inviter_limit_7d", -1}, {"site_limit_24h", 0.000000001}, {"unknown_option", true},
	} {
		var m map[string]any
		require.NoError(t, json.Unmarshal(data, &m))
		m[tc.key] = tc.value
		input, err := json.Marshal(m)
		require.NoError(t, err)
		require.Equal(t, http.StatusBadRequest, send(http.MethodPut, input).Code, tc.key)
		delete(m, tc.key)
		if tc.key != "unknown_option" {
			incomplete, err := json.Marshal(m)
			require.NoError(t, err)
			require.Equal(t, http.StatusBadRequest, send(http.MethodPut, incomplete).Code, tc.key)
		}
	}
	require.Equal(t, http.StatusBadRequest, send(http.MethodPut, append(data, bytes.Repeat([]byte(" "), 8193)...)).Code)
	stored, err := settings.GetGuardPolicy(ctx)
	require.NoError(t, err)
	require.Equal(t, p, stored)
	repo.values[service.SettingKeyInviteGuardPolicy] = `{"mode":"enforce","window_days":30,"register_action":"review"}`
	_, err = settings.GetGuardPolicy(ctx)
	require.Error(t, err)
}
