//go:build unit

package routes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	adminhandler "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type scopedBalanceAccounts struct{ scopedRouteAccounts }

func (s *scopedBalanceAccounts) ScopedAdminList(ctx context.Context, _ pagination.PaginationParams, _, _, _, _ string, _ int64) ([]service.Account, int64, error) {
	_, filtered := service.UpstreamBalanceAccountIDs(ctx)
	require.False(s.t, filtered)
	account, err := s.GetAccount(ctx, 1)
	return []service.Account{*account}, 1, err
}

func TestUpstreamBalanceRoutesRequireUnrestrictedAdmin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	settings := newScopedRouteSettings(t, nil)
	settings.SetScopedAdminKeyRepository(&scopedRouteKeys{})
	limited, _, err := settings.CreateScopedAdminKey(t.Context(), service.ScopedAdminKeyInput{
		Name: "account reader", Enabled: true, Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{
			GroupIDs: []int64{1}, AccountTypes: []string{"oauth"}, Permissions: []string{"accounts.read", "accounts.usage.read", "accounts.credentials"},
		}}},
	}, 9)
	require.NoError(t, err)
	auth := middleware.NewAdminAuthMiddleware(nil, service.NewUserService(&scopedRouteUsers{}, nil, nil, nil), settings, nil)
	router := gin.New()
	accounts := adminhandler.NewAccountHandler(&scopedBalanceAccounts{scopedRouteAccounts{t: t}}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	handlers := &handler.Handlers{Admin: &handler.AdminHandlers{Account: accounts, Setting: adminhandler.NewSettingHandler(settings, nil, nil, nil, nil, nil, nil)}}
	RegisterAdminRoutes(router.Group("/api/v1"), handlers, auth, func(c *gin.Context) { c.Next() }, func(c *gin.Context) { c.Next() }, settings, nil)
	request := func(method, suffix, key string, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/admin/accounts"+suffix, nil)
		if key != "" {
			req.Header.Set("x-api-key", key)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, status, rec.Code, "%s %s %s", method, suffix, rec.Body.String())
		require.NotContains(t, rec.Body.String(), "wallet_total")
		require.NotContains(t, rec.Body.String(), "绝不返回")
		return rec.Body.String()
	}
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/upstream-balances"}, {http.MethodPut, "/1/upstream-balance"},
		{http.MethodPost, "/1/upstream-balance/test"}, {http.MethodPost, "/upstream-balances/refresh"},
	} {
		request(route.method, route.path, "", http.StatusUnauthorized)
		request(route.method, route.path, limited, http.StatusForbidden)
	}
	// Restricted account reads have their own DTO and query path. A balance filter
	// must never affect their result or reveal a matching count through pagination.
	plain := request(http.MethodGet, "", limited, http.StatusOK)
	require.JSONEq(t, plain, request(http.MethodGet, "?balance_status=low", limited, http.StatusOK))
}
