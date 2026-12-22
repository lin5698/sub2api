//go:build unit

package service

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Native understanding uses the Responses token quote. Audio is already included
// in input_tokens, and a video_read_call is not a generated video or a search.
func TestOpenAIMediaLockedUsage(t *testing.T) {
	const audio = `"input":[{"role":"user","content":[{"type":"input_audio","audio_url":"data:audio/wav;base64,UklGRg=="}]}]`
	const localID = "file-sub2-20261221-1001-4000-abcd-000000000001"
	const video = `"tools":[{"type":"video_read","execution":"server"}],"input":[{"role":"user","content":[{"type":"input_video_reference","execution":"server","file_id":"` + localID + `"}]}]`
	for _, tc := range []struct {
		name, input, output, usage                 string
		stream                                     bool
		uncached, read, write, audioTokens, images int
		cost                                       float64
	}{
		{"audio", audio, `[]`, `{"input_tokens":67,"output_tokens":16}`, false, 67, 0, 0, 0, 0, 214e-6},
		{"hosted video", video, `[{"type":"video_read_call","execution":"server","status":"completed"}]`, `{"input_tokens":13012,"output_tokens":74}`, false, 13012, 0, 0, 0, 0, 26394e-6},
		{"streaming audio with explicit cache", audio, `[]`, `{"input_tokens":100,"input_tokens_details":{"audio_tokens":40,"cached_tokens":30,"cache_write_tokens":10},"output_tokens":2}`, true, 60, 30, 10, 40, 0, 175e-6},
		{"audio with generated image", audio + `,"tools":[{"type":"image_generation"}]`,
			`[{"type":"image_generation_call","id":"ig_1","status":"completed","result":"aGVsbG8="}]`,
			`{"input_tokens":67,"output_tokens":16,"output_tokens_details":{"image_tokens":10}}`, false, 67, 0, 0, 0, 1, 214e-6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			group := &Group{ID: lockedMediaGroupID, Platform: PlatformOpenAI, Status: StatusActive,
				RateMultiplier: 1.5, VideoRateIndependent: true, VideoRateMultiplier: 7,
				AllowImageGeneration: true, ImageCountBilling: true, ImagePrice1K: float64Ptr(.5),
				ModelPricing: []ChannelModelPricing{{
					Models: []string{AstraMediaModel}, BillingMode: BillingModeToken,
					InputPrice: float64Ptr(2e-6), OutputPrice: float64Ptr(5e-6),
					CacheReadPrice: float64Ptr(.5e-6), CacheWritePrice: float64Ptr(3e-6),
				}},
			}
			f := newLockedMediaFixture(t, group, AstraMediaModel)
			f.account = mediaTestAccount()
			f.account.ID = lockedMediaAccountID
			if tc.input == video {
				f.svc.cache = &mediaTestCache{saved: &OpenAIMediaFile{
					OpenAIMediaFileInfo: OpenAIMediaFileInfo{ID: localID, ExpiresAt: time.Now().Unix() + 900},
					AccountID:           f.account.ID, UserID: f.key.UserID, KeyID: f.key.ID, GroupID: group.ID,
					Origin: mediaOrigin(f.account), UpstreamID: "file-provider", Kind: "video",
				}}
			}
			body := fmt.Sprintf(`{"model":%q,"stream":%t,%s}`, AstraMediaModel, tc.stream, tc.input)
			ctx, prepared, detected, err := f.svc.PrepareOpenAIMedia(f.ctx, f.key, []byte(body), "")
			require.NoError(t, err)
			require.True(t, detected)
			require.NoError(t, f.svc.ValidateRequestPricing(ctx, f.key, InflightEstimateRequest{Model: AstraMediaModel}))
			// Live edits between admission and settlement must not affect the quote.
			group.RateMultiplier = 9
			*group.ModelPricing[0].InputPrice = 1
			reply := fmt.Sprintf(`{"id":"resp_media","status":"completed","output":%s,"usage":%s}`, tc.output, tc.usage)
			mime := "application/json"
			if tc.stream {
				mime = "text/event-stream"
				reply = "data: {\"type\":\"response.in_progress\",\"usage\":" + tc.usage + "}\n\n" +
					"data: {\"type\":\"response.completed\",\"response\":" + reply + "}\n\ndata: [DONE]\n\n"
			}
			upstream := &httpUpstreamRecorder{resp: mediaTestResponse(http.StatusOK, reply)}
			upstream.resp.Header.Set("Content-Type", mime)
			f.svc.httpUpstream = upstream
			result, err := f.svc.Forward(ctx, withNativeLockedRequestContext(ctx, body), f.account, prepared)
			require.NoError(t, err)
			require.Len(t, upstream.requests, 1)
			require.Equal(t, tc.audioTokens, result.Usage.AudioInputTokens)
			require.Nil(t, result.AudioUsage)
			require.Zero(t, result.VideoCount)
			f.ctx = TransferGatewayRequestPricingContext(context.Background(), ctx)
			require.NoError(t, f.record(t, result))
			require.Equal(t, 1, f.billingRepo.calls)
			require.Equal(t, 1, f.usageRepo.calls)
			row := f.usageRepo.lastLog
			require.Equal(t, tc.uncached, row.InputTokens)
			require.Equal(t, tc.read, row.CacheReadTokens)
			require.Equal(t, tc.write, row.CacheCreationTokens)
			require.Equal(t, tc.images, row.ImageCount)
			require.Equal(t, string(BillingModeToken), *row.BillingMode)
			require.InDelta(t, tc.cost, row.TotalCost, 1e-12)
			require.InDelta(t, tc.cost*1.5, row.ActualCost, 1e-12)
			require.InDelta(t, row.ActualCost, f.billingRepo.lastCmd.BalanceCost, 1e-12)
			require.Equal(t, GatewayRequestBillingFromContext(ctx).RequestID(), f.billingRepo.lastCmd.RequestID)
		})
	}
}
