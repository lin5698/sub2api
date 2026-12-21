package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestUsageProbeTemplates(t *testing.T) {
	claude, err := createTestPayload("claude")
	require.NoError(t, err)
	const responses = ContentModerationProtocolOpenAIResponses
	for _, tc := range []struct {
		protocol, rule string
		payload        map[string]any
		legacy         bool
	}{
		{ContentModerationProtocolAnthropicMessages, "health_check", claude, true},
		{responses, "health_check", createOpenAITestPayload("gpt", false), true},
		{responses, "health_check", createOpenAITestPayload("gpt", true), true},
		{responses, "account_compact", createOpenAICompactProbePayload("gpt", true), false},
	} {
		b, err := json.Marshal(tc.payload)
		require.NoError(t, err)
		rule := ClassifyGatewayProbe(nil, tc.protocol, b)
		require.Equal(t, tc.rule, rule)
		require.Equal(t, tc.legacy, IsLegacyGlobalProbeRule(rule))
		if tc.rule == "health_check" {
			for _, words := range [][]string{{}, {"ready"}} {
				cfg := &config.Config{}
				cfg.Gateway.ProbeGuard = config.DefaultProbeGuardConfig()
				cfg.Gateway.ProbeGuard.Keywords = words
				require.NotEmpty(t, ClassifyGatewayProbe(cfg, tc.protocol, b), tc.protocol)
			}
		}
		tc.payload["tools"] = []any{map[string]any{"type": "function"}}
		b, err = json.Marshal(tc.payload)
		require.NoError(t, err)
		require.Empty(t, ClassifyGatewayProbe(nil, tc.protocol, b))
	}
	gemini := ClassifyGatewayProbe(nil, ContentModerationProtocolGemini, createGeminiTestPayload("gemini-pro", ""))
	require.Equal(t, "account_gemini", gemini)
	require.False(t, IsLegacyGlobalProbeRule(gemini))
	require.Empty(t, ClassifyGatewayProbe(nil, ContentModerationProtocolGemini, createGeminiTestPayload("gemini-pro", "translate this")))
}

func TestUsageProbeGroupDefaults(t *testing.T) {
	body, err := providerOpenAIResponsesAdapter.buildBody("model", generateChallenge().Prompt)
	require.NoError(t, err)
	for _, cfg := range []*config.Config{nil, {}} {
		rule := ClassifyGatewayProbe(cfg, ContentModerationProtocolOpenAIResponses, body)
		require.Equal(t, "channel_challenge", rule)
		require.True(t, IsLegacyGlobalProbeRule(rule))
		require.Equal(t, "keyword", ClassifyGatewayProbe(cfg, ContentModerationProtocolOpenAIResponses, []byte(`{"input":"hi"}`)))
	}
}

func TestUsageProbeBoundaries(t *testing.T) {
	const responses = ContentModerationProtocolOpenAIResponses
	for _, body := range []string{
		`{"input":"hi","previous_response_id":"resp_1"}`,
		`{"input":"hi","conversation":"abc"}`,
		`{"input":"hi","tools":[{}]}`,
		`{"input":"hi","instructions":"translate"}`,
		`{"input":"hi, can you help?"}`,
		`{"input":"你好，请翻译"}`,
		`{"input":[{"role":"user","content":[{"type":"input_text","text":"hi","file_id":"file_1"}]}]}`,
		`{"max_tokens":1,"input":"explain this"}`,
	} {
		require.Empty(t, ClassifyGatewayProbe(nil, responses, []byte(body)), body)
	}
	for _, body := range []string{
		`{"messages":[{"role":"user","content":"hello"},{"role":"assistant","content":"hi"},{"role":"user","content":"hi"}]}`,
		`{"messages":[{"role":"system","content":"x"},{"role":"user","content":"你好"}]}`,
		`{"system":"translate", "messages":[{"role":"user","content":"hi"}]}`,
		`{"messages":[{"role":"user","content":[{"type":"text","text":"hi"},{"type":"image_url"}]}]}`,
		`{"messages":[{"role":"assistant","content":"hi"}]}`,
	} {
		require.Empty(t, ClassifyGatewayProbe(nil, ContentModerationProtocolOpenAIChat, []byte(body)), body)
	}
}

func TestUsageProbeGroupAuthSnapshot(t *testing.T) {
	svc := &APIKeyService{}
	groupID := int64(10)
	key := &APIKey{ID: 1, UserID: 2, User: &User{ID: 2, Status: StatusActive}, Status: StatusActive, GroupID: &groupID, Group: &Group{ID: groupID, Status: StatusActive, Hydrated: true, BlockProbes: true}}
	payload, err := json.Marshal(APIKeyAuthCacheEntry{Snapshot: svc.snapshotFromAPIKey(context.Background(), key)})
	require.NoError(t, err)
	var cached APIKeyAuthCacheEntry
	require.NoError(t, json.Unmarshal(payload, &cached))
	got, used, err := svc.applyAuthCacheEntry(key.Key, &cached)
	require.NoError(t, err)
	require.True(t, used)
	require.True(t, got.Group.BlockProbes)
}
