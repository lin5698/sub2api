//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const mediaTestModel = "gpt-6.3-astra"

func mediaTestAccount() *Account {
	return &Account{ID: 42, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 1, Credentials: map[string]any{"base_url": "https://media.example.test/v1", "api_key": "fixture"}, Extra: map[string]any{"openai_responses_supported": true, "openai_media_capabilities": map[string]any{mediaTestModel: map[string]any{"audio": true, "hosted_video": true}}}}
}

func TestOpenAIMediaExplicitAudioCache(t *testing.T) {
	body, err := json.Marshal(map[string]any{"model": mediaTestModel, "store": false, "input": []any{map[string]any{"role": "user", "content": []any{map[string]any{"type": "input_audio", "audio_url": "data:audio/wav;base64,UklGRg==", "prompt_cache_breakpoint": map[string]any{"mode": "explicit"}}}}}, "prompt_cache_options": map[string]any{"mode": "explicit"}})
	require.NoError(t, err)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/responses", bytes.NewReader(body))
	up := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader("{\"id\":\"resp_audio\",\"object\":\"response\",\"status\":\"completed\",\"output\":[],\"usage\":{\"input_tokens\":100,\"input_tokens_details\":{\"audio_tokens\":40,\"cached_tokens\":30},\"output_tokens\":2}}"))}}
	svc := &OpenAIGatewayService{httpUpstream: up}
	ctx, prepared, _, err := svc.PrepareOpenAIMedia(context.Background(), &APIKey{}, body, "")
	require.NoError(t, err)
	res, err := svc.Forward(ctx, c, mediaTestAccount(), prepared)
	require.NoError(t, err)
	require.Equal(t, "explicit", gjson.GetBytes(up.lastBody, "prompt_cache_options.mode").String())
	require.Equal(t, 100, res.Usage.InputTokens)
	require.Equal(t, 30, res.Usage.CacheReadInputTokens)
	require.Equal(t, 70, res.Usage.billingUsageTokens().InputTokens)
	require.Equal(t, 40, res.Usage.AudioInputTokens)
}

func TestOpenAIMediaRouting(t *testing.T) {
	for _, mode := range openAIImageSizeSchedulerModes {
		t.Run(mode.name, func(t *testing.T) {
			group := int64(7)
			unsupported, supported := mediaTestAccount(), mediaTestAccount()
			unsupported.ID = 1
			delete(unsupported.Extra, OpenAIMediaCapabilitiesKey)
			supported.Priority = 10
			for _, a := range []*Account{unsupported, supported} {
				a.GroupIDs = []int64{group}
				a.Credentials["model_mapping"] = map[string]any{"public": AstraMediaModel}
			}
			cache := &schedulerTestGatewayCache{sessionBindings: map[string]int64{"openai:audio-session": 1}}
			svc := newOpenAIImageSizeSchedulerTestService(mode, []Account{*unsupported, *supported}, cache, schedulerTestConcurrencyCache{})
			ctx, _, isMedia, err := svc.PrepareOpenAIMedia(context.Background(), &APIKey{}, []byte(`{"input":[{"role":"user","content":[{"type":"input_audio","audio_url":"data:audio/wav;base64,UklGRg=="}]}]}`), "")
			require.NoError(t, err)
			require.True(t, isMedia)
			selection, _, err := svc.SelectAccountWithSchedulerForCapability(ctx, &group, "", "audio-session", "public", nil, OpenAIUpstreamTransportHTTPSSE, OpenAIEndpointCapabilityResponses, false, false, true)
			require.NoError(t, err)
			require.Equal(t, supported.ID, selection.Account.ID)
			selection, _, err = svc.SelectAccountWithSchedulerForCapability(ctx, &group, "", "", "public", map[int64]struct{}{supported.ID: {}}, OpenAIUpstreamTransportHTTPSSE, OpenAIEndpointCapabilityResponses, false, false, true)
			require.ErrorIs(t, err, ErrNoAvailableAccounts)
			require.Nil(t, selection)
		})
	}
}

func TestOpenAIMediaExecutionModes(t *testing.T) {
	a := mediaTestAccount()
	for _, tc := range []struct {
		json                   string
		invalid, media, accept bool
	}{
		{`{"input":"tell me about input_audio and video_read"}`, false, false, true},
		{`{"tools":[{"type":"function","name":"video_read"}]}`, false, false, true},
		{`{"input":[{"content":[{"type":"input_video"}]}]}`, true, false, false},
		{`{"input":[{"content":[{"type":"input_audio","audio_url":"http://example.test/a"}]}]}`, true, false, false},
		{`{"input":[{"content":[{"type":"input_video_reference","execution":"server","file_id":"file-x"}]}],"tools":[{"type":"video_read","execution":"client"}]}`, true, false, false},
		{`{"input":[{"type":"video_read_call_output","call_id":"call_x"}]}`, false, true, false},
		{`{"tools":[{"type":"video_read","execution":"client"}]}`, false, true, false},
		{`{"tools":[{"type":"video_read","execution":"server"}],"stream":true}`, false, true, false},
		{`{"tools":[{"type":"video_read","execution":"server"}],"stream":false}`, false, true, true},
	} {
		m, _, err := parseOpenAIMedia([]byte(tc.json))
		if tc.invalid {
			require.Error(t, err, tc.json)
			continue
		}
		require.NoError(t, err, tc.json)
		require.Equal(t, tc.media, m.required(), tc.json)
		require.Equal(t, tc.accept, m.accepts(a, AstraMediaModel), tc.json)
	}
	a.Extra["openai_responses_mode"] = "force_chat_completions"
	require.False(t, a.OpenAIMediaCapabilities(AstraMediaModel).Audio)
}

func TestOpenAIMediaPlazaAndCatalog(t *testing.T) {
	a := mediaTestAccount()
	a.GroupIDs = []int64{4}
	a.Credentials["model_mapping"] = map[string]any{"public": AstraMediaModel}
	b := mediaTestAccount()
	b.ID = 1
	b.GroupIDs = []int64{4, 5}
	b.Credentials["model_mapping"] = map[string]any{"public": AstraMediaModel}
	delete(b.Extra, OpenAIMediaCapabilitiesKey)
	groups := []Group{{ID: 4, Platform: PlatformOpenAI}, {ID: 5, Platform: PlatformOpenAI}}
	s := newPlazaService(nil, groups, nil)
	s.accountRepo = plazaAccounts{accounts: []Account{*a, *b}}
	out, err := s.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 2)
	for _, g := range out {
		require.Len(t, g.Models, 1)
		if g.ID == 4 {
			require.Equal(t, &OpenAIMediaCapabilities{Audio: true, HostedVideo: true}, g.Models[0].MediaCapabilities)
		} else {
			require.Nil(t, g.Models[0].MediaCapabilities)
		}
	}
	m, ok := groupCodexModelMetadata(PlatformOpenAI, "public", []Account{*b, *a}, &groups[0], nil, nil, false)
	require.True(t, ok)
	require.True(t, m.audioInput)
}

func TestOpenAIMediaCapabilityBoundaries(t *testing.T) {
	t.Run("Responses disabled", func(t *testing.T) {
		a := mediaTestAccount()
		a.Credentials[openAIEndpointCapabilitiesCredentialKey] = []any{"embeddings"}
		require.Empty(t, a.OpenAIMediaCapabilities(AstraMediaModel))
	})
	t.Run("official model alone is not evidence for file or video tools", func(t *testing.T) {
		a := mediaTestAccount()
		delete(a.Extra, OpenAIMediaCapabilitiesKey)
		delete(a.Credentials, "base_url")
		require.Equal(t, OpenAIMediaCapabilities{Audio: true}, a.OpenAIMediaCapabilities(AstraMediaModel))
	})
}

func TestOpenAIMediaReplayAndInvalidInputs(t *testing.T) {
	const id = "file-sub2-20261221-1010-4545-a303-000000000000"
	for _, kind := range []string{"video_read_call", "video_metadata_call"} {
		t.Run(kind, func(t *testing.T) {
			body := []byte(`{"input":[{"type":"` + kind + `","file_id":"` + id + `","execution":"server","status":"completed"}]}`)
			a := mediaTestAccount()
			cache := &mediaTestCache{saved: &OpenAIMediaFile{OpenAIMediaFileInfo: OpenAIMediaFileInfo{ID: id, ExpiresAt: time.Now().Unix() + 900}, AccountID: a.ID, Origin: mediaOrigin(a), UpstreamID: "file-provider", Kind: "video"}}
			svc := &OpenAIGatewayService{cache: cache}
			ctx, out, ok, err := svc.PrepareOpenAIMedia(context.Background(), &APIKey{}, body, "")
			require.NoError(t, err)
			require.True(t, ok)
			require.True(t, OpenAIMediaPinned(ctx))
			require.Equal(t, "file-provider", gjson.GetBytes(out, "input.0.file_id").String())
			_, _, _, err = svc.PrepareOpenAIMedia(context.Background(), &APIKey{ID: 99}, body, "")
			require.ErrorIs(t, err, ErrMediaFileNotFound)
		})
	}
	for _, bad := range []string{
		`{"input":[{"type":"video_read_call_output","execution":"client","output":{"audio":{"audio_url":"https://example.test/clip"}}}]}`,
		`{"input":[{"type":"video_read_call","execution":"client","file_id":"file-provider"}]}`,
		`{"input":[{"content":[{"type":"input_audio","audio_url":"data:audio/wav;base64,"}]}]}`,
		`{"input":[{"content":[{"type":"input_audio","audio_url":"data:audio/wav;base64,!!!!"}]}]}`,
		`{"input":[{"content":[{"type":"input_audio","audio_url":"data:audio/wav;base64,SGVsbG8=","file_id":""}]}]}`,
	} {
		_, _, err := parseOpenAIMedia([]byte(bad))
		require.Error(t, err, bad)
	}
}
