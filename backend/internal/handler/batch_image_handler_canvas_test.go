//go:build unit

package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type batchCanvasAccountRepo struct {
	service.BatchImageAccountSelectionRepository
	groupID  int64
	accounts []service.Account
}

func (r *batchCanvasAccountRepo) ListSchedulableByGroupIDAndPlatform(_ context.Context, groupID int64, platform string) ([]service.Account, error) {
	if groupID != r.groupID || platform != service.PlatformGemini {
		return nil, nil
	}
	return r.accounts, nil
}

type batchCanvasGroupRepo struct{ group *service.Group }

func (r batchCanvasGroupRepo) GetByIDLite(_ context.Context, id int64) (*service.Group, error) {
	if id != r.group.ID {
		return nil, service.ErrGroupNotFound
	}
	return r.group, nil
}

func TestBatchImageHandlerCanvas(t *testing.T) {
	gid := int64(7)
	price := 0.4
	group := &service.Group{ID: gid, Status: service.StatusActive, Platform: service.PlatformGemini, AllowBatchImageGeneration: true, ImagePrice1K: &price}
	accounts := &batchCanvasAccountRepo{groupID: gid, accounts: []service.Account{{
		ID: 11, Status: service.StatusActive, Schedulable: true, Platform: service.PlatformGemini, Type: service.AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "fixture", "model_mapping": map[string]any{
			"gemini-3.1-*": "gemini-private-image", "studio": "gemini-private-image",
		}},
	}}}
	svc := &service.BatchImagePublicService{
		Repo: struct{ service.BatchImageRepository }{}, AccountRepo: accounts, GroupRepo: batchCanvasGroupRepo{group},
		Config:           &config.Config{BatchImage: config.BatchImageConfig{Enabled: true}},
		ProviderRegistry: service.NewBatchImageProviderRegistry(service.NewGeminiAPIBatchImageProvider(nil)),
	}
	h := NewBatchImageHandler(svc, nil, nil)
	list := func(query string, key *service.APIKey) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/v1/images/batches/models"+query, nil)
		if key != nil {
			c.Set(string(middleware.ContextKeyAPIKey), key)
		}
		h.Models(c)
		return w
	}
	key := &service.APIKey{ID: 8, UserID: 5, GroupID: &gid, Group: group}
	t.Run("isolates explicit canvas names from SDK expansion", func(t *testing.T) {
		legacy := list("", key)
		require.Equal(t, http.StatusOK, legacy.Code)
		require.Contains(t, legacy.Body.String(), "gemini-3.1-flash-image")
		strict := list("?scope=canvas&group_id=1234", key)
		require.Equal(t, http.StatusOK, strict.Code)
		require.Equal(t, "no-store", strict.Header().Get("Cache-Control"))
		require.JSONEq(t, `{"key_id":8,"group_id":7,"object":"list","data":[{"id":"studio","object":"image.batch.model","provider":"gemini_api"}]}`, strict.Body.String())
	})
	t.Run("includes explicit group names supported by a wildcard and honors the key snapshot", func(t *testing.T) {
		current := *group
		current.ModelAllowlist = service.GroupModelAllowlist{Enabled: true, Models: []string{"gemini-3.1-studio-image", "studio"}}
		svc.GroupRepo = batchCanvasGroupRepo{&current}
		keyCopy, snapshot := *key, *group
		snapshot.ModelAllowlist = service.GroupModelAllowlist{Enabled: true, Models: []string{"gemini-3.1-studio-image"}}
		keyCopy.Group = &snapshot
		strict := list("?scope=canvas", &keyCopy)
		require.Equal(t, http.StatusOK, strict.Code)
		var response service.BatchImagePublicModelsResponse
		require.NoError(t, json.Unmarshal(strict.Body.Bytes(), &response))
		require.Equal(t, []service.BatchImagePublicModel{{ID: "gemini-3.1-studio-image", Object: "image.batch.model", Provider: "gemini_api"}}, response.Data)
	})
	t.Run("requires authenticated key", func(t *testing.T) {
		require.Equal(t, http.StatusUnauthorized, list("?scope=canvas", nil).Code)
	})
}
