package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

type canvasAccounts struct {
	service.AccountRepository
	groupID  int64
	accounts []service.Account
	err      error
}

func (r *canvasAccounts) ListSchedulableByGroupID(_ context.Context, groupID int64) ([]service.Account, error) {
	r.groupID = groupID
	return r.accounts, r.err
}

func TestCanvasModelsCurrentKeyOnly(t *testing.T) {
	unit := .23
	group := &service.Group{ID: 7, Name: "internal group", Platform: service.PlatformOpenAI, Status: service.StatusActive,
		RateMultiplier: 2, ImageRateIndependent: true, ImageRateMultiplier: .65, AllowImageGeneration: true, ImagePrice1K: &unit}
	key := &service.APIKey{ID: 13, UserID: 42, Group: group, GroupID: &group.ID, Status: service.StatusActive, Key: "local-placeholder"}
	rate := .51
	repo := &keyBillingUserGroupRateRepo{rate: &rate}
	accounts := &canvasAccounts{accounts: []service.Account{{
		ID: 45, Status: service.StatusActive, Schedulable: true, Platform: group.Platform, Type: service.AccountTypeAPIKey,
		Credentials: map[string]any{"model_mapping": map[string]any{"gpt-image-user": "gpt-image-private"}},
	}}}
	h := newKeyBillingHandler(repo)
	h.gatewayService = service.NewGatewayService(accounts, nil, nil, nil, nil, nil, repo, nil, nil, nil, nil, nil, nil, nil,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	list := func(k *service.APIKey) *httptest.ResponseRecorder {
		c, w := newKeyBillingContext(k)
		c.Request = httptest.NewRequest(http.MethodGet, "/v1/sub2api/canvas-models?group_id=98&key_id=96", nil)
		h.CanvasModels(c)
		return w
	}
	result := list(key)
	require.Equal(t, http.StatusOK, result.Code)
	require.Equal(t, "no-store", result.Header().Get("Cache-Control"))
	var body struct {
		KeyID     int64                `json:"key_id"`
		ID        int64                `json:"id"`
		Platform  string               `json:"platform"`
		Rate      float64              `json:"rate_multiplier"`
		ImageRate float64              `json:"image_rate_multiplier"`
		Models    []userSupportedModel `json:"models"`
	}
	require.NoError(t, json.Unmarshal(result.Body.Bytes(), &body))
	require.Equal(t, key.ID, body.KeyID)
	require.Equal(t, group.ID, body.ID)
	require.Equal(t, group.ID, accounts.groupID)
	require.Equal(t, group.ID, repo.gotGroupID)
	require.Equal(t, key.UserID, repo.gotUserID)
	require.Equal(t, group.Platform, body.Platform)
	require.Equal(t, rate, body.Rate)
	require.Equal(t, group.ImageRateMultiplier, body.ImageRate)
	require.Len(t, body.Models, 1)
	require.Equal(t, "gpt-image-user", body.Models[0].Name)
	require.Equal(t, "image", body.Models[0].Pricing.BillingMode)
	require.Equal(t, unit, *body.Models[0].Pricing.Intervals[0].PerRequestPrice)
	for _, private := range []string{key.Key, group.Name, "gpt-image-private", "model_mapping"} {
		require.NotContains(t, result.Body.String(), private)
	}
	accounts.accounts = nil
	require.Contains(t, list(key).Body.String(), `"models":[]`)
	accounts.err = errors.New("private database message")
	failed := list(key)
	require.Equal(t, http.StatusServiceUnavailable, failed.Code)
	require.NotContains(t, failed.Body.String(), accounts.err.Error())
	require.Equal(t, http.StatusUnauthorized, list(nil).Code)
	otherGroup := int64(8)
	stale := *key
	stale.GroupID = &otherGroup
	require.Equal(t, http.StatusForbidden, list(&stale).Code)
	stale.GroupID = nil
	require.Equal(t, http.StatusForbidden, list(&stale).Code)
	h.cfg = &config.Config{RunMode: config.RunModeSimple}
	group.Platform = service.PlatformGrok
	require.Equal(t, http.StatusForbidden, list(key).Code)
	group.Platform = service.PlatformComposite
	require.Equal(t, http.StatusForbidden, list(key).Code)
}
