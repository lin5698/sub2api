package service

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// Synthetic probes contain two separated tones and two successive number cards.
//
//go:embed probes/tones.wav
var mediaProbeAudio []byte

//go:embed probes/digits.mp4
var mediaProbeVideo []byte

const mediaProbePrefix = "openai_media_probe_"

// mediaProbeError carries a complete message shown verbatim in the account test stream.
type mediaProbeError string

func (e mediaProbeError) Error() string { return string(e) }

const errMediaProbeAnswer mediaProbeError = "The model did not return the sample's expected answer"

var mediaProbeModes = []string{"audio", "audio_file", "client_video", "hosted_video", "hosted_stream", localAVMode, localSeekMode}

// OpenAIMediaStateKeys lists the settings tied to the provider account and project.
func OpenAIMediaStateKeys() []string {
	keys := []string{OpenAIMediaCapabilitiesKey}
	for _, mode := range mediaProbeModes {
		keys = append(keys, mediaProbePrefix+mode)
	}
	return keys
}

// Probe results are managed by the test endpoint. Account forms may contain stale copies.
func keepOpenAIMediaProbes(extra, stored map[string]any) {
	for _, mode := range mediaProbeModes {
		key := mediaProbePrefix + mode
		if last, ok := stored[key]; ok {
			extra[key] = last
		} else {
			delete(extra, key)
		}
	}
}

func clearOpenAIMediaState(extra map[string]any) {
	delete(extra, OpenAIMediaCapabilitiesKey)
	keepOpenAIMediaProbes(extra, nil)
}

// A probe records evidence for the selected mode. It never enables routing.
func (s *AccountTestService) testOpenAIMedia(c *gin.Context, a *Account, model, mode string) error {
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-store")
	c.Header("X-Accel-Buffering", "no")
	if !slices.Contains(mediaProbeModes, mode) {
		return s.sendErrorAndEnd(c, "Unknown media test mode")
	}
	if a.IsSyntheticUITest() || !a.IsOpenAIApiKey() || model == "" || !a.IsModelSupported(model) || !a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityResponses) {
		return s.sendErrorAndEnd(c, "Select a model on an OpenAI Responses API key account")
	}
	model = resolveOpenAIAccountUpstreamModelForRequest(a, model, false)
	if resolveUpstreamProtocol(a, APIProtocolResponses, model, nil) != APIProtocolResponses {
		return s.sendErrorAndEnd(c, "Media tests require native Responses")
	}
	s.sendEvent(c, TestEvent{Type: "test_start", Model: model})
	err := s.runOpenAIMediaProbe(c, a, model, mode)
	record := map[string]any{"model": model, "success": err == nil, "checked_at": time.Now().UTC().Format(time.RFC3339)}
	if saveErr := s.accountRepo.UpdateExtra(c.Request.Context(), a.ID, map[string]any{mediaProbePrefix + mode: record}); saveErr != nil {
		return s.sendErrorAndEnd(c, errors.Join(err, mediaProbeError("Could not save media test result")).Error())
	}
	s.sendEvent(c, TestEvent{Type: "media_probe", Code: mode, Data: record})
	if err != nil {
		return s.sendErrorAndEnd(c, err.Error())
	}
	s.sendEvent(c, TestEvent{Type: "test_complete", Success: true})
	return nil
}

func (s *AccountTestService) runOpenAIMediaProbe(c *gin.Context, a *Account, model, mode string) (result error) {
	ctx := c.Request.Context()
	gateway := s.openaiGatewayService
	stream := mode == "hosted_stream"
	payload := gin.H{"model": model, "store": false, "stream": stream, "max_output_tokens": openaiResponsesProbeMaxOutputTokens}
	part := gin.H{"type": "input_audio"}
	prompt := "How many separate tones are played? Reply with only one digit."
	want := "2"
	switch mode {
	case "audio", localAVMode, localSeekMode:
		part["audio_url"] = "data:audio/wav;base64," + base64.StdEncoding.EncodeToString(mediaProbeAudio)
		if mode != "audio" {
			return s.runOpenAILocalMediaProbe(c, a, payload, part, mode)
		}
	case "client_video":
		part = gin.H{"type": "input_video_reference", "execution": "client", "video_id": "clip"}
		payload["tools"] = []gin.H{{"type": "video_read", "execution": "client"}}
		prompt = "Use the video tool to determine this clip's duration and frame rate."
	case "audio_file", "hosted_video", "hosted_stream":
		data, name, mime := mediaProbeAudio, "tones.wav", "audio/wav"
		if mode != "audio_file" {
			part = gin.H{"type": "input_video_reference", "execution": "server"}
			payload["tools"] = []gin.H{{"type": "video_read", "execution": "server"}}
			data, name, mime = mediaProbeVideo, "digits.mp4", "video/mp4"
			prompt = "Read both number cards in chronological order. Reply with the four digits only, no spaces."
			want = "4729"
		}
		f, err := gateway.uploadOpenAIProviderMedia(ctx, a, bytes.NewReader(data), int64(len(data)), name, mime, 0)
		if err != nil {
			return fmt.Errorf("sample upload: %w", err)
		}
		defer func() {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			if _, err := gateway.mediaFileRequest(cleanup, a, http.MethodDelete, f.ID, nil, "", 0); err != nil {
				result = errors.Join(result, fmt.Errorf("sample deletion: %w", err))
			}
		}()
		part["file_id"] = f.ID
	}
	payload["input"] = []gin.H{{"role": "user", "content": []gin.H{part, {"type": "input_text", "text": prompt}}}}
	raw, err := s.sendOpenAIMediaProbe(c, a, payload, responsesProbeMaxBodyBytes)
	if err != nil {
		return err
	}
	var output gjson.Result
	if stream {
		final, ok := extractCodexFinalResponse(string(raw))
		if !ok {
			return mediaProbeError("Missing completed Responses stream")
		}
		output = gjson.GetBytes(final, "output")
		if len(output.Array()) == 0 {
			if items, ok := reconstructResponseOutputFromSSE(string(raw)); ok {
				output = gjson.ParseBytes(items)
			}
		}
		raw = final
	} else {
		output = gjson.GetBytes(raw, "output")
	}
	if gjson.GetBytes(raw, "status").String() != "completed" {
		return mediaProbeError("Media response was not completed")
	}
	var text strings.Builder
	read := false
	for _, item := range output.Array() {
		switch item.Get("type").String() {
		case "video_read_call", "video_metadata_call":
			if mode == "client_video" && item.Get("execution").String() == "client" && item.Get("video_id").String() == "clip" && item.Get("call_id").String() != "" {
				return nil
			}
			if item.Get("type").String() == "video_read_call" && item.Get("execution").String() == "server" && item.Get("status").String() == "completed" {
				read = true
			}
		case "message":
			for _, p := range item.Get("content").Array() {
				if p.Get("type").String() == "output_text" {
					_, _ = text.WriteString(p.Get("text").String())
				}
			}
		}
	}
	if mode == "client_video" {
		return mediaProbeError("No client video tool call for the supplied clip")
	}
	if (mode == "hosted_video" || stream) && !read {
		return mediaProbeError("No completed hosted video read")
	}
	if strings.TrimSpace(text.String()) != want {
		return errMediaProbeAnswer
	}
	return nil
}

// Each call makes one request and closes its response before a possible next turn.
func (s *AccountTestService) sendOpenAIMediaProbe(c *gin.Context, a *Account, payload gin.H, limit int64) ([]byte, error) {
	ctx := c.Request.Context()
	gateway := s.openaiGatewayService
	stream := payload["stream"] == true
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	token, _, err := gateway.GetAccessToken(ctx, a)
	if err != nil {
		return nil, mediaProbeError("Could not authorize media test request")
	}
	req, err := gateway.buildUpstreamRequest(ctx, c, a, body, token, stream, "", false)
	if err != nil {
		return nil, mediaProbeError("Could not build media test request")
	}
	req.Header.Set("Content-Type", "application/json")
	if stream {
		req.Header.Set("Accept", "text/event-stream")
	} else {
		req.Header.Set("Accept", "application/json")
	}
	resp, err := s.doOpenAIAccountTestUpstream(req, resolveAccountProxyURL(a), a, false)
	if err != nil {
		return nil, mediaProbeError("Media test request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, mediaProbeError(fmt.Sprintf("Media test returned HTTP %d", resp.StatusCode))
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil {
		return nil, mediaProbeError("Could not read media test response")
	}
	return raw, nil
}
