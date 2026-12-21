//go:build unit

package service

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenAIMediaCatalogEligibility(t *testing.T) {
	for _, tc := range []struct {
		name                                                   string
		passthrough, embeddingsOnly, mixed, routedToText, want bool
	}{
		{name: "mapped public alias", want: true},
		{name: "passthrough ignores a stale mapping", passthrough: true},
		{name: "embeddings only", embeddingsOnly: true},
		{name: "verified route among different targets", mixed: true, want: true},
		{name: "explicit route excludes media account", mixed: true, routedToText: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			group := Group{ID: 7, Platform: PlatformOpenAI}
			if tc.routedToText {
				group.ModelRoutingEnabled = true
				group.ModelRouting = map[string][]int64{"public": {1}}
			}
			a := mediaTestAccount()
			a.GroupIDs = []int64{group.ID}
			a.Credentials["model_mapping"] = map[string]any{"public": AstraMediaModel}
			a.Extra["openai_passthrough"] = tc.passthrough
			if tc.embeddingsOnly {
				a.Credentials[openAIEndpointCapabilitiesCredentialKey] = []any{"embeddings"}
			}
			accounts := []Account{*a}
			if tc.mixed {
				peer := mediaTestAccount()
				peer.ID = 1
				peer.GroupIDs = a.GroupIDs
				peer.Credentials["model_mapping"] = map[string]any{"public": "text-only"}
				accounts = append([]Account{*peer}, accounts...)
			}
			plaza := newPlazaService(nil, []Group{group}, nil)
			plaza.accountRepo = plazaAccounts{accounts: accounts}
			groups, err := plaza.ListGroups(context.Background())
			require.NoError(t, err)
			require.Len(t, groups, 1)
			require.Len(t, groups[0].Models, 1)
			model := groups[0].Models[0]
			require.Equal(t, "public", model.Name)
			if tc.want {
				require.Equal(t, &OpenAIMediaCapabilities{Audio: true, HostedVideo: true}, model.MediaCapabilities)
			} else {
				require.Nil(t, model.MediaCapabilities)
			}
			svc := &OpenAIGatewayService{accountRepo: codexFallbackAccountRepo{accounts: accounts}}
			manifest, ok, err := svc.BuildGroupConfiguredCodexModelsManifest(context.Background(), &group, "")
			require.NoError(t, err)
			require.True(t, ok)
			models := decodeCodexManifestModels(t, manifest.Body)
			i := slices.IndexFunc(models, func(m map[string]any) bool { return m["slug"] == "public" })
			require.NotEqual(t, -1, i)
			if tc.want {
				require.Contains(t, models[i]["input_modalities"], "audio")
			} else {
				require.NotContains(t, models[i]["input_modalities"], "audio")
			}
		})
	}
}

func TestOpenAIMediaCatalogChannelMapping(t *testing.T) {
	group := Group{ID: 7, Platform: PlatformOpenAI, ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{"public"}}}
	a := mediaTestAccount()
	a.GroupIDs = []int64{group.ID}
	a.Credentials["model_mapping"] = map[string]any{"channel-target": AstraMediaModel}
	// Exact channel aliases display the target's quote while request admission
	// still checks the customer-facing model price.
	ch := plazaPricedChannel(1, "test", []int64{group.ID}, PlatformOpenAI, "channel-target")
	ch.ModelMapping = map[string]map[string]string{PlatformOpenAI: {"public": "channel-target"}}
	svc := &OpenAIGatewayService{accountRepo: codexFallbackAccountRepo{accounts: []Account{*a}}, channelService: newTestChannelService(makeStandardRepo(ch, map[int64]string{group.ID: PlatformOpenAI}))}
	gateway := &GatewayService{accountRepo: svc.accountRepo, channelService: svc.channelService}
	body, err := gateway.BuildCodexModelsManifestForGroup(context.Background(), &group, "", []string{"public"})
	require.NoError(t, err)
	require.Contains(t, decodeCodexManifestModels(t, body)[0]["input_modalities"], "audio")
	for _, build := range []func(context.Context, *Group, string) (*OpenAIModelsResponse, bool, error){svc.BuildGroupConfiguredCodexModelsManifest, svc.BuildLocalCodexModelsFallbackManifest} {
		manifest, ok, err := build(context.Background(), &group, "")
		require.NoError(t, err)
		require.True(t, ok)
		models := decodeCodexManifestModels(t, manifest.Body)
		require.Len(t, models, 1)
		require.Equal(t, "public", models[0]["slug"])
		require.Contains(t, models[0]["input_modalities"], "audio")
	}
	for _, priced := range []bool{false, true} {
		prices := map[string]*LiteLLMModelPricing{}
		if priced {
			prices["public"] = &LiteLLMModelPricing{InputCostPerToken: 3e-6, OutputCostPerToken: 1.5e-5, TokenPricePresence: completeTokenPricePresence()}
		}
		plaza := newPlazaServiceWithBilling([]Channel{ch}, []Group{group}, map[int64]string{group.ID: PlatformOpenAI}, newStubPricingServiceFromMap(prices))
		plaza.accountRepo = plazaAccounts{accounts: []Account{*a}}
		groups, err := plaza.ListGroups(context.Background())
		require.NoError(t, err)
		require.Len(t, groups, 1)
		require.Len(t, groups[0].Models, 1)
		model := groups[0].Models[0]
		require.Equal(t, "public", model.Name)
		require.Equal(t, !priced, model.ReferenceOnly)
		if priced {
			require.Equal(t, &OpenAIMediaCapabilities{Audio: true, HostedVideo: true}, model.MediaCapabilities)
		} else {
			require.Nil(t, model.MediaCapabilities)
		}
	}
}

func TestOpenAIMediaCatalogLiveOverride(t *testing.T) {
	for _, tc := range []struct {
		body  string
		audio bool
	}{
		{`{"models":[{"slug":"gpt-6.3-astra","input_modalities":["text","image"]}]}`, true},
		{`{"models":[{"slug":"gpt-6.3-astra","input_modalities":["text","image","audio"]}]}`, false},
	} {
		account := mediaTestAccount()
		account.Extra[OpenAIMediaCapabilitiesKey] = map[string]any{AstraMediaModel: map[string]any{"audio": tc.audio}}
		manifest := &OpenAIModelsResponse{Body: []byte(tc.body)}
		require.NoError(t, (&OpenAIGatewayService{}).CompleteAPIKeyCodexModelsManifestForClient(manifest, account))
		model := decodeCodexManifestModels(t, manifest.Body)[0]
		if tc.audio {
			require.Equal(t, []any{"text", "image", "audio"}, model["input_modalities"])
		} else {
			require.Equal(t, []any{"text", "image"}, model["input_modalities"])
		}
	}
}

func TestOpenAIMediaCatalogMergeAlias(t *testing.T) {
	group := Group{ID: 7, Platform: PlatformOpenAI}
	a := mediaTestAccount()
	a.Credentials["model_mapping"] = map[string]any{"public": AstraMediaModel}
	svc := &OpenAIGatewayService{accountRepo: codexFallbackAccountRepo{accounts: []Account{*a}}}
	manifest := &OpenAIModelsResponse{Body: []byte(`{"models":[]}`)}
	require.NoError(t, svc.MergeGroupConfiguredCodexModels(context.Background(), &group, manifest, ""))
	models := decodeCodexManifestModels(t, manifest.Body)
	require.Len(t, models, 1)
	require.Equal(t, "public", models[0]["slug"])
	require.Contains(t, models[0]["input_modalities"], "audio")
}
