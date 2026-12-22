//go:build unit

package handler

import (
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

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
