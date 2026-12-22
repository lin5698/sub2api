package service

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"unicode"

	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// Synthetic frame from probes/digits.mp4 at 0.75 seconds.
//
//go:embed probes/local-frame.jpg
var mediaProbeLocalFrame []byte

const localFrameProbeTool = "read_local_frames"

func (s *AccountTestService) runOpenAILocalMediaProbe(c *gin.Context, a *Account, payload, audio gin.H, mode string) error {
	const question = "Read the number on the card and count the separate tones in the audio. Reply with only the card number, a comma, and the tone count, without spaces."
	label := gin.H{"type": "input_text", "text": "Frame at 0.75 seconds. " + question}
	frame := gin.H{"type": "input_image", "image_url": "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(mediaProbeLocalFrame), "detail": "auto"}
	if mode == localAVMode {
		payload["input"] = []gin.H{{"role": "user", "content": []gin.H{audio, label, frame}}}
	} else {
		prompt := "First call read_local_frames once with start_seconds 0.5 and end_seconds 1.0. Then use the returned frame. " + question
		user := gin.H{"role": "user", "content": []gin.H{audio, {"type": "input_text", "text": prompt}}}
		payload["input"] = []gin.H{user}
		payload["tools"] = []gin.H{{
			"type": "function", "name": localFrameProbeTool, "strict": true,
			"description": "Read one interval of up to 30 seconds in the selected clip. Use absolute seconds in the original video.",
			"parameters": gin.H{
				"type": "object", "additionalProperties": false,
				"properties": gin.H{"start_seconds": gin.H{"type": "number"}, "end_seconds": gin.H{"type": "number"}},
				"required":   []string{"start_seconds", "end_seconds"},
			},
		}}
		payload["parallel_tool_calls"] = false
		payload["tool_choice"] = "required"
		call, err := s.localMediaProbeOutput(c, a, payload, "function_call")
		if err != nil {
			return err
		}
		id, args := call.Get("call_id"), call.Get("arguments")
		if call.Get("name").String() != localFrameProbeTool || id.Type != gjson.String || id.Str == "" ||
			strings.IndexFunc(id.Str, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 ||
			args.Type != gjson.String || len(args.Str) > 1024 || !validLocalProbeInterval(args.Str) {
			return errors.New("Invalid local frame request for the sample interval")
		}

		// Store is disabled. Replay only the original input and the validated call,
		// without provider-specific IDs, reasoning or any other output items.
		payload["tool_choice"] = "none"
		payload["input"] = []gin.H{
			user,
			{"type": "function_call", "name": localFrameProbeTool, "call_id": id.Str, "arguments": args.Str},
			{"type": "function_call_output", "call_id": id.Str, "output": "Frames from [0.5, 1.0) s follow in the next message."},
			{"role": "user", "content": []gin.H{label, frame}},
		}
	}

	message, err := s.localMediaProbeOutput(c, a, payload, "message")
	if err != nil {
		return err
	}
	content := message.Get("content")
	if message.Get("role").String() != "assistant" || !content.IsArray() || len(content.Array()) != 1 ||
		content.Get("0.type").String() != "output_text" || strings.TrimSpace(content.Get("0.text").String()) != "47,2" {
		return errors.New("The model did not return the sample's expected answer")
	}
	return nil
}

// Only the advertised interval has a fixture. Reject ambiguous or extra fields
// before making a second billable request.
func validLocalProbeInterval(arguments string) bool {
	raw := []byte(arguments)
	var interval map[string]float64
	if _, duplicate := requestmodel.ConflictingField("application/json", raw); duplicate || json.Unmarshal(raw, &interval) != nil {
		return false
	}
	return len(interval) == 2 && interval["start_seconds"] == 0.5 && interval["end_seconds"] == 1
}

// A turn must complete exactly one requested action, optionally alongside reasoning.
func (s *AccountTestService) localMediaProbeOutput(c *gin.Context, a *Account, payload gin.H, expected string) (gjson.Result, error) {
	// An extra byte distinguishes a complete response from a truncated JSON prefix.
	raw, err := s.sendOpenAIMediaProbe(c, a, payload, responsesProbeMaxBodyBytes+1)
	if err != nil {
		return gjson.Result{}, err
	}
	if len(raw) > responsesProbeMaxBodyBytes || !json.Valid(raw) {
		return gjson.Result{}, errors.New("Invalid local media test response")
	}
	if _, duplicate := requestmodel.ConflictingField("application/json", raw); duplicate {
		return gjson.Result{}, errors.New("Invalid local media test response")
	}
	response := gjson.ParseBytes(raw)
	output := response.Get("output")
	if response.Get("status").String() != "completed" || response.Get("error").Type != gjson.Null || !output.IsArray() {
		return gjson.Result{}, errors.New("Local media response was not completed")
	}
	var result gjson.Result
	for _, item := range output.Array() {
		if item.Get("type").String() == "reasoning" {
			if status := item.Get("status"); status.Exists() && status.Str != "completed" {
				return gjson.Result{}, errors.New("Incomplete local media test output")
			}
			continue
		}
		if result.Exists() || item.Get("type").String() != expected || item.Get("status").String() != "completed" {
			return gjson.Result{}, errors.New("Unexpected or incomplete local media test output")
		}
		result = item
	}
	if !result.Exists() {
		return gjson.Result{}, errors.New("Missing local media test output")
	}
	return result, nil
}
