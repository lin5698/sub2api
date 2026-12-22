//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const (
	localMediaAudio = `{"type":"input_audio","audio_url":"data:audio/wav;base64,UklGRg=="}`
	localMediaImage = `{"type":"input_image","image_url":"data:image/jpeg;base64,/9j/2Q=="}`
	localMediaAV    = `{"store":false,"metadata":{"trace":"keep","sub2api_media_mode":"local_av"},"input":[{"role":"user","content":[` + localMediaAudio + `,` + localMediaImage + `]}]}`
	localMediaSeek  = `{"store":false,"stream":false,"metadata":{"sub2api_media_mode":"local_seek"},"input":[{"role":"user","content":[` + localMediaAudio + `]}],"tools":[{"type":"function","name":"read_local_frames"}]}`
)

func localMediaAccount(id int64, flags map[string]any) *Account {
	a := mediaTestAccount()
	a.ID = id
	a.GroupIDs = []int64{7}
	a.Credentials["model_mapping"] = map[string]any{"public": AstraMediaModel}
	a.Extra[OpenAIMediaCapabilitiesKey] = map[string]any{AstraMediaModel: flags}
	return a
}

func TestOpenAIMediaLocalRouting(t *testing.T) {
	for _, scheduler := range openAIImageSizeSchedulerModes {
		for _, tc := range []struct{ mode, other, body string }{
			{"local_av", "local_seek", localMediaAV},
			{"local_seek", "local_av", localMediaSeek},
		} {
			t.Run(scheduler.name+"/"+tc.mode, func(t *testing.T) {
				wrong := localMediaAccount(1, map[string]any{"audio": true, "client_video": true, tc.other: true})
				// The public alias may have different capabilities from its actual mapped model.
				wrong.Extra[OpenAIMediaCapabilitiesKey].(map[string]any)["public"] = map[string]any{"audio": true, tc.mode: true}
				valid := localMediaAccount(2, map[string]any{"audio": true, tc.mode: true})
				valid.Priority = 10
				cache := &schedulerTestGatewayCache{sessionBindings: map[string]int64{"openai:local-session": wrong.ID}}
				svc := newOpenAIImageSizeSchedulerTestService(scheduler, []Account{*wrong, *valid}, cache, schedulerTestConcurrencyCache{})
				ctx, _, media, err := svc.PrepareOpenAIMedia(context.Background(), &APIKey{}, []byte(tc.body), "")
				require.NoError(t, err)
				require.True(t, media)
				require.False(t, openAISchedulingModelSupported(ctx, localMediaAccount(3, map[string]any{tc.mode: true}), "public", false))
				require.False(t, OpenAIMediaPinned(ctx))
				group := int64(7)
				sel, _, err := svc.SelectAccountWithSchedulerForCapability(ctx, &group, "", "local-session", "public", nil, OpenAIUpstreamTransportAny, OpenAIEndpointCapabilityResponses, false, false, true)
				require.NoError(t, err)
				require.Equal(t, valid.ID, sel.Account.ID)
				sel, _, err = svc.SelectAccountWithSchedulerForCapability(ctx, &group, "", "", "public", map[int64]struct{}{valid.ID: {}}, OpenAIUpstreamTransportAny, OpenAIEndpointCapabilityResponses, false, false, true)
				require.ErrorIs(t, err, ErrNoAvailableAccounts)
				require.Nil(t, sel)
				require.Contains(t, OpenAIMediaUnavailable(ctx), tc.mode)
			})
		}
	}
}

func TestOpenAIMediaLocalPlaza(t *testing.T) {
	audio := localMediaAccount(1, map[string]any{"audio": true})
	noAudio := localMediaAccount(2, map[string]any{"local_av": true, "local_seek": true})
	av := localMediaAccount(3, map[string]any{"audio": true, "local_av": true})
	seek := localMediaAccount(4, map[string]any{"audio": true, "local_seek": true})
	for _, tc := range []struct {
		name     string
		routed   []int64
		av, seek bool
	}{
		{"split flags do not combine", []int64{1, 2}, false, false},
		{"AV without seek", []int64{3}, true, false},
		{"seek without AV", []int64{4}, false, true},
		{"independently available", nil, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			group := Group{ID: 7, Platform: PlatformOpenAI, ModelRoutingEnabled: true, ModelRouting: map[string][]int64{"public": tc.routed}}
			svc := newPlazaService(nil, []Group{group}, nil)
			svc.accountRepo = plazaAccounts{accounts: []Account{*audio, *noAudio, *av, *seek}}
			groups, err := svc.ListGroups(context.Background())
			require.NoError(t, err)
			require.Len(t, groups, 1)
			require.Len(t, groups[0].Models, 1)
			model := groups[0].Models[0]
			require.Equal(t, "public", model.Name)
			caps, err := json.Marshal(model.MediaCapabilities)
			require.NoError(t, err)
			require.True(t, gjson.GetBytes(caps, "audio").Bool())
			require.False(t, gjson.GetBytes(caps, "client_video").Bool())
			require.Equal(t, tc.av, gjson.GetBytes(caps, "local_av").Bool())
			require.Equal(t, tc.seek, gjson.GetBytes(caps, "local_seek").Bool())
		})
	}
}

func TestOpenAIMediaLocalMarker(t *testing.T) {
	for _, body := range []string{
		localMediaAV,
		strings.Replace(localMediaAV, `"store":false`, `"store":false,"stream":false`, 1),
		strings.Replace(localMediaAV, "sub2api_media_mode", `sub2api_media_\u006dode`, 1),
		strings.Replace(localMediaAV, "metadata", `metad\u0061ta`, 1),
		localMediaSeek,
	} {
		raw := []byte(`{"model":"public",` + body[1:])
		recorder := &httpUpstreamRecorder{resp: mediaTestResponse(200, `{"id":"resp_local","object":"response","status":"completed","output":[],"usage":{"input_tokens":100,"output_tokens":2}}`)}
		svc := &OpenAIGatewayService{httpUpstream: recorder}
		ctx, prepared, media, err := svc.PrepareOpenAIMedia(context.Background(), &APIKey{}, raw, "")
		require.NoError(t, err)
		require.True(t, media)
		require.True(t, gjson.ValidBytes(prepared))
		require.False(t, gjson.GetBytes(prepared, "metadata.sub2api_media_mode").Exists())
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/v1/responses", bytes.NewReader(raw)).WithContext(ctx)
		account := localMediaAccount(1, map[string]any{"audio": true, "local_av": true, "local_seek": true})
		_, err = svc.Forward(ctx, c, account, prepared)
		require.NoError(t, err)
		require.Equal(t, AstraMediaModel, gjson.GetBytes(recorder.lastBody, "model").String())
		require.False(t, gjson.GetBytes(recorder.lastBody, "metadata.sub2api_media_mode").Exists())
		for _, path := range []string{"metadata.trace", "input", "tools", "store", "stream"} {
			require.Equal(t, gjson.GetBytes(raw, path).Value(), gjson.GetBytes(recorder.lastBody, path).Value(), path)
		}
	}
}

func TestOpenAIMediaLocalWS(t *testing.T) {
	svc := &OpenAIGatewayService{}
	account := localMediaAccount(1, map[string]any{"audio": true, "local_av": true, "local_seek": true})
	for _, body := range []string{localMediaAV, localMediaAVStream, localMediaSeek} {
		frame := []byte(`{"type":"response.create","model":"` + AstraMediaModel + `",` + body[1:])
		_, _, err := svc.PrepareOpenAIWSMedia(context.Background(), frame)
		require.ErrorContains(t, err, "HTTP /v1/responses")
		err = svc.validateOpenAIWSMedia(context.Background(), nil, account, frame)
		require.ErrorContains(t, err, "HTTP /v1/responses")
	}
}

func TestOpenAIMediaLocalForwardRechecksActualModel(t *testing.T) {
	for _, body := range []string{localMediaAV, localMediaAVStream, localMediaSeek} {
		recorder := &httpUpstreamRecorder{resp: mediaTestResponse(200, `{"id":"resp_local","object":"response","status":"completed","output":[]}`)}
		svc := &OpenAIGatewayService{httpUpstream: recorder}
		raw := []byte(`{"model":"public",` + body[1:])
		ctx, prepared, _, err := svc.PrepareOpenAIMedia(context.Background(), &APIKey{}, raw, "")
		require.NoError(t, err)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(raw)).WithContext(ctx)
		account := localMediaAccount(1, map[string]any{"audio": true, "client_video": true})
		_, err = svc.Forward(ctx, c, account, prepared)
		require.Error(t, err)
		require.Empty(t, recorder.requests)
		require.Equal(t, http.StatusServiceUnavailable, w.Code)
		require.Contains(t, w.Body.String(), gjson.Get(body, "metadata.sub2api_media_mode").String())
	}
}

func TestOpenAIMediaLocalUnmarked(t *testing.T) {
	svc := &OpenAIGatewayService{}
	for _, body := range []string{
		strings.Replace(localMediaAV, `,"sub2api_media_mode":"local_av"`, "", 1),
		strings.Replace(localMediaSeek, `"sub2api_media_mode":"local_seek"`, `"trace":"sub2api_media_mode"`, 1),
		`{"input":[{"role":"user","content":[` + localMediaAudio + `,{"type":"input_image","image_url":"https://example.test/frame.jpg"}]}]}`,
	} {
		ctx, prepared, media, err := svc.PrepareOpenAIMedia(context.Background(), &APIKey{}, []byte(body), "")
		require.NoError(t, err)
		require.True(t, media)
		require.Equal(t, body, string(prepared))
		require.True(t, openAISchedulingModelSupported(ctx, mediaTestAccount(), AstraMediaModel, false))
	}
	body := []byte(`{"input":"sub2api_media_mode","tools":[{"type":"function","name":"read_local_frames"}]}`)
	_, prepared, media, err := svc.PrepareOpenAIMedia(context.Background(), &APIKey{}, body, "")
	require.NoError(t, err)
	require.False(t, media)
	require.Equal(t, body, prepared)
}

func TestOpenAIMediaLocalInvalid(t *testing.T) {
	svc := &OpenAIGatewayService{}
	withReceipt := func(part string) string {
		return strings.Replace(localMediaSeek, `"input":[`, `"input":[{"type":"function_call_output","call_id":"call_read","output":[`+part+`]},`, 1)
	}
	for name, body := range map[string]string{
		"unknown marker":     `{"metadata":{"sub2api_media_mode":"unknown"}}`,
		"null marker":        strings.Replace(localMediaAV, `"local_av"`, "null", 1),
		"duplicate marker":   strings.Replace(localMediaAV, `"trace"`, `"sub2api_media_mode":"local_av","trace"`, 1),
		"duplicate metadata": strings.Replace(localMediaAV, `"metadata"`, `"metadata":{},"metadata"`, 1),
		"missing store":      strings.Replace(localMediaAV, `"store":false,`, "", 1),
		"store true":         strings.Replace(localMediaAV, "false", "true", 1),
		"seek stream true":   strings.Replace(localMediaSeek, `"stream":false`, `"stream":true`, 1),
		"seek stream string": strings.Replace(localMediaSeek, `"stream":false`, `"stream":"false"`, 1),
		"AV stream string":   strings.Replace(localMediaAVStream, `"stream":true`, `"stream":"true"`, 1),
		"AV stream null":     strings.Replace(localMediaAVStream, `"stream":true`, `"stream":null`, 1),
		"AV stream number":   strings.Replace(localMediaAVStream, `"stream":true`, `"stream":1`, 1),
		"AV stream store":    strings.Replace(localMediaAVStream, `"store":false`, `"store":true`, 1),
		"AV stream previous": strings.Replace(localMediaAVStream, `"store":false`, `"store":false,"previous_response_id":null`, 1),
		"AV stream upload":   strings.Replace(localMediaAVStream, localMediaAudio, localMediaAudio+`,{"type":"input_file","file_id":"file-test"}`, 1),
		"AV stream hosted":   strings.Replace(localMediaAVStream, `"input":[`, `"tools":[{"type":"video_read","execution":"server"}],"input":[`, 1),
		"store not boolean":  strings.Replace(localMediaAV, `"store":false`, `"store":null`, 1),
		"duplicate store":    strings.Replace(localMediaAV, `"store":false`, `"store":false,"store":true`, 1),
		"no audio":           strings.Replace(localMediaAV, localMediaAudio+",", "", 1),
		"audio file":         strings.Replace(localMediaSeek, localMediaAudio, `{"type":"input_audio","file_id":"file-test"}`, 1),
		"no image":           strings.Replace(localMediaAV, ","+localMediaImage, "", 1),
		"empty image":        strings.Replace(localMediaAV, localMediaImage, `{"type":"input_image"}`, 1),
		"image bad data":     strings.Replace(localMediaAV, "/9j/2Q==", "%%%", 1),
		"image missing type": strings.Replace(localMediaAV, "image/jpeg", "image/", 1),
		"remote image":       strings.Replace(localMediaAV, "data:image/jpeg;base64,/9j/2Q==", "https://example.test/frame.jpg", 1),
		"image file":         strings.Replace(localMediaAV, `"image_url"`, `"file_id":"file-test","image_url"`, 1),
		"seek remote image":  strings.Replace(localMediaSeek, localMediaAudio, localMediaAudio+`,{"type":"input_image","image_url":"https://example.test/frame.jpg"}`, 1),
		"additional upload":  strings.Replace(localMediaAV, localMediaAudio, localMediaAudio+`,{"type":"input_file","file_id":"file-test"}`, 1),
		"receipt upload":     withReceipt(`{"type":"input_file","file_id":"file-test"}`),
		"receipt image":      withReceipt(`{"type":"input_image","image_url":"https://example.test/frame.jpg"}`),
		"duplicate part":     strings.Replace(localMediaAV, `"type":"input_image"`, `"type":"input_image","type":"input_file"`, 1),
		"wrong function":     strings.Replace(localMediaSeek, "read_local_frames", "other", 1),
		"wrong tool type":    strings.Replace(localMediaSeek, "function", "custom", 1),
		"native video":       strings.Replace(localMediaSeek, `"tools":[`, `"tools":[{"type":"video_read","execution":"client"},`, 1),
		"native tool replay": strings.Replace(localMediaAV, `"input":[`, `"input":[{"type":"video_read_call","execution":"client"},`, 1),
		"duplicate tool":     strings.Replace(localMediaSeek, `"type":"function"`, `"type":"function","type":"video_read"`, 1),
		"prior response":     strings.Replace(localMediaAV, `"store":false`, `"store":false,"previous_response_id":"resp_previous"`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			_, _, _, err := svc.PrepareOpenAIMedia(context.Background(), &APIKey{}, []byte(body), gjson.Get(body, "previous_response_id").String())
			require.Error(t, err)
			require.NotErrorIs(t, err, ErrMediaStorage)
			require.NotErrorIs(t, err, ErrMediaFileNotFound)
			require.NotErrorIs(t, err, ErrMediaOwnerConflict)
		})
	}
	for _, tc := range []struct {
		ctx      context.Context
		previous string
	}{
		{context.Background(), "resp_previous"},
		{context.WithValue(context.Background(), openAIMediaHistoryKey{}, []string{"file-test"}), ""},
	} {
		_, _, _, err := svc.PrepareOpenAIMedia(tc.ctx, &APIKey{}, []byte(localMediaAV), tc.previous)
		require.ErrorContains(t, err, "stored response")
	}
}
