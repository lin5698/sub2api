//go:build unit

package handler

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"os"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type localAVHTTPUpstream struct {
	*lockedHTTPUpstream
	body []byte
}

func (u *localAVHTTPUpstream) Do(req *http.Request, proxy string, accountID int64, concurrency int) (*http.Response, error) {
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	u.body = body
	req.Body = io.NopCloser(bytes.NewReader(body))
	return u.lockedHTTPUpstream.Do(req, proxy, accountID, concurrency)
}

func TestOpenAIMediaLocalAVStreamHTTP(t *testing.T) {
	inline := func(name string) string {
		t.Helper()
		data, err := os.ReadFile("../service/probes/" + name)
		require.NoError(t, err)
		return base64.StdEncoding.EncodeToString(data)
	}
	body := fmt.Sprintf(`{"model":"client-model","store":false,"stream":true,"metadata":{"trace":"keep","sub2api_media_mode":"local_av"},"input":[{"role":"user","content":[{"type":"input_audio","audio_url":"data:audio/wav;base64,%s"},{"type":"input_image","image_url":"data:image/jpeg;base64,%s"}]}]}`, inline("tones.wav"), inline("local-frame.jpg"))
	audio := map[string]any{"audio": true}
	seek := map[string]any{"audio": true, "local_seek": true}
	av := map[string]any{"local_av": true}
	both := map[string]any{"audio": true, "local_av": true}
	for _, tc := range []struct {
		name          string
		first, second map[string]any
		want          int
	}{
		{"skip audio-only account", audio, both, http.StatusOK},
		{"seek cannot authorize AV", audio, seek, http.StatusServiceUnavailable},
		{"AV requires audio on same account", audio, av, http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLockedHTTPFixture(t, false)
			for i, flags := range []map[string]any{tc.first, tc.second} {
				f.accounts[i].Extra["openai_responses_supported"] = true
				f.accounts[i].Extra[service.OpenAIMediaCapabilitiesKey] = map[string]any{"client-model": flags}
			}
			up := &localAVHTTPUpstream{lockedHTTPUpstream: f.upstream}
			repo := &openAIWSFailoverHandlerAccountRepoStub{accounts: []service.Account{*f.accounts[0], *f.accounts[1]}}
			scheduler := service.NewSchedulerSnapshotService(&fakeSchedulerCache{accounts: f.accounts}, nil, nil, nil, f.cfg)
			billing := service.NewBillingService(f.cfg, nil)
			f.handler.gatewayService = service.NewOpenAIGatewayService(repo, f.logs, f.ledger, nil, nil, f.rates, nil, f.cfg,
				scheduler, service.NewConcurrencyService(&fakeConcurrencyCache{}), billing, nil, f.handler.billingCacheService, up,
				&service.DeferredService{}, nil, nil, service.NewModelPricingResolver(f.channels, billing), f.channels, nil, nil, nil)

			rec, _ := f.requestBody(t, body, nil)
			require.Equal(t, tc.want, rec.Code, rec.Body.String())
			require.NotContains(t, rec.Body.String(), "sub2api_media_mode")
			if tc.want != http.StatusOK {
				require.Equal(t, "media_unavailable", gjson.GetBytes(rec.Body.Bytes(), "error.type").String())
				require.Nil(t, up.body)
				require.Empty(t, up.calls)
				require.Empty(t, f.ledger.commands)
				require.Empty(t, f.logs.rows)
				return
			}
			require.Contains(t, rec.Header().Get("Content-Type"), "text/event-stream")
			require.True(t, rec.Flushed)
			require.Contains(t, rec.Body.String(), "event: response.completed")
			require.Contains(t, rec.Body.String(), `"status":"completed"`)
			require.False(t, gjson.GetBytes(up.body, "metadata.sub2api_media_mode").Exists())
			require.Equal(t, "keep", gjson.GetBytes(up.body, "metadata.trace").String())
			require.Equal(t, gjson.False, gjson.GetBytes(up.body, "store").Type)
			require.Equal(t, gjson.True, gjson.GetBytes(up.body, "stream").Type)
			for _, path := range []string{"input.0.content.0.audio_url", "input.0.content.1.image_url"} {
				require.True(t, gjson.Get(body, path).Str == gjson.GetBytes(up.body, path).Str, "%s changed", path)
			}
			require.Len(t, up.calls, 1)
			require.Equal(t, f.accounts[1].ID, up.calls[0].accountID)
			require.Len(t, f.ledger.commands, 1)
			require.Equal(t, up.calls[0].id, f.ledger.commands[0].RequestID)
			require.InDelta(t, 0.0024, f.ledger.commands[0].BalanceCost, 1e-12)
			require.Len(t, f.logs.rows, 1)
			require.True(t, f.logs.rows[0].Stream)
		})
	}
}

func TestOpenAIMediaLocalSeekGroupFailover(t *testing.T) {
	// Stateless second turn replays the original audio, tool call, receipt and selected frame.
	const body = `{"model":"client-model","store":false,"stream":false,"metadata":{"sub2api_media_mode":"local_seek"},"tools":[{"type":"function","name":"read_local_frames"}],"input":[{"role":"user","content":[{"type":"input_audio","audio_url":"data:audio/wav;base64,UklGRg=="}]},{"type":"function_call","call_id":"call_read","name":"read_local_frames","arguments":"{}"},{"type":"function_call_output","call_id":"call_read","output":"ok"},{"role":"user","content":[{"type":"input_image","image_url":"data:image/jpeg;base64,/9j/2Q=="}]}]}`
	for _, tc := range []struct {
		name          string
		first, next   bool
		status, calls int
	}{
		{"no compatible account", false, false, http.StatusServiceUnavailable, 0},
		{"skip incompatible first group", false, true, http.StatusOK, 1},
		{"exclude incompatible retry", true, false, http.StatusBadGateway, 1},
		{"retry on compatible account", true, true, http.StatusOK, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, _ := newOpenAIResponsesChainFixture(t)
			for i, a := range f.accounts {
				a.Extra["openai_responses_supported"] = true
				a.Extra[service.OpenAIMediaCapabilitiesKey] = map[string]any{"client-model": map[string]any{"audio": true, "local_av": true, "local_seek": []bool{tc.first, tc.next}[i]}}
			}
			rec, _ := f.requestBody(t, body, nil)
			require.Len(t, f.upstream.calls, tc.calls, rec.Body.String())
			require.Equal(t, tc.status, rec.Code, rec.Body.String())
			if tc.status == http.StatusOK {
				require.Len(t, f.ledger.commands, 1)
				require.Equal(t, f.accounts[1].ID, f.upstream.calls[tc.calls-1].accountID)
				for _, call := range f.upstream.calls {
					require.Equal(t, f.ledger.commands[0].RequestID, call.id)
				}
			} else {
				require.Empty(t, f.ledger.commands)
				if tc.calls == 0 {
					require.Equal(t, "media_unavailable", gjson.GetBytes(rec.Body.Bytes(), "error.type").String())
					require.Contains(t, rec.Body.String(), "local_seek")
				}
			}
		})
	}
}
