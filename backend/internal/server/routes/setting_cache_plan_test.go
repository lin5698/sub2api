//go:build unit

package routes

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	adminhandler "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestCachePlanRoutesRequireAdmin(t *testing.T) {
	settings := newScopedRouteSettings(t, nil)
	settings.SetScopedAdminKeyRepository(&scopedRouteKeys{})
	limited, _, err := settings.CreateScopedAdminKey(t.Context(), service.ScopedAdminKeyInput{
		Name: "group reader", Enabled: true, Policy: adminaccess.Policy{GlobalPermissions: []string{"groups.read"}},
	}, 9)
	require.NoError(t, err)
	auth := middleware.NewAdminAuthMiddleware(nil, service.NewUserService(&scopedRouteUsers{}, nil, nil, nil), settings, nil)
	router := gin.New()
	handlers := &handler.Handlers{Admin: &handler.AdminHandlers{Setting: adminhandler.NewSettingHandler(settings, nil, nil, nil, nil, nil, nil)}}
	RegisterAdminRoutes(router.Group("/api/v1"), handlers, auth, func(c *gin.Context) { c.Next() }, func(c *gin.Context) { c.Next() }, settings, nil)
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		for _, tc := range []struct {
			key    string
			status int
		}{{"", http.StatusUnauthorized}, {limited, http.StatusForbidden}} {
			req := httptest.NewRequest(method, "/api/v1/admin/settings/cache-plan?group_id=1", nil)
			if tc.key != "" {
				req.Header.Set("x-api-key", tc.key)
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			require.Equal(t, tc.status, rec.Code, rec.Body.String())
			require.NotContains(t, rec.Body.String(), "upstream_multiplier")
		}
	}
}
