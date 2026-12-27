//go:build unit

package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAIMediaAccountProbe(t *testing.T) {
	const tones = `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"2"}]}]}`
	const video = `{"status":"completed","output":[{"type":"video_read_call","execution":"server","status":"completed"},{"type":"message","content":[{"type":"output_text","text":"4729"}]}]}`
	const call = `{"status":"completed","output":[{"type":"video_metadata_call","call_id":"probe-call","video_id":"clip","execution":"client"}]}`
	const wrong = `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"ok"}]}]}`
	const stream = "data: {\"type\":\"response.completed\",\"response\":" + video + "}\n\ndata: [DONE]\n\n"
	for _, tc := range []struct {
		name, mode, fixture, reply string
		status                     int
		failDelete, success        bool
	}{
		{"inline", "audio", "", tones, 200, false, true},
		{"wrong answer", "audio", "", wrong, 200, false, false},
		{"uploaded audio", "audio_file", "tones.wav", tones, 200, false, true},
		{"client call", "client_video", "", call, 200, false, true},
		{"client plain text", "client_video", "", wrong, 200, false, false},
		{"hosted", "hosted_video", "digits.mp4", video, 200, false, true},
		{"upstream failure still deletes", "hosted_video", "digits.mp4", `{"error":{"message":"file-provider private error"}}`, 400, false, false},
		{"deletion failure", "hosted_video", "digits.mp4", video, 200, true, false},
		{"streamed", "hosted_stream", "digits.mp4", stream, 200, false, true},
		{"unary is not stream proof", "hosted_stream", "digits.mp4", video, 200, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := mediaTestAccount()
			delete(a.Extra, OpenAIMediaCapabilitiesKey)
			a.Credentials["model_mapping"] = map[string]any{"public": AstraMediaModel}
			repo := &snapshotUpdateAccountRepo{stubOpenAIAccountRepo: stubOpenAIAccountRepo{accounts: []Account{*a}}, updateExtraCalls: make(chan map[string]any, 1)}
			up := &httpUpstreamRecorder{}
			index := 0
			if tc.fixture != "" {
				info, err := os.Stat("probes/" + tc.fixture)
				require.NoError(t, err)
				record := fmt.Sprintf(`{"id":"file-provider","bytes":%d,"purpose":"user_data","expires_at":%d}`, info.Size(), time.Now().Unix()+900)
				up.responses = append(up.responses, mediaTestResponse(200, record))
				index++
			}
			reply := mediaTestResponse(tc.status, tc.reply)
			if tc.reply == stream {
				reply.Header.Set("Content-Type", "text/event-stream")
			}
			up.responses = append(up.responses, reply)
			if tc.fixture != "" {
				deletion := mediaTestResponse(200, mediaDeleted)
				if tc.failDelete {
					deletion = mediaTestResponse(502, "unavailable")
				}
				up.responses = append(up.responses, deletion)
			}
			svc := &AccountTestService{accountRepo: repo, httpUpstream: up, cfg: &config.Config{}, openaiGatewayService: &OpenAIGatewayService{httpUpstream: up, accountRepo: repo}}
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/accounts/42/test", nil)
			err := svc.TestAccountConnection(c, a.ID, "public", "", "media_"+tc.mode)
			require.Len(t, up.requests, 1+index*2)
			require.Equal(t, "/v1/responses", up.requests[index].URL.Path)
			body := gjson.ParseBytes(up.bodies[index])
			require.Equal(t, AstraMediaModel, body.Get("model").String())
			require.Equal(t, tc.mode == "hosted_stream", body.Get("stream").Bool())
			parts := body.Get("input.0.content")
			if tc.fixture != "" {
				require.Equal(t, "/v1/files", up.requests[0].URL.Path)
				require.Equal(t, "file-provider", parts.Get(`#(file_id).file_id`).String())
				require.Equal(t, "/v1/files/file-provider", up.lastReq.URL.Path)
				require.Equal(t, http.MethodDelete, up.lastReq.Method)
			} else if tc.mode == "audio" {
				require.Contains(t, parts.Get(`#(type=="input_audio").audio_url`).String(), "data:audio/wav;base64,")
			} else {
				require.Equal(t, "client", body.Get("tools.0.execution").String())
			}
			if tc.success {
				require.NoError(t, err)
				require.Contains(t, w.Body.String(), `"type":"test_complete"`)
			} else {
				require.Error(t, err)
				require.Contains(t, w.Body.String(), `"type":"error"`)
				if tc.status == http.StatusBadRequest {
					require.EqualError(t, err, "Media test returned HTTP 400")
					require.Contains(t, w.Body.String(), `"error":"Media test returned HTTP 400"`)
				}
			}
			require.NotContains(t, w.Body.String(), "file-provider")
			require.Len(t, repo.updateExtraCalls, 1)
			updates := <-repo.updateExtraCalls
			require.Len(t, updates, 1)
			require.NotContains(t, updates, OpenAIMediaCapabilitiesKey)
			record := updates["openai_media_probe_"+tc.mode].(map[string]any)
			require.Equal(t, AstraMediaModel, record["model"])
			require.Equal(t, tc.success, record["success"])
			require.NotEmpty(t, record["checked_at"])
			require.Contains(t, w.Body.String(), `"type":"media_probe"`)
		})
	}
}

func TestOpenAIMediaProbeLifecycle(t *testing.T) {
	const probe = "openai_media_probe_audio"
	ctx := context.Background()
	t.Run("copy omits results and grants", func(t *testing.T) {
		a := mediaTestAccount()
		a.Extra[probe] = map[string]any{"success": true}
		extra, err := duplicateAccountExtra(a.Extra)
		require.NoError(t, err)
		require.NotContains(t, extra, probe)
		require.NotContains(t, extra, OpenAIMediaCapabilitiesKey)
		require.Contains(t, a.Extra, probe)
	})
	t.Run("stale account editor cannot overwrite recent probes", func(t *testing.T) {
		a := mediaTestAccount()
		a.Extra[probe] = map[string]any{"success": true}
		repo := &upstreamBillingProbeAccountRepo{accounts: map[int64]*Account{a.ID: a}}
		svc := &adminServiceImpl{accountRepo: repo}
		edited, err := svc.UpdateAccount(ctx, a.ID, &UpdateAccountInput{Extra: map[string]any{probe: map[string]any{"success": false}, "openai_media_probe_hosted_video": map[string]any{"success": true}, OpenAIMediaCapabilitiesKey: a.Extra[OpenAIMediaCapabilitiesKey]}})
		require.NoError(t, err)
		require.Equal(t, map[string]any{"success": true}, edited.Extra[probe])
		require.NotContains(t, edited.Extra, "openai_media_probe_hosted_video")
		require.Contains(t, edited.Extra, OpenAIMediaCapabilitiesKey)
	})
	t.Run("identity change", func(t *testing.T) {
		a := mediaTestAccount()
		a.Extra[probe] = map[string]any{"success": true}
		repo := &upstreamBillingProbeAccountRepo{accounts: map[int64]*Account{a.ID: a}}
		svc := &adminServiceImpl{accountRepo: repo}
		edited, err := svc.UpdateAccount(ctx, a.ID, &UpdateAccountInput{Credentials: map[string]any{"base_url": "https://another.example.test", "api_key": "replaced"}})
		require.NoError(t, err)
		require.NotContains(t, edited.Extra, probe)
		require.NotContains(t, edited.Extra, OpenAIMediaCapabilitiesKey)
	})
}
