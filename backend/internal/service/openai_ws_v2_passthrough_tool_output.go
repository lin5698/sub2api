package service

import (
	"fmt"
	"strings"
	"sync"

	"github.com/tidwall/gjson"
)

// openAIWSPassthroughToolOutputs anchors OAuth tool outputs on the passthrough
// relay, which keeps no replay history. The relay's two directions run on
// different goroutines.
type openAIWSPassthroughToolOutputs struct {
	mu       sync.Mutex
	chain    openAIWSToolCallChain
	windowID string
}

// start records the first client frame, which is sent without anchoring.
func (o *openAIWSPassthroughToolOutputs) start(payload []byte) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.windowID = openAIWSPayloadCodexWindowID(payload)
	o.chain.startTurn(payload, openAIWSPayloadStringFromRaw(payload, "previous_response_id") != "")
}

func (o *openAIWSPassthroughToolOutputs) observeUpstream(payload []byte) {
	eventType := strings.TrimSpace(gjson.Get(openAIWSPayloadStringView(payload), "type").String())
	terminal := isOpenAIWSTerminalEvent(eventType) || eventType == "error"
	if !terminal && eventType != "response.output_item.done" {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	forEachOpenAIWSReplayOutputItem(eventType, payload, func(item gjson.Result) bool {
		o.chain.observe(item)
		return true
	})
	if terminal {
		o.chain.finishTurn(eventType, gjson.Get(openAIWSPayloadStringView(payload), "response.id").String())
	}
}

// anchor prepares a follow-up response.create whose orphan cleanup was deferred.
// Tool outputs without previous_response_id continue the last response; if there
// is none, the turn is refused because the relay cannot replay their calls.
func (o *openAIWSPassthroughToolOutputs) anchor(account *Account, payload []byte) ([]byte, error) {
	if !account.IsOpenAIOAuthLike() {
		return payload, nil
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	payload, boundary, err := normalizeOpenAIWSContextWindowBoundary(payload, o.windowID)
	if err != nil {
		return payload, fmt.Errorf("reset websocket tool output context: %w", err)
	}
	if boundary.Changed {
		o.chain.reset()
	}
	if boundary.WindowID != "" {
		o.windowID = boundary.WindowID
	}
	resolution, err := o.chain.resolveToolOutputs(account, payload, nil)
	if err != nil {
		return payload, err
	}
	if resolution.needsAnchor {
		anchorID := o.chain.anchorID()
		if anchorID == "" {
			return payload, newOpenAIWSUnmatchedToolOutputCloseError()
		}
		if resolution.payload, err = setPreviousResponseIDToRawPayload(resolution.payload, anchorID); err != nil {
			return payload, fmt.Errorf("anchor websocket tool outputs: %w", err)
		}
	}
	if resolution.needsAnchor || resolution.dropped > 0 {
		logOpenAIWSV2Passthrough("tool_output_resolve account_id=%d anchored=%v dropped=%d", account.ID, resolution.needsAnchor, resolution.dropped)
	}
	o.chain.startTurn(resolution.payload, openAIWSPayloadStringFromRaw(resolution.payload, "previous_response_id") != "")
	return resolution.payload, nil
}
