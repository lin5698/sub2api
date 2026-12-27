package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const cachePlanTestJSON = `{"mode":"custom","target_pct":93.75,"model_targets":{"m":0},"dynamic_enabled":false,"window_hours":24,"loss_pct":2,"include_writes":false,"show_to_users":false,"upstream_multiplier":0.123456,"margin_pct":19.95}`

type cachePlanHandlerRepo struct{ settingHandlerRepoStub }

func (r *cachePlanHandlerRepo) Set(ctx context.Context, key, value string) error {
	return r.SetMultiple(ctx, map[string]string{key: value})
}

type cachePlanHandlerGroups struct{}

func (cachePlanHandlerGroups) GetByID(_ context.Context, id int64) (*service.Group, error) {
	if id != 42 {
		return nil, service.ErrGroupNotFound
	}
	return &service.Group{ID: id}, nil
}

func cachePlanHandlerFixture() (*cachePlanHandlerRepo, func(method, query, body string) *httptest.ResponseRecorder) {
	repo := &cachePlanHandlerRepo{}
	s := service.NewSettingService(repo, nil)
	s.SetDefaultSubscriptionGroupReader(cachePlanHandlerGroups{})
	h := NewSettingHandler(s, nil, nil, nil, nil, nil, nil)
	router := gin.New()
	const path = "/api/v1/admin/settings/cache-plan"
	router.GET(path, h.GetCachePlan)
	router.PUT(path, h.UpdateCachePlan)
	return repo, func(method, query, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path+query, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(rec, req)
		return rec
	}
}

func TestCachePlanHandlerRoundTrip(t *testing.T) {
	repo, request := cachePlanHandlerFixture()
	global := request(http.MethodPut, "", cachePlanTestJSON)
	require.Equal(t, 200, global.Code, global.Body.String())
	require.Equal(t, "private, no-store", global.Header().Get("Cache-Control"))
	var result struct {
		Data struct{ Plan, Defaults json.RawMessage }
	}
	require.NoError(t, json.Unmarshal(global.Body.Bytes(), &result))
	require.JSONEq(t, cachePlanTestJSON, string(result.Data.Plan))
	require.JSONEq(t, cachePlanTestJSON, string(result.Data.Defaults))
	loaded := request(http.MethodGet, "", "")
	require.Equal(t, "private, no-store", loaded.Header().Get("Cache-Control"))
	require.JSONEq(t, global.Body.String(), loaded.Body.String())
	require.JSONEq(t, global.Body.String(), request(http.MethodGet, "?timezone=Asia%2FShanghai", "").Body.String())
	groupBody := strings.NewReplacer(`"custom"`, `"inherit"`, `"show_to_users":false`, `"show_to_users":true`, `"target_pct":93.75`, `"target_pct":0`, `"loss_pct":2`, `"loss_pct":0`).Replace(cachePlanTestJSON)
	group := request(http.MethodPut, "?group_id=42", groupBody)
	require.Equal(t, 200, group.Code, group.Body.String())
	require.NoError(t, json.Unmarshal(group.Body.Bytes(), &result))
	require.JSONEq(t, cachePlanTestJSON, string(result.Data.Defaults))
	require.JSONEq(t, strings.Replace(groupBody, `"target_pct":0`, `"target_pct":93.75`, 1), string(result.Data.Plan))
	require.JSONEq(t, group.Body.String(), request(http.MethodGet, "?group_id=42", "").Body.String())
	require.JSONEq(t, group.Body.String(), request(http.MethodGet, "?group_id=42&timezone=UTC", "").Body.String())
	require.Len(t, repo.values, 2)
}

func TestCachePlanHandlerRejectsInvalidScopeAndBody(t *testing.T) {
	repo, request := cachePlanHandlerFixture()
	for _, query := range []string{"?group_id=", "?group_id=0", "?group_id=-1", "?group_id=1e2", "?group_id=abc", "?group_id=42&group_id=5", "?group_id=999999999999999999999", "?group_id=%ZZ", "?groupId=42"} {
		for _, method := range []string{http.MethodGet, http.MethodPut} {
			require.Equal(t, 400, request(method, query, cachePlanTestJSON).Code, query)
		}
	}
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		require.Equal(t, 404, request(method, "?group_id=999", cachePlanTestJSON).Code)
	}
	replace := func(before, after string) string { return strings.Replace(cachePlanTestJSON, before, after, 1) }
	for _, body := range []string{
		"", "{}", "null", cachePlanTestJSON + "{}", replace(`"mode":"custom"`, `"mode":"custom","mode":"off"`),
		replace(`"mode":"custom"`, `"mode":"inherit"`), replace(`"show_to_users":false`, `"show_to_users":true`),
		replace(`"loss_pct":2,`, ""), replace(`"include_writes":false`, `"include_writes":null`), replace(`"dynamic_enabled":false`, `"dynamic_enabled":1`),
		replace(`"m":0`, `"m":0,"m":2`), replace(`"m":0`, `"m":0," M ":0`), replace(`"m":0`, `"m":null`),
		replace(`{"m":0}`, "null"), replace(`"m":0`, `"m":0.001`), replace("93.75", "null"), replace("93.75", `"92"`),
		replace("93.75", "1e500"), replace("93.75", "1e-500"), replace("93.75", "100.000000000000000001"), replace("93.75", "-1"),
		replace("0.123456", "0.0000001"), replace("0.123456", "0"), replace("19.95", "100"), replace(`"margin_pct"`, `"other"`),
		replace(`"mode":"custom"`, `"mode":"custom","other":1`),
	} {
		rec := request(http.MethodPut, "", body)
		require.Equal(t, 400, rec.Code, body)
		require.Empty(t, repo.values)
	}
}
