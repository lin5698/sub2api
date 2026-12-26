package service

import "strings"

// A bare error can be superseded by response.completed/done. Keep already
// transformed frames until the terminal data identifies which outcome won.
// The current event is separate: its id/event lines belong to the terminal
// even on failure. The upstream may continue sending usage after overflow.
type openAIBareErrorBuffer struct {
	frames, event        strings.Builder
	hasPayload, overflow bool
}

func (b *openAIBareErrorBuffer) resetEvent() {
	b.event.Reset()
	b.hasPayload = false
}

func (b *openAIBareErrorBuffer) releaseEvent(release func(string)) {
	if b.event.Len() > 0 {
		release(b.event.String())
	}
	b.resetEvent()
}

func (b *openAIBareErrorBuffer) resolve(success bool, release func(string)) {
	if success && b.frames.Len() > 0 {
		release(b.frames.String())
	}
	b.frames.Reset()
	b.releaseEvent(release)
}

// hold returns false for a comment-only heartbeat. Release its prefix now
// and let the usual blank-line handling flush it at the event boundary.
func (b *openAIBareErrorBuffer) hold(line string, release func(string)) bool {
	if line == "" && !b.hasPayload {
		b.releaseEvent(release)
		return false
	}
	if !b.hasPayload {
		_, isEvent := extractOpenAISSEEventLine(line)
		_, isData := extractOpenAISSEDataLine(line)
		b.hasPayload = isEvent || isData
	}
	size := len(line) + 1
	if !b.overflow && b.frames.Len()+b.event.Len()+size > openAIFirstOutputStageMaxBytes {
		// A partial replay would silently corrupt the output. Keep the error
		// authoritative, but retain the next response.failed header if any.
		b.overflow = true
		b.frames.Reset()
	}
	if b.event.Len()+size <= openAIFirstOutputStageMaxBytes {
		_, _ = b.event.WriteString(line)
		_ = b.event.WriteByte('\n')
	}
	if line == "" {
		if !b.overflow {
			_, _ = b.frames.WriteString(b.event.String())
		}
		b.resetEvent()
	}
	return true
}
