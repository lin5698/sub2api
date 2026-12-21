package admin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestGroupProbePolicyAdminAPI(t *testing.T) {
	svc := newStubAdminService()
	svc.groups = []service.Group{{ID: 1, Platform: service.PlatformOpenAI, ProbeMarkOnly: true}}
	h := NewGroupHandler(svc, nil, nil)
	r := gin.New()
	r.POST("/groups", h.Create)
	r.PUT("/groups/:id", h.Update)
	r.GET("/groups/all", h.GetAll)
	res := httptest.NewRecorder()
	r.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/groups/all", nil))
	require.Equal(t, http.StatusOK, res.Code)
	require.Contains(t, res.Body.String(), `"probe_policy":"mark"`)
	require.Contains(t, res.Body.String(), `"block_probes":false`)
	require.NotContains(t, res.Body.String(), `"probe_mark_only"`)

	for _, router := range []*gin.Engine{r, newSimpleModeGroupRouter(svc)} {
		for method, path := range map[string]string{http.MethodPost: "/groups", http.MethodPut: "/groups/1"} {
			res := httptest.NewRecorder()
			router.ServeHTTP(res, httptest.NewRequest(method, path, strings.NewReader(`{"name":"group","probe_policy":"mark","block_probes":false}`)))
			require.Equal(t, http.StatusOK, res.Code, res.Body.String())
			if router != r {
				require.NotContains(t, res.Body.String(), "probe_policy")
			}
		}
	}
	require.Equal(t, "mark", *svc.createdGroups[0].ProbePolicy)
	require.False(t, *svc.createdGroups[0].BlockProbes)
	require.Equal(t, "mark", *svc.updatedGroups[0].ProbePolicy)
	require.False(t, *svc.updatedGroups[0].BlockProbes)
	require.Nil(t, svc.createdGroups[1].ProbePolicy)
	require.Nil(t, svc.createdGroups[1].BlockProbes)
	require.Nil(t, svc.updatedGroups[1].ProbePolicy)
	require.Nil(t, svc.updatedGroups[1].BlockProbes)
}
