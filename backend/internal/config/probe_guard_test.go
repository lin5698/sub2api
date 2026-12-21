package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGatewayProbeGuardLoading(t *testing.T) {
	for _, tc := range []struct {
		name, yaml         string
		enabled, challenge bool
		words              []string
	}{
		{"defaults", "{}", true, true, []string{"hi", "你好", "hello", "ping", "health check", "只回复 OK", "只回复OK", "Output only your specific model name with no additional text.", "You just need to output 'hi' next."}},
		{"override", `gateway: {probe_guard: {enabled: false, keywords: ["  ready  ", ""], channel_challenge: false}}`, false, false, []string{"ready"}},
		{"empty", `gateway: {probe_guard: {keywords: []}}`, true, true, []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetViperWithJWTSecret(t)
			for _, key := range []string{"ENABLED", "KEYWORDS", "CHANNEL_CHALLENGE", "OBSERVE_NEW_RULES", "TRUSTED_API_KEY_IDS"} {
				t.Setenv("GATEWAY_PROBE_GUARD_"+key, "")
			}
			path := filepath.Join(t.TempDir(), "config.yaml")
			require.NoError(t, os.WriteFile(path, []byte(tc.yaml), 0600))
			t.Setenv("CONFIG_FILE", path)
			cfg, err := Load()
			require.NoError(t, err)
			require.Equal(t, tc.enabled, cfg.Gateway.ProbeGuard.Enabled)
			require.Equal(t, tc.challenge, cfg.Gateway.ProbeGuard.ChannelChallenge)
			require.ElementsMatch(t, tc.words, cfg.Gateway.ProbeGuard.Keywords)
			require.NotNil(t, cfg.Gateway.ProbeGuard.Keywords)
			require.Equal(t, tc.name != "defaults", cfg.Gateway.ProbeGuard.KeywordsExplicit)
		})
	}
}

func TestProbeGuardRolloutConfig(t *testing.T) {
	for _, tc := range []struct {
		name, yaml, envObserve, envIDs string
		observe                        bool
		ids                            []int64
	}{
		{"defaults", "{}", "", "", false, nil},
		{"yaml", `gateway: {probe_guard: {observe_new_rules: true, trusted_api_key_ids: [12, 34]}}`, "", "", true, []int64{12, 34}},
		{"env", "{}", "true", "37,42", true, []int64{37, 42}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetViperWithJWTSecret(t)
			path := filepath.Join(t.TempDir(), "config.yaml")
			require.NoError(t, os.WriteFile(path, []byte(tc.yaml), 0600))
			t.Setenv("CONFIG_FILE", path)
			t.Setenv("GATEWAY_PROBE_GUARD_OBSERVE_NEW_RULES", tc.envObserve)
			t.Setenv("GATEWAY_PROBE_GUARD_TRUSTED_API_KEY_IDS", tc.envIDs)
			cfg, err := Load()
			require.NoError(t, err)
			require.Equal(t, tc.observe, cfg.Gateway.ProbeGuard.ObserveNewRules)
			require.ElementsMatch(t, tc.ids, cfg.Gateway.ProbeGuard.TrustedAPIKeyIDs)
		})
	}
}
