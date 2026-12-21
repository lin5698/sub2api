//go:build unit

package handler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestOpenAIMediaPrivacyOps(t *testing.T) {
	const echo = `{"error":{"type":"invalid_request_error","code":"invalid_audio","message":"bad clip data:audio/wav;base64,UklGRg== Bearer test-provider-credential","input":{"image_url":"data:image/jpeg;base64,ZnJhbWU="}}}`
	for _, path := range []string{"http", "sse", "recovered", "in-band", "ws", "local-price"} {
		t.Run(path, func(t *testing.T) {
			setupOpsErrorLogTestQueue(t, 2)
			repo := &ingressRejectOpsRepo{}
			ops := service.NewOpsService(repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			router := gin.New()
			router.Use(OpsErrorLoggerMiddleware(ops))
			router.POST("/v1/responses", func(c *gin.Context) {
				ctx, _, media, err := new(service.OpenAIGatewayService).PrepareOpenAIMedia(c.Request.Context(), &service.APIKey{}, []byte(mixedAudioImageRequest), "")
				require.NoError(t, err)
				require.True(t, media)
				initial := c.Request
				c.Request = c.Request.WithContext(ctx)
				if path == "local-price" {
					c.JSON(503, gin.H{"error": gin.H{"type": "pricing_unavailable", "message": "Model pricing is unavailable. Please retry later."}})
					return
				}
				if path == "ws" {
					service.SetOpenAIClientTransport(c, service.OpenAIClientTransportWS)
					service.BeginOpsStreamTurn(c, 1)
				}
				service.SetOpsUpstreamError(c, 400, echo, echo)
				c.Set(service.OpsUpstreamErrorsKey, []*service.OpsUpstreamErrorEvent{{
					UpstreamStatusCode: 400, Kind: "http_error", Message: echo, Detail: echo, UpstreamResponseBody: echo,
				}})
				switch path {
				case "http":
					c.Data(400, "application/json", []byte(echo))
				case "sse":
					c.Data(200, "text/event-stream", []byte("data: {\"type\":\"response.failed\",\"response\":"+echo+"}\n\n"))
				case "recovered":
					c.JSON(200, gin.H{"status": "completed"})
				case "in-band", "ws":
					service.MarkOpsStreamFailure(c, "invalid_request_error", "invalid_audio", echo, 400)
					if path == "ws" {
						c.Request = initial
						service.BeginOpsStreamTurn(c, 2)
						service.MarkOpsStreamFailure(c, "invalid_request_error", "bad_text", "plain text failed", 400)
					}
					c.Status(200)
				}
			})
			router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/v1/responses", nil))
			if path == "ws" {
				require.Equal(t, int64(2), OpsErrorLogQueueLength())
			} else {
				require.Equal(t, int64(1), OpsErrorLogQueueLength())
			}
			job := <-opsErrorLogQueue
			if path == "local-price" {
				require.True(t, service.IsMissingPriceRejection(job.entry.StatusCode, job.entry.ErrorMessage))
				return
			}
			if path == "ws" {
				require.Equal(t, "plain text failed", (<-opsErrorLogQueue).entry.ErrorMessage)
			}
			queued, err := json.Marshal(job.entry)
			require.NoError(t, err)
			flushOpsErrorLogBatch([]opsErrorLogJob{job})
			require.Len(t, repo.entries, 1)
			stored, err := json.Marshal(repo.entries[0])
			require.NoError(t, err)
			for _, data := range []string{string(queued), string(stored)} {
				require.NotContains(t, data, "UklGRg==")
				require.NotContains(t, data, "ZnJhbWU=")
				require.NotContains(t, data, "test-provider-credential")
				require.Contains(t, data, "http_error")
			}
			require.NotEmpty(t, repo.entries[0].ErrorType)
			require.NotNil(t, repo.entries[0].UpstreamStatusCode)
			require.Equal(t, 400, *repo.entries[0].UpstreamStatusCode)
		})
	}
}

func TestOpenAIMediaPrivacyMalformedResponses(t *testing.T) {
	log, logs := newObservedLogger(t)
	body := []byte(`{"input":[{"content":[{"type":"input_audio","audio_url":"data:audio/wav;base64,UklGRg=="}]}]`)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(body))
	c.Request = c.Request.WithContext(logger.IntoContext(c.Request.Context(), log))
	c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 101, User: &service.User{ID: 1}})
	c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 1, Concurrency: 1})
	newOpenAIHandlerForPreviousResponseIDValidation(t, nil).Responses(c)
	require.Equal(t, http.StatusBadRequest, w.Code)
	fields := loggedFields(t, logs.FilterMessage("parse request body failed"))
	require.Equal(t, len(body), fields["body_len"])
	require.Contains(t, fields["error"], "offset=")
	require.NotContains(t, fields, "body_head")
	require.NotContains(t, fields, "body_tail")
}

func TestOpenAIResponses_RejectsInvalidUTF8BeforeRouting(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, suffix := range []string{"", `,"stream":false`, `,"stream":true`} {
		for _, invalid := range [][]byte{{0xbb, 0xd8, 0xb8, 0xb4}, {0xe4, 0xbd}, {0xff}} {
			t.Run(fmt.Sprintf("%s/%x", suffix, invalid), func(t *testing.T) {
				body := append([]byte(`{"input":"`), invalid...)
				body = append(body, []byte(`"`+suffix+`}`)...)
				w := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(w)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(body))
				groupID := int64(2)
				c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 101, GroupID: &groupID, User: &service.User{ID: 1}})
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 1, Concurrency: 1})
				h := newOpenAIHandlerForPreviousResponseIDValidation(t, nil)
				h.Responses(c)
				require.Equal(t, http.StatusBadRequest, w.Code)
				require.Contains(t, w.Body.String(), "valid UTF-8 JSON")
				require.Contains(t, w.Body.String(), "invalid_request_error")
			})
		}
	}
}

func TestOpenAIResponses_ValidUnicodeReachesFieldValidation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewBufferString(`{"input":"回复 ok 🌍"}`))
	groupID := int64(2)
	c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 101, GroupID: &groupID, User: &service.User{ID: 1}})
	c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 1, Concurrency: 1})
	h := newOpenAIHandlerForPreviousResponseIDValidation(t, nil)
	h.Responses(c)
	require.Equal(t, http.StatusBadRequest, w.Code)
	require.Contains(t, w.Body.String(), "model is required")
	require.NotContains(t, w.Body.String(), "UTF-8")
}
