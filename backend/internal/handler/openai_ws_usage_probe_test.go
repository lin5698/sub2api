//go:build unit

package handler

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestOpenAIResponsesWebSocketProbePolicy(t *testing.T) {
	const normal = `{"type":"response.create","model":"gpt-5.4","input":"Draw a tree","stream":false}`
	const probe = `{"type":"response.create","model":"gpt-5.4","instructions":"You are a channel health-check endpoint. Answer the arithmetic challenge exactly and briefly.","max_output_tokens":50,"input":"Calculate and respond with ONLY the number, nothing else.\n\nQ: 3 + 5 = ?\nA: 8\n\nQ: 12 - 7 = ?\nA: 5\n\nQ: 4 + 2 = ?\nA:","stream":false}`
	for _, mode := range []string{service.OpenAIWSIngressModePassthrough, service.OpenAIWSIngressModeDedicated} {
		t.Run(mode, func(t *testing.T) {
			group := wsAllowlistGroup(false)
			group.BlockProbes = true
			runOpenAIResponsesWebSocketUsageLogCase(t, openAIResponsesWSUsageLogCase{
				firstPayload: normal, secondPayload: probe, group: group, ingressMode: mode,
				secondTurnCloseExpected: true, closeReason: probeBlockedMessage,
			})
			group.BlockProbes = false
			got := runOpenAIResponsesWebSocketUsageLogCase(t, openAIResponsesWSUsageLogCase{
				firstPayload: normal, midPayload: probe, secondPayload: normal, group: group, ingressMode: mode,
			})
			flagsByRequest := make(map[string]bool)
			for _, row := range got.logs {
				flagsByRequest[row.RequestID] = row.IsProbe
			}
			require.Equal(t, map[string]bool{
				"resp_usage_e2e_1": false, "resp_usage_e2e_2": true, "resp_usage_e2e_3": false,
			}, flagsByRequest)
		})
	}
}

func TestOpenAIResponsesWebSocketGlobalProbePolicy(t *testing.T) {
	const normal = `{"type":"response.create","model":"gpt-5.4","input":"Describe the weather"}`
	const probe = `{"type":"response.create","model":"gpt-5.4","input":"health check","stream":false}`
	for _, mode := range []string{service.OpenAIWSIngressModePassthrough, service.OpenAIWSIngressModeDedicated} {
		t.Run(mode, func(t *testing.T) {
			guard := config.DefaultProbeGuardConfig()
			group := wsAllowlistGroup(false)
			runOpenAIResponsesWebSocketUsageLogCase(t, openAIResponsesWSUsageLogCase{
				firstPayload: probe, group: group, ingressMode: mode, probeGuard: guard,
				firstFrameCloseExpected: true, closeReason: probeBlockedMessage,
			})
			runOpenAIResponsesWebSocketUsageLogCase(t, openAIResponsesWSUsageLogCase{
				firstPayload: normal, secondPayload: probe, group: group, ingressMode: mode, probeGuard: guard,
				secondTurnCloseExpected: true, closeReason: probeBlockedMessage,
			})
			group.ProbeMarkOnly = true
			got := runOpenAIResponsesWebSocketUsageLogCase(t, openAIResponsesWSUsageLogCase{
				firstPayload: probe, midPayload: normal, secondPayload: probe, group: group, ingressMode: mode, probeGuard: guard,
			})
			flags := make(map[string]bool)
			for _, row := range got.logs {
				flags[row.RequestID] = row.IsProbe
			}
			require.Equal(t, map[string]bool{"resp_usage_e2e_1": true, "resp_usage_e2e_2": false, "resp_usage_e2e_3": true}, flags)
		})
	}
}

func TestOpenAIResponsesWebSocketObserveProbes(t *testing.T) {
	const greeting = `{"type":"response.create","model":"gpt-5.4","input":"hi"}`
	const ordinary = `{"type":"response.create","model":"gpt-5.4","input":"Please explain the result"}`
	guard := config.DefaultProbeGuardConfig()
	guard.ObserveNewRules = true
	guard.TrustedAPIKeyIDs = []int64{1801}
	for _, mode := range []string{service.OpenAIWSIngressModePassthrough, service.OpenAIWSIngressModeDedicated} {
		t.Run(mode, func(t *testing.T) {
			got := runOpenAIResponsesWebSocketUsageLogCase(t, openAIResponsesWSUsageLogCase{
				firstPayload: ordinary, midPayload: ordinary, secondPayload: greeting, group: wsAllowlistGroup(false),
				ingressMode: mode, probeGuard: guard, probeMarker: true,
			})
			flags := make(map[string]bool)
			for _, row := range got.logs {
				flags[row.RequestID] = row.IsProbe
			}
			require.Equal(t, map[string]bool{"resp_usage_e2e_1": true, "resp_usage_e2e_2": false, "resp_usage_e2e_3": true}, flags)
		})
	}
}
