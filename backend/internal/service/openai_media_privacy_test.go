//go:build unit

package service

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestOpenAIMediaPrivacyUpstreamErrors(t *testing.T) {
	const echo = `{"type":"invalid_request_error","code":"invalid_audio","message":"bad clip data:audio/wav;base64,UklGRg== Bearer test-provider-credential","input":{"image_url":"data:image/jpeg;base64,ZnJhbWU="}}`
	for _, stream := range []bool{false, true} {
		for _, pass := range []bool{false, true} {
			t.Run(fmt.Sprintf("stream=%t/pass=%t", stream, pass), func(t *testing.T) {
				a := mediaTestAccount()
				a.Extra["openai_passthrough"] = pass
				a.Credentials["api_key"] = "test-provider-credential"
				body := []byte(fmt.Sprintf(`{"model":"gpt-6.3-astra","stream":%t,"input":[{"role":"user","content":[{"type":"input_audio","audio_url":"data:audio/wav;base64,UklGRg=="}]}]}`, stream))
				up := &httpUpstreamRecorder{resp: mediaTestResponse(400, `{"error":`+echo+`}`)}
				if stream {
					up.resp = mediaTestResponse(200, "data: "+`{"type":"response.failed","response":{"status":"failed","error":`+echo+`}}`+"\n\n")
					up.resp.Header.Set("Content-Type", "text/event-stream")
				}
				svc := &OpenAIGatewayService{httpUpstream: up, cfg: &config.Config{}}
				svc.cfg.Gateway.LogUpstreamErrorBody = true
				ctx, ready, _, err := svc.PrepareOpenAIMedia(context.Background(), &APIKey{}, body, "")
				require.NoError(t, err)
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest("POST", "/v1/responses", bytes.NewReader(body)).WithContext(ctx)
				var diagnostics bytes.Buffer
				old := log.Writer()
				log.SetOutput(&diagnostics)
				t.Cleanup(func() { log.SetOutput(old) })
				_, err = svc.Forward(ctx, c, a, ready)
				require.Error(t, err)
				require.Contains(t, string(up.lastBody), "UklGRg==")
				require.NotContains(t, diagnostics.String(), "UklGRg==")
				require.NotContains(t, diagnostics.String(), "ZnJhbWU=")
				require.NotContains(t, diagnostics.String(), "test-provider-credential")
				if pass && !stream {
					require.Contains(t, rec.Body.String(), "upstream_error")
				} else {
					require.Contains(t, rec.Body.String(), "invalid_audio")
					require.Contains(t, rec.Body.String(), "bad clip")
				}
				require.NotContains(t, rec.Body.String(), "test-provider-credential")
			})
		}
	}
}

func TestOpenAIMediaPrivacyWSFailure(t *testing.T) {
	payload := []byte(`{"type":"response.create","model":"gpt-6.3-astra","input":[{"content":[{"type":"input_audio","audio_url":"data:audio/wav;base64,UklGRg=="}]}]}`)
	const echo = `{"error":{"code":"cyber_policy","message":"bad clip data:audio/wav;base64,UklGRg== Bearer test-provider-credential"}}`
	a := mediaTestAccount()
	a.Credentials["api_key"] = "test-provider-credential"
	up := &httpUpstreamRecorder{resp: mediaTestResponse(400, echo)}
	svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: up}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx, media, err := svc.PrepareOpenAIWSMedia(context.Background(), payload)
	require.NoError(t, err)
	require.True(t, media)
	c.Request = httptest.NewRequest("GET", "/v1/responses", nil).WithContext(ctx)
	var client string
	_, err = svc.proxyOpenAIWSHTTPBridgeTurn(ctx, c, a, "test-provider-credential", payload, len(payload), mediaTestModel, "", "", "", "", 1, nil, func(message []byte) error {
		client = string(message)
		return nil
	})
	require.Error(t, err)
	require.Contains(t, client, "bad clip")
	require.NotContains(t, client, "test-provider-credential")
	mark := GetOpsCyberPolicy(c)
	require.NotNil(t, mark)
	require.Equal(t, "cyber_policy", mark.Code)
	require.Equal(t, 400, mark.UpstreamStatus)
	require.NotContains(t, mark.Message+mark.Body, "UklGRg==")
	require.NotContains(t, mark.Message+mark.Body, "test-provider-credential")
}
