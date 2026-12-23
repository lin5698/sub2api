package routes

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestGatewayCanvasModelsRequiresAuthorizedGroup(t *testing.T) {
	router, _, key := newKeyBillingRouteTestRouter(config.RunModeStandard, nil)
	for _, test := range []struct {
		name   string
		header string
		status int
	}{
		{"anonymous", "", http.StatusUnauthorized},
		{"group without image permission", "Bearer " + key, http.StatusForbidden},
	} {
		t.Run(test.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/v1/sub2api/canvas-models?group_id=99", nil)
			if test.header != "" {
				req.Header.Set("Authorization", test.header)
			}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			require.Equal(t, test.status, w.Code)
			require.Contains(t, w.Header().Get("Content-Type"), "application/json")
			require.NotContains(t, w.Body.String(), key)
		})
	}
}
