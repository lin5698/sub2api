//go:build unit

package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestCanvasCatalogAuth(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const direct = "/v1/sub2api/canvas-models"
	const batch = "/v1/images/batches/models"
	for _, tc := range []struct {
		name, mode, path, status string
		code, touches            int
	}{
		{"direct", config.RunModeStandard, direct, service.StatusActive, http.StatusOK, 0},
		{"simple", config.RunModeSimple, direct, service.StatusActive, http.StatusOK, 0},
		{"batch", config.RunModeStandard, batch + "?scope=canvas", service.StatusActive, http.StatusOK, 0},
		{"SDK listing", config.RunModeStandard, batch, service.StatusActive, http.StatusOK, 1},
		{"quota", config.RunModeStandard, direct, service.StatusAPIKeyQuotaExhausted, http.StatusTooManyRequests, 0},
		{"batch quota", config.RunModeStandard, batch + "?scope=canvas", service.StatusAPIKeyQuotaExhausted, http.StatusTooManyRequests, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user := &service.User{ID: 7, Status: service.StatusActive, Balance: 10, Role: service.RoleUser}
			group := &service.Group{ID: 41, Status: service.StatusActive, Platform: service.PlatformGemini, Hydrated: true, AllowImageGeneration: true, AllowBatchImageGeneration: true}
			touches := 0
			repo := &stubApiKeyRepo{
				getByKey: func(_ context.Context, key string) (*service.APIKey, error) {
					return &service.APIKey{ID: 9, UserID: user.ID, Key: key, User: user, Status: tc.status, GroupID: &group.ID, Group: group}, nil
				},
				updateLastUsed: func(context.Context, int64, time.Time) error { touches++; return nil },
			}
			cfg := &config.Config{RunMode: tc.mode}
			svc := service.NewAPIKeyService(repo, nil, nil, nil, nil, nil, cfg)
			router := gin.New()
			router.Use(gin.HandlerFunc(NewAPIKeyAuthMiddleware(svc, nil, cfg)))
			for _, path := range []string{direct, batch} {
				router.GET(path, func(c *gin.Context) {
					key, ok := GetAPIKeyFromContext(c)
					require.True(t, ok)
					require.Equal(t, group.ID, *key.GroupID)
					c.Status(http.StatusOK)
				})
			}
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			req.Header.Set("x-api-key", "canvas-auth-test")
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, req)
			require.Equal(t, tc.code, recorder.Code)
			require.Equal(t, tc.touches, touches)
		})
	}
}
