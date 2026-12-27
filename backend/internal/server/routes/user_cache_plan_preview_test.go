package routes

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestUserCachePlanPreviewRouteIsAuthenticatedAndReadOnly(t *testing.T) {
	router := gin.New()
	auth := middleware.NewJWTAuthMiddleware(nil, nil, nil, nil)
	RegisterUserRoutes(router.Group("/api/v1"), &handler.Handlers{}, auth, func(c *gin.Context) { c.Next() }, nil, nil)
	for method, status := range map[string]int{
		http.MethodGet: http.StatusUnauthorized, http.MethodPut: http.StatusNotFound,
		http.MethodPost: http.StatusNotFound, http.MethodDelete: http.StatusNotFound,
	} {
		for _, path := range []string{"/api/v1/groups/cache-plan-previews", "/api/v1/groups/cache-plan-previews/1/period"} {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(method, path, nil))
			require.Equal(t, status, w.Code, "%s %s", method, path)
		}
	}
}
