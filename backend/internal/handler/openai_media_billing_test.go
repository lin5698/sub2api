//go:build unit

package handler

import (
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const mixedAudioImageRequest = `{"model":"client-model","input":[{"role":"user","content":[{"type":"input_audio","audio_url":"data:audio/wav;base64,UklGRg=="}]}],"tools":[{"type":"image_generation"}]}`

func TestOpenAIMediaMixedImagePricing(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		allowImage, completeQuote bool
		status                    int
		errorType                 string
	}{
		{"image permission required", false, true, http.StatusForbidden, "permission_error"},
		{"missing token price", true, false, http.StatusServiceUnavailable, "pricing_unavailable"},
		{"locked token price", true, true, http.StatusOK, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLockedHTTPFixture(t, false)
			f.group.AllowImageGeneration = tc.allowImage
			if !tc.completeQuote {
				f.group.ModelPricing[0].CacheReadPrice = nil
			}
			for _, account := range f.accounts {
				account.Extra["openai_responses_supported"] = true
				account.Extra[service.OpenAIMediaCapabilitiesKey] = map[string]any{"client-model": map[string]any{"audio": true}}
			}
			rec, c := f.requestBody(t, mixedAudioImageRequest, nil)
			require.Equal(t, tc.status, rec.Code, rec.Body.String())
			if tc.status != http.StatusOK {
				require.Equal(t, tc.errorType, gjson.GetBytes(rec.Body.Bytes(), "error.type").String())
				_, selected := c.Get(opsAccountIDKey)
				require.False(t, selected)
				require.Empty(t, f.upstream.calls)
				require.Empty(t, f.ledger.commands)
				return
			}
			require.Len(t, f.upstream.calls, 1)
			require.Len(t, f.ledger.commands, 1)
			require.Equal(t, f.upstream.calls[0].id, f.ledger.commands[0].RequestID)
			require.InDelta(t, .0024, f.ledger.commands[0].BalanceCost, 1e-12)
		})
	}
}

func TestOpenAIMediaMixedImageGroupFailover(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		allowImage, allowAudio bool
	}{
		{"image prohibited", false, true},
		{"audio unavailable", true, false},
		{"both allowed", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, next := newOpenAIResponsesChainFixture(t)
			f.group.AllowImageGeneration = true
			next.AllowImageGeneration = tc.allowImage
			for i, account := range f.accounts {
				account.Extra["openai_responses_supported"] = true
				account.Extra[service.OpenAIMediaCapabilitiesKey] = map[string]any{"client-model": map[string]any{"audio": i == 0 || tc.allowAudio}}
			}
			rec, _ := f.requestBody(t, mixedAudioImageRequest, nil)
			if !tc.allowImage || !tc.allowAudio {
				require.Len(t, f.upstream.calls, 1, "unauthorized second group must not receive the request")
				require.Empty(t, f.ledger.commands)
				if !tc.allowImage {
					require.Equal(t, http.StatusForbidden, rec.Code)
					require.Equal(t, "permission_error", gjson.GetBytes(rec.Body.Bytes(), "error.type").String())
				} else {
					require.NotEqual(t, http.StatusOK, rec.Code)
				}
				return
			}
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.Len(t, f.upstream.calls, 2)
			require.Len(t, f.ledger.commands, 1)
			require.Equal(t, f.upstream.calls[0].id, f.upstream.calls[1].id)
			require.Equal(t, f.upstream.calls[1].id, f.ledger.commands[0].RequestID)
			require.InDelta(t, .0024, f.ledger.commands[0].BalanceCost, 1e-12)
			require.Len(t, f.logs.rows, 1)
			assertResponsesRouting(t, f.logs.rows[0], 71, next.ID, service.RoutingFailoverGroup, 2)
		})
	}
}
