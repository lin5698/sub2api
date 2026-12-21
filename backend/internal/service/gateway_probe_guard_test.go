package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestGatewayProbeGuardTemplates(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.ProbeGuard = config.DefaultProbeGuardConfig()
	const chat = ContentModerationProtocolOpenAIChat
	const responses = ContentModerationProtocolOpenAIResponses
	for _, tc := range []struct {
		name, proto, body string
		match             bool
	}{
		{"new api", chat, `{"stream":false,"messages":[{"role":"user","content":"hi"}],"max_tokens":16}`, true},
		{"one api", chat, `{"messages":[{"role":"user","content":"Hi"}],"max_tokens":2}`, true},
		{"one api preview", chat, `{"messages":[{"role":"user","content":"Output only your specific model name with no additional text."}]}`, true},
		{"one hub", responses, `{"input":"You just need to output 'hi' next."}`, true},
		{"one hub chat", chat, `{"messages":[{"role":"user","content":"You just need to output 'hi' next."}]}`, true},
		{"new api responses", responses, `{"input":[{"role":"user","content":"hi"}]}`, true},
		{"text array", responses, `{"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"  HI! "}]}],"stream":true}`, true},
		{"greeting", responses, `{"input":"你好。"}`, true},
		{"longer", responses, `{"input":"hi, how do I configure a gateway?"}`, false},
		{"substring", responses, `{"input":"shipping"}`, false},
		{"system", ContentModerationProtocolAnthropicMessages, `{"system":"classify this","messages":[{"role":"user","content":"hi"}]}`, false},
		{"tools", chat, `{"tools":[{"type":"function"}],"messages":[{"role":"user","content":"hi"}]}`, false},
		{"image", chat, `{"messages":[{"role":"user","content":[{"type":"text","text":"hi"},{"type":"image_url"}]}]}`, false},
		{"assistant", chat, `{"messages":[{"role":"assistant","content":"hi"}]}`, false},
		{"context", responses, `{"input":"hi","previous_response_id":"resp_previous"}`, false},
		{"prompt", responses, `{"input":"hi","prompt":{"id":"saved"}}`, false},
		{"conversation", responses, `{"input":"hi","conversation":{"id":"session"}}`, false},
		{"tool result", responses, `{"input":[{"type":"function_call_output","role":"user","content":"hi"}]}`, false},
		{"multimodal", ContentModerationProtocolGemini, `{"contents":[{"parts":[{"text":"hi"},{"inlineData":{}}]}]}`, false},
		{"gemini single", ContentModerationProtocolGemini, `{"contents":[{"parts":[{"text":"ping"}]}]}`, true},
		{"invalid", responses, `{"input":"hi"`, false},
		{"arithmetic", chat, `{"messages":[{"role":"user","content":"3 + 5 = ?"}],"max_tokens":50}`, false},
		{"image endpoint", ContentModerationProtocolOpenAIImages, `{"prompt":"hi"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.match, ClassifyGatewayProbe(cfg, tc.proto, []byte(tc.body)) != "")
		})
	}
	cfg.Gateway.ProbeGuard.Keywords = []string{"ready"}
	require.NotEmpty(t, ClassifyGatewayProbe(cfg, responses, []byte(`{"input":"READY"}`)))
	require.Empty(t, ClassifyGatewayProbe(cfg, responses, []byte(`{"input":"hi"}`)))
}

func TestGatewayProbeGuardOutputFormats(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.ProbeGuard = config.DefaultProbeGuardConfig()
	for _, tc := range []struct {
		name, options string
		probe         bool
	}{
		{"image", `"generationConfig":{"responseModalities":["IMAGE"]}`, false},
		{"duplicate image config", `"generationConfig":{},"generationConfig":{"responseModalities":["IMAGE"]}`, false},
		{"duplicate image modalities", `"generationConfig":{"responseModalities":[],"responseModalities":["IMAGE"]}`, false},
		{"snake image", `"generation_config":{"response_modalities":["IMAGE"]}`, false},
		{"mixed image enum", `"generationConfig":{"response_modalities":[2]}`, false},
		{"json schema", `"generationConfig":{"responseJsonSchema":{"type":"object"}}`, false},
		{"snake json schema", `"generation_config":{"response_json_schema":{"type":"object"}}`, false},
		{"mixed schema", `"generation_config":{"responseSchema":{"type":"object"}}`, false},
		{"snake schema", `"generationConfig":{"response_schema":{"type":"object"}}`, false},
		{"json MIME", `"generation_config":{"response_mime_type":"application/json"}`, false},
		{"enum MIME", `"generationConfig":{"responseMimeType":"text/x.enum"}`, false},
		{"empty options", `"generationConfig":{"responseSchema":null,"responseModalities":[]}`, true},
		{"plain text", `"generation_config":{"response_mime_type":"text/plain"}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"contents":[{"parts":[{"text":"hi"}]}],` + tc.options + `}`
			require.True(t, json.Valid([]byte(body)))
			require.Equal(t, tc.probe, ClassifyGatewayProbe(cfg, ContentModerationProtocolGemini, []byte(body)) != "")
		})
	}
	for _, format := range []string{`"output_config":{"format":{"type":"json_schema","schema":{"type":"object"}}}`, `"output_format":{"type":"json_schema"}`} {
		body := `{"messages":[{"role":"user","content":"hi"}],` + format + `}`
		require.True(t, json.Valid([]byte(body)))
		require.Empty(t, ClassifyGatewayProbe(cfg, ContentModerationProtocolAnthropicMessages, []byte(body)))
	}
}

func TestGatewayProbeGuardGeneratedChecks(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.ProbeGuard = config.DefaultProbeGuardConfig()
	anthropic, err := createTestPayload("test-model")
	require.NoError(t, err)
	for _, tc := range []struct {
		protocol string
		data     map[string]any
	}{
		{ContentModerationProtocolAnthropicMessages, anthropic},
		{ContentModerationProtocolOpenAIResponses, createOpenAITestPayload("test-model", true)},
		{ContentModerationProtocolOpenAIChat, createOpenAIChatCompletionsTestPayload("test-model", "")},
	} {
		t.Run(tc.protocol, func(t *testing.T) {
			b, err := json.Marshal(tc.data)
			require.NoError(t, err)
			require.NotEmpty(t, ClassifyGatewayProbe(cfg, tc.protocol, b))
		})
	}
	for _, tc := range []struct {
		protocol string
		adapter  providerAdapter
	}{
		{ContentModerationProtocolOpenAIChat, providerOpenAIChatAdapter},
		{ContentModerationProtocolOpenAIResponses, providerOpenAIResponsesAdapter},
		{ContentModerationProtocolAnthropicMessages, providerAdapters[MonitorProviderAnthropic]},
		{ContentModerationProtocolGemini, providerAdapters[MonitorProviderGemini]},
	} {
		t.Run("monitor/"+tc.protocol, func(t *testing.T) {
			challenge := generateChallenge()
			body, err := tc.adapter.buildBody("test-model", challenge.Prompt)
			require.NoError(t, err)
			require.Equal(t, "channel_challenge", ClassifyGatewayProbe(cfg, tc.protocol, body))
			other, err := tc.adapter.buildBody("test-model", challenge.Prompt+" Explain your reasoning.")
			require.NoError(t, err)
			require.Empty(t, ClassifyGatewayProbe(cfg, tc.protocol, other))
			disabled := *cfg
			disabled.Gateway.ProbeGuard.ChannelChallenge = false
			require.Equal(t, "channel_challenge", ClassifyGatewayProbe(&disabled, tc.protocol, body))
		})
	}
}

func TestGatewayProbeGuardExactHealthPhrases(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.ProbeGuard = config.DefaultProbeGuardConfig()
	cfg.Gateway.ProbeGuard.Enabled = false
	const responses = ContentModerationProtocolOpenAIResponses
	for _, tc := range []struct {
		phrase, rule string
	}{
		{"health check", "health_check_new"}, {"HEALTH CHECK!", "health_check_new"},
		{"只回复 OK", "reply_ok"}, {"只回复OK。", "reply_ok"},
		{"health check results", ""}, {"只回复 OK 或 NO", ""}, {"Respond with OK.", ""},
	} {
		body := []byte(`{"input":"` + tc.phrase + `","stream":false}`)
		rule := ClassifyGatewayProbe(cfg, responses, body)
		require.Equal(t, tc.rule, rule, tc.phrase)
		require.False(t, IsLegacyGlobalProbeRule(rule))
	}
	cfg.Gateway.ProbeGuard.KeywordsExplicit = true
	cfg.Gateway.ProbeGuard.Keywords = []string{"health check", "private phrase"}
	for _, phrase := range []string{"health check", "private phrase"} {
		rule := ClassifyGatewayProbe(cfg, responses, []byte(`{"input":"`+phrase+`"}`))
		require.Equal(t, "keyword", rule)
		require.True(t, IsLegacyGlobalProbeRule(rule))
	}
	require.Empty(t, ClassifyGatewayProbe(cfg, responses, []byte(`{"input":"只回复 OK"}`)))
	cfg.Gateway.ProbeGuard.Keywords = []string{}
	require.Empty(t, ClassifyGatewayProbe(cfg, responses, []byte(`{"input":"hi"}`)))
}

func TestGatewayProbeGuardNewAPI(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.ProbeGuard = config.DefaultProbeGuardConfig()
	cfg.Gateway.ProbeGuard.Enabled = false
	for _, tc := range []struct{ proto, fields string }{
		{ContentModerationProtocolOpenAIChat, `"messages":[{"role":"user","content":"hi"}],"max_tokens":16`},
		{ContentModerationProtocolOpenAIChat, `"messages":[{"role":"user","content":"hi"}],"max_completion_tokens":16`},
		{ContentModerationProtocolAnthropicMessages, `"messages":[{"role":"user","content":[{"type":"text","text":"hi"}]}],"max_tokens":16`},
		{ContentModerationProtocolOpenAIResponses, `"input":[{"role":"user","content":"hi"}],"max_output_tokens":16`},
		{ContentModerationProtocolOpenAIResponses, `"type":"response.create","input":"hi"`},
		{ContentModerationProtocolGemini, `"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"maxOutputTokens":16}`},
	} {
		for _, stream := range []string{"", `,"stream":false`, `,"stream":true,"stream_options":{"include_usage":true}`} {
			body := []byte(`{"model":"example",` + tc.fields + stream + `}`)
			rule := ClassifyGatewayProbe(cfg, tc.proto, body)
			require.Equal(t, "keyword", rule, string(body))
			require.True(t, IsLegacyGlobalProbeRule(rule))
		}
	}
}

func TestGatewayProbeGuardContextBoundaries(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.ProbeGuard = config.DefaultProbeGuardConfig()
	require.Empty(t, ClassifyGatewayProbe(cfg, ContentModerationProtocolOpenAIResponses, []byte(`{"input":"hi"}`+strings.Repeat(" ", 32<<10))))
	for _, fields := range []string{
		`"context":"translate"`, `"conversation_id":"conv_123"`, `"messages":[{"role":"user","content":"real question"}]`,
		`"modalities":["audio"]`, `"audio":{"voice":"alloy"}`, `"tool_config":{"function_calling_config":{}}`,
	} {
		require.Empty(t, ClassifyGatewayProbe(cfg, ContentModerationProtocolOpenAIResponses, []byte(`{"input":"hi",`+fields+`}`)), fields)
	}
}
