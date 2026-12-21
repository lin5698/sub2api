package service

import (
	"fmt"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/tidwall/gjson"
)

// ClassifyGatewayProbe returns a content-free rule ID. Global and group policy
// are applied by the caller, including when the global guard is disabled.
func ClassifyGatewayProbe(cfg *config.Config, protocol string, body []byte) string {
	if len(body) > 32<<10 || !gjson.ValidBytes(body) {
		return ""
	}
	var guard config.ProbeGuardConfig
	if cfg == nil || cfg.Gateway.ProbeGuard.Keywords == nil {
		// An uninitialized gateway still has group policy. An explicit [] disables words.
		guard = config.DefaultProbeGuardConfig()
	} else {
		guard = cfg.Gateway.ProbeGuard
	}
	root := gjson.ParseBytes(body)
	var envelope string
	var limit gjson.Result
	switch protocol {
	case ContentModerationProtocolOpenAIChat, ContentModerationProtocolAnthropicMessages:
		envelope, limit = "messages", root.Get("max_tokens")
	case ContentModerationProtocolOpenAIResponses:
		envelope, limit = "input", root.Get("max_output_tokens")
	case ContentModerationProtocolGemini:
		envelope, limit = "contents", root.Get("generationConfig.maxOutputTokens")
		if geminiRequestAsksForImageOutput(body) || geminiHasOutputFormat(root) {
			return ""
		}
	default:
		return ""
	}

	var input gjson.Result
	contextFree := true
	root.ForEach(func(k, v gjson.Result) bool {
		switch k.Str {
		case "messages", "input", "contents":
			contextFree = k.Str == envelope && !input.Exists()
			input = v
		case "tools", "functions", "tool_choice", "toolConfig", "tool_config", "function_call",
			"previous_response_id", "conversation", "conversation_id", "prompt", "context", "context_management",
			"cachedContent", "cached_content", "system_instruction", "attachments", "modalities", "audio",
			"response_format", "output_format":
			contextFree = !probeOptionSet(v)
		case "text", "output_config":
			contextFree = !probeOptionSet(v.Get("format"))
		}
		return contextFree
	})
	if !contextFree {
		return ""
	}
	instructions, system, geminiSystem := root.Get("instructions"), root.Get("system"), root.Get("systemInstruction")
	if protocol == ContentModerationProtocolOpenAIResponses && input.IsArray() && input.Get("1").Exists() {
		// The native Compact account test is a single user message plus a trigger.
		first, trigger := input.Get("0"), input.Get("1")
		if !system.Exists() && !geminiSystem.Exists() && instructions.Str == "You are a helpful coding assistant." &&
			root.Get("stream").Type == gjson.True && first.Get("type").Str == "message" &&
			first.Get("role").Str == "user" && first.Get("content").Str == "Respond with OK." &&
			len(first.Map()) == 3 && trigger.Get("type").Str == "compaction_trigger" &&
			len(trigger.Map()) == 1 && !input.Get("2").Exists() {
			return "account_compact"
		}
		return ""
	}
	text := singleProbeText(input, protocol)
	if text == "" {
		return ""
	}
	if probeOptionSet(geminiSystem) {
		if protocol == ContentModerationProtocolGemini && !instructions.Exists() && !system.Exists() &&
			text == "hi" && input.Get("0.role").Str == "user" && len(geminiSystem.Map()) == 1 &&
			geminiSystem.Get("parts.0.text").Str == "You are a helpful AI assistant." &&
			len(geminiSystem.Get("parts.0").Map()) == 1 && !geminiSystem.Get("parts.1").Exists() {
			return "account_gemini"
		}
		return ""
	}
	if limit.Type == gjson.Number && limit.Float() == monitorChallengeMaxTokens && !system.Exists() && isMonitorChallenge(text) {
		if protocol == ContentModerationProtocolOpenAIResponses && instructions.Str == monitorResponseInstructions ||
			protocol != ContentModerationProtocolOpenAIResponses && !instructions.Exists() {
			return "channel_challenge"
		}
		return ""
	}
	// Only the exact built-in account-test envelopes may carry nonempty instructions.
	rule := "keyword"
	if instructions.Type != gjson.Null && (instructions.Type != gjson.String || strings.TrimSpace(instructions.Str) != "") {
		if protocol != ContentModerationProtocolOpenAIResponses || instructions.Str != openai.DefaultInstructions || root.Get("stream").Type != gjson.True || input.Get("0.content.0.type").Str != "input_text" {
			return ""
		}
		rule = "health_check"
	}
	if system.Type != gjson.Null && (system.Type != gjson.String || strings.TrimSpace(system.Str) != "") {
		if protocol != ContentModerationProtocolAnthropicMessages || !system.IsArray() || system.Get("1").Exists() || system.Get("0.type").Str != "text" || system.Get("0.text").Str != claudeCodeSystemPrompt || system.Get("0.cache_control.type").Str != "ephemeral" || input.Get("0.content.0.cache_control.type").Str != "ephemeral" || root.Get("stream").Type != gjson.True || limit.Type != gjson.Number || limit.Float() != 1024 || root.Get("metadata.user_id").Str == "" {
			return ""
		}
		rule = "health_check"
	}
	word := normalizeProbeText(text)
	if word == "" {
		return ""
	}
	for _, keyword := range guard.Keywords {
		if strings.EqualFold(word, normalizeProbeText(keyword)) {
			if !guard.KeywordsExplicit {
				switch strings.ToLower(word) {
				case "health check":
					return "health_check_new"
				case "只回复 ok", "只回复ok":
					return "reply_ok"
				}
			}
			return rule
		}
	}
	// The account tester sends exactly "hi". Preserve its group-level identity
	// even if the operator has removed ordinary greetings from the keyword list.
	if rule == "health_check" && text == "hi" {
		return "account_health"
	}
	return ""
}

// IsLegacyGlobalProbeRule identifies the matches previously enforced globally.
func IsLegacyGlobalProbeRule(rule string) bool {
	return rule == "keyword" || rule == "health_check" || rule == "channel_challenge"
}

func probeOptionSet(v gjson.Result) bool {
	return v.Type != gjson.Null && (!v.IsArray() || v.Get("0").Exists()) && (v.Type != gjson.String || v.Str != "")
}

// Gemini accepts either spelling at each level. A MIME type alone can request
// JSON or an enum without a schema. Keep other explicit modalities out of text probes.
func geminiHasOutputFormat(root gjson.Result) bool {
	for _, key := range []string{"generationConfig", "generation_config"} {
		cfg := root.Get(key)
		if !cfg.IsObject() {
			continue
		}
		for _, field := range []string{"imageConfig", "image_config", "responseSchema", "response_schema", "responseJsonSchema", "response_json_schema", "responseModalities", "response_modalities"} {
			if probeOptionSet(cfg.Get(field)) {
				return true
			}
		}
		for _, field := range []string{"responseMimeType", "response_mime_type"} {
			if mime := strings.TrimSpace(cfg.Get(field).Str); mime != "" && !strings.EqualFold(mime, "text/plain") {
				return true
			}
		}
	}
	return false
}

func normalizeProbeText(s string) string {
	return strings.TrimSpace(strings.TrimRight(strings.TrimSpace(s), ".,!?。，！？"))
}

func singleProbeText(input gjson.Result, protocol string) string {
	if protocol == ContentModerationProtocolOpenAIResponses && input.Type == gjson.String {
		return input.Str
	}
	if !input.IsArray() || input.Get("1").Exists() {
		return ""
	}
	msg := input.Get("0")
	if !msg.IsObject() {
		return ""
	}
	if kind := msg.Get("type"); kind.Exists() && kind.Str != "message" {
		return ""
	}
	gemini := protocol == ContentModerationProtocolGemini
	if role := msg.Get("role"); role.Str != "user" && (!gemini || role.Exists()) {
		return ""
	}
	for _, key := range []string{"tool_calls", "tool_call_id", "function_call", "attachments", "audio", "images", "files"} {
		if msg.Get(key).Type != gjson.Null {
			return ""
		}
	}
	content := msg.Get("content")
	if gemini {
		content = msg.Get("parts")
	} else if content.Type == gjson.String {
		return content.Str
	}
	if !content.IsArray() || content.Get("1").Exists() {
		return ""
	}
	part := content.Get("0")
	if gemini {
		if !part.IsObject() || len(part.Map()) != 1 {
			return ""
		}
	} else {
		if typ := part.Get("type").Str; typ != "text" && typ != "input_text" {
			return ""
		}
		for _, key := range []string{"image_url", "input_audio", "file", "file_id", "file_data", "source"} {
			if probeOptionSet(part.Get(key)) {
				return ""
			}
		}
	}
	return part.Get("text").Str
}

// Reuse the generator format, then compare the entire canonical string: Sscanf alone
// would also accept extra prose, different whitespace and out-of-range operands.
func isMonitorChallenge(text string) bool {
	if !strings.HasPrefix(text, "Calculate and respond with ONLY") || len(text) > 256 {
		return false
	}
	var left, right int
	var op string
	if n, err := fmt.Sscanf(text, monitorChallengePromptTemplate, &left, &op, &right); err != nil || n != 3 {
		return false
	}
	if left < monitorChallengeMin || left > monitorChallengeMax || right < monitorChallengeMin || right > monitorChallengeMax {
		return false
	}
	return (op == "+" || op == "-" && left >= right) && text == fmt.Sprintf(monitorChallengePromptTemplate, left, op, right)
}
