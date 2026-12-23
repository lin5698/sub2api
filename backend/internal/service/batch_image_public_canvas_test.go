//go:build unit

package service

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

type canvasBatchAccountReads struct {
	*publicBatchImageAccountRepo
	reads int
}

func (r *canvasBatchAccountReads) ListSchedulableByGroupIDAndPlatform(ctx context.Context, groupID int64, platform string) ([]Account, error) {
	r.reads++
	return r.publicBatchImageAccountRepo.ListSchedulableByGroupIDAndPlatform(ctx, groupID, platform)
}

type canvasBatchVertexProvider struct{ *publicBatchImageProvider }

func (p canvasBatchVertexProvider) SupportsAccount(account *Account) bool {
	return account.Type == AccountTypeServiceAccount
}

func TestBatchImageCanvasModels(t *testing.T) {
	ctx := context.Background()
	gid := int64(7)
	price := 0.4
	configured := func(accounts ...Account) (*BatchImagePublicService, BatchImageOwner, *Group) {
		svc, _, _, _, _ := newTestBatchImagePublicService(true)
		group := &Group{ID: gid, Status: StatusActive, Platform: PlatformGemini, AllowBatchImageGeneration: true, ImagePrice1K: &price}
		svc.GroupRepo = &publicBatchImageGroupRepo{groups: map[int64]*Group{gid: group}}
		svc.AccountRepo = &publicBatchImageAccountRepo{accounts: accounts}
		svc.ProviderRegistry = NewBatchImageProviderRegistry(NewGeminiAPIBatchImageProvider(nil))
		svc.Pricing = nil
		return svc, BatchImageOwner{UserID: 11, APIKeyID: 22, GroupID: &gid}, group
	}
	mapped := func(mapping map[string]any) Account {
		return testBatchImageMappedAccount(11, AccountTypeAPIKey, mapping)
	}
	ids := func(t *testing.T, svc *BatchImagePublicService, owner BatchImageOwner) []string {
		t.Helper()
		result, err := svc.ListCanvasModels(ctx, owner)
		require.NoError(t, err)
		require.NotNil(t, result.Data)
		names := make([]string, 0, len(result.Data))
		for _, model := range result.Data {
			names = append(names, model.ID)
		}
		return names
	}
	t.Run("explicit public configuration and group permission", func(t *testing.T) {
		svc, owner, group := configured(mapped(map[string]any{
			"studio": "gemini-secret-image", "blocked": "gemini-other-image", "gemini-3.1-*": "gemini-private-image",
			"gemini-blank-image": " ", "text": "gemini-text", "malformed": 12,
		}))
		require.Equal(t, []string{"blocked", "studio"}, ids(t, svc, owner))
		group.ModelAllowlist = GroupModelAllowlist{Enabled: true, Models: []string{
			"st*", "gemini-3.1-*", "gemini-3.1-group-image", "gemini-other-image", "missing", "wrong?",
		}}
		require.Equal(t, []string{"gemini-3.1-group-image", "studio"}, ids(t, svc, owner))
		group.ModelAllowlist = GroupModelAllowlist{Enabled: true}
		require.Empty(t, ids(t, svc, owner))
	})
	t.Run("requires explicit support from an eligible account", func(t *testing.T) {
		disabled := mapped(map[string]any{"unavailable": "gemini-private-image"})
		disabled.Schedulable = false
		missingKey := mapped(map[string]any{"missing-credentials": "gemini-private-image"})
		delete(missingKey.Credentials, "api_key")
		svc, owner, group := configured(disabled, missingKey, mapped(nil))
		group.ModelAllowlist = GroupModelAllowlist{Enabled: true, Models: []string{"gemini-other-image", "missing-credentials", "unavailable"}}
		require.Empty(t, ids(t, svc, owner))
	})
	t.Run("rejects fallback account mappings", func(t *testing.T) {
		google := testBatchImageAccount(22, AccountTypeOAuth)
		google.Credentials["oauth_type"] = "google_one"
		require.NotEmpty(t, google.GetModelMapping())
		svc, owner, _ := configured(google)
		// Force provider eligibility so this tests the source of listed names.
		svc.ProviderRegistry = NewBatchImageProviderRegistry(&publicBatchImageProvider{name: BatchImageProviderGeminiAPI})
		svc.Pricing = &fakeBatchImagePricingResolver{unitPrice: 1}
		require.Empty(t, ids(t, svc, owner))
	})
	t.Run("no cross group or ungrouped fallback", func(t *testing.T) {
		svc, owner, group := configured(mapped(map[string]any{"studio": "gemini-private-image"}))
		svc.Pricing = &fakeBatchImagePricingResolver{unitPrice: 1}
		require.Empty(t, ids(t, svc, testBatchImageOwner()))
		group.Status = StatusDisabled
		require.Empty(t, ids(t, svc, owner))
		group.AllowBatchImageGeneration = false
		_, err := svc.ListCanvasModels(ctx, owner)
		require.ErrorIs(t, err, ErrBatchImageGroupDisabled)
	})
	t.Run("rejects missing invalid and nonfinite prices but accepts configured zero", func(t *testing.T) {
		svc, owner, group := configured(mapped(map[string]any{"studio": "gemini-private-image", "unpriced": "gemini-other-image"}))
		group.ImagePrice1K = nil
		svc.Pricing = &fakeBatchImagePricingResolver{unitPrice: 0, missingModels: map[string]bool{"unpriced": true}}
		require.Equal(t, []string{"studio"}, ids(t, svc, owner))
		for _, value := range []float64{-1, math.NaN(), math.Inf(1)} {
			svc.Pricing = &fakeBatchImagePricingResolver{unitPrice: value}
			require.Empty(t, ids(t, svc, owner))
		}
		group.ImagePrice1K = new(float64)
		require.Equal(t, []string{"studio", "unpriced"}, ids(t, svc, owner))
	})
	t.Run("checks the first supported account instead of advertising a later mapping", func(t *testing.T) {
		valid := testBatchImageMappedAccount(21, AccountTypeAPIKey, map[string]any{"studio": "gemini-3-pro-image"})
		valid.Priority = 2
		for _, tc := range []struct {
			name       string
			mapping    map[string]any
			priority   int
			disabled   bool
			selectedID int64
			visible    bool
		}{
			{"empty", nil, 1, false, 42, false},
			{"wildcard text", map[string]any{"*": "gemini-2.5-flash"}, 1, false, 42, false},
			{"explicit text", map[string]any{"studio": "gemini-2.5-flash"}, 1, false, 42, false},
			{"wildcard image", map[string]any{"*": "gemini-2.5-flash-image"}, 1, false, 42, true},
			{"unrelated", map[string]any{"different": "gemini-2.5-flash"}, 1, false, 21, true},
			{"disabled", nil, 1, true, 21, true},
			{"lower priority", nil, 3, false, 21, true},
			{"equal priority lower ID first", nil, 2, false, 21, true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				other := testBatchImageMappedAccount(42, AccountTypeAPIKey, tc.mapping)
				other.Priority, other.Schedulable = tc.priority, !tc.disabled
				for _, order := range [][]Account{{valid, other}, {other, valid}} {
					svc, owner, group := configured(order...)
					_, selected, err := svc.selectProviderAndAccount(ctx, owner, "", "studio")
					require.NoError(t, err)
					require.Equal(t, tc.selectedID, selected.ID)
					for _, allow := range []bool{false, true} {
						group.ModelAllowlist = GroupModelAllowlist{Enabled: allow, Models: []string{"studio"}}
						if tc.visible {
							require.Equal(t, []string{"studio"}, ids(t, svc, owner))
						} else {
							require.Empty(t, ids(t, svc, owner))
						}
					}
					legacy, err := svc.ListModels(ctx, owner)
					require.NoError(t, err)
					require.Contains(t, legacy.Data, BatchImagePublicModel{ID: "studio", Object: "image.batch.model", Provider: BatchImageProviderGeminiAPI})
				}
			})
		}
	})
	t.Run("an image alias or fallback price cannot turn a text target into an image", func(t *testing.T) {
		svc, owner, group := configured(mapped(map[string]any{
			"gemini-public-image": "gemini-2.5-flash", "studio": "gemini-secret-image", "text": "gemini-text",
		}))
		svc.Pricing = &fakeBatchImagePricingResolver{unitPrice: 1}
		require.Equal(t, []string{"studio"}, ids(t, svc, owner))
		group.ImagePrice1K = nil
		require.Equal(t, []string{"studio"}, ids(t, svc, owner))
	})
	t.Run("provider order precedes account priority with one group read", func(t *testing.T) {
		api := testBatchImageMappedAccount(99, AccountTypeAPIKey, map[string]any{"studio": "gemini-api-image", "blocked": "gemini-2.5-flash"})
		vertex := testBatchImageMappedAccount(1, AccountTypeServiceAccount, map[string]any{
			"studio": "gemini-vertex-image", "blocked": "gemini-vertex-image", "only-vertex": "gemini-vertex-image",
		})
		svc, owner, _ := configured(vertex, api)
		reads := &canvasBatchAccountReads{publicBatchImageAccountRepo: svc.AccountRepo.(*publicBatchImageAccountRepo)}
		svc.AccountRepo = reads
		svc.ProviderRegistry = NewBatchImageProviderRegistry(NewGeminiAPIBatchImageProvider(nil),
			canvasBatchVertexProvider{&publicBatchImageProvider{name: BatchImageProviderVertex}})
		result, err := svc.ListCanvasModels(ctx, owner)
		require.NoError(t, err)
		require.Equal(t, []BatchImagePublicModel{
			{ID: "studio", Object: "image.batch.model", Provider: BatchImageProviderGeminiAPI},
			{ID: "only-vertex", Object: "image.batch.model", Provider: BatchImageProviderVertex},
		}, result.Data)
		require.Equal(t, 1, reads.reads)
	})
}
