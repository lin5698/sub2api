//go:build integration

package repository

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestOpenAIMediaBulkUpdateKeepsOnlyMatchingAccountState(t *testing.T) {
	ctx := context.Background()
	tx := testEntTx(t)
	repo := newAccountRepositoryWithSQL(tx.Client(), tx, nil)
	const probe = "openai_media_probe_hosted_video"
	var ids []int64
	for _, key := range []string{"original", "replacement"} {
		a := mustCreateAccount(t, tx.Client(), &service.Account{
			Name: "media-" + key, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
			Credentials: map[string]any{"api_key": key, "base_url": "https://opencode.ai/zen/go/v1"},
			Extra: map[string]any{
				"other": "kept", probe: map[string]any{"success": true},
				service.OpenCodeGoUsageAutoRefreshExtraKey: true,
				service.OpenAIMediaCapabilitiesKey:         map[string]any{service.AstraMediaModel: map[string]any{"hosted_video": true}},
			},
		})
		ids = append(ids, a.ID)
	}
	_, err := repo.BulkUpdate(ctx, ids, service.AccountBulkUpdate{Credentials: map[string]any{"api_key": "replacement"}})
	require.NoError(t, err)
	for i, id := range ids {
		a, err := repo.GetByID(ctx, id)
		require.NoError(t, err)
		require.Equal(t, "kept", a.Extra["other"])
		require.Equal(t, i == 1, a.OpenAIMediaCapabilities(service.AstraMediaModel).HostedVideo)
		require.Equal(t, i == 1, a.Extra[probe] != nil)
		require.Equal(t, i == 1, a.Extra[service.OpenCodeGoUsageAutoRefreshExtraKey] != nil)
	}
	for _, tc := range []struct {
		headers map[string]any
		keep    bool
	}{{map[string]any{"x-routed": "yes"}, true}, {map[string]any{"openai-project": "other"}, false}} {
		_, err = repo.BulkUpdate(ctx, ids, service.AccountBulkUpdate{Credentials: map[string]any{"header_override_enabled": true, "header_overrides": tc.headers}})
		require.NoError(t, err)
		a, err := repo.GetByID(ctx, ids[1])
		require.NoError(t, err)
		require.Equal(t, tc.keep, a.Extra[probe] != nil)
		require.Equal(t, tc.keep, a.OpenAIMediaCapabilities(service.AstraMediaModel).HostedVideo)
	}
}
