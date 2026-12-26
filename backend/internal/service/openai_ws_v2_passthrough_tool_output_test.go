//go:build unit

package service

import (
	"context"
	"strings"
	"testing"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Every dial goes to the staged connection, so these sessions stay offline.
func TestOpenAIWSPassthroughOAuthToolOutputsAreAnchoredOrRefused(t *testing.T) {
	frame := func(items ...string) string { return orphanTestFrame("w1", items...) }
	withPrev := func(frame string) string {
		return strings.Replace(frame, `"store":false`, `"store":false,"previous_response_id":"resp_1"`, 1)
	}
	for name, tc := range map[string]struct {
		apiKey bool
		second string // upstream answer to the second turn
		frames []string
		want   []string // expected upstream input after the first turn
	}{
		"tool output only":           {frames: []string{frame(parallelTestOut1)}, want: []string{"resp_1|out:1"}},
		"client anchor is kept":      {frames: []string{withPrev(frame(parallelTestOut1, orphanTestStray))}, want: []string{"resp_1|out:1 out:unknown"}},
		"output without call_id":     {frames: []string{frame(parallelTestOut1, noCallIDOutput)}, want: []string{"resp_1|out:1"}},
		"client pair next to it":     {frames: []string{frame(parallelTestCall3, parallelTestOut3, parallelTestOut1)}, want: []string{"resp_1|call:3 out:3 out:1"}},
		"self-contained with stray":  {frames: []string{frame(orphanTestUser, parallelTestCall1, parallelTestOut1, orphanTestStray)}, want: []string{"|message call:1 out:1"}},
		"nothing but a stray":        {frames: []string{frame(orphanTestStray)}, want: []string{"refused"}},
		"new window":                 {frames: []string{orphanTestFrame("w2", parallelTestOut1, orphanTestUser)}, want: []string{"|message"}},
		"new window with old parent": {frames: []string{withPrev(orphanTestFrame("w2", parallelTestOut1))}, want: []string{"refused"}},
		"resend after failure": {
			second: `{"type":"response.failed","response":{"id":"resp_2","model":"gpt-5.1","error":{"code":"previous_response_not_found","message":"Previous response not found"}}}`,
			frames: []string{frame(parallelTestOut1), frame(parallelTestOut1, orphanTestUser)},
			want:   []string{"resp_1|out:1", "refused"},
		},
		"answered over two turns": {
			second: orphanTestCompleted("resp_2", "[]"),
			frames: []string{frame(parallelTestOut1), frame(parallelTestOut2)},
			want:   []string{"resp_1|out:1", "resp_2|out:2"},
		},
		"api key is untouched": {apiKey: true, frames: []string{frame(parallelTestOut1)}, want: []string{"|out:1"}},
	} {
		t.Run(name, func(t *testing.T) {
			outputs := []string{parallelTestCalls}
			if tc.second != "" {
				outputs = append(outputs, tc.second)
			}
			frames := append([]string{frame(orphanTestUser)}, tc.frames...)
			require.Equal(t, tc.want, playPassthroughToolOutputs(t, tc.apiKey, outputs, frames)[1:])
		})
	}
}

// playPassthroughToolOutputs returns what upstream received per frame. A refused
// frame ends the session and is reported as "refused".
func playPassthroughToolOutputs(t *testing.T, apiKey bool, outputs, frames []string) []string {
	t.Helper()
	gin.SetMode(gin.TestMode)
	cfg := passthroughLifecycleConfig()
	cfg.Gateway.OpenAIWS.OAuthEnabled = true
	cfg.Gateway.OpenAIWS.IngressInterTurnIdleTimeoutSeconds = 30
	upstream := newStagedPassthroughConn()
	svc := newPassthroughLifecycleService(cfg, upstream)
	pool := newOpenAIWSConnPool(cfg)
	defer pool.Close()
	pool.setClientDialerForTest(&openAIWSQueueDialer{})
	svc.openaiWSPool = pool
	account := passthroughLifecycleAccount()
	if !apiKey {
		account.Type = AccountTypeOAuth
		account.Credentials = map[string]any{"access_token": "test-token"}
		account.Extra = map[string]any{"openai_oauth_responses_websockets_v2_mode": OpenAIWSIngressModePassthrough}
	}
	server, serverErr := startWSIngressTestServer(t, svc, account)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client, _, err := coderws.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	require.NoError(t, err)
	defer func() { _ = client.CloseNow() }()

	var got []string
	for i, frame := range frames {
		answer := "[]"
		if i < len(outputs) {
			answer = outputs[i]
		}
		if strings.HasPrefix(answer, "[") {
			answer = orphanTestCompleted("resp_"+string(rune('1'+i)), answer)
		}
		require.NoError(t, client.Write(ctx, coderws.MessageText, []byte(frame)))
		// Read concurrently so the client acknowledges a close frame before
		// the server waits for the close handshake to finish and returns.
		readCh := make(chan error, 1)
		go func() {
			_, _, readErr := client.Read(ctx)
			readCh <- readErr
		}()
		select {
		case body := <-upstream.writes:
			got = append(got, upstreamInput(string(body)))
			upstream.Send(answer)
			require.NoError(t, <-readCh)
		case proxyErr := <-serverErr:
			requireTryAgainLater(t, proxyErr)
			readErr := <-readCh
			require.Error(t, readErr)
			// The relay closes a live connection. Before the relay is started,
			// the HTTP handler sends the close, outside this service fixture.
			if i > 0 {
				require.Equal(t, coderws.StatusTryAgainLater, coderws.CloseStatus(readErr))
			}
			return append(got, "refused")
		case <-ctx.Done():
			t.Fatal("timed out waiting for the passthrough relay")
		}
	}
	return got
}
