package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestGroupProbePolicyGet(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.ProbeGuard = config.ProbeGuardConfig{Enabled: false, ObserveNewRules: true, Keywords: []string{"private-keyword"}, TrustedAPIKeyIDs: []int64{16384}}
	h := NewGroupHandlerWithConfig(nil, nil, nil, cfg)
	r := gin.New()
	r.GET("/groups/probe-policy", h.GetProbePolicy)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/groups/probe-policy", nil))
	require.Equal(t, http.StatusOK, w.Code)
	var envelope responseEnvelope
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &envelope))
	require.JSONEq(t, `{"enabled":false,"observe_new_rules":true}`, string(envelope.Data))

	cfg.RunMode = config.RunModeSimple
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/groups/probe-policy", nil))
	require.Equal(t, http.StatusForbidden, w.Code)
	require.Contains(t, w.Body.String(), "SIMPLE_MODE_OPERATION_UNSUPPORTED")
	require.NotContains(t, w.Body.String(), "observe_new_rules")
}
