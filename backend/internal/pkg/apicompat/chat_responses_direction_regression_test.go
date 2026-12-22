package apicompat

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestConvertResponsesInputToAnthropic_MidTurnSystemPreservesOrder(t *testing.T) {
	input := json.RawMessage(`[{"role":"system","content":"Top."},{"role":"user","content":"first"},{"role":"assistant","content":"answer"},{"role":"system","content":"Mid."},{"role":"user","content":"next"}]`)
	system, messages, err := convertResponsesInputToAnthropic("", input, false)
	require.NoError(t, err)
	var systemText string
	require.NoError(t, json.Unmarshal(system, &systemText))
	require.Equal(t, "Top.", systemText)
	require.Len(t, messages, 3)
	require.Equal(t, "user", messages[2].Role)
	blocks := parseContentBlocks(messages[2].Content)
	require.Len(t, blocks, 2)
	require.Equal(t, "<system-reminder>\nMid.\n</system-reminder>", blocks[0].Text)
	require.Equal(t, "next", blocks[1].Text)
}

func TestChatCompletionsResponseToResponses_PreservesRefusal(t *testing.T) {
	resp := &ChatCompletionsResponse{Choices: []ChatChoice{{FinishReason: "stop", Message: ChatMessage{Role: "assistant", Refusal: "Cannot help with that."}}}}
	out := ChatCompletionsResponseToResponses(resp, "gpt-4o", nil, nil, false, nil)
	require.Len(t, out.Output, 1)
	require.Len(t, out.Output[0].Content, 1)
	require.Equal(t, "refusal", out.Output[0].Content[0].Type)
	require.Equal(t, "Cannot help with that.", out.Output[0].Content[0].Refusal)
}

func TestChatCompletionsChunkToResponsesEvents_PreservesRefusal(t *testing.T) {
	state := NewChatCompletionsToResponsesStreamState("gpt-4o")
	refusal := "Cannot help."
	chunk := &ChatCompletionsChunk{Choices: []ChatChunkChoice{{Index: 0, Delta: ChatDelta{Refusal: &refusal}}}}
	events := ChatCompletionsChunkToResponsesEvents(chunk, state)
	events = append(events, FinalizeChatCompletionsResponsesStream(state)...)
	var gotDelta, gotDone bool
	for _, event := range events {
		if event.Type == "response.refusal.delta" && event.Delta == refusal {
			gotDelta = true
		}
		if event.Type == "response.refusal.done" && event.Refusal == refusal {
			gotDone = true
		}
	}
	require.True(t, gotDelta)
	require.True(t, gotDone)
}

func TestChatCompletionsRefusalEventsSerializeCorrectly(t *testing.T) {
	state := NewChatCompletionsToResponsesStreamState("gpt-4o")
	refusal := "No."
	events := ChatCompletionsChunkToResponsesEvents(&ChatCompletionsChunk{Choices: []ChatChunkChoice{{Delta: ChatDelta{Refusal: &refusal}}}}, state)
	events = append(events, FinalizeChatCompletionsResponsesStream(state)...)
	seen := map[string]bool{}
	for _, event := range events {
		if event.Type != "response.refusal.delta" && event.Type != "response.refusal.done" && event.Type != "response.content_part.added" && event.Type != "response.content_part.done" {
			continue
		}
		encoded, err := json.Marshal(event)
		require.NoError(t, err)
		var wire map[string]any
		require.NoError(t, json.Unmarshal(encoded, &wire))
		require.Contains(t, wire, "output_index", string(encoded))
		require.Contains(t, wire, "content_index", string(encoded))
		require.EqualValues(t, 0, wire["output_index"])
		require.EqualValues(t, 0, wire["content_index"])
		if event.Type == "response.refusal.delta" {
			require.Equal(t, "No.", wire["delta"])
		}
		if event.Type == "response.refusal.done" {
			require.Equal(t, "No.", wire["refusal"])
		}
		if event.Type == "response.content_part.added" || event.Type == "response.content_part.done" {
			part, ok := wire["part"].(map[string]any)
			require.True(t, ok)
			require.Equal(t, "refusal", part["type"])
			if event.Type == "response.content_part.done" {
				require.Equal(t, "No.", part["refusal"])
			}
		}
		seen[event.Type] = true
	}
	for _, typ := range []string{"response.refusal.delta", "response.refusal.done", "response.content_part.added", "response.content_part.done"} {
		require.True(t, seen[typ], "missing %s", typ)
	}
}

func TestChatCompletionsContentFilterDoesNotFallbackReasoningToText(t *testing.T) {
	state := NewChatCompletionsToResponsesStreamState("gpt-4o")
	reasoning, finish := "private reasoning", "content_filter"
	events := ChatCompletionsChunkToResponsesEvents(&ChatCompletionsChunk{Choices: []ChatChunkChoice{{Delta: ChatDelta{ReasoningContent: &reasoning}, FinishReason: &finish}}}, state)
	events = append(events, FinalizeChatCompletionsResponsesStream(state)...)
	for _, event := range events {
		require.NotEqual(t, "response.output_text.delta", event.Type)
		if event.Type == "response.incomplete" {
			encoded, err := json.Marshal(event)
			require.NoError(t, err)
			var wire struct {
				Response ResponsesResponse `json:"response"`
			}
			require.NoError(t, json.Unmarshal(encoded, &wire))
			require.Equal(t, "incomplete", wire.Response.Status)
			require.NotNil(t, wire.Response.IncompleteDetails)
			require.Equal(t, "content_filter", wire.Response.IncompleteDetails.Reason)
			require.Len(t, wire.Response.Output, 1)
			require.Equal(t, "reasoning", wire.Response.Output[0].Type)
			return
		}
	}
	t.Fatal("expected serialized response.incomplete")
}
