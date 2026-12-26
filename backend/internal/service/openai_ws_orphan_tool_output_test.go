//go:build unit

package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const (
	orphanTestImage  = "data:image/png;base64,iVBORw0KGgo="
	orphanTestAudio  = "data:audio/wav;base64,UklGRiQAAABXQVZF"
	orphanTestOutput = `{"type":"custom_tool_call_output","call_id":"call_1","output":[{"type":"input_text","text":"done"},{"type":"input_image","image_url":"` + orphanTestImage + `"},{"type":"input_audio","audio_url":"` + orphanTestAudio + `"}]}`
	orphanTestStray  = `{"type":"custom_tool_call_output","call_id":"call_unknown","output":"stray"}`
	orphanTestUser   = `{"type":"message","role":"user","content":[{"type":"input_text","text":"next"}]}`
	orphanTestCall   = `[{"type":"custom_tool_call","id":"ctc_1","call_id":"call_1","name":"exec","input":"pwd"}]`
)

func orphanTestFrame(windowID string, items ...string) string {
	return orphanTestModelFrame("gpt-5.1", windowID, items...)
}

func orphanTestMediaFrame(windowID string, items ...string) string {
	return orphanTestModelFrame(AstraMediaModel, windowID, items...)
}

func orphanTestModelFrame(model, windowID string, items ...string) string {
	return `{"type":"response.create","model":"` + model + `","store":false,"client_metadata":{"x-codex-window-id":"` + windowID + `"},"input":[` + strings.Join(items, ",") + `]}`
}

func orphanTestCompleted(responseID, output string) string {
	return orphanTestModelCompleted("gpt-5.1", responseID, output)
}

func orphanTestModelCompleted(model, responseID, output string) string {
	return `{"type":"response.completed","response":{"id":"` + responseID + `","model":"` + model + `","output":` + output + `,"usage":{"input_tokens":1,"output_tokens":1}}}`
}

type toolOutputSession struct {
	firstOutputItem string // streamed as output_item.done, absent from the terminal response
	seedParentID    string // first issue call_1 on a separate client using the same upstream pool
	bridge          bool
	apiKey          bool
	hooks           *OpenAIWSIngressHooks
	outputs         []string // upstream output per turn; a full event object is sent verbatim
	frames          []string
}

// runOAuthOrphanToolOutputSession plays the frames through an OAuth account
// whose first response issues call_1, and returns the bodies upstream received.
func runOAuthOrphanToolOutputSession(t *testing.T, bridge bool, frames ...string) []string {
	t.Helper()
	bodies, err := toolOutputSession{bridge: bridge, outputs: []string{orphanTestCall}, frames: frames}.run(t)
	require.NoError(t, err)
	require.Len(t, bodies, len(frames))
	return bodies
}

// run returns the request bodies that reached upstream and the error that
// ended the session, if any.
func (session toolOutputSession) run(t *testing.T) ([]string, error) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	bridge, frames := session.bridge, session.frames

	cfg := &config.Config{}
	cfg.Security.URLAllowlist.Enabled = false
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	cfg.Gateway.OpenAIWS.Enabled = true
	cfg.Gateway.OpenAIWS.OAuthEnabled = true
	cfg.Gateway.OpenAIWS.APIKeyEnabled = true
	cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
	cfg.Gateway.OpenAIWS.HTTPBridgeEnabled = true
	cfg.Gateway.OpenAIWS.IngressPreviousResponseRecoveryEnabled = true
	cfg.Gateway.OpenAIWS.StoreDisabledConnMode = "strict"
	cfg.Gateway.OpenAIWS.StoreDisabledForceNewConn = true
	cfg.Gateway.OpenAIWS.StickySessionTTLSeconds = 3600
	cfg.Gateway.OpenAIWS.StickyResponseIDTTLSeconds = 3600
	cfg.Gateway.OpenAIWS.MaxConnsPerAccount = 1
	cfg.Gateway.OpenAIWS.MaxIdlePerAccount = 1
	cfg.Gateway.OpenAIWS.QueueLimitPerConn = 8
	cfg.Gateway.OpenAIWS.DialTimeoutSeconds = 3
	cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 3
	cfg.Gateway.OpenAIWS.WriteTimeoutSeconds = 3
	if bridge {
		cfg.Gateway.OpenAIWS.HTTPBridgeThresholdBytes = 1
	}

	upstream := &httpUpstreamRecorder{}
	conn := &openAIWSCaptureConn{}
	if session.seedParentID != "" {
		conn.events = append(conn.events, []byte(orphanTestCompleted(session.seedParentID, orphanTestCall)))
	}
	for i := range frames {
		output := "[]"
		if i < len(session.outputs) {
			output = session.outputs[i]
		}
		event := output
		if strings.HasPrefix(output, "[") {
			event = orphanTestModelCompleted(gjson.Get(frames[i], "model").String(), "resp_"+string(rune('1'+i)), output)
		}
		httpEvent := event
		if i == 0 && session.firstOutputItem != "" {
			done := `{"type":"response.output_item.done","output_index":0,"item":` + session.firstOutputItem + `}`
			conn.events = append(conn.events, []byte(done))
			httpEvent = done + "\n\ndata: " + event
		}
		conn.events = append(conn.events, []byte(event))
		upstream.responses = append(upstream.responses, &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			Body:       io.NopCloser(strings.NewReader("data: " + httpEvent + "\n\n")),
		})
	}
	pool := newOpenAIWSConnPool(cfg)
	defer pool.Close()
	dialer := &openAIWSCaptureDialer{conn: conn}
	pool.setClientDialerForTest(dialer)
	svc := &OpenAIGatewayService{
		cfg: cfg, httpUpstream: upstream, cache: &stubGatewayCache{}, openaiWSPool: pool,
		openaiWSResolver: NewOpenAIWSProtocolResolver(cfg), toolCorrector: NewCodexToolCorrector(),
	}
	account := &Account{
		ID: 9101, Name: "oauth-orphan-output", Platform: PlatformOpenAI, Type: AccountTypeOAuth,
		Credentials: map[string]any{"access_token": "test-token"},
		Extra:       map[string]any{"responses_websockets_v2_enabled": true},
		Concurrency: 1, Status: StatusActive, Schedulable: true,
	}
	if session.apiKey {
		account.Type = AccountTypeAPIKey
		account.Credentials = map[string]any{"api_key": "test-token"}
	}

	errCh := make(chan error, 1)
	wsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serverConn, err := coderws.Accept(w, r, nil)
		if err != nil {
			errCh <- err
			return
		}
		defer func() { _ = serverConn.CloseNow() }()
		_, first, err := serverConn.Read(r.Context())
		if err != nil {
			errCh <- err
			return
		}
		ginCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
		ginCtx.Request = r.Clone(r.Context())
		errCh <- svc.ProxyResponsesWebSocketFromClient(r.Context(), ginCtx, serverConn, account, "test-token", first, session.hooks)
	}))
	defer wsServer.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	play := func(frames []string) error {
		t.Helper()
		client, _, err := coderws.Dial(ctx, "ws"+strings.TrimPrefix(wsServer.URL, "http"), nil)
		require.NoError(t, err)
		defer func() { _ = client.CloseNow() }()
		for i, frame := range frames {
			require.NoError(t, client.Write(ctx, coderws.MessageText, []byte(frame)))
			if i == 0 && session.firstOutputItem != "" {
				_, done, readErr := client.Read(ctx)
				require.NoError(t, readErr)
				require.Equal(t, "response.output_item.done", gjson.GetBytes(done, "type").String())
				require.JSONEq(t, session.firstOutputItem, gjson.GetBytes(done, "item").Raw)
			}
			if _, _, readErr := client.Read(ctx); readErr != nil {
				break // The proxy ended the session; its error is returned below.
			}
		}
		_ = client.Close(coderws.StatusNormalClosure, "done")
		select {
		case proxyErr := <-errCh:
			return proxyErr
		case <-ctx.Done():
			t.Fatal("timed out waiting for websocket proxy to finish")
		}
		return nil
	}
	// Production store=false continuations require a live preferred socket.
	// Seed it via a completed turn and let the real ingress bind the response.
	if session.seedParentID != "" {
		require.NoError(t, play([]string{orphanTestFrame("w1", orphanTestUser)}))
		bound, ok := svc.getOpenAIWSStateStore().GetResponseConn(session.seedParentID)
		require.True(t, ok)
		require.NotEmpty(t, bound)
		require.Len(t, conn.writes, 1)
	}
	start := len(conn.writes)
	proxyErr := play(frames)
	if session.seedParentID != "" {
		require.Equal(t, 1, dialer.DialCount(), "the reconnect must reuse the bound upstream socket")
	}

	var bodies []string
	if bridge {
		for _, body := range upstream.bodies {
			bodies = append(bodies, string(body))
		}
	} else {
		for _, write := range conn.writes[start:] {
			bodies = append(bodies, requestToJSONString(write))
		}
	}
	return bodies, proxyErr
}

func TestOpenAIGatewayService_ProxyResponsesWebSocketFromClient_OAuthToolOutputArrayBackfillsPreviousResponseID(t *testing.T) {
	bodies := runOAuthOrphanToolOutputSession(t, false,
		orphanTestMediaFrame("w1", orphanTestUser), orphanTestMediaFrame("w1", orphanTestOutput))
	require.Equal(t, "resp_1", gjson.Get(bodies[1], "previous_response_id").String())
	require.Len(t, gjson.Get(bodies[1], "input").Array(), 1)
	require.Equal(t, orphanTestImage, gjson.Get(bodies[1], "input.0.output.1.image_url").String())
	require.Equal(t, orphanTestAudio, gjson.Get(bodies[1], "input.0.output.2.audio_url").String())
}

func TestOpenAIWSOAuthToolOutputChainSwitchKeepsExplicitParentWithoutToolOutput(t *testing.T) {
	first := orphanTestFrame("w1", strings.Replace(orphanTestUser, "next", "branch A", 1))
	second := orphanTestFrame("w1", strings.Replace(orphanTestUser, "next", "branch B", 1))
	second = strings.Replace(second, `"store":false`, `"store":false,"previous_response_id":"resp_other"`, 1)
	bodies, err := toolOutputSession{frames: []string{first, second}}.run(t)
	require.NoError(t, err)
	require.Len(t, bodies, 2)
	require.Equal(t, "branch A", gjson.Get(bodies[0], "input.0.content.0.text").String())
	require.NotContains(t, bodies[1], "branch A")
	require.Equal(t, "resp_other", gjson.Get(bodies[1], "previous_response_id").String())
	require.JSONEq(t, gjson.Get(second, "input").Raw, gjson.Get(bodies[1], "input").Raw)
}

// A response item ID identifies an item, not necessarily its call. In particular,
// the bridge cannot reconstruct a call from an output carrying only the item ID.
func TestOpenAIWSOAuthToolOutputItemIDIsNotAReplayCallID(t *testing.T) {
	const output = `{"type":"function_call_output","call_id":"fc_a","output":"sunny"}`
	for _, tc := range []struct {
		name   string
		item   string
		paired bool
	}{
		{"item ID alone", `{"type":"function_call","id":"fc_a","name":"weather","arguments":"{}"}`, false},
		{"different call ID", `{"type":"function_call","id":"fc_a","call_id":"call_other","name":"weather","arguments":"{}"}`, false},
		{"explicit call ID", `{"type":"function_call","id":"fc_a","call_id":"fc_a","name":"weather","arguments":"{}"}`, true},
	} {
		for name, bridge := range map[string]bool{"native": false, "bridge": true} {
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				bodies, err := toolOutputSession{
					bridge: bridge, firstOutputItem: tc.item,
					frames: []string{orphanTestFrame("w1", orphanTestUser), orphanTestFrame("w1", output)},
				}.run(t)
				if !tc.paired {
					require.Len(t, bodies, 1, "never send a tool output without its call or verified parent: %v", bodies)
					requireTryAgainLater(t, err)
					return
				}
				require.NoError(t, err)
				require.Len(t, bodies, 2)
				if bridge {
					require.Equal(t, `["message","function_call","function_call_output"]`, gjson.Get(bodies[1], "input.#.type").Raw)
					require.Equal(t, "fc_a", gjson.Get(bodies[1], "input.1.call_id").String())
					require.JSONEq(t, output, gjson.Get(bodies[1], "input.2").Raw)
				} else {
					require.Equal(t, "resp_1", gjson.Get(bodies[1], "previous_response_id").String())
					require.JSONEq(t, output, gjson.Get(bodies[1], "input.0").Raw)
				}
			})
		}
	}
}

func TestOpenAIWSHTTPBridgeOAuthToolOutputArrayReplaysMatchingCall(t *testing.T) {
	bodies := runOAuthOrphanToolOutputSession(t, true,
		orphanTestMediaFrame("w1", orphanTestUser), orphanTestMediaFrame("w1", orphanTestOutput))
	require.Equal(t, `["message","custom_tool_call","custom_tool_call_output"]`, gjson.Get(bodies[1], "input.#.type").Raw)
	require.Equal(t, "call_1", gjson.Get(bodies[1], "input.1.call_id").String())
	require.Equal(t, orphanTestImage, gjson.Get(bodies[1], "input.2.output.1.image_url").String())
	require.Equal(t, orphanTestAudio, gjson.Get(bodies[1], "input.2.output.2.audio_url").String())
}

// A new Codex context window discards the previous response and replay chain,
// so a tool output without its call has nothing left to anchor to.
func TestOpenAIGatewayService_ProxyResponsesWebSocketFromClient_OAuthDropsUnanchoredToolOutput(t *testing.T) {
	for name, bridge := range map[string]bool{"native": false, "http_bridge": true} {
		t.Run(name, func(t *testing.T) {
			bodies := runOAuthOrphanToolOutputSession(t, bridge,
				orphanTestMediaFrame("w1", orphanTestUser), orphanTestMediaFrame("w2", orphanTestOutput, orphanTestUser))
			require.False(t, gjson.Get(bodies[1], "previous_response_id").Exists())
			require.Equal(t, `["message"]`, gjson.Get(bodies[1], "input.#.type").Raw)
		})
	}
}

func TestOpenAIWSHTTPBridgeOAuthDropsToolOutputMissingFromReplayHistory(t *testing.T) {
	bodies := runOAuthOrphanToolOutputSession(t, true,
		orphanTestMediaFrame("w1", orphanTestUser),
		orphanTestMediaFrame("w1", orphanTestStray, orphanTestOutput))
	for _, body := range bodies[1:] {
		require.NotContains(t, body, "call_unknown")
		require.Contains(t, body, orphanTestImage)
		require.Equal(t, orphanTestAudio, gjson.Get(body, "input.2.output.2.audio_url").String())
	}
}

const (
	parallelTestCalls = `[{"type":"custom_tool_call","id":"ctc_1","call_id":"call_1","name":"exec","input":"a"},{"type":"custom_tool_call","id":"ctc_2","call_id":"call_2","name":"exec","input":"b"}]`
	parallelTestOut1  = `{"type":"custom_tool_call_output","call_id":"call_1","output":"one"}`
	parallelTestOut2  = `{"type":"custom_tool_call_output","call_id":"call_2","output":"two"}`
	parallelTestCall1 = `{"type":"custom_tool_call","id":"ctc_1","call_id":"call_1","name":"exec","input":"a"}`
	parallelTestCall3 = `{"type":"custom_tool_call","id":"ctc_3","call_id":"call_3","name":"exec","input":"c"}`
	parallelTestOut3  = `{"type":"custom_tool_call_output","call_id":"call_3","output":"three"}`
	noCallIDOutput    = `{"type":"function_call_output","output":"no id"}`
	prevNotFoundEvent = `{"type":"error","error":{"type":"invalid_request_error","code":"previous_response_not_found","message":"Previous response not found"}}`
)

// upstreamInput renders one upstream body as "previous_response_id|type:call_id ...".
func upstreamInput(body string) string {
	var items []string
	for _, item := range gjson.Get(body, "input").Array() {
		name := map[string]string{"custom_tool_call": "call", "custom_tool_call_output": "out"}[item.Get("type").String()]
		if name == "" {
			name = item.Get("type").String()
		}
		if callID := item.Get("call_id").String(); callID != "" {
			name += ":" + strings.TrimPrefix(callID, "call_")
		}
		items = append(items, name)
	}
	return gjson.Get(body, "previous_response_id").String() + "|" + strings.Join(items, " ")
}

func requireTryAgainLater(t *testing.T, err error) {
	t.Helper()
	var closeErr *OpenAIWSClientCloseError
	require.ErrorAs(t, err, &closeErr)
	require.Equal(t, coderws.StatusTryAgainLater, closeErr.StatusCode())
}

func TestOpenAIWSNativeOAuthToolOutputsAreAnchoredOrRefused(t *testing.T) {
	frame := func(items ...string) string { return orphanTestFrame("w1", items...) }
	first := frame(orphanTestUser)
	withSearch := strings.Replace(first, `"store":false`, `"store":false,"tools":[{"type":"web_search"}]`, 1)
	reasoning := `[{"type":"reasoning","id":"rs_1","summary":[]},` + strings.TrimPrefix(parallelTestCalls, "[")
	for name, tc := range map[string]struct {
		outputs []string
		frames  []string
		want    []string // expected upstream input after the first turn
		refused bool
	}{
		"resend after lost anchor replays the call": {
			outputs: []string{orphanTestCall, prevNotFoundEvent},
			frames:  []string{first, frame(parallelTestOut1), frame(parallelTestOut1)},
			want:    []string{"resp_1|out:1", "|message call:1 out:1"},
		},
		"resend after lost anchor replays reasoning and leaves out the unanswered call": {
			outputs: []string{reasoning, prevNotFoundEvent},
			frames:  []string{first, frame(parallelTestOut1, parallelTestOut2), frame(parallelTestOut1, orphanTestUser)},
			want:    []string{"resp_1|out:1 out:2", "|message reasoning call:1 out:1 message"},
		},
		// With web search declared, native turns remember tool calls only.
		"resend after lost anchor with incomplete history": {
			outputs: []string{reasoning, prevNotFoundEvent},
			frames:  []string{withSearch, frame(parallelTestOut1, parallelTestOut2), frame(parallelTestOut1, orphanTestUser)},
			want:    []string{"resp_1|out:1 out:2"},
			refused: true,
		},
		"full resend after lost anchor drops a stray": {
			outputs: []string{orphanTestCall, prevNotFoundEvent},
			frames:  []string{first, frame(parallelTestOut1), frame(orphanTestUser, parallelTestCall1, parallelTestOut1, orphanTestStray)},
			want:    []string{"resp_1|out:1", "|message call:1 out:1"},
		},
		"output without call_id": {
			outputs: []string{orphanTestCall},
			frames:  []string{first, frame(parallelTestOut1, noCallIDOutput)},
			want:    []string{"resp_1|out:1"},
		},
		"client pair next to pending outputs": {
			outputs: []string{parallelTestCalls},
			frames:  []string{first, frame(parallelTestCall3, parallelTestOut3, parallelTestOut1, parallelTestOut2)},
			want:    []string{"resp_1|call:3 out:3 out:1 out:2"},
		},
		"self-contained input with a stray": {
			outputs: []string{orphanTestCall},
			frames:  []string{first, frame(orphanTestUser, parallelTestCall1, parallelTestOut1, orphanTestStray)},
			want:    []string{"|message call:1 out:1"},
		},
		"nothing but an output without call_id": {
			outputs: []string{orphanTestCall},
			frames:  []string{first, frame(noCallIDOutput)},
			refused: true,
		},
		"new window with nothing but an old output": {
			outputs: []string{orphanTestCall},
			frames:  []string{first, orphanTestFrame("w2", parallelTestOut1)},
			refused: true,
		},
		"new window carrying the old anchor": {
			outputs: []string{orphanTestCall},
			frames: []string{first, strings.Replace(orphanTestFrame("w2", parallelTestOut1),
				`"store":false`, `"store":false,"previous_response_id":"resp_1"`, 1)},
			refused: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			bodies, err := toolOutputSession{outputs: tc.outputs, frames: tc.frames}.run(t)
			var got []string
			for _, body := range bodies[1:] {
				got = append(got, upstreamInput(body))
			}
			require.Equal(t, tc.want, got)
			if tc.refused {
				requireTryAgainLater(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestOpenAIWSToolCallChainWithUnseenParent(t *testing.T) {
	oauth := &Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	frame := func(prev string, items ...string) []byte {
		return []byte(`{"previous_response_id":"` + prev + `","input":[` + strings.Join(items, ",") + `]}`)
	}
	chain := &openAIWSToolCallChain{}
	chain.startTurn(frame("resp_elsewhere", parallelTestOut2), true)
	chain.finishTurn("response.failed", "resp_1")
	resolution, err := chain.resolveToolOutputs(oauth, frame("", parallelTestOut1, orphanTestUser), nil)
	requireTryAgainLater(t, err)
	require.False(t, resolution.needsAnchor, "never infer an unknown call on an unseen parent")

	chain.startTurn(frame("resp_elsewhere", parallelTestOut2), true)
	chain.finishTurn("response.completed", "resp_2")
	resolution, err = chain.resolveToolOutputs(oauth, frame("", parallelTestOut2, orphanTestUser), nil)
	require.NoError(t, err)
	require.False(t, resolution.needsAnchor, "already answered")
	require.Equal(t, 1, resolution.dropped)

	chain.startTurn(frame("", orphanTestUser), false)
	chain.finishTurn("response.completed", "resp_3")
	resolution, err = chain.resolveToolOutputs(oauth, frame("", parallelTestOut1, orphanTestUser), nil)
	require.NoError(t, err)
	require.False(t, resolution.needsAnchor)
	require.Equal(t, 1, resolution.dropped)
}

const (
	failedEvent    = `{"type":"response.failed","response":{"id":"resp_failed","model":"gpt-5.1","error":{"code":"server_error","message":"boom"}}}`
	cancelledEvent = `{"type":"response.cancelled","response":{"id":"resp_failed","model":"gpt-5.1"}}`
	assistantReply = `{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}`
)

// Each case lists what upstream receives after the first turn, per transport.
// A trailing "refused" means the session ended with 1013.
func TestOpenAIWSOAuthToolOutputsFollowTheCurrentChain(t *testing.T) {
	frame := func(items ...string) string { return orphanTestFrame("w1", items...) }
	withPrev := func(id, frame string) string {
		return strings.Replace(frame, `"store":false`, `"store":false,"previous_response_id":"`+id+`"`, 1)
	}
	user, out1, out2, call1 := orphanTestUser, parallelTestOut1, parallelTestOut2, parallelTestCall1
	call2 := `{"type":"custom_tool_call","id":"ctc_2","call_id":"call_2","name":"exec","input":"b"}`
	reference := `{"type":"item_reference","id":"call_1"}`
	question := `{"type":"message","role":"user","content":[{"type":"input_text","text":"first question"}]}`
	first := frame(question)
	for name, tc := range map[string]struct {
		outputs              []string
		frames               []string
		native, bridge, pass []string
	}{
		"a different parent cannot inherit our pending calls": {
			outputs: []string{orphanTestCall, "[]"},
			frames:  []string{withPrev("resp_elsewhere", frame(out2)), frame(out1, user)},
			native:  []string{"resp_elsewhere|out:2", "refused"},
			pass:    []string{"resp_elsewhere|out:2", "refused"},
		},
		"a different parent can issue new calls": {
			outputs: []string{"[]", orphanTestCall},
			frames:  []string{withPrev("resp_elsewhere", frame(out2)), frame(out1)},
			native:  []string{"resp_elsewhere|out:2", "resp_2|out:1"},
			pass:    []string{"resp_elsewhere|out:2", "resp_2|out:1"},
		},
		"object output of an unissued call": {
			outputs: []string{orphanTestCall},
			frames:  []string{strings.Replace(frame(out2), "["+out2+"]", out2, 1)},
			native:  []string{"refused"}, bridge: []string{"refused"}, pass: []string{"refused"},
		},
		"failed turns never become the anchor": {
			outputs: []string{orphanTestCall, failedEvent, failedEvent},
			frames:  []string{frame(out1, user), frame(out1, user), frame(out1, user)},
			native:  []string{"resp_1|out:1 message", "|message call:1 out:1 message", "|message call:1 out:1 message"},
			bridge:  []string{"|message call:1 out:1 message", "|message call:1 out:1 message", "|message call:1 out:1 message"},
			pass:    []string{"resp_1|out:1 message", "refused"},
		},
		"cancelled turn": {
			outputs: []string{parallelTestCalls, cancelledEvent},
			frames:  []string{frame(out1), frame(out1, out2)},
			native:  []string{"resp_1|out:1", "|message call:1 call:2 out:1 out:2"},
			bridge:  []string{"|message call:1 out:1", "|message call:1 call:2 out:1 out:2"},
			pass:    []string{"resp_1|out:1", "refused"},
		},
		"client anchor is kept after a failure": {
			outputs: []string{"[]", failedEvent},
			frames:  []string{withPrev("resp_1", frame(user)), withPrev("resp_1", frame(user))},
			native:  []string{"resp_1|message", "resp_1|message"},
			pass:    []string{"resp_1|message", "resp_1|message"},
		},
		"new chain abandons the call": {
			outputs: []string{orphanTestCall},
			frames:  []string{frame(user), frame(out1, user), frame(out1)},
			native:  []string{"|message", "|message", "refused"},
			bridge:  []string{"|message", "|message", "refused"},
			pass:    []string{"|message", "|message", "refused"},
		},
		"failed new chain keeps the old one": {
			outputs: []string{orphanTestCall, failedEvent},
			frames:  []string{frame(user), frame(out1, user)},
			native:  []string{"|message", "|message call:1 out:1 message"},
			bridge:  []string{"|message", "refused"},
			pass:    []string{"|message", "refused"},
		},
		"trimmed full history": {
			outputs: []string{orphanTestCall},
			frames:  []string{frame(question, call1, out1), frame(out1, assistantReply, user)},
			native:  []string{"|message call:1 out:1", "|message message"},
			bridge:  []string{"|message call:1 out:1", "|message message"},
			pass:    []string{"|message call:1 out:1", "|message message"},
		},
		"trimmed full history after an anchored answer": {
			outputs: []string{orphanTestCall},
			frames:  []string{frame(out1), frame(out1, assistantReply, user)},
			native:  []string{"resp_1|out:1", "|message message"},
			bridge:  []string{"|message call:1 out:1", "|message message"},
			pass:    []string{"resp_1|out:1", "|message message"},
		},
		"full history without a pending call": {
			outputs: []string{parallelTestCalls},
			frames:  []string{frame(question, call1, out1, out2)},
			native:  []string{"refused"}, bridge: []string{"refused"}, pass: []string{"refused"},
		},
		"client repeats one pending call": {
			outputs: []string{parallelTestCalls},
			frames:  []string{frame(call1, out1, out2)},
			native:  []string{"resp_1|out:1 out:2"},
			bridge:  []string{"|message call:1 call:2 out:1 out:2"},
			pass:    []string{"resp_1|out:1 out:2"},
		},
		"client repeats the retained call": {
			outputs: []string{parallelTestCalls},
			frames:  []string{withPrev("resp_1", frame(out1)), withPrev("resp_2", frame(call2, out2))},
			native:  []string{"resp_1|out:1", "resp_2|call:2 out:2"},
			bridge:  []string{"|message call:1 out:1", "|message call:1 out:1 call:2 out:2"},
			pass:    []string{"resp_1|out:1", "resp_2|call:2 out:2"},
		},
		"full history with anchor": {
			outputs: []string{parallelTestCalls},
			frames:  []string{withPrev("resp_1", frame(out1)), withPrev("resp_2", frame(question, call1, call2, out1, out2))},
			bridge:  []string{"|message call:1 out:1", "|message call:1 call:2 out:1 out:2"},
		},
		"item reference still needs the anchor": {
			outputs: []string{orphanTestCall},
			frames:  []string{frame(reference, out1)},
			native:  []string{"resp_1|item_reference out:1"},
			pass:    []string{"resp_1|item_reference out:1"},
		},
		"client anchor after a failed tool turn": {
			outputs: []string{orphanTestCall, failedEvent},
			frames:  []string{withPrev("resp_1", frame(out1)), withPrev("resp_1", frame(out1))},
			native:  []string{"resp_1|out:1", "resp_1|out:1"},
			bridge:  []string{"|message call:1 out:1", "|message call:1 out:1"},
			pass:    []string{"resp_1|out:1", "resp_1|out:1"},
		},
		"client repeats the retained call before answering it": {
			outputs: []string{parallelTestCalls},
			frames:  []string{withPrev("resp_1", frame(out1)), withPrev("resp_2", frame(call2)), withPrev("resp_3", frame(out2))},
			bridge:  []string{"|message call:1 out:1", "|message call:1 out:1 call:2", "|message call:1 out:1 call:2 out:2"},
		},
		"output of a call that the replay left out": {
			outputs: []string{parallelTestCalls, failedEvent},
			frames:  []string{frame(out1), frame(out1), frame(out2)},
			native:  []string{"resp_1|out:1", "|message call:1 out:1", "refused"},
			bridge:  []string{"|message call:1 out:1", "|message call:1 out:1", "|message call:1 call:2 out:1 out:2"},
			pass:    []string{"resp_1|out:1", "refused"},
		},
		"call ID issued again": {
			outputs: []string{orphanTestCall, orphanTestCall},
			frames:  []string{frame(out1), frame(out1)},
			native:  []string{"resp_1|out:1", "resp_2|out:1"},
			pass:    []string{"resp_1|out:1", "resp_2|out:1"},
		},
		"rest of parallel calls after a user turn": {
			outputs: []string{parallelTestCalls},
			frames:  []string{withPrev("resp_1", frame(out1)), withPrev("resp_2", frame(user)), frame(out2)},
			native:  []string{"resp_1|out:1", "resp_2|message", "resp_3|out:2"},
			bridge:  []string{"|message call:1 out:1", "|message call:1 out:1 message", "|message call:1 call:2 out:1 message out:2"},
			pass:    []string{"resp_1|out:1", "resp_2|message", "resp_3|out:2"},
		},
	} {
		frames := append([]string{first}, tc.frames...)
		for transport, want := range map[string][]string{"native": tc.native, "bridge": tc.bridge} {
			if want == nil {
				continue
			}
			t.Run(name+"/"+transport, func(t *testing.T) {
				bodies, err := toolOutputSession{bridge: transport == "bridge", outputs: tc.outputs, frames: frames}.run(t)
				var got []string
				for _, body := range bodies[1:] {
					got = append(got, upstreamInput(body))
				}
				if err != nil {
					requireTryAgainLater(t, err)
					got = append(got, "refused")
				}
				require.Equal(t, want, got)
			})
		}
		if tc.pass != nil {
			t.Run(name+"/passthrough", func(t *testing.T) {
				require.Equal(t, tc.pass, playPassthroughToolOutputs(t, false, tc.outputs, frames)[1:])
			})
		}
	}
}

func TestOpenAIWSHTTPBridgeToolOutputsAnsweredOverTwoTurns(t *testing.T) {
	frames := []string{
		orphanTestFrame("w1", orphanTestUser),
		orphanTestFrame("w1", parallelTestOut1),
		orphanTestFrame("w1", parallelTestOut2),
	}
	bodies, err := toolOutputSession{bridge: true, outputs: []string{parallelTestCalls}, frames: frames}.run(t)
	require.NoError(t, err)
	require.Len(t, bodies, 3)
	require.Equal(t, "|message call:1 out:1", upstreamInput(bodies[1]), "an unanswered call must not reach upstream")
	require.Equal(t, "|message call:1 call:2 out:1 out:2", upstreamInput(bodies[2]))

	bodies, err = toolOutputSession{bridge: true, apiKey: true, outputs: []string{parallelTestCalls}, frames: frames}.run(t)
	require.NoError(t, err)
	require.Len(t, bodies, 3)
	require.Equal(t, "|message call:1 out:1 out:2", upstreamInput(bodies[2]), "API-key accounts keep the existing behavior")
}

func TestOpenAIWSHTTPBridgeLostHistory(t *testing.T) {
	for name, tc := range map[string]struct {
		items []string
		want  string
	}{
		"self-contained input drops a stray": {
			items: []string{orphanTestUser, parallelTestCall1, parallelTestOut1, orphanTestStray, orphanTestUser},
			want:  "|message call:1 out:1 message",
		},
		"incremental output":                {items: []string{parallelTestOut1}},
		"incremental output with a message": {items: []string{parallelTestOut1, orphanTestUser}},
		"incremental output next to a pair": {items: []string{parallelTestCall3, parallelTestOut3, parallelTestOut1}},
		"nothing but a stray":               {items: []string{orphanTestStray}},
	} {
		t.Run(name, func(t *testing.T) {
			history := &ResponsesWSBridgeHistory{}
			require.True(t, history.TryReserve(ResponsesWSBridgeHistoryLimit-100))
			defer history.Release(ResponsesWSBridgeHistoryLimit - 100)
			bodies, err := toolOutputSession{
				bridge: true, hooks: &OpenAIWSIngressHooks{BridgeHistory: history}, outputs: []string{orphanTestCall},
				frames: []string{orphanTestFrame("w1", orphanTestUser), orphanTestFrame("w1", tc.items...)},
			}.run(t)
			if tc.want == "" {
				require.Len(t, bodies, 1)
				requireTryAgainLater(t, err)
				return
			}
			require.NoError(t, err)
			require.Len(t, bodies, 2)
			require.Equal(t, tc.want, upstreamInput(bodies[1]))
		})
	}
}

func TestResolveOpenAIWSToolOutputsMatchesOrphanSanitizer(t *testing.T) {
	oauth := &Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	for name, items := range map[string]string{
		"orphan":            orphanTestStray + "," + orphanTestUser,
		"paired":            `{"type":"custom_tool_call","call_id":"call_1","name":"exec","input":"x"},` + orphanTestOutput,
		"call id from item": `{"type":"custom_tool_call","id":"call_1","name":"exec","input":"x"},` + orphanTestOutput,
		"item reference":    `{"type":"item_reference","id":"call_1"},` + orphanTestOutput,
		"missing call id":   `{"type":"function_call_output","output":"x"},` + orphanTestUser,
		"standalone named":  `{"type":"function_call_output","name":"create_thread","output":"x"}`,
	} {
		t.Run(name, func(t *testing.T) {
			payload := []byte(`{"model":"gpt-5.1","input":[` + items + `]}`)
			var want map[string]any
			require.NoError(t, json.Unmarshal(payload, &want))
			sanitizeOpenAIResponsesOrphanToolOutputs(want, want["input"].([]any), false)
			wantJSON, err := json.Marshal(want)
			require.NoError(t, err)

			got, err := (&openAIWSToolCallChain{}).resolveToolOutputs(oauth, payload, nil)
			require.NoError(t, err)
			require.JSONEq(t, string(wantJSON), string(got.payload))
		})
	}

	payload := []byte(`{"input":[` + orphanTestStray + `]}`)
	_, err := (&openAIWSToolCallChain{}).resolveToolOutputs(oauth, payload, nil)
	requireTryAgainLater(t, err)
	got, err := (&openAIWSToolCallChain{}).resolveToolOutputs(&Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey}, payload, nil)
	require.NoError(t, err)
	require.Zero(t, got.dropped, "API-key accounts keep the existing behavior")
	require.Equal(t, payload, got.payload)
}
