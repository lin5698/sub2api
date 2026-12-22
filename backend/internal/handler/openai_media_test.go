//go:build unit

package handler

import (
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	coderws "github.com/coder/websocket"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAIMediaWebSocket(t *testing.T) {
	const text = `{"type":"response.create","model":"gpt-5.4","input":"text"}`
	const audio = `{"type":"response.create","model":"gpt-5.4","input":[{"role":"user","content":[{"type":"input_audio","audio_url":"data:audio/wav;base64,UklGRg=="}]}]}`
	const hosted = `{"type":"response.create","model":"gpt-5.4","tools":[{"type":"video_read","execution":"server"}],"input":[{"role":"user","content":[{"type":"input_video_reference","execution":"server","file_id":"file-private"}]}]}`
	const fileAudio = `{"type":"response.create","model":"gpt-5.4","input":[{"role":"user","content":[{"type":"input_audio","file_id":"file-private"}]}]}`
	const tool = `{"type":"response.create","model":"gpt-5.4","input":[{"type":"video_read_call_output","execution":"client","call_id":"read1","output":"silent"}]}`
	for _, mode := range []string{service.OpenAIWSIngressModePassthrough, service.OpenAIWSIngressModeDedicated} {
		t.Run(mode, func(t *testing.T) {
			runOpenAIResponsesWebSocketUsageLogCase(t, openAIResponsesWSUsageLogCase{firstPayload: hosted, ingressMode: mode, firstFrameCloseExpected: true, closeReason: "HTTP /v1/responses"})
			runOpenAIResponsesWebSocketUsageLogCase(t, openAIResponsesWSUsageLogCase{firstPayload: audio, ingressMode: mode, firstFrameCloseExpected: true, closeReason: "native audio", closeStatus: coderws.StatusTryAgainLater})
			runOpenAIResponsesWebSocketUsageLogCase(t, openAIResponsesWSUsageLogCase{firstPayload: fileAudio, ingressMode: mode, firstFrameCloseExpected: true, closeReason: "HTTP /v1/responses"})
			for _, payload := range []string{audio, tool, hosted, fileAudio} {
				runOpenAIResponsesWebSocketUsageLogCase(t, openAIResponsesWSUsageLogCase{firstPayload: text, secondPayload: payload, ingressMode: mode, secondTurnCloseExpected: true, closeReason: "media"})
			}
			runOpenAIResponsesWebSocketUsageLogCase(t, openAIResponsesWSUsageLogCase{
				firstPayload: audio, secondPayload: strings.Replace(audio, "gpt-5.4", "gpt-5.5", 1), ingressMode: mode,
				mediaCapabilities:       map[string]any{"gpt-5.4": map[string]any{"audio": true}},
				secondTurnCloseExpected: true, closeReason: "media",
			})
			got := runOpenAIResponsesWebSocketUsageLogCase(t, openAIResponsesWSUsageLogCase{firstPayload: audio, secondPayload: tool, ingressMode: mode, mediaCapabilities: map[string]any{"gpt-5.4": map[string]any{"audio": true, "client_video": true}}})
			require.Len(t, got.upstreamPayloads, 2)
			require.Contains(t, string(got.upstreamPayloads[0]), "UklGRg==")
			require.Contains(t, string(got.upstreamPayloads[1]), "read1")
			require.Len(t, got.logs, 2)
		})
	}
}

func TestOpenAIMediaWebSocketMappedModel(t *testing.T) {
	const audio = `{"type":"response.create","model":"public-audio","input":[{"role":"user","content":[{"type":"input_audio","audio_url":"data:audio/wav;base64,UklGRg=="}]}]}`
	const text = `{"type":"response.create","model":"public-text","input":"text"}`
	for _, test := range []struct{ mode, target, other string }{
		{service.OpenAIWSIngressModePassthrough, "channel-audio", "account-audio"},
		{service.OpenAIWSIngressModeDedicated, "account-audio", "channel-audio"},
	} {
		t.Run(test.mode, func(t *testing.T) {
			tc := openAIResponsesWSUsageLogCase{
				firstPayload: audio, secondPayload: strings.Replace(audio, `"model":"public-audio",`, "", 1), ingressMode: test.mode,
				accountPassthroughFlag: test.mode == service.OpenAIWSIngressModeDedicated,
				channelMapping:         map[string]string{"public-audio": "channel-audio", "public-text": "gpt-5.4"},
				accountModelMapping:    map[string]any{"channel-audio": "account-audio", "gpt-5.4": "gpt-5.4"},
				channelModelPricing:    []service.ChannelModelPricing{wsFixtureTokenPricing([]string{"channel-audio", "account-audio"}, 1e-6, 2e-6)},
				mediaCapabilities:      map[string]any{test.target: map[string]any{"audio": true}},
			}
			got := runOpenAIResponsesWebSocketUsageLogCase(t, tc)
			require.Len(t, got.upstreamPayloads, 2)
			for _, p := range got.upstreamPayloads {
				require.Equal(t, test.target, gjson.GetBytes(p, "model").String())
			}
			tc.firstPayload, tc.secondPayload = text, audio
			got = runOpenAIResponsesWebSocketUsageLogCase(t, tc)
			require.Equal(t, test.target, gjson.GetBytes(got.upstreamPayloads[1], "model").String())
			tc.mediaCapabilities = map[string]any{test.other: map[string]any{"audio": true}}
			tc.secondTurnCloseExpected = true
			tc.closeReason = "media"
			runOpenAIResponsesWebSocketUsageLogCase(t, tc)
			tc.firstPayload, tc.secondPayload = audio, ""
			tc.firstFrameCloseExpected = true
			tc.closeReason, tc.closeStatus = "native audio", coderws.StatusTryAgainLater
			runOpenAIResponsesWebSocketUsageLogCase(t, tc)
		})
	}
}

func TestOpenAIMediaWebSocketSessionUpdate(t *testing.T) {
	runOpenAIResponsesWebSocketUsageLogCase(t, openAIResponsesWSUsageLogCase{
		firstPayload:            `{"type":"response.create","model":"gpt-5.4","input":"text"}`,
		midPayload:              `{"type":"session.update","session":{"model":"gpt-5.5"}}`,
		secondPayload:           `{"type":"response.create","input":[{"role":"user","content":[{"type":"input_audio","audio_url":"data:audio/wav;base64,UklGRg=="}]}]}`,
		mediaCapabilities:       map[string]any{"gpt-5.4": map[string]any{"audio": true}},
		ingressMode:             service.OpenAIWSIngressModePassthrough,
		secondTurnCloseExpected: true, closeReason: "media",
	})
}

func TestOpenAIMediaWebSocketPassthroughBridgePricing(t *testing.T) {
	const audio = `{"type":"response.create","model":"public-audio","input":[{"role":"user","content":[{"type":"input_audio","audio_url":"data:audio/wav;base64,UklGRg=="}]}]}`
	tc := openAIResponsesWSUsageLogCase{
		firstPayload: audio, secondPayload: `{"type":"response.create","model":"public-audio","input":"text"}`,
		ingressMode: service.OpenAIWSIngressModePassthrough, httpBridgeThreshold: int64(len(audio)),
		billingModelSource:  service.BillingModelSourceUpstream,
		channelMapping:      map[string]string{"public-audio": "channel-audio"},
		accountModelMapping: map[string]any{"channel-audio": "account-audio"},
		channelModelPricing: []service.ChannelModelPricing{wsFixtureTokenPricing([]string{"account-audio"}, 1e-6, 2e-6)},
		mediaCapabilities:   map[string]any{"account-audio": map[string]any{"audio": true}},
	}
	got := runOpenAIResponsesWebSocketUsageLogCase(t, tc)
	require.Len(t, got.logs, 2)
	for i, frame := range got.upstreamPayloads {
		require.Equal(t, "account-audio", gjson.GetBytes(frame, "model").String())
		require.NotNil(t, got.logs[i].UpstreamModel)
		require.Equal(t, "account-audio", *got.logs[i].UpstreamModel)
		require.InDelta(t, 4e-6, got.logs[i].TotalCost, 1e-12)
	}
	tc.channelModelPricing = []service.ChannelModelPricing{wsFixtureTokenPricing([]string{"channel-audio"}, 1e-6, 2e-6)}
	tc.firstFrameCloseExpected, tc.closeReason = true, "request pricing unavailable"
	runOpenAIResponsesWebSocketUsageLogCase(t, tc)
}

func TestOpenAIMediaWebSocketGroupFailover(t *testing.T) {
	const mixed = `{"type":"response.create","model":"gpt-5.1","tools":[{"type":"image_generation"}],"input":[{"role":"user","content":[{"type":"input_audio","audio_url":"data:audio/wav;base64,UklGRg=="}]}]}`
	for _, tc := range []struct {
		name         string
		image, audio bool
	}{
		{"image_prohibited", false, true},
		{"audio_unavailable", true, false},
		{"both_allowed", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := runWSGroupCase(t, wsGroupCase{
				maxSwitches: 3, firstPayload: mixed, firstAllowImage: true,
				secondAllowImage: tc.image, secondAllowAudio: tc.audio,
			})
			if !tc.image || !tc.audio {
				require.True(t, got.closed)
				require.Empty(t, got.upstreamFrames)
				require.Empty(t, got.usageRows)
				if !tc.image {
					require.Contains(t, got.closeReason, service.ImageGenerationPermissionMessage())
				} else {
					require.Contains(t, got.closeReason, "native audio")
				}
				return
			}
			require.Len(t, got.upstreamFrames, 1)
			require.Contains(t, string(got.upstreamFrames[0]), "UklGRg==")
			require.Len(t, got.usageRows, 1)
			assertResponsesRouting(t, got.usageRows[0], 8801, 8802, service.RoutingFailoverGroup, 1)
		})
	}
}

func TestOpenAIMediaWebSocketLockedPricing(t *testing.T) {
	const image = `{"type":"response.create","model":"gpt-5.4","tools":[{"type":"image_generation"}]}`
	const text = `{"type":"response.create","model":"gpt-5.4","input":"text"}`
	const audio = `{"type":"response.create","model":"ws-media-unpriced","input":[{"role":"user","content":[{"type":"input_audio","audio_url":"data:audio/wav;base64,UklGRg=="}]}]}`
	const mixed = `{"type":"response.create","model":"ws-media-unpriced","tools":[{"type":"image_generation"}],"input":[{"role":"user","content":[{"type":"input_audio","audio_url":"data:audio/wav;base64,UklGRg=="}]}]}`
	for _, mode := range []string{service.OpenAIWSIngressModePassthrough, service.OpenAIWSIngressModeDedicated} {
		group := wsAllowlistGroup(false)
		group.AllowImageGeneration = true
		for _, tc := range []struct{ name, first, second string }{
			{"mixed_first", mixed, ""},
			{"mixed_later", text, mixed},
			{"audio_after_image", image, audio},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				runOpenAIResponsesWebSocketUsageLogCase(t, openAIResponsesWSUsageLogCase{
					firstPayload: tc.first, secondPayload: tc.second, ingressMode: mode, group: group,
					mediaCapabilities:       map[string]any{"ws-media-unpriced": map[string]any{"audio": true}},
					firstFrameCloseExpected: tc.second == "", secondTurnCloseExpected: tc.second != "",
					closeReason: "request pricing unavailable", closeStatus: coderws.StatusPolicyViolation,
				})
			})
		}
		t.Run(mode+"/image_permission", func(t *testing.T) {
			runOpenAIResponsesWebSocketUsageLogCase(t, openAIResponsesWSUsageLogCase{
				firstPayload: text, secondPayload: mixed, ingressMode: mode, group: wsAllowlistGroup(false),
				mediaCapabilities:       map[string]any{"ws-media-unpriced": map[string]any{"audio": true}},
				secondTurnCloseExpected: true, closeReason: service.ImageGenerationPermissionMessage(),
			})
		})
		t.Run(mode+"/priced", func(t *testing.T) {
			got := runOpenAIResponsesWebSocketUsageLogCase(t, openAIResponsesWSUsageLogCase{
				firstPayload: strings.Replace(mixed, "ws-media-unpriced", "ws-media-priced", 1), ingressMode: mode, group: group,
				mediaCapabilities:   map[string]any{"ws-media-priced": map[string]any{"audio": true}},
				channelModelPricing: []service.ChannelModelPricing{wsFixtureTokenPricing([]string{"ws-media-priced"}, 1e-6, 2e-6)},
			})
			require.Len(t, got.logs, 1)
			require.NotNil(t, got.logs[0].UpstreamModel)
			require.Equal(t, "ws-media-priced", *got.logs[0].UpstreamModel)
			require.InDelta(t, 4e-6, got.logs[0].TotalCost, 1e-12)
		})
	}
}
