//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const localMediaAVStream = `{"stream":true,"store":false,"metadata":{"trace":"keep","sub2api_media_mode":"local_av"},"input":[{"role":"user","content":[` + localMediaAudio + `,{"type":"input_text","text":"Frame at 0.75 s"},` + localMediaImage + `]}]}`

func TestOpenAIMediaLocalAVStream(t *testing.T) {
	body := strings.Replace(localMediaAVStream, "UklGRg==", base64.StdEncoding.EncodeToString(mediaProbeAudio), 1)
	body = strings.Replace(body, "/9j/2Q==", base64.StdEncoding.EncodeToString(mediaProbeLocalFrame), 1)
	raw := []byte(`{"model":"public",` + body[1:])
	const delta = `data: {"type":"response.output_text.delta","delta":"47,2"}` + "\n\n"
	const completed = `data: {"type":"response.completed","response":{"id":"resp_local","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"47,2"}]}],"usage":{"input_tokens":100,"input_tokens_details":{"audio_tokens":40},"output_tokens":3}}}` + "\n\n"
	// The provider cannot send the terminal event until the client sees the first delta.
	gate, release := context.WithCancel(t.Context())
	defer release()
	up := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}},
		Body: &stagedOpenAISSEReadCloser{segments: [][]byte{[]byte(delta), []byte(completed)}, gates: []<-chan struct{}{nil, gate.Done()}},
	}}
	svc := &OpenAIGatewayService{httpUpstream: up}
	ctx, prepared, media, err := svc.PrepareOpenAIMedia(t.Context(), &APIKey{}, raw, "")
	require.NoError(t, err)
	require.True(t, media)
	require.False(t, OpenAIMediaPinned(ctx))
	account := localMediaAccount(1, map[string]any{"audio": true, "local_av": true})
	require.True(t, openAISchedulingModelSupported(ctx, account, "public", false))
	for _, flags := range []map[string]any{{"audio": true, "hosted_video": true, "hosted_stream": true}, {"local_av": true}} {
		require.False(t, openAISchedulingModelSupported(ctx, localMediaAccount(2, flags), "public", false))
	}
	rec := newOpenAIResponseFlushRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(raw)).WithContext(ctx)
	var result *OpenAIForwardResult
	done := make(chan struct{})
	go func() {
		defer close(done)
		result, err = svc.Forward(ctx, c, account, prepared)
	}()
	waitOpenAIResponseFlushCount(t, rec, 1)
	_, flushes := rec.snapshot()
	require.Equal(t, delta, flushes[0])
	release()
	waitOpenAIResponseFlushSignal(t, done)
	require.NoError(t, err)
	require.True(t, result.Stream)
	require.False(t, result.OpenAIWSMode)
	require.Equal(t, 40, result.Usage.AudioInputTokens)
	require.Equal(t, 3, result.Usage.OutputTokens)
	require.Contains(t, rec.Header().Get("Content-Type"), "text/event-stream")
	output, _ := rec.snapshot()
	require.Contains(t, output, `"type":"response.completed"`)
	require.Len(t, up.requests, 1)
	require.Equal(t, "/v1/responses", up.lastReq.URL.Path)
	sent := gjson.ParseBytes(up.lastBody)
	require.Equal(t, AstraMediaModel, sent.Get("model").String())
	require.Equal(t, gjson.True, sent.Get("stream").Type)
	require.Equal(t, gjson.False, sent.Get("store").Type)
	require.JSONEq(t, `{"trace":"keep"}`, sent.Get("metadata").Raw)
	require.JSONEq(t, gjson.Get(body, "input").Raw, sent.Get("input").Raw)
}

func TestOpenAIMediaUnmarkedMP4Audio(t *testing.T) {
	url := "data:audio/mp4;base64," + base64.StdEncoding.EncodeToString(mediaProbeVideo)
	raw := []byte(`{"model":"public","store":false,"input":[{"role":"user","content":[{"type":"input_audio","audio_url":"` + url + `"},` + localMediaImage + `]}]}`)
	up := &httpUpstreamRecorder{resp: mediaTestResponse(http.StatusOK, `{"id":"resp_audio","status":"completed","output":[],"usage":{"input_tokens":70,"output_tokens":2}}`)}
	svc := &OpenAIGatewayService{httpUpstream: up}
	ctx, prepared, media, err := svc.PrepareOpenAIMedia(t.Context(), &APIKey{}, raw, "")
	require.NoError(t, err)
	require.True(t, media)
	require.Equal(t, raw, prepared)
	account := localMediaAccount(1, map[string]any{"audio": true})
	require.True(t, openAISchedulingModelSupported(ctx, account, "public", false))
	videoOnly := localMediaAccount(2, map[string]any{"hosted_video": true, "client_video": true, "audio_file": true})
	require.False(t, openAISchedulingModelSupported(ctx, videoOnly, "public", false))
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(raw)).WithContext(ctx)
	_, err = svc.Forward(ctx, c, account, prepared)
	require.NoError(t, err)
	require.Len(t, up.requests, 1)
	require.Equal(t, "input_audio", gjson.GetBytes(up.lastBody, "input.0.content.0.type").String())
	require.Equal(t, url, gjson.GetBytes(up.lastBody, "input.0.content.0.audio_url").String())
}

func TestOpenAIMediaHostedReadModalities(t *testing.T) {
	const localID = "file-sub2-20261222-1010-4545-a303-000000000000"
	const tools = `[{"type":"video_read","execution":"server"}]`
	// Synthetic provider response: preserve a returned audio track as well as frames.
	const call = `{"type":"video_read_call","execution":"server","status":"completed","file_id":"file-provider","modalities":["frames","audio"],"start_seconds":0,"end_seconds":6,"video_metadata":{"duration_seconds":6,"has_audio":true},"output":{"frames":[{"timestamp_seconds":0.75,"image_url":"data:image/jpeg;base64,/9j/2Q=="}],"audio":{"audio_url":"data:audio/wav;base64,UklGRg=="}}}`
	const response = `{"id":"resp_video","status":"completed","output":[` + call + `,{"type":"message","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":70,"output_tokens":2}}`
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%t", stream), func(t *testing.T) {
			flags := map[string]any{"hosted_video": true}
			a := localMediaAccount(1, flags)
			cache := &mediaTestCache{saved: &OpenAIMediaFile{OpenAIMediaFileInfo: OpenAIMediaFileInfo{ID: localID, ExpiresAt: time.Now().Unix() + 900}, AccountID: a.ID, Origin: mediaOrigin(a), UpstreamID: "file-provider", Kind: "video"}}
			raw := []byte(fmt.Sprintf(`{"model":"public","stream":%t,"tools":%s,"input":[{"role":"user","content":[{"type":"input_video_reference","execution":"server","file_id":"%s"}]}]}`, stream, tools, localID))
			up := &httpUpstreamRecorder{resp: mediaTestResponse(http.StatusOK, response)}
			if stream {
				up.resp = mediaTestResponse(http.StatusOK, `data: {"type":"response.completed","response":`+response+"}\n\n")
				up.resp.Header.Set("Content-Type", "text/event-stream")
			}
			svc := &OpenAIGatewayService{cache: cache, httpUpstream: up}
			ctx, prepared, media, err := svc.PrepareOpenAIMedia(t.Context(), &APIKey{}, raw, "")
			require.NoError(t, err)
			require.True(t, media)
			require.True(t, OpenAIMediaPinned(ctx))
			require.Equal(t, !stream, openAISchedulingModelSupported(ctx, a, "public", false))
			if stream {
				flags["hosted_stream"] = true
			}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(raw)).WithContext(ctx)
			_, err = svc.Forward(ctx, c, a, prepared)
			require.NoError(t, err)
			require.JSONEq(t, tools, gjson.GetBytes(up.lastBody, "tools").Raw)
			require.Equal(t, "file-provider", gjson.GetBytes(up.lastBody, "input.0.content.0.file_id").String())
			received := rec.Body.Bytes()
			if stream {
				var ok bool
				received, ok = extractCodexFinalResponse(rec.Body.String())
				require.True(t, ok)
			}
			require.JSONEq(t, strings.Replace(call, "file-provider", localID, 1), gjson.GetBytes(received, "output.0").Raw)
		})
	}
}
