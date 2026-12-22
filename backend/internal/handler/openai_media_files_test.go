//go:build unit

package handler

import (
	"bytes"
	"fmt"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/testutil"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type mediaFilesUpstream struct {
	service.HTTPUpstream
	t     *testing.T
	calls []string
	clip  []byte
}

func (u *mediaFilesUpstream) Do(req *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	require.Equal(u.t, int64(42), accountID)
	u.calls = append(u.calls, req.Method+" "+req.URL.Path)
	payload := "{\"id\":\"file-provider\",\"deleted\":true}"
	if req.Method == http.MethodPost {
		require.Equal(u.t, "/v1/files", req.URL.Path, "unexpected inference request")
		require.NoError(u.t, req.ParseMultipartForm(1<<20))
		defer req.MultipartForm.RemoveAll()
		require.Equal(u.t, map[string][]string{"purpose": {"user_data"}}, req.MultipartForm.Value)
		file, header, err := req.FormFile("file")
		require.NoError(u.t, err)
		defer file.Close()
		require.Equal(u.t, "upload.mp4", header.Filename)
		data, err := io.ReadAll(file)
		require.NoError(u.t, err)
		require.True(u.t, bytes.Equal(u.clip, data), "provider must receive the original MP4 bytes")
		payload = fmt.Sprintf(`{"id":"file-provider","purpose":"user_data","bytes":%d,"created_at":%d,"expires_at":%d}`, len(data), time.Now().Unix(), time.Now().Unix()+900)
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(payload))}, nil
}

func TestOpenAIMediaFilesHTTP(t *testing.T) {
	const alias = "public-video"
	clip, err := os.ReadFile("../service/probes/digits.mp4")
	require.NoError(t, err)
	for _, tc := range []struct {
		name        string
		models      []string
		allowed     string
		want        int
		credentials map[string]any
	}{
		{"standard SDK", nil, service.AstraMediaModel, 200, nil},
		{"public alias", []string{alias}, alias, 200, nil},
		{"allowlist enforced", []string{alias}, service.AstraMediaModel, 503, nil},
		{"unpriced alias", []string{"unpriced"}, "unpriced", 503, nil},
		{"ambiguous model", []string{alias, service.AstraMediaModel}, alias, 400, nil},
		{"empty model", []string{"  "}, alias, 400, nil},
		{"embeddings only", nil, service.AstraMediaModel, 503, map[string]any{"openai_capabilities": []any{"embeddings"}}},
		{"per-request project", nil, service.AstraMediaModel, 503, map[string]any{"header_override_enabled": true, "header_overrides": map[string]any{"OpenAI-Project": "project-{{ request_id }}"}}},
		{"per-key project", nil, service.AstraMediaModel, 200, map[string]any{"header_override_enabled": true, "header_overrides": map[string]any{"OpenAI-Project": "project-{{api_key_id}}", "X-Extra": "{{request_id}}"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{RunMode: config.RunModeSimple}
			cfg.Default.RateMultiplier = 1
			price, cachePrice := 1e-6, 0.0
			group := &service.Group{ID: 5, Platform: service.PlatformOpenAI, Status: service.StatusActive,
				ModelAllowlist: service.GroupModelAllowlist{Enabled: true, Models: []string{tc.allowed}},
				ModelPricing:   []service.ChannelModelPricing{{Models: []string{alias, service.AstraMediaModel}, InputPrice: &price, OutputPrice: &price, CacheReadPrice: &cachePrice, CacheWritePrice: &cachePrice}},
			}
			account := service.Account{ID: 42, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, GroupIDs: []int64{group.ID},
				Credentials: map[string]any{"api_key": "fixture", "base_url": "https://media.example.test/v1", "model_mapping": map[string]any{alias: service.AstraMediaModel, service.AstraMediaModel: service.AstraMediaModel, "unpriced": service.AstraMediaModel}},
				Extra:       map[string]any{"openai_responses_supported": true, service.OpenAIMediaCapabilitiesKey: map[string]any{service.AstraMediaModel: map[string]any{"hosted_video": true}}},
			}
			maps.Copy(account.Credentials, tc.credentials)
			repo := &openAIWSUsageHandlerAccountRepoStub{account: account}
			upstream := &mediaFilesUpstream{t: t, clip: clip}
			snapshot := service.NewSchedulerSnapshotService(&fakeSchedulerCache{accounts: []*service.Account{&account}}, nil, nil, nil, cfg)
			billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
			t.Cleanup(billing.Stop)
			gateway := service.NewOpenAIGatewayService(repo, nil, nil, nil, nil, nil, testutil.NewRedisGatewayCache(t), cfg, snapshot, nil, service.NewBillingService(cfg, nil), nil, billing, upstream, &service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil)
			h := NewOpenAIGatewayHandler(gateway, service.NewConcurrencyService(nil), billing, &service.APIKeyService{}, nil, nil, nil, nil, cfg)
			key := &service.APIKey{ID: 12, UserID: 34, GroupID: &group.ID, Group: group, User: &service.User{ID: 34, Status: service.StatusActive}}
			router := gin.New()
			router.Use(func(c *gin.Context) {
				c.Request = c.Request.WithContext(service.WithHeaderOverrideRequestScope(c.Request.Context(), key.UserID, key.ID, key.GroupID))
				c.Set(string(middleware.ContextKeyAPIKey), key)
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: key.UserID})
			})
			router.POST("/v1/files", h.UploadMediaFile)
			router.POST("/v1/responses", h.Responses)
			router.GET("/v1/files/:file_id", h.GetMediaFile)
			router.DELETE("/v1/files/:file_id", h.DeleteMediaFile)
			var b bytes.Buffer
			w := multipart.NewWriter(&b)
			for _, model := range tc.models {
				require.NoError(t, w.WriteField("model", model))
			}
			require.NoError(t, w.WriteField("purpose", "user_data"))
			part, err := w.CreateFormFile("file", "private.mp4")
			require.NoError(t, err)
			_, err = part.Write(clip)
			require.NoError(t, err)
			require.NoError(t, w.Close())
			req := httptest.NewRequest(http.MethodPost, "/v1/files", &b)
			req.Header.Set("Content-Type", w.FormDataContentType())
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			require.Equal(t, tc.want, rec.Code, rec.Body.String())
			if tc.want != 200 {
				require.Empty(t, upstream.calls)
				if tc.allowed == "unpriced" {
					require.Equal(t, "pricing_unavailable", gjson.Get(rec.Body.String(), "error.type").String())
				}
				return
			}
			id := gjson.Get(rec.Body.String(), "id").String()
			require.True(t, strings.HasPrefix(id, "file-sub2-"))
			require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
			require.NotContains(t, rec.Body.String(), "file-provider")

			// The upload owner supports hosted_video only. Refusing SSE must leave the file usable.
			body := fmt.Sprintf(`{"model":%q,"stream":true,"tools":[{"type":"video_read","execution":"server"}],"input":[{"role":"user","content":[{"type":"input_video_reference","execution":"server","file_id":%q}]}]}`, tc.allowed, id)
			req = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			rec = httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			require.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
			require.Equal(t, "media_unavailable", gjson.GetBytes(rec.Body.Bytes(), "error.type").String())
			require.Contains(t, rec.Body.String(), "stream=false")
			require.NotContains(t, rec.Body.String(), "file-provider")
			require.Equal(t, []string{"POST /v1/files"}, upstream.calls)

			for _, action := range []struct {
				method string
				keyID  int64
				want   int
			}{{"GET", 15, 404}, {"DELETE", 15, 404}, {"GET", 12, 200}, {"DELETE", 12, 200}, {"GET", 12, 404}} {
				key.ID = action.keyID
				rec = httptest.NewRecorder()
				router.ServeHTTP(rec, httptest.NewRequest(action.method, "/v1/files/"+id, nil))
				require.Equal(t, action.want, rec.Code, rec.Body.String())
				require.NotContains(t, rec.Body.String(), "file-provider")
				if action.want == 200 {
					require.Equal(t, id, gjson.Get(rec.Body.String(), "id").String())
				}
			}
			require.Equal(t, []string{"POST /v1/files", "DELETE /v1/files/file-provider"}, upstream.calls)
		})
	}
}
