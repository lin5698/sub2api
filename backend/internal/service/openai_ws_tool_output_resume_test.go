//go:build unit

package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenAIWSOAuthToolOutputOnReconnect(t *testing.T) {
	frame := func(items ...string) string { return orphanTestFrame("w1", items...) }
	withParent := strings.Replace(frame(parallelTestOut1), `"store":false`, `"store":false,"previous_response_id":"resp_existing"`, 1)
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
				bodies, err := toolOutputSession{bridge: transport == "bridge", frames: frames}.run(t)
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
