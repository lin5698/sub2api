//go:build unit

package service

import (
	"strings"
	"testing"

	coderws "github.com/coder/websocket"
	"github.com/stretchr/testify/require"
)

func TestOpenAIWSOAuthToolOutputOnReconnect(t *testing.T) {
	frame := func(items ...string) string { return orphanTestFrame("w1", items...) }
	withParent := strings.Replace(frame(parallelTestOut1), `"store":false`, `"store":false,"previous_response_id":"resp_existing"`, 1)
	t.Run("explicit parent without its native connection", func(t *testing.T) {
		bodies, err := toolOutputSession{frames: []string{withParent}}.run(t)
		require.Empty(t, bodies)
		require.ErrorIs(t, err, errOpenAIWSPreferredConnUnavailable)
		var closeErr *OpenAIWSClientCloseError
		require.ErrorAs(t, err, &closeErr)
		require.Equal(t, coderws.StatusPolicyViolation, closeErr.StatusCode())
	})
	for _, tc := range []struct {
		name  string
		first string
		want  string
	}{
		{"incremental", frame(parallelTestOut1), "refused"},
		{"mixed incremental", frame(parallelTestOut1, orphanTestUser), "refused"},
		{"complete resend", frame(orphanTestUser, parallelTestCall1, parallelTestOut1), "|message call:1 out:1"},
		{"explicit parent", withParent, "resp_existing|out:1"},
	} {
		for _, transport := range []string{"native", "bridge", "passthrough"} {
			// An explicit parent selects native WS even above the bridge threshold.
			if tc.first == withParent && transport == "bridge" {
				continue
			}
			t.Run(tc.name+"/"+transport, func(t *testing.T) {
				frames := []string{tc.first}
				if transport == "passthrough" {
					require.Equal(t, []string{tc.want}, playPassthroughToolOutputs(t, false, nil, frames))
					return
				}
				session := toolOutputSession{bridge: transport == "bridge", frames: frames}
				if tc.first == withParent {
					session.seedParentID = "resp_existing"
				}
				bodies, err := session.run(t)
				if tc.want == "refused" {
					requireTryAgainLater(t, err)
					require.Empty(t, bodies)
					return
				}
				require.NoError(t, err)
				require.Len(t, bodies, 1)
				require.Equal(t, tc.want, upstreamInput(bodies[0]))
			})
		}
	}
}
