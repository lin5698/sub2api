//go:build unit

package service

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const (
	localProbeReasoning = `{"type":"reasoning","id":"rs_local","summary":[],"encrypted_content":"private-reasoning"}`
	localProbeCall      = `{"type":"function_call","id":"fc_local","call_id":"call_local","status":"completed","name":"read_local_frames","arguments":"{\"end_seconds\":1,\"start_seconds\":0.5}"}`
	localProbeRequest   = `{"status":"completed","output":[` + localProbeReasoning + "," + localProbeCall + `]}`
	localProbeAnswer    = `{"status":"completed","output":[{"type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"47,2"}]}]}`
)

func runLocalMediaProbe(t *testing.T, mode string, success bool, replies ...string) []gjson.Result {
	t.Helper()
	a := mediaTestAccount()
	delete(a.Extra, OpenAIMediaCapabilitiesKey)
	a.Credentials["model_mapping"] = map[string]any{"public": AstraMediaModel}
	repo := &snapshotUpdateAccountRepo{stubOpenAIAccountRepo: stubOpenAIAccountRepo{accounts: []Account{*a}}, updateExtraCalls: make(chan map[string]any, 3)}
	up := &httpUpstreamRecorder{resp: mediaTestResponse(500, "private-extra-request")}
	for _, reply := range replies {
		up.responses = append(up.responses, mediaTestResponse(200, reply))
	}
	svc := &AccountTestService{accountRepo: repo, httpUpstream: up, cfg: &config.Config{}, openaiGatewayService: &OpenAIGatewayService{httpUpstream: up, accountRepo: repo}}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/accounts/42/test", nil)
	err := svc.TestAccountConnection(c, a.ID, "public", "private-user-prompt", "media_"+mode)
	require.Len(t, up.requests, len(replies))
	if success {
		require.NoError(t, err)
		require.Contains(t, w.Body.String(), `"type":"test_complete"`)
	} else {
		require.Error(t, err)
		require.NotContains(t, err.Error(), "private-")
		require.Contains(t, w.Body.String(), `"type":"error"`)
		require.NotContains(t, w.Body.String(), `"type":"test_complete"`)
	}
	require.NotContains(t, w.Body.String(), "private-")
	require.NotContains(t, w.Body.String(), "call_local")
	require.Contains(t, w.Body.String(), `"code":"`+mode+`"`)
	require.Len(t, repo.updateExtraCalls, 1)
	updates := <-repo.updateExtraCalls
	require.Len(t, updates, 1)
	record := updates["openai_media_probe_"+mode].(map[string]any)
	require.Len(t, record, 3)
	require.Equal(t, AstraMediaModel, record["model"])
	require.Equal(t, success, record["success"])
	require.NotEmpty(t, record["checked_at"])
	var bodies []gjson.Result
	for i, req := range up.requests {
		require.Equal(t, http.MethodPost, req.Method)
		require.Equal(t, "/v1/responses", req.URL.Path)
		require.Equal(t, "application/json", req.Header.Get("Accept"))
		body := gjson.ParseBytes(up.bodies[i])
		require.Equal(t, AstraMediaModel, body.Get("model").String())
		require.Equal(t, gjson.False, body.Get("stream").Type)
		require.Equal(t, gjson.False, body.Get("store").Type)
		require.False(t, body.Get("previous_response_id").Exists())
		require.NotContains(t, body.Raw, "input_video")
		require.NotContains(t, body.Raw, "video_read")
		require.NotContains(t, body.Raw, "private-user-prompt")
		require.NotContains(t, body.Raw, "private-reasoning")
		bodies = append(bodies, body)
	}
	return bodies
}

func TestOpenAIMediaLocalProbeRequests(t *testing.T) {
	require.Equal(t, []string{"audio", "audio_file", "client_video", "hosted_video", "hosted_stream", "local_av", "local_seek"}, mediaProbeModes)
	for _, mode := range []string{"local_av", "local_seek"} {
		t.Run(mode, func(t *testing.T) {
			replies := []string{localProbeAnswer}
			if mode == "local_seek" {
				replies = []string{localProbeRequest, localProbeAnswer}
			}
			bodies := runLocalMediaProbe(t, mode, true, replies...)
			first := bodies[0]
			require.Len(t, first.Get("input").Array(), 1)
			require.Equal(t, "user", first.Get("input.0.role").String())
			parts := first.Get("input.0.content")
			require.Equal(t, "data:audio/wav;base64,"+base64.StdEncoding.EncodeToString(mediaProbeAudio), parts.Get(`#(type=="input_audio").audio_url`).String())
			prompt := parts.Get(`#(type=="input_text").text`).String()
			require.NotContains(t, prompt, "47")
			require.NotContains(t, prompt, "2")
			require.Contains(t, prompt, "tone")
			if mode == "local_seek" {
				require.False(t, parts.Get(`#(type=="input_image")`).Exists())
				require.Contains(t, prompt, "0.5")
				require.Contains(t, prompt, "1.0")
				require.False(t, first.Get("include").Exists())
				require.Equal(t, "required", first.Get("tool_choice").String())
				require.Equal(t, gjson.False, first.Get("parallel_tool_calls").Type)
				require.Len(t, first.Get("tools").Array(), 1)
				tool := first.Get("tools.0")
				require.Equal(t, "function", tool.Get("type").String())
				require.Equal(t, "read_local_frames", tool.Get("name").String())
				require.Equal(t, gjson.True, tool.Get("strict").Type)
				require.NotEmpty(t, tool.Get("description").String())
				require.Equal(t, "number", tool.Get("parameters.properties.start_seconds.type").String())
				require.Equal(t, "number", tool.Get("parameters.properties.end_seconds.type").String())
				require.JSONEq(t, `["start_seconds","end_seconds"]`, tool.Get("parameters.required").Raw)
				require.Equal(t, gjson.False, tool.Get("parameters.additionalProperties").Type)
				second := bodies[1]
				require.Equal(t, "none", second.Get("tool_choice").String())
				input := second.Get("input")
				require.Len(t, input.Array(), 4)
				require.JSONEq(t, first.Get("tools").Raw, second.Get("tools").Raw)
				require.JSONEq(t, first.Get("input.0").Raw, input.Get("0").Raw)
				require.Len(t, input.Get("1").Map(), 4)
				for _, key := range []string{"type", "call_id", "name", "arguments"} {
					require.Equal(t, gjson.Get(localProbeCall, key).String(), input.Get("1."+key).String())
				}
				require.Equal(t, "function_call_output", input.Get("2.type").String())
				require.Equal(t, "call_local", input.Get("2.call_id").String())
				require.Equal(t, gjson.String, input.Get("2.output").Type)
				require.NotEmpty(t, input.Get("2.output").String())
				require.NotContains(t, input.Get("2.output").String(), "47")
				require.NotContains(t, input.Get("2.output").String(), "2")
				require.Equal(t, "user", input.Get("3.role").String())
				parts = input.Get("3.content")
				label := parts.Get(`#(type=="input_text").text`).String()
				require.Contains(t, label, "0.75")
				require.NotContains(t, label, "47")
				require.NotContains(t, label, "2")
			} else {
				require.False(t, first.Get("tools").Exists())
				require.Contains(t, prompt, "0.75")
			}
			require.Equal(t, "auto", parts.Get(`#(type=="input_image").detail`).String())
			frame, err := os.ReadFile("probes/local-frame.jpg")
			require.NoError(t, err)
			require.Equal(t, "data:image/jpeg;base64,"+base64.StdEncoding.EncodeToString(frame), parts.Get(`#(type=="input_image").image_url`).String())
		})
	}
}

func TestOpenAIMediaLocalProbeNeedsNoReasoningReplay(t *testing.T) {
	first := strings.Replace(localProbeRequest, localProbeReasoning+",", "", 1)
	first = strings.Replace(first, "call_local", "another-call", 1)
	final := strings.Replace(localProbeAnswer, `"output":[`, `"output":[`+localProbeReasoning+",", 1)
	bodies := runLocalMediaProbe(t, "local_seek", true, first, final)
	require.Equal(t, "another-call", bodies[1].Get("input.1.call_id").String())
	require.Equal(t, "another-call", bodies[1].Get("input.2.call_id").String())
}

func TestOpenAIMediaLocalProbeRejectsBadSeekBeforeSendingFrame(t *testing.T) {
	for name, first := range map[string]string{
		"answer instead of call": localProbeAnswer,
		"unexpected function":    strings.Replace(localProbeRequest, "read_local_frames", "private-not-allowed", 1),
		"empty call id":          strings.Replace(localProbeRequest, "call_local", "  ", 1),
		"numeric call id":        strings.Replace(localProbeRequest, `"call_local"`, "123", 1),
		"control in call id":     strings.Replace(localProbeRequest, "call_local", `call_\u0000local`, 1),
		"duplicate call id":      strings.Replace(localProbeRequest, `"call_local"`, `"call_local","call_id":"other"`, 1),
		"response has error":     strings.Replace(localProbeRequest, `"output"`, `"error":{"message":"private-error"},"output"`, 1),
		"reasoning alone":        strings.Replace(localProbeRequest, ","+localProbeCall, "", 1),
		"incomplete response":    strings.Replace(localProbeRequest, "completed", "incomplete", 1),
		"incomplete call":        strings.Replace(localProbeRequest, `"status":"completed","name"`, `"status":"in_progress","name"`, 1),
		"incomplete reasoning":   strings.Replace(localProbeRequest, `"summary":[]`, `"summary":[],"status":"in_progress"`, 1),
		"missing call status":    strings.Replace(localProbeRequest, `"status":"completed","name"`, `"name"`, 1),
		"wrong start":            strings.Replace(localProbeRequest, "0.5", "0.25", 1),
		"wrong end":              strings.Replace(localProbeRequest, `end_seconds\":1`, `end_seconds\":3`, 1),
		"string start":           strings.Replace(localProbeRequest, "0.5", `\"0.5\"`, 1),
		"duplicate time":         strings.Replace(localProbeRequest, "0.5", `0.5,\"start_seconds\":0`, 1),
		"extra argument":         strings.Replace(localProbeRequest, "0.5", `0.5,\"path\":\"private-file\"`, 1),
		"not JSON arguments":     strings.Replace(localProbeRequest, "0.5", "private-invalid", 1),
		"oversized arguments":    strings.Replace(localProbeRequest, "0.5", "0.5"+strings.Repeat(" ", 1024), 1),
		"multiple calls":         strings.Replace(localProbeRequest, localProbeCall, localProbeCall+","+localProbeCall, 1),
		"malformed envelope":     localProbeRequest + "private-trailer",
		"truncated response":     localProbeRequest + strings.Repeat(" ", responsesProbeMaxBodyBytes),
	} {
		t.Run(name, func(t *testing.T) { runLocalMediaProbe(t, "local_seek", false, first) })
	}
}

func TestOpenAIMediaLocalProbeRequiresCorrectFinalAnswer(t *testing.T) {
	for name, final := range map[string]string{
		"wrong card":             strings.Replace(localProbeAnswer, "47,2", "29,2", 1),
		"wrong count":            strings.Replace(localProbeAnswer, "47,2", "47,1", 1),
		"wrong role":             strings.Replace(localProbeAnswer, "assistant", "user", 1),
		"missing message status": strings.Replace(localProbeAnswer, `"status":"completed","content"`, `"content"`, 1),
		"ambiguous response":     strings.Replace(localProbeAnswer, `"output"`, `"status":"incomplete","output"`, 1),
		"provider error":         `{"status":"failed","error":{"message":"private-upstream-error"}}`,
		"unfinished":             strings.Replace(localProbeAnswer, "completed", "incomplete", 1),
		"unfinished message":     strings.Replace(localProbeAnswer, `"status":"completed","content"`, `"status":"incomplete","content"`, 1),
		"another call":           localProbeRequest,
		"call plus answer":       strings.Replace(localProbeAnswer, `"output":[`, `"output":[`+localProbeCall+",", 1),
	} {
		t.Run(name, func(t *testing.T) {
			runLocalMediaProbe(t, "local_av", false, final)
			runLocalMediaProbe(t, "local_seek", false, localProbeRequest, final)
		})
	}
}
