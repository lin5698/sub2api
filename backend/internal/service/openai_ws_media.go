package service

import (
	"context"
	"errors"
	"strings"

	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

func parseOpenAIWSMedia(payload []byte) (openAIMediaRequirement, error) {
	media, _, err := parseOpenAIMedia(payload)
	if err != nil {
		return media, err
	}
	if media.localMode != "" {
		return media, errors.New("local media modes require HTTP /v1/responses")
	}
	// Uploaded handles must go through HTTP ownership checks and ID translation.
	if media.audioFile || media.hosted {
		return media, errors.New("uploaded media and server video_read require HTTP /v1/responses")
	}
	return media, nil
}

// OpenAIWSUsesImagePricing leaves only image-only turns on the legacy path.
// All other OpenAI turns require a token quote before forwarding.
func OpenAIWSUsesImagePricing(imageIntent bool, payload []byte) (bool, error) {
	if !imageIntent {
		return false, nil
	}
	media, err := parseOpenAIWSMedia(payload)
	return !media.required(), err
}

// PrepareOpenAIWSMedia scopes selection to the current attempt, including
// any history replayed by a failover. Never attach it to the whole connection.
func (s *OpenAIGatewayService) PrepareOpenAIWSMedia(ctx context.Context, payload []byte) (context.Context, bool, error) {
	media, err := parseOpenAIWSMedia(payload)
	if err != nil || !media.required() {
		return ctx, false, err
	}
	payloadBytes := len(payload)
	previous := gjson.GetBytes(payload, "previous_response_id").String()
	media.wsModel = func(account *Account, model string) string {
		return s.resolveOpenAIWSIngressModel(account, model, payloadBytes, previous)
	}
	return context.WithValue(ctx, openAIMediaKey{}, media), true, nil
}

// The actual outgoing frame includes the effective session model and any
// replayed input. A later turn can request different capabilities on the same connection.
func (s *OpenAIGatewayService) validateOpenAIWSMedia(ctx context.Context, c *gin.Context, account *Account, payload []byte) error {
	media, err := parseOpenAIWSMedia(payload)
	if err != nil {
		return NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, err.Error(), err)
	}
	if previous := gjson.GetBytes(payload, "previous_response_id").String(); previous != "" {
		files, err := s.mediaResponse(ctx, getOpenAIGroupIDFromContext(c), previous)
		if err != nil {
			return NewOpenAIWSClientCloseError(coderws.StatusInternalError, ErrMediaStorage.Error(), err)
		}
		if files != nil {
			return NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, "uploaded media and server video_read require HTTP /v1/responses", nil)
		}
	}
	if media.required() && !media.accepts(account, gjson.GetBytes(payload, "model").String()) {
		return NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, "this connection does not support the requested media for this model", nil)
	}
	if c != nil {
		c.Set(openAIWSMediaTurn, media.required())
	}
	return nil
}

const openAIWSMediaTurn = "openai_ws_media_turn"

// IsOpenAIMediaRequest identifies HTTP media requests and the current WS turn.
// WS routing contexts are attempt-local and cannot be attached to the connection.
func IsOpenAIMediaRequest(c *gin.Context) bool {
	return c != nil && (c.GetBool(openAIWSMediaTurn) || c.Request != nil && c.Request.Context().Value(openAIMediaKey{}) != nil)
}

// Only touch the client copy of an error. Provider codes, rule matching and
// failover decisions continue to use the original event.
func redactOpenAIMediaError[T ~string | ~[]byte](c *gin.Context, account *Account, payload T) T {
	if !IsOpenAIMediaRequest(c) {
		return payload
	}
	for _, key := range []string{"api_key", "access_token", "refresh_token"} {
		if secret := strings.TrimSpace(account.GetCredential(key)); len(secret) >= 6 && strings.Contains(string(payload), secret) {
			payload = T(strings.ReplaceAll(string(payload), secret, "[redacted]"))
		}
	}
	return payload
}
