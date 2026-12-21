package admin

import (
	"context"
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

type opsProbeCaptureRepo struct {
	service.OpsRepository
	filter *service.OpsProbeFilter
}

func (r *opsProbeCaptureRepo) GetProbeStats(_ context.Context, f *service.OpsProbeFilter) ([]service.OpsProbeStatsItem, error) {
	r.filter = f
	return []service.OpsProbeStatsItem{{Bucket: f.StartTime.UTC(), GroupID: 42, Protocol: "chat", Rule: "greeting", Blocked: 3, Marked: 1}}, nil
}

func TestOpsProbeStatsHandler(t *testing.T) {
	repo := &opsProbeCaptureRepo{}
	cfg := &config.Config{}
	cfg.Ops.Enabled = true
	h := NewOpsHandler(service.NewOpsService(repo, nil, cfg, nil, nil, nil, nil, nil, nil, nil, nil))
	router := gin.New()
	router.GET("/probes", h.GetProbeStats)
	for _, query := range []string{"group_id=-1", "group_id=x", "time_range=30d", "start_time=bad", "start_time=2026-12-20T00:00:00Z&end_time=2026-12-20T00:00:00Z", "start_time=2026-12-13T00:00:00Z&end_time=2026-12-20T00:00:01Z"} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/probes?"+query, nil))
		require.Equal(t, http.StatusBadRequest, w.Code, query)
	}
	require.Nil(t, repo.filter)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/probes?group_id=42&start_time=2026-12-13T10:00:00.000Z&end_time=2026-12-20T10:00:00.000Z", nil))
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, int64(42), *repo.filter.GroupID)
	require.Equal(t, 7*24*time.Hour, repo.filter.EndTime.Sub(repo.filter.StartTime))
	var envelope responseEnvelope
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &envelope))
	require.JSONEq(t, `{"items":[{"bucket":"2026-12-13T10:00:00Z","group_id":42,"protocol":"chat","stream":false,"rule":"greeting","blocked":3,"marked":1}]}`, string(envelope.Data))
	cfg.Ops.Enabled = false
	repo.filter = nil
	w = httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/probes", nil))
	require.Equal(t, http.StatusNotFound, w.Code)
	require.Nil(t, repo.filter)
}
