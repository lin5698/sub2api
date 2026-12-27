//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type mediaTestCache struct {
	stubGatewayCache
	responses map[string]*OpenAIMediaResponseFiles
	saved     *OpenAIMediaFile
	ttl       time.Duration
	saveErr   error
}

func (m *mediaTestCache) SaveMediaFile(_ context.Context, f *OpenAIMediaFile, ttl time.Duration) error {
	if m.saveErr != nil {
		return m.saveErr
	}
	m.saved, m.ttl = f, ttl
	return nil
}
func (m *mediaTestCache) LoadMediaFile(_ context.Context, id string) (*OpenAIMediaFile, error) {
	if m.saved == nil || m.saved.ID != id {
		return nil, nil
	}
	return m.saved, nil
}
func (m *mediaTestCache) DeleteMediaFile(_ context.Context, id string) error {
	if m.saved.ID != id {
		return errors.New("wrong file handle")
	}
	m.saved = nil
	return nil
}

func (m *mediaTestCache) SaveMediaResponseFiles(_ context.Context, key string, files OpenAIMediaResponseFiles, _ time.Duration) error {
	if m.responses == nil {
		m.responses = make(map[string]*OpenAIMediaResponseFiles)
	}
	m.responses[key] = &files
	return nil
}

func (m *mediaTestCache) LoadMediaResponseFiles(_ context.Context, key string) (*OpenAIMediaResponseFiles, error) {
	return m.responses[key], nil
}

func mediaTestResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
}

func mediaTestUpload(t *testing.T) *multipart.FileHeader {
	t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	part, err := w.CreateFormFile("file", "demo.mp4")
	require.NoError(t, err)
	_, err = part.Write([]byte("test-clip"))
	require.NoError(t, err)
	require.NoError(t, w.Close())
	req := httptest.NewRequest("POST", "/v1/files", &b)
	req.Header.Set("Content-Type", w.FormDataContentType())
	require.NoError(t, req.ParseMultipartForm(100))
	t.Cleanup(func() { require.NoError(t, req.MultipartForm.RemoveAll()) })
	return req.MultipartForm.File["file"][0]
}

const mediaDeleted = `{"id":"file-provider","deleted":true}`

func TestOpenAIMediaFileContinuation(t *testing.T) {
	const id = "file-sub2-20261221-1010-4545-a303-000000000000"
	const response = "resp_first_media"
	ctx := context.Background()
	group := int64(20)
	key := &APIKey{ID: 45, UserID: 3, GroupID: &group}
	a := mediaTestAccount()
	cache := &mediaTestCache{saved: &OpenAIMediaFile{OpenAIMediaFileInfo: OpenAIMediaFileInfo{ID: id, ExpiresAt: time.Now().Unix() + 900}, UserID: key.UserID, KeyID: key.ID, GroupID: group, AccountID: a.ID, Origin: mediaOrigin(a), UpstreamID: "file-provider", Kind: "video"}}
	svc := &OpenAIGatewayService{cache: cache}
	first := []byte(`{"model":"gpt-6.3-astra","tools":[{"type":"video_read","execution":"server"}],"input":[{"role":"user","content":[{"type":"input_video_reference","execution":"server","file_id":"` + id + `"}]}]}`)
	routed, _, _, err := svc.PrepareOpenAIMedia(ctx, key, first, "")
	require.NoError(t, err)
	t.Run("binding requires media storage", func(t *testing.T) {
		worker := &OpenAIGatewayService{cache: &stubGatewayCache{}}
		require.ErrorIs(t, worker.BindOpenAIHTTPResponseOwner(routed, group, response, key.UserID, key.ID), ErrMediaStorage)
	})
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set("api_key", key)
	c.Request = httptest.NewRequest("GET", "/v1/responses", nil)
	SetOpenAIHTTPResponseOwner(c, key.UserID, key.ID)
	svc.bindHTTPResponseAccount(routed, c, a, response)

	// A second worker must recover the scoped IDs even if the new turn does not repeat the upload.
	reader := &OpenAIGatewayService{cache: cache}
	for _, owner := range [][3]int64{{group, key.UserID, key.ID + 1}, {group, key.UserID + 1, key.ID}, {group + 1, key.UserID, key.ID}} {
		_, other, _ := reader.AuthorizeOpenAIHTTPContinuation(ctx, owner[0], response, owner[1], owner[2])
		require.False(t, other)
	}
	t.Run("HTTP file history cannot be resumed on a WebSocket", func(t *testing.T) {
		err := reader.validateOpenAIWSMedia(ctx, c, a, []byte(`{"type":"response.create","model":"gpt-6.3-astra","previous_response_id":"resp_first_media","input":"Describe it again"}`))
		require.ErrorContains(t, err, "HTTP /v1/responses")
	})
	prior, owned, err := reader.AuthorizeOpenAIHTTPContinuation(ctx, group, response, key.UserID, key.ID)
	require.NoError(t, err)
	require.True(t, owned)
	body := []byte(`{"previous_response_id":"resp_first_media","tools":[{"type":"video_read","execution":"server"}],"input":"What changed?"}`)
	follow, out, media, err := reader.PrepareOpenAIMedia(prior, key, body, response)
	require.NoError(t, err)
	require.True(t, media)
	require.Equal(t, body, out)
	require.Equal(t, id, restoreOpenAIMediaHandles(follow, "file-provider"))
	changed := mediaTestAccount()
	changed.Credentials["project_id"] = "other-project"
	require.False(t, openAISchedulingModelSupported(follow, changed, AstraMediaModel, false))
	reader.bindHTTPResponseAccount(follow, c, a, "resp_second_media")
	text := []byte(`{"previous_response_id":"resp_second_media","input":"describe the clip","stream":true}`)
	next, owned, err := reader.AuthorizeOpenAIHTTPContinuation(ctx, group, "resp_second_media", key.UserID, key.ID)
	require.NoError(t, err)
	require.True(t, owned)
	last, _, media, err := reader.PrepareOpenAIMedia(next, key, text, "resp_second_media")
	require.NoError(t, err)
	require.True(t, media)
	require.False(t, openAISchedulingModelSupported(last, a, AstraMediaModel, false))
	cache.saved.ExpiresAt = time.Now().Unix() - 1
	_, _, _, err = reader.PrepareOpenAIMedia(prior, key, body, response)
	require.ErrorIs(t, err, ErrMediaFileNotFound)
	cache.saved = nil
	_, _, _, err = reader.PrepareOpenAIMedia(next, key, text, "resp_second_media")
	require.ErrorIs(t, err, ErrMediaFileNotFound)
}

func TestOpenAIMediaFilesLifecycle(t *testing.T) {
	ctx, budget := EnsureRequestAttemptBudget(context.Background(), 1, time.Minute, time.Time{})
	group, otherGroup := int64(20), int64(21)
	key := &APIKey{ID: 1, UserID: 2, GroupID: &group}
	cache := &mediaTestCache{}
	account := mediaTestAccount()
	raw := fmt.Sprintf(`{"id":"file-provider","bytes":9,"purpose":"user_data","created_at":%d,"expires_at":%d}`, time.Now().Unix(), time.Now().Unix()+900)
	up := &httpUpstreamRecorder{responses: []*http.Response{mediaTestResponse(200, raw), mediaTestResponse(503, ""), mediaTestResponse(200, `{"deleted":false}`), mediaTestResponse(200, mediaDeleted)}}
	svc := &OpenAIGatewayService{cache: cache, httpUpstream: up, accountRepo: stubOpenAIAccountRepo{accounts: []Account{*account}}}
	info, err := svc.UploadOpenAIMedia(ctx, key, account, mediaTestUpload(t), "video", "video/mp4", 0)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(info.ID, mediaFilePrefix))
	require.InDelta(t, 900, cache.ttl.Seconds(), 2)
	require.Equal(t, "/v1/files", up.lastReq.URL.Path)
	require.Equal(t, int64(len(up.lastBody)), up.lastReq.ContentLength)
	require.NoError(t, up.lastReq.ParseMultipartForm(100))
	require.Equal(t, map[string][]string{"purpose": {"user_data"}}, up.lastReq.MultipartForm.Value)
	require.Equal(t, "upload.mp4", up.lastReq.MultipartForm.File["file"][0].Filename)
	got, err := svc.OpenAIMediaFile(ctx, key, info.ID)
	require.NoError(t, err)
	public, err := json.Marshal(got.OpenAIMediaFileInfo)
	require.NoError(t, err)
	require.NotContains(t, string(public), "file-provider")
	require.NotContains(t, string(public), "AccountID")
	for _, other := range []*APIKey{{ID: 3, UserID: 2, GroupID: &group}, {ID: 1, UserID: 3, GroupID: &group}, {ID: 1, UserID: 2, GroupID: &otherGroup}} {
		_, err := svc.OpenAIMediaFile(ctx, other, info.ID)
		require.ErrorIs(t, err, ErrMediaFileNotFound)
		require.ErrorIs(t, svc.DeleteOpenAIMedia(ctx, other, info.ID), ErrMediaFileNotFound)
	}
	require.Len(t, up.requests, 1)
	cache.saved.ExpiresAt = time.Now().Unix() - 1
	_, err = svc.OpenAIMediaFile(ctx, key, info.ID)
	require.ErrorIs(t, err, ErrMediaFileNotFound)
	cache.saved.ExpiresAt = info.ExpiresAt
	body := []byte(fmt.Sprintf(`{"model":"gpt-6.3-astra","tools":[{"type":"video_read","execution":"server"}],"input":[{"role":"user","content":[{"type":"input_video_reference","file_id":%q,"execution":"server"},{"type":"input_text","text":%q}]}]}`, info.ID, info.ID))
	routed, out, detected, err := svc.PrepareOpenAIMedia(ctx, key, body, "")
	require.NoError(t, err)
	require.True(t, detected)
	require.True(t, OpenAIMediaPinned(routed))
	require.Equal(t, "file-provider", gjson.GetBytes(out, "input.0.content.0.file_id").String())
	require.Equal(t, info.ID, gjson.GetBytes(out, "input.0.content.1.text").String())
	require.True(t, openAISchedulingModelSupported(routed, account, AstraMediaModel, false))
	other := mediaTestAccount()
	other.ID++
	require.False(t, openAISchedulingModelSupported(routed, other, AstraMediaModel, false))
	require.NoError(t, svc.getOpenAIWSStateStore().BindResponseAccount(ctx, group, "resp_other", other.ID, time.Hour))
	_, _, _, err = svc.PrepareOpenAIMedia(ctx, key, body, "resp_other")
	require.ErrorIs(t, err, ErrMediaOwnerConflict)
	_, _, _, err = svc.PrepareOpenAIMedia(ctx, key, out, "")
	require.ErrorIs(t, err, ErrMediaFileNotFound)
	embeddings := mediaTestAccount()
	embeddings.Credentials["openai_capabilities"] = []any{"embeddings"}
	require.False(t, openAISchedulingModelSupported(routed, embeddings, AstraMediaModel, false))
	for _, field := range []string{"api_key", "project_id", "base_url"} {
		changed := mediaTestAccount()
		changed.Credentials[field] = "changed"
		require.False(t, openAISchedulingModelSupported(routed, changed, AstraMediaModel, false), field)
	}
	for _, header := range []string{"OpenAI-Project", "OpenAI-Organization"} {
		changed := mediaTestAccount()
		changed.Credentials[credKeyHeaderOverrideEnabled] = true
		changed.Credentials[credKeyHeaderOverrides] = map[string]any{header: "different"}
		require.False(t, openAISchedulingModelSupported(routed, changed, AstraMediaModel, false), header)
	}
	for range 2 {
		require.ErrorIs(t, svc.DeleteOpenAIMedia(ctx, key, info.ID), ErrMediaProvider)
		require.NotNil(t, cache.saved)
	}
	require.Zero(t, budget.Used())
	require.NoError(t, budget.AllowSend())
	require.True(t, budget.Exhausted())
	require.NoError(t, svc.DeleteOpenAIMedia(ctx, key, info.ID))
	require.Equal(t, "DELETE", up.lastReq.Method)
	require.Equal(t, "/v1/files/file-provider", up.lastReq.URL.Path)
	_, err = svc.OpenAIMediaFile(ctx, key, info.ID)
	require.ErrorIs(t, err, ErrMediaFileNotFound)
}

func TestOpenAIMediaFilesReclaimUnusableUpload(t *testing.T) {
	for _, tc := range []struct {
		name               string
		ttl                int64
		saveErr, errorWant error
	}{{"expired", -1, nil, ErrMediaProvider}, {"cache unavailable", 900, errors.New("unavailable"), ErrMediaStorage}} {
		t.Run(tc.name, func(t *testing.T) {
			raw := fmt.Sprintf(`{"id":"file-provider","bytes":9,"purpose":"user_data","expires_at":%d}`, time.Now().Unix()+tc.ttl)
			up := &httpUpstreamRecorder{responses: []*http.Response{mediaTestResponse(200, raw), mediaTestResponse(200, mediaDeleted)}}
			svc := &OpenAIGatewayService{cache: &mediaTestCache{saveErr: tc.saveErr}, httpUpstream: up}
			_, err := svc.UploadOpenAIMedia(context.Background(), &APIKey{}, mediaTestAccount(), mediaTestUpload(t), "video", "video/mp4", 0)
			require.ErrorIs(t, err, tc.errorWant)
			require.Len(t, up.requests, 2)
			require.Equal(t, "DELETE", up.lastReq.Method)
			require.Equal(t, "/v1/files/file-provider", up.lastReq.URL.Path)
		})
	}
}

func TestOpenAIMediaResponseUsesLocalHandles(t *testing.T) {
	const localID = "file-sub2-20261221-1010-4545-a303-000000000000"
	for _, stream := range []bool{false, true} {
		for _, pass := range []bool{false, true} {
			t.Run(fmt.Sprintf("stream=%v/pass=%v", stream, pass), func(t *testing.T) {
				a := mediaTestAccount()
				a.Extra["openai_passthrough"] = pass
				a.Extra[OpenAIMediaCapabilitiesKey].(map[string]any)[AstraMediaModel].(map[string]any)["hosted_stream"] = true
				cache := &mediaTestCache{saved: &OpenAIMediaFile{OpenAIMediaFileInfo: OpenAIMediaFileInfo{ID: localID, ExpiresAt: time.Now().Unix() + 900}, AccountID: a.ID, Origin: mediaOrigin(a), UpstreamID: "file-provider", Kind: "video"}}
				body := []byte(fmt.Sprintf(`{"model":"gpt-6.3-astra","stream":%t,"tools":[{"type":"video_read","execution":"server"}],"input":[{"role":"user","content":[{"type":"input_video_reference","execution":"server","file_id":"%s"}]}]}`, stream, localID))
				out := `{"id":"resp_video","status":"completed","output":[{"type":"video_read_call","file_id":"file-provider"},{"type":"message","content":[{"type":"output_text","text":"blue"}]}],"usage":{"input_tokens":10,"output_tokens":3}}`
				if stream {
					out = "data: {\"type\":\"response.completed\",\"response\":" + out + "}\n\ndata: [DONE]\n\n"
				}
				up := &httpUpstreamRecorder{resp: mediaTestResponse(200, out)}
				if stream {
					up.resp.Header.Set("Content-Type", "text/event-stream")
				}
				svc := &OpenAIGatewayService{cache: cache, httpUpstream: up}
				ctx, ready, _, err := svc.PrepareOpenAIMedia(context.Background(), &APIKey{}, body, "")
				require.NoError(t, err)
				ctx, budget := EnsureRequestAttemptBudget(ctx, 1, time.Minute, time.Time{})
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest("POST", "/v1/responses", bytes.NewReader(body)).WithContext(ctx)
				res, err := svc.Forward(ctx, c, a, ready)
				require.NoError(t, err)
				require.Contains(t, string(up.lastBody), "file-provider")
				require.NotContains(t, rec.Body.String(), "file-provider")
				require.Contains(t, rec.Body.String(), localID)
				require.Equal(t, 10, res.Usage.InputTokens)
				require.Equal(t, 1, budget.Used())
				if !stream {
					// Stored tool results can omit execution. The scoped file_id identifies a hosted call.
					call := gjson.GetBytes(rec.Body.Bytes(), "output.0")
					replay := []byte(`{"input":[` + call.Raw + `]}`)
					again, request, detected, err := svc.PrepareOpenAIMedia(context.Background(), &APIKey{}, replay, "")
					require.NoError(t, err)
					require.True(t, detected && OpenAIMediaPinned(again))
					require.Equal(t, "file-provider", gjson.GetBytes(request, "input.0.file_id").String())
				}
			})
		}
	}
}

func TestOpenAIMediaFileProviderDeleteAcknowledgement(t *testing.T) {
	account := mediaTestAccount()
	account.Credentials[credKeyHeaderOverrideEnabled] = true
	account.Credentials[credKeyHeaderOverrides] = map[string]any{"OpenAI-Project": "project-demo", "X-Test-User": "{{user_id}}"}
	for _, tc := range []struct {
		name   string
		status int
		body   string
		ok     bool
	}{
		{"unknown endpoint", 404, "", false},
		{"wrong file", 200, "{\"id\":\"file-other\",\"deleted\":true}", false},
		{"confirmed", 200, mediaDeleted, true},
		{"no content", 204, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			up := &httpUpstreamRecorder{resp: mediaTestResponse(tc.status, tc.body)}
			svc := &OpenAIGatewayService{httpUpstream: up}
			ctx := WithHeaderOverrideRequestScope(context.Background(), 17, 8, nil)
			_, err := svc.mediaFileRequest(ctx, account, http.MethodDelete, "file-provider", nil, "", 0)
			if !tc.ok {
				require.ErrorIs(t, err, ErrMediaProvider)
				return
			}
			require.NoError(t, err)
			require.Equal(t, "project-demo", getHeaderRaw(up.lastReq.Header, "openai-project"))
			require.Equal(t, "17", getHeaderRaw(up.lastReq.Header, "x-test-user"))
		})
	}
}

func TestOpenAIMediaFileProviderInvalidMetadataCleanup(t *testing.T) {
	up := &httpUpstreamRecorder{responses: []*http.Response{mediaTestResponse(200, "{\"id\":\"file-provider\",\"bytes\":\"unknown\"}"), mediaTestResponse(200, mediaDeleted)}}
	svc := &OpenAIGatewayService{cache: &mediaTestCache{}, httpUpstream: up}
	_, err := svc.UploadOpenAIMedia(context.Background(), &APIKey{}, mediaTestAccount(), mediaTestUpload(t), "video", "video/mp4", 0)
	require.ErrorIs(t, err, ErrMediaProvider)
	require.Len(t, up.requests, 2)
	require.Equal(t, "DELETE", up.lastReq.Method)
	require.Equal(t, "/v1/files/file-provider", up.lastReq.URL.Path)
}

func TestOpenAIMediaFileRequiresStableProject(t *testing.T) {
	for _, name := range []string{"OpenAI-Project", "OpenAI-Organization"} {
		t.Run(name, func(t *testing.T) {
			a := mediaTestAccount()
			a.Credentials[credKeyHeaderOverrideEnabled] = true
			a.Credentials[credKeyHeaderOverrides] = map[string]any{name: "tenant-{{user_id}}-{{ request_id }}"}
			a.Extra[OpenAIMediaCapabilitiesKey] = map[string]any{AstraMediaModel: map[string]any{"audio": true, "audio_file": true, "client_video": true, "hosted_video": true, "hosted_stream": true}}
			up := &httpUpstreamRecorder{resp: mediaTestResponse(500, "")}
			svc := &OpenAIGatewayService{httpUpstream: up}
			_, err := svc.uploadOpenAIProviderMedia(context.Background(), a, strings.NewReader("clip"), 4, "demo.mp4", "video/mp4", 0)
			require.ErrorIs(t, err, ErrMediaNoAccount)
			require.Empty(t, up.requests)
			caps := a.OpenAIMediaCapabilities(AstraMediaModel)
			require.Equal(t, OpenAIMediaCapabilities{Audio: true, ClientVideo: true}, caps)
		})
	}
}

func TestOpenAIMediaFileAudioReference(t *testing.T) {
	ctx := context.Background()
	account := mediaTestAccount()
	account.Credentials["base_url"] = "https://api.openai.com/v1"
	account.Extra[OpenAIMediaCapabilitiesKey] = map[string]any{AstraMediaModel: map[string]any{"audio_file": true}}
	key := &APIKey{ID: 17, UserID: 12}
	f := mediaTestUpload(t)
	f.Filename = "recording.wav"
	receipt := fmt.Sprintf(`{"id":"file-provider","bytes":9,"purpose":"user_data","expires_at":%d}`, time.Now().Unix()+86400)
	up := &httpUpstreamRecorder{resp: mediaTestResponse(200, receipt)}
	svc := &OpenAIGatewayService{cache: &mediaTestCache{}, httpUpstream: up}
	info, err := svc.UploadOpenAIMedia(ctx, key, account, f, "audio", "audio/wav", 0)
	require.NoError(t, err)
	require.NoError(t, up.lastReq.ParseMultipartForm(100))
	require.Equal(t, []string{"created_at"}, up.lastReq.MultipartForm.Value["expires_after[anchor]"])
	require.Equal(t, []string{"86400"}, up.lastReq.MultipartForm.Value["expires_after[seconds]"])
	require.Equal(t, "upload.wav", up.lastReq.MultipartForm.File["file"][0].Filename)
	body := []byte(fmt.Sprintf(`{"input":[{"role":"user","content":[{"type":"input_audio","file_id":%q}]}]}`, info.ID))
	routed, out, detected, err := svc.PrepareOpenAIMedia(ctx, key, body, "")
	require.NoError(t, err)
	require.True(t, detected)
	require.True(t, OpenAIMediaPinned(routed))
	require.Equal(t, "file-provider", gjson.GetBytes(out, "input.0.content.0.file_id").String())
	require.True(t, openAISchedulingModelSupported(routed, account, AstraMediaModel, false))
	inlineOnly := mediaTestAccount()
	inlineOnly.Credentials["base_url"] = "https://api.openai.com/v1"
	require.False(t, openAISchedulingModelSupported(routed, inlineOnly, AstraMediaModel, false))
}

func TestOpenAIMediaToolOutputAudio(t *testing.T) {
	ctx := context.Background()
	key := &APIKey{ID: 17, UserID: 12}
	account := mediaTestAccount()
	account.Extra["openai_passthrough"] = true
	account.Extra[OpenAIMediaCapabilitiesKey] = map[string]any{AstraMediaModel: map[string]any{"audio_file": true, "audio": true}}
	const id = "file-sub2-20261221-1010-4545-a303-000000000000"
	svc := &OpenAIGatewayService{cache: &mediaTestCache{saved: &OpenAIMediaFile{
		OpenAIMediaFileInfo: OpenAIMediaFileInfo{ID: id, ExpiresAt: time.Now().Unix() + 900},
		UserID:              key.UserID, KeyID: key.ID, AccountID: account.ID, Origin: mediaOrigin(account), UpstreamID: "file-provider", Kind: "audio",
	}}}
	for _, typ := range []string{"function_call_output", "custom_tool_call_output"} {
		tool := `{"type":"custom","name":"exec"}`
		call := `{"type":"custom_tool_call","name":"exec","call_id":"c1","input":"test"}`
		if typ == "function_call_output" {
			tool = `{"type":"function","name":"exec","parameters":{"type":"object"}}`
			call = `{"type":"function_call","name":"exec","call_id":"c1","arguments":"{}"}`
		}
		body := func(fields string) []byte {
			return []byte(fmt.Sprintf(`{"model":%q,"tools":[%s],"input":[%s,{"type":%q,"call_id":"c1","output":[{"type":"input_text","text":"audio"},{"type":"input_audio",%s}]}]}`, AstraMediaModel, tool, call, typ, fields))
		}
		t.Run(typ+"/inline", func(t *testing.T) {
			inline := body(`"audio_url":"data:audio/wav;base64,UklGRg=="`)
			routed, out, media, err := svc.PrepareOpenAIMedia(ctx, key, inline, "")
			require.NoError(t, err)
			require.True(t, media)
			require.Equal(t, inline, out)
			require.False(t, OpenAIMediaPinned(routed))
			_, media, err = svc.PrepareOpenAIWSMedia(ctx, inline)
			require.NoError(t, err)
			require.True(t, media)
			_, _, _, err = svc.PrepareOpenAIMedia(ctx, key, body(`"audio_url":"data:audio/wav;base64,!!!!"`), "")
			require.ErrorContains(t, err, "base64")
			_, _, _, err = svc.PrepareOpenAIMedia(ctx, key, body(fmt.Sprintf(`"audio_url":"data:audio/wav;base64,UklGRg==","file_id":%q`, id)), "")
			require.ErrorContains(t, err, "only one of file_id and audio_url")
		})
		t.Run(typ+"/uploaded", func(t *testing.T) {
			file := body(fmt.Sprintf(`"file_id":%q`, id))
			routed, out, media, err := svc.PrepareOpenAIMedia(ctx, key, file, "")
			require.NoError(t, err)
			require.True(t, media)
			require.True(t, OpenAIMediaPinned(routed))
			require.True(t, openAISchedulingModelSupported(routed, account, AstraMediaModel, false))
			require.Equal(t, "file-provider", gjson.GetBytes(out, "input.1.output.1.file_id").String())
			require.False(t, gjson.GetBytes(out, "input.1.content").Exists())
			require.Equal(t, id, restoreOpenAIMediaHandles(routed, "file-provider"))
			up := &httpUpstreamRecorder{resp: mediaTestResponse(200, `{"id":"resp_audio","status":"completed","output":[],"usage":{"input_tokens":16,"output_tokens":2}}`)}
			svc.httpUpstream = up
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("POST", "/v1/responses", bytes.NewReader(file)).WithContext(routed)
			_, err = svc.Forward(routed, c, account, out)
			require.NoError(t, err)
			require.Equal(t, "function_call_output", gjson.GetBytes(up.lastBody, "input.1.type").String())
			require.Equal(t, "file-provider", gjson.GetBytes(up.lastBody, "input.1.output.1.file_id").String())
			require.NotContains(t, string(up.lastBody), id)
			_, _, _, err = svc.PrepareOpenAIMedia(ctx, &APIKey{ID: key.ID + 1, UserID: key.UserID}, file, "")
			require.ErrorIs(t, err, ErrMediaFileNotFound)
			_, _, err = svc.PrepareOpenAIWSMedia(ctx, file)
			require.ErrorContains(t, err, "require HTTP")
		})
	}
}
