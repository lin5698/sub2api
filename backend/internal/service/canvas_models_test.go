//go:build unit

package service

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/stretchr/testify/require"
)

type canvasAccountRepo struct {
	AccountRepository
	groupID    int64
	rows       []Account
	configured []Account
	scans      *int
	err        error
}

func (r canvasAccountRepo) ListSchedulableByGroupID(_ context.Context, groupID int64) ([]Account, error) {
	if groupID != r.groupID {
		return nil, errors.New("unexpected group")
	}
	return r.rows, r.err
}

func (r canvasAccountRepo) ListModelAvailabilityCandidates(_ context.Context, groupID *int64, platforms []string, includeGrouped bool) ([]Account, error) {
	if groupID == nil || *groupID != r.groupID || includeGrouped || !slices.Equal(platforms, compositeOwnershipQueryPlatforms()) {
		return nil, errors.New("unexpected ownership scope")
	}
	if r.scans != nil {
		*r.scans++
	}
	if r.configured != nil {
		return r.configured, r.err
	}
	return r.rows, r.err
}

func canvasAccount(platform string, mappings map[string]any) Account {
	return Account{ID: 1, Platform: platform, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Credentials: map[string]any{"model_mapping": mappings}}
}

func canvasKey(platform string) *APIKey {
	group := &Group{ID: 73, Platform: platform, Status: StatusActive, AllowImageGeneration: true, RateMultiplier: 1, ImageRateMultiplier: 1, VideoRateMultiplier: 1}
	return &APIKey{ID: 11, UserID: 55, Status: StatusActive, GroupID: &group.ID, Group: group}
}

func canvasServices(key *APIKey, accounts []Account, channels ...Channel) (*GatewayService, *OpenAIGatewayService) {
	pl := newPlazaServiceWithBilling(channels, []Group{*key.Group}, map[int64]string{key.Group.ID: key.Group.Platform}, nil)
	repo := canvasAccountRepo{groupID: key.Group.ID, rows: accounts}
	gateway := &GatewayService{accountRepo: repo, channelService: pl.resolver.channelService, resolver: pl.resolver, billingService: pl.billingService}
	openAI := &OpenAIGatewayService{accountRepo: repo, channelService: pl.resolver.channelService, resolver: pl.resolver, billingService: pl.billingService}
	return gateway, openAI
}

func TestCanvasModelsRequiresAnAllowedRoutableImageWithAPrice(t *testing.T) {
	key := canvasKey(PlatformOpenAI)
	group := key.Group
	group.ModelAllowlist = GroupModelAllowlist{Enabled: true, Models: []string{"gpt-image-atlas", "gpt-image-no-account", "gpt-image-unpriced", "text-only"}}
	group.ModelPricing = []ChannelModelPricing{{Platform: PlatformOpenAI, Models: []string{"gpt-image-atlas", "gpt-image-no-account", "gpt-image-private", "text-only"}, BillingMode: BillingModeImage, PerRequestPrice: testPtrFloat64(.24)}}
	acc := canvasAccount(PlatformOpenAI, map[string]any{"gpt-image-atlas": "gpt-image-2", "gpt-image-private": "gpt-image-2", "gpt-image-unpriced": "gpt-image-2", "text-only": "text-only"})
	acc.Extra = map[string]any{AccountExtraOpenAIImageSizeTiers: []string{"2K"}}
	gw, openAI := canvasServices(key, []Account{acc})
	got, err := gw.CanvasModels(context.Background(), key, openAI)
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, "gpt-image-atlas", got[0].Name)
	require.Equal(t, PlatformOpenAI, got[0].Platform)
	require.Equal(t, BillingModeImage, got[0].Pricing.BillingMode)
	require.Len(t, got[0].Pricing.Intervals, 1)
	require.Equal(t, "2K", got[0].Pricing.Intervals[0].TierLabel)
	require.Equal(t, .24, *got[0].Pricing.Intervals[0].PerRequestPrice)
	require.Nil(t, got[0].Pricing.PerRequestPrice, "a default price must not advertise blocked size tiers")
	require.Empty(t, group.ModelPricing[0].Intervals, "do not mutate cached pricing")
}

func TestCanvasModelsSkipsUnconfiguredModelsAndDefaultPrices(t *testing.T) {
	for _, platform := range []string{PlatformGrok, PlatformOpenAI, PlatformGemini} {
		t.Run(platform, func(t *testing.T) {
			key := canvasKey(platform)
			key.Group.ImagePrice1K = testPtrFloat64(.12)
			key.Group.VideoPrice480P = testPtrFloat64(.15)
			gw, oai := canvasServices(key, []Account{canvasAccount(platform, nil)})
			models, err := gw.CanvasModels(context.Background(), key, oai)
			require.NoError(t, err)
			require.Empty(t, models)
		})
	}
	key := canvasKey(PlatformGrok)
	gw, oai := canvasServices(key, []Account{canvasAccount(PlatformGrok, map[string]any{"grok-imagine-video": "grok-imagine-video", "grok-imagine-image": "grok-imagine-image"})})
	models, err := gw.CanvasModels(context.Background(), key, oai)
	require.NoError(t, err)
	require.Empty(t, models, "bundled Grok rates are not group configuration")
}

func TestCanvasModelsCombinesExplicitGroupAndChannelTiersWithoutLeakingOtherPlatforms(t *testing.T) {
	key := canvasKey(PlatformOpenAI)
	key.Group.ImagePrice1K = testPtrFloat64(0)
	key.Group.ModelAllowlist = GroupModelAllowlist{Enabled: true, Models: []string{"gpt-image-*"}}
	ch := Channel{ID: 1, Status: StatusActive, GroupIDs: []int64{key.Group.ID}, RestrictModels: true,
		BillingModelSource: BillingModelSourceChannelMapped,
		ModelMapping:       map[string]map[string]string{PlatformOpenAI: {"gpt-image-user": "gpt-image-billed"}},
		ModelPricing: []ChannelModelPricing{
			{Platform: PlatformOpenAI, Models: []string{"gpt-image-billed"}, BillingMode: BillingModeImage, Intervals: []PricingInterval{{TierLabel: "1K", PerRequestPrice: testPtrFloat64(.07)}, {TierLabel: "4K", PerRequestPrice: testPtrFloat64(.33)}}},
			{Platform: PlatformGemini, Models: []string{"gpt-image-foreign"}, BillingMode: BillingModeImage, PerRequestPrice: testPtrFloat64(.50)},
		},
	}
	acc := canvasAccount(PlatformOpenAI, map[string]any{"gpt-image-user": "gpt-image-2", "gpt-image-denied": "gpt-image-2", "gpt-image-foreign": "gpt-image-2"})
	gw, oai := canvasServices(key, []Account{acc}, ch)
	models, err := gw.CanvasModels(context.Background(), key, oai)
	require.NoError(t, err)
	require.Len(t, models, 1)
	require.Equal(t, "gpt-image-user", models[0].Name)
	tiers := models[0].Pricing.Intervals
	require.Len(t, tiers, 2)
	require.Equal(t, "1K", tiers[0].TierLabel)
	require.Zero(t, *tiers[0].PerRequestPrice)
	require.Equal(t, "4K", tiers[1].TierLabel)
	require.Equal(t, .33, *tiers[1].PerRequestPrice)
}

func TestCanvasModelsRejectsIneligibleKeysAndAccounts(t *testing.T) {
	key := canvasKey(PlatformOpenAI)
	key.Group.ImagePrice1K = testPtrFloat64(.16)
	acc := canvasAccount(PlatformOpenAI, map[string]any{"gpt-image-company": "gpt-image-2"})
	gw, oai := canvasServices(key, []Account{acc})
	models, err := gw.CanvasModels(context.Background(), key, oai)
	require.NoError(t, err)
	require.Len(t, models, 1)
	require.Len(t, models[0].Pricing.Intervals, 1)
	for _, mutate := range []func(*APIKey, *Account){
		func(k *APIKey, _ *Account) { k.GroupID = nil },
		func(k *APIKey, _ *Account) { k.Group.ID++ },
		func(k *APIKey, _ *Account) { k.Status = "disabled" },
		func(k *APIKey, _ *Account) { k.Quota, k.QuotaUsed = 5, 5 },
		func(k *APIKey, _ *Account) { k.Group.Status = "disabled" },
		func(k *APIKey, _ *Account) { k.Group.AllowImageGeneration = false },
		func(k *APIKey, _ *Account) { k.Group.RequirePrivacySet = true },
		func(_ *APIKey, a *Account) { a.Schedulable = false },
		func(_ *APIKey, a *Account) { a.Platform = PlatformGemini },
	} {
		k := canvasKey(PlatformOpenAI)
		k.Group.ImagePrice1K = testPtrFloat64(.16)
		id := k.Group.ID
		k.GroupID = &id
		a := acc
		mutate(k, &a)
		gw, oai = canvasServices(k, []Account{a})
		got, err := gw.CanvasModels(context.Background(), k, oai)
		require.NoError(t, err)
		require.Empty(t, got)
	}
	dbError := errors.New("account list unavailable")
	gw.accountRepo = canvasAccountRepo{groupID: key.Group.ID, err: dbError}
	_, err = gw.CanvasModels(context.Background(), key, oai)
	require.ErrorIs(t, err, dbError)
}

func TestCanvasModelsCompositeRouteAndGeminiAlias(t *testing.T) {
	key := canvasKey(PlatformComposite)
	key.Group.ImagePrice2K = testPtrFloat64(.23)
	key.Group.ModelAllowlist = GroupModelAllowlist{Enabled: true, Models: []string{"illustrator", "photo-gemini", "only-chat"}}
	gw, oai := canvasServices(key, []Account{
		canvasAccount(PlatformOpenAI, map[string]any{"gpt-image-2": "gpt-image-2"}),
		canvasAccount(PlatformGemini, map[string]any{"photo-gemini": "gemini-3-pro-image-preview"}),
	})
	gw.compositeResolver = NewCompositeRouteResolver(compositeRouteRepoStub{routes: []CompositeModelRoute{
		{GroupID: key.Group.ID, Enabled: true, Endpoint: CompositeRouteEndpointImages, MatchType: CompositeRouteMatchExact, PublicModel: "illustrator", UpstreamModel: "gpt-image-2", TargetPlatform: PlatformOpenAI},
		{GroupID: key.Group.ID, Enabled: true, Endpoint: CompositeRouteEndpointResponses, MatchType: CompositeRouteMatchExact, PublicModel: "only-chat", UpstreamModel: "gpt-image-2", TargetPlatform: PlatformOpenAI},
	}})
	models, err := gw.CanvasModels(context.Background(), key, oai)
	require.NoError(t, err)
	require.Len(t, models, 2)
	byName := plazaModelsByName(models)
	require.Equal(t, PlatformOpenAI, byName["illustrator"].Platform)
	require.Equal(t, PlatformGemini, byName["photo-gemini"].Platform)
}

func TestCanvasModelsGrokRequiresReal480pTariffAndEligibleAccount(t *testing.T) {
	key := canvasKey(PlatformGrok)
	model := "grok-imagine-video"
	acc := canvasAccount(PlatformGrok, map[string]any{model: model})
	key.Group.VideoModelPrices = map[string]map[string]float64{model: {"720p": .17}}
	gw, oai := canvasServices(key, []Account{acc})
	got, err := gw.CanvasModels(context.Background(), key, oai)
	require.NoError(t, err)
	require.Empty(t, got)
	key.Group.VideoModelPrices[model]["480p"] = 0
	got, err = gw.CanvasModels(context.Background(), key, oai)
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, model, got[0].Name)
	require.Equal(t, BillingModeVideo, got[0].Pricing.BillingMode)
	require.Len(t, got[0].Pricing.Intervals, 1)
	require.Equal(t, "480p", got[0].Pricing.Intervals[0].TierLabel)
	require.Zero(t, *got[0].Pricing.Intervals[0].PerRequestPrice)
	acc.Type = AccountTypeOAuth
	gw, oai = canvasServices(key, []Account{acc})
	got, err = gw.CanvasModels(context.Background(), key, oai)
	require.NoError(t, err)
	require.Empty(t, got, "never probe an OAuth account with no billing evidence")
}

func TestCanvasModelsUnionsRoutableTiersWithoutModelCooldown(t *testing.T) {
	key := canvasKey(PlatformOpenAI)
	key.Group.ModelPricing = []ChannelModelPricing{{Platform: PlatformOpenAI, Models: []string{"gpt-image-*"}, BillingMode: BillingModeImage, PerRequestPrice: testPtrFloat64(.06)}}
	var accounts []Account
	for i, tier := range []string{"4K", "1K", "2K"} {
		a := canvasAccount(PlatformOpenAI, map[string]any{"gpt-image-client": "gpt-image-2"})
		a.ID = int64(i + 1)
		a.Extra = map[string]any{AccountExtraOpenAIImageSizeTiers: []string{tier}}
		if tier == "2K" {
			a.Extra[modelRateLimitsKey] = map[string]any{"gpt-image-2": map[string]any{"rate_limit_reset_at": time.Now().Add(time.Hour).Format(time.RFC3339)}}
		}
		accounts = append(accounts, a)
	}
	gw, oai := canvasServices(key, accounts)
	models, err := gw.CanvasModels(context.Background(), key, oai)
	require.NoError(t, err)
	require.Len(t, models, 1)
	require.Len(t, models[0].Pricing.Intervals, 2)
	require.Equal(t, "1K", models[0].Pricing.Intervals[0].TierLabel)
	require.Equal(t, "4K", models[0].Pricing.Intervals[1].TierLabel)
}

func TestCanvasModelsUpstreamRestrictionsAndPricingUseSameAccount(t *testing.T) {
	key := canvasKey(PlatformOpenAI)
	key.Group.ModelAllowlist = GroupModelAllowlist{Enabled: true, Models: []string{"gpt-image-user"}}
	ch := Channel{ID: 1, Status: StatusActive, GroupIDs: []int64{key.Group.ID}, RestrictModels: true, BillingModelSource: BillingModelSourceUpstream,
		ModelPricing: []ChannelModelPricing{{Platform: PlatformOpenAI, Models: []string{"gpt-image-permitted"}, BillingMode: BillingModeImage, PerRequestPrice: testPtrFloat64(.07)}}}
	a := canvasAccount(PlatformOpenAI, map[string]any{"gpt-image-user": "gpt-image-permitted"})
	a.Extra = map[string]any{AccountExtraOpenAIImageSizeTiers: []string{"2K"}}
	b := canvasAccount(PlatformOpenAI, map[string]any{"gpt-image-user": "gpt-image-denied"})
	gw, oai := canvasServices(key, []Account{b, a}, ch)
	models, err := gw.CanvasModels(context.Background(), key, oai)
	require.NoError(t, err)
	require.Len(t, models, 1)
	require.Equal(t, "gpt-image-user", models[0].Name)
	require.Equal(t, []string{"gpt-image-user"}, models[0].Pricing.Models)
	require.Len(t, models[0].Pricing.Intervals, 1)
	require.Equal(t, "2K", models[0].Pricing.Intervals[0].TierLabel)
	require.Equal(t, .07, *models[0].Pricing.Intervals[0].PerRequestPrice)
}

func TestCanvasModelsGrokUsesAliasAndOnlyConfiguredVideoUnits(t *testing.T) {
	key := canvasKey(PlatformGrok)
	acc := canvasAccount(PlatformGrok, map[string]any{"custom-clip": "grok-imagine-video", "custom-image": "grok-imagine-image", "grok-text": "grok-4"})
	key.Group.VideoPricePlans = map[string]domain.VideoPricePlan{"custom-clip": {Mode: domain.VideoBillingModePerSecond, PerSecondPrices: map[string]float64{"480p": .029}}}
	key.Group.ImagePrice1K = testPtrFloat64(.045)
	gw, oai := canvasServices(key, []Account{acc})
	models, err := gw.CanvasModels(context.Background(), key, oai)
	require.NoError(t, err)
	require.Len(t, models, 2)
	require.Equal(t, "custom-clip", models[0].Name)
	require.Equal(t, .029, *models[0].Pricing.Intervals[0].PerRequestPrice)
	require.Equal(t, "custom-image", models[1].Name)
	require.Equal(t, .045, *models[1].Pricing.Intervals[0].PerRequestPrice)
	key.Group.VideoPricePlans["custom-clip"] = domain.VideoPricePlan{Mode: domain.VideoBillingModePerRequest, PerRequestPrice: testPtrFloat64(.02)}
	models, err = gw.CanvasModels(context.Background(), key, oai)
	require.NoError(t, err)
	require.Len(t, models, 1)
	require.Equal(t, "custom-image", models[0].Name)
}

func TestCanvasModelsNoUnknownOrInvalidTiers(t *testing.T) {
	key := canvasKey(PlatformGemini)
	key.Group.ModelPricing = []ChannelModelPricing{
		{Platform: PlatformGemini, Models: []string{"empty"}, BillingMode: BillingModeImage},
		{Platform: PlatformGemini, Models: []string{"negative"}, BillingMode: BillingModeImage, PerRequestPrice: testPtrFloat64(-1)},
		{Platform: PlatformGemini, Models: []string{"incorrect-case"}, BillingMode: BillingModeImage, Intervals: []PricingInterval{{TierLabel: "2k", PerRequestPrice: testPtrFloat64(.08)}}},
		{Platform: PlatformGemini, Models: []string{"unknown"}, BillingMode: BillingModeImage, Intervals: []PricingInterval{{TierLabel: "unspecified", PerRequestPrice: testPtrFloat64(.06)}}},
		{Platform: PlatformGemini, Models: []string{"token"}, BillingMode: BillingModeToken, InputPrice: testPtrFloat64(.01)},
		{Platform: PlatformGemini, Models: []string{"video"}, BillingMode: BillingModeVideo, PerRequestPrice: testPtrFloat64(.06)},
		{Platform: PlatformGemini, Models: []string{"free-image"}, BillingMode: BillingModeImage, Intervals: []PricingInterval{{TierLabel: "2K", PerRequestPrice: testPtrFloat64(0)}}},
	}
	gw, oai := canvasServices(key, []Account{canvasAccount(PlatformGemini, map[string]any{"*": "gemini-3-pro-image"})})
	models, err := gw.CanvasModels(context.Background(), key, oai)
	require.NoError(t, err)
	require.Len(t, models, 1)
	require.Equal(t, "free-image", models[0].Name)
	require.Len(t, models[0].Pricing.Intervals, 1)
	require.Zero(t, *models[0].Pricing.Intervals[0].PerRequestPrice)
}

func TestCanvasModelsDoesNotAdvertiseIncompatibleMediaRequests(t *testing.T) {
	key := canvasKey(PlatformGrok)
	key.Group.VideoPrice480P = testPtrFloat64(.03)
	key.Group.ModelPricing = []ChannelModelPricing{{Platform: PlatformGrok, Models: []string{"future-clip"}, BillingMode: BillingModeVideo, PerRequestPrice: testPtrFloat64(.01)}}
	gw, oai := canvasServices(key, []Account{canvasAccount(PlatformGrok, map[string]any{"requires-image": "grok-imagine-video-1.5", "future-clip": "private-clip-v3"})})
	models, err := gw.CanvasModels(context.Background(), key, oai)
	require.NoError(t, err)
	require.Len(t, models, 1, "the canvas sends a text prompt and cannot supply the mandatory image for Grok 1.5")
	require.Equal(t, "future-clip", models[0].Name)
	require.Equal(t, .01, *models[0].Pricing.Intervals[0].PerRequestPrice)

	key = canvasKey(PlatformOpenAI)
	key.Group.ImagePrice1K = testPtrFloat64(.15)
	a := canvasAccount(PlatformOpenAI, map[string]any{"gpt-image-wrong-protocol": "gemini-3-pro-image", "gpt-image-text-only": "gpt-5"})
	a.Type = AccountTypeOAuth
	gw, oai = canvasServices(key, []Account{a})
	models, err = gw.CanvasModels(context.Background(), key, oai)
	require.NoError(t, err)
	require.Empty(t, models, "forwarding rejects a Gemini model on OpenAI OAuth and a non-image mapping")
}

func TestCanvasModelsCompositeDoesNotGuessPlatformOrVideoRoute(t *testing.T) {
	key := canvasKey(PlatformComposite)
	key.Group.VideoPrice480P = testPtrFloat64(.08)
	key.Group.ImagePrice1K = testPtrFloat64(.09)
	key.Group.ModelAllowlist = GroupModelAllowlist{Enabled: true, Models: []string{"gpt-image-multiple", "image-endpoint-only", "video-public"}}
	gw, oai := canvasServices(key, []Account{
		canvasAccount(PlatformOpenAI, map[string]any{"gpt-image-multiple": "gpt-image-2"}),
		canvasAccount(PlatformGemini, map[string]any{"gpt-image-multiple": "gemini-3-pro-image"}),
		canvasAccount(PlatformGrok, map[string]any{"grok-imagine-video": "grok-imagine-video"}),
	})
	gw.compositeResolver = NewCompositeRouteResolver(compositeRouteRepoStub{routes: []CompositeModelRoute{
		{GroupID: key.Group.ID, Enabled: true, Endpoint: CompositeRouteEndpointImages, MatchType: CompositeRouteMatchExact, PublicModel: "image-endpoint-only", UpstreamModel: "grok-imagine-video", TargetPlatform: PlatformGrok},
		{GroupID: key.Group.ID, Enabled: true, Endpoint: CompositeRouteEndpointAny, MatchType: CompositeRouteMatchExact, PublicModel: "video-public", UpstreamModel: "grok-imagine-video", TargetPlatform: PlatformGrok},
	}})
	models, err := gw.CanvasModels(context.Background(), key, oai)
	require.NoError(t, err)
	require.Len(t, models, 1)
	require.Equal(t, "video-public", models[0].Name)
	require.Equal(t, PlatformGrok, models[0].Platform)
	require.Equal(t, BillingModeVideo, models[0].Pricing.BillingMode)
}

func TestCanvasModelsRequiresVideoPriceOnTheResolvedPlatform(t *testing.T) {
	key := canvasKey(PlatformComposite)
	key.Group.ModelPricing = []ChannelModelPricing{{Platform: PlatformGemini, Models: []string{"grok-imagine-video"}, BillingMode: BillingModeVideo, PerRequestPrice: testPtrFloat64(.06)}}
	gw, oai := canvasServices(key, []Account{canvasAccount(PlatformGrok, map[string]any{"grok-imagine-video": "grok-imagine-video"})})
	models, err := gw.CanvasModels(context.Background(), key, oai)
	require.NoError(t, err)
	require.Empty(t, models)
	key.Group.ModelPricing[0].Platform = PlatformGrok
	models, err = gw.CanvasModels(context.Background(), key, oai)
	require.NoError(t, err)
	require.Len(t, models, 1)
	require.Equal(t, .06, *models[0].Pricing.Intervals[0].PerRequestPrice)
}

func TestCanvasModelsCompositeClaimTierLimitsAccountSizes(t *testing.T) {
	const model = "gpt-image-public"
	key := canvasKey(PlatformComposite)
	key.Group.ModelPricing = []ChannelModelPricing{{Platform: PlatformOpenAI, Models: []string{model}, BillingMode: BillingModeImage, PerRequestPrice: testPtrFloat64(.20)}}
	strong := canvasAccount(PlatformOpenAI, map[string]any{model: "gpt-image-2"})
	strong.Extra = map[string]any{AccountExtraOpenAIImageSizeTiers: []string{"1K"}}
	weak := canvasAccount(PlatformOpenAI, map[string]any{"gpt-image-*": "gpt-image-2"})
	weak.ID = 2
	weak.Extra = map[string]any{AccountExtraOpenAIImageSizeTiers: []string{"4K"}}
	for _, tt := range []struct {
		name     string
		accounts []Account
		want     []string
		explicit bool
	}{
		{"exact claim excludes wildcard", []Account{strong, weak}, []string{"1K"}, false},
		{"account order does not change tier", []Account{weak, strong}, []string{"1K"}, false},
		{"wildcard fallback", []Account{weak}, []string{"4K"}, false},
		{"explicit platform route is not an ownership decision", []Account{strong, weak}, []string{"1K", "4K"}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			gw, oai := canvasServices(key, tt.accounts)
			if tt.explicit {
				gw.compositeResolver = NewCompositeRouteResolver(compositeRouteRepoStub{routes: []CompositeModelRoute{{GroupID: key.Group.ID, Enabled: true, PublicModel: model, TargetPlatform: PlatformOpenAI, Endpoint: CompositeRouteEndpointImages, MatchType: CompositeRouteMatchExact}}})
			}
			got, err := gw.CanvasModels(context.Background(), key, oai)
			require.NoError(t, err)
			require.Len(t, got, 1)
			var labels []string
			for _, tier := range got[0].Pricing.Intervals {
				labels = append(labels, tier.TierLabel)
			}
			require.Equal(t, tt.want, labels)
		})
	}
}

func TestCanvasModelsCompositeUsesConfiguredOwnershipDuringCooldown(t *testing.T) {
	const claimed = "gpt-image-claimed"
	const available = "gpt-image-available"
	key := canvasKey(PlatformComposite)
	key.Group.ModelAllowlist = GroupModelAllowlist{Enabled: true, Models: []string{claimed, available}}
	key.Group.ImagePrice1K = testPtrFloat64(.09)
	weak := canvasAccount(PlatformOpenAI, map[string]any{"gpt-image-*": "gpt-image-2"})
	for _, platform := range []string{PlatformOpenAI, PlatformGemini} {
		t.Run(platform, func(t *testing.T) {
			strong := canvasAccount(platform, map[string]any{claimed: "gemini-3-pro-image"})
			if platform == PlatformOpenAI {
				strong.Credentials["model_mapping"] = map[string]any{claimed: "gpt-image-2"}
			}
			strong.ID = 2
			reset := time.Now().Add(time.Hour)
			strong.RateLimitResetAt = &reset
			scans := 0
			gw, oai := canvasServices(key, []Account{weak})
			gw.accountRepo = canvasAccountRepo{groupID: key.Group.ID, rows: []Account{weak}, configured: []Account{strong, weak}, scans: &scans}
			got, err := gw.CanvasModels(context.Background(), key, oai)
			require.NoError(t, err)
			require.Len(t, got, 1, "the wildcard cannot take over a cooling exact claim")
			require.Equal(t, available, got[0].Name)
			require.Equal(t, 1, scans, "all model names must share the group ownership snapshot")
		})
	}
}

func TestCanvasModelsGeminiSchedulesChannelTargetWithPublicAllowlist(t *testing.T) {
	const public, target = "studio-x7", "gemini-3-pro-image"
	for _, tt := range []struct {
		name, accountModel, restrictedPrice string
		cooling, want                       bool
	}{
		{"target account", target, "", false, true},
		{"original account cannot serve target", public, "", false, false},
		{"scheduled target is cooling", target, "", true, false},
		{"requested billing still restricts scheduled target", target, public, false, false},
		{"restriction allows scheduled target", target, target, false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			key := canvasKey(PlatformGemini)
			key.Group.ModelAllowlist = GroupModelAllowlist{Enabled: true, Models: []string{public}}
			key.Group.ImagePrice1K = testPtrFloat64(.21)
			ch := Channel{ID: 1, Status: StatusActive, GroupIDs: []int64{key.Group.ID}, BillingModelSource: BillingModelSourceChannelMapped, ModelMapping: map[string]map[string]string{PlatformGemini: {public: target}}}
			if tt.restrictedPrice != "" {
				ch.RestrictModels = true
				ch.BillingModelSource = BillingModelSourceRequested
				ch.ModelPricing = []ChannelModelPricing{{Platform: PlatformGemini, Models: []string{tt.restrictedPrice}, BillingMode: BillingModeImage, PerRequestPrice: testPtrFloat64(.2)}}
				key.Group.ModelPricing = []ChannelModelPricing{{Platform: PlatformGemini, Models: []string{public}, BillingMode: BillingModeImage, PerRequestPrice: testPtrFloat64(.2)}}
			}
			a := canvasAccount(PlatformGemini, map[string]any{tt.accountModel: tt.accountModel})
			if tt.cooling {
				a.Extra = map[string]any{modelRateLimitsKey: map[string]any{target: map[string]any{"rate_limit_reset_at": time.Now().Add(time.Hour).Format(time.RFC3339)}}}
			}
			gw, oai := canvasServices(key, []Account{a}, ch)
			ctx := context.Background()
			mapping, _ := gw.ResolveChannelMappingAndRestrict(ctx, key.GroupID, public)
			require.Equal(t, target, mapping.MappedModel)
			require.Equal(t, tt.want, !gw.checkChannelPricingRestriction(ctx, key.GroupID, target) && gw.isModelSupportedByAccountWithContext(ctx, &a, target) && a.IsSchedulableForModelWithContext(ctx, target))
			models, err := gw.CanvasModels(ctx, key, oai)
			require.NoError(t, err)
			if !tt.want {
				require.Empty(t, models)
				return
			}
			require.Len(t, models, 1)
			require.Equal(t, public, models[0].Name)
			require.Equal(t, .21, *models[0].Pricing.Intervals[0].PerRequestPrice)
		})
	}
}

func TestCanvasModelsGeminiAccountAliasRequiresLockedBilling(t *testing.T) {
	const public, target = "studio-x7", "gemini-3-pro-image"
	for _, explicit := range []bool{false, true} {
		name := "group tiers alone cannot price public model"
		if explicit {
			name = "explicit public image card"
		}
		t.Run(name, func(t *testing.T) {
			key := canvasKey(PlatformGemini)
			key.Group.ImagePrice1K = testPtrFloat64(.35)
			if explicit {
				key.Group.ModelPricing = []ChannelModelPricing{{Platform: PlatformGemini, Models: []string{public}, BillingMode: BillingModeImage, PerRequestPrice: testPtrFloat64(.35)}}
			}
			gw, oai := canvasServices(key, []Account{canvasAccount(PlatformGemini, map[string]any{public: target})})
			req := InflightEstimateRequest{Model: public, Kind: InflightEstimateToken}
			locked, _, err := gw.PrepareRequestBilling(context.Background(), key, req)
			require.NoError(t, err)
			err = gw.ValidateRequestPricing(locked, key, req)
			if explicit {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, ErrModelPricingUnavailable)
			}
			models, err := gw.CanvasModels(context.Background(), key, oai)
			require.NoError(t, err)
			if !explicit {
				require.Empty(t, models)
				return
			}
			require.Len(t, models, 1)
			require.Equal(t, public, models[0].Name)
		})
	}
}

func TestCanvasModelsGeminiRequiresSafeURLModels(t *testing.T) {
	const target = "gemini-3-pro-image"
	key := canvasKey(PlatformGemini)
	key.Group.ModelPricing = []ChannelModelPricing{{Platform: PlatformGemini, Models: []string{"brand/illustrator", "unsafe-target", "valid"}, BillingMode: BillingModeImage, PerRequestPrice: testPtrFloat64(.05)}}
	gw, oai := canvasServices(key, []Account{canvasAccount(PlatformGemini, map[string]any{"brand/illustrator": target, "unsafe-target": "brand/invalid", "valid": target})})
	models, err := gw.CanvasModels(context.Background(), key, oai)
	require.NoError(t, err)
	require.Len(t, models, 1)
	require.Equal(t, "valid", models[0].Name)
}

func TestCanvasModelsVideoAliasCanComeFromGroupTariff(t *testing.T) {
	for _, tt := range []struct {
		label, alias, upstream, tier string
		legacy, want                 bool
	}{
		{"price plan", "studio-clip", "grok-imagine-video", "480p", false, true},
		{"model prices", "studio-clip", "grok-imagine-video", "480p", true, true},
		{"wrong resolution", "studio-clip", "grok-imagine-video", "720p", true, false},
		{"image mapping", "studio-clip", "grok-imagine-image", "480p", false, false},
		{"text mapping", "studio-clip", "grok-4", "480p", false, false},
		{"input image required", "studio-clip", "grok-imagine-video-1.5", "480p", true, false},
		{"other provider family", "seedance", "grok-imagine-video", "480p", false, false},
		{"wildcard is not a name", "studio-*", "grok-imagine-video", "480p", false, false},
	} {
		t.Run(tt.label, func(t *testing.T) {
			key := canvasKey(PlatformGrok)
			if tt.legacy {
				key.Group.VideoModelPrices = map[string]map[string]float64{tt.alias: {tt.tier: .04}}
			} else {
				key.Group.VideoPricePlans = map[string]domain.VideoPricePlan{tt.alias: {Mode: domain.VideoBillingModePerSecond, PerSecondPrices: map[string]float64{tt.tier: .04}}}
			}
			key.Group.ImagePrice1K = testPtrFloat64(.23)
			a := canvasAccount(PlatformGrok, map[string]any{"studio-*": tt.upstream, "seed*": tt.upstream})
			gw, oai := canvasServices(key, []Account{a})
			if tt.want {
				require.Equal(t, tt.upstream, a.GetMappedModel(tt.alias))
				plan, _, _, err := oai.resolveVideoTariff(context.Background(), key, tt.alias, VideoBillingResolution480P)
				require.NoError(t, err)
				require.NotNil(t, plan)
				require.Equal(t, .04, plan.PerSecondPrices[VideoBillingResolution480P])
			}
			got, err := gw.CanvasModels(context.Background(), key, oai)
			require.NoError(t, err)
			if !tt.want {
				require.Empty(t, got)
				return
			}
			require.Len(t, got, 1)
			require.Equal(t, tt.alias, got[0].Name)
			require.Equal(t, BillingModeVideo, got[0].Pricing.BillingMode)
			require.Equal(t, .04, *got[0].Pricing.Intervals[0].PerRequestPrice)
		})
	}
}

func TestCanvasModelsGrokAllScheduledAccountsMustSupportTextVideo(t *testing.T) {
	const model = "film"
	key := canvasKey(PlatformGrok)
	key.Group.VideoPricePlans = map[string]domain.VideoPricePlan{model: {Mode: domain.VideoBillingModePerSecond, PerSecondPrices: map[string]float64{"480p": .08}}}
	good := canvasAccount(PlatformGrok, map[string]any{model: "grok-imagine-video"})
	for _, other := range []string{"grok-imagine-video-1.5", "grok-imagine-image"} {
		t.Run(other, func(t *testing.T) {
			bad := canvasAccount(PlatformGrok, map[string]any{model: other})
			bad.ID = 2
			for _, accounts := range [][]Account{{bad, good}, {good, bad}} {
				gw, oai := canvasServices(key, accounts)
				got, err := gw.CanvasModels(context.Background(), key, oai)
				require.NoError(t, err)
				require.Empty(t, got)
			}
			reset := time.Now().Add(time.Hour)
			bad.RateLimitResetAt = &reset
			gw, oai := canvasServices(key, []Account{bad, good})
			got, err := gw.CanvasModels(context.Background(), key, oai)
			require.NoError(t, err)
			require.Len(t, got, 1)
		})
	}
}

func TestCanvasModelsCompositeGrokMediaUsesPlatformWithoutClaimTier(t *testing.T) {
	const model = "studio-film"
	key := canvasKey(PlatformComposite)
	key.Group.ModelAllowlist = GroupModelAllowlist{Enabled: true, Models: []string{model}}
	key.Group.VideoPrice480P = testPtrFloat64(.03)
	strong := canvasAccount(PlatformGrok, map[string]any{model: "grok-imagine-video"})
	reset := time.Now().Add(time.Hour)
	strong.RateLimitResetAt = &reset
	weak := canvasAccount(PlatformGrok, map[string]any{"studio-*": "grok-imagine-video"})
	weak.ID = 2
	gw, oai := canvasServices(key, []Account{strong, weak})
	got, err := gw.CanvasModels(context.Background(), key, oai)
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, model, got[0].Name)
}

func TestCanvasModelsReflectsSchedulingForAlreadyBoundAPIKeyAccounts(t *testing.T) {
	const model = "gpt-image-display"
	key := canvasKey(PlatformOpenAI)
	key.Group.RequireOAuthOnly = true
	key.Group.ImagePrice1K = testPtrFloat64(.07)
	a := canvasAccount(PlatformOpenAI, map[string]any{model: "gpt-image-2"})
	ctx := WithOpenAIImagesEndpoint(WithOpenAIImageGenerationIntent(context.Background()))
	require.True(t, isOpenAICompatibleAccountEligibleForRequestBeforeProfit(ctx, &a, PlatformOpenAI, model, false, ""))
	gw, oai := canvasServices(key, []Account{a})
	models, err := gw.CanvasModels(context.Background(), key, oai)
	require.NoError(t, err)
	require.Len(t, models, 1)
	require.Equal(t, model, models[0].Name)
}

func TestCanvasModelsGeminiUpstreamPricingCoversFrozenCandidates(t *testing.T) {
	const model = "studio-x7"
	key := canvasKey(PlatformGemini)
	key.Group.ModelAllowlist = GroupModelAllowlist{Enabled: true, Models: []string{model}}
	key.Group.ImagePrice1K = testPtrFloat64(.08)
	ch := Channel{ID: 1, Status: StatusActive, GroupIDs: []int64{key.Group.ID}, BillingModelSource: BillingModelSourceUpstream}
	first := canvasAccount(PlatformGemini, map[string]any{model: "gemini-3-pro-image"})
	second := canvasAccount(PlatformGemini, map[string]any{model: "unpriced-upstream"})
	second.ID = 2
	for _, accounts := range [][]Account{{second, first}, {first, second}, {first}} {
		gw, oai := canvasServices(key, accounts, ch)
		req := InflightEstimateRequest{Model: model, Kind: InflightEstimateToken}
		deps := gw.inflightEstimateDeps(req)
		deps.accountMappingSnapshot = requestAccountMappingsFromSnapshot(func(context.Context, *int64, string, bool) ([]Account, error) { return accounts, nil }, func(ctx context.Context, _ *APIKey, _ string) (context.Context, string, bool, bool) {
			return ctx, PlatformGemini, false, true
		}, resolveGatewayRequestAccountUpstreamModel)
		locked, _, err := deps.prepareRequestBilling(context.Background(), key, req)
		require.NoError(t, err)
		err = gw.ValidateRequestPricing(locked, key, req)
		if len(accounts) == 1 {
			require.NoError(t, err)
		} else {
			require.ErrorIs(t, err, ErrModelPricingUnavailable)
		}
		models, err := gw.CanvasModels(context.Background(), key, oai)
		require.NoError(t, err)
		if len(accounts) == 1 {
			require.Len(t, models, 1)
		} else {
			require.Empty(t, models)
		}
	}
}

func TestCanvasModelsOpenAIFrozenUpstreamPricing(t *testing.T) {
	const model, target = "gpt-image-studio-x7", "gpt-image-artwork-x7"
	good := canvasAccount(PlatformOpenAI, map[string]any{model: target})
	other := canvasAccount(PlatformOpenAI, map[string]any{"unrelated": "another-model"})
	other.ID = 2
	cooling := other
	reset := time.Now().Add(time.Hour)
	cooling.RateLimitResetAt = &reset
	foreign := canvasAccount(PlatformGemini, map[string]any{"unrelated": "gemini-3-pro-image"})
	foreign.ID = 3
	for _, tc := range []struct {
		name     string
		platform string
		accounts []Account
		visible  bool
	}{
		{"single account", PlatformOpenAI, []Account{good}, true},
		{"unmapped first", PlatformOpenAI, []Account{other, good}, false},
		{"unmapped last", PlatformOpenAI, []Account{good, other}, false},
		{"composite openai", PlatformComposite, []Account{good, other}, false},
		{"composite other platform and cooldown", PlatformComposite, []Account{good, cooling, foreign}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key := canvasKey(tc.platform)
			key.Group.ImageCountBilling = true
			key.Group.ModelAllowlist = GroupModelAllowlist{Enabled: true, Models: []string{model}}
			key.Group.ModelPricing = []ChannelModelPricing{{Platform: PlatformOpenAI, Models: []string{target}, BillingMode: BillingModeImage, PerRequestPrice: testPtrFloat64(.21)}}
			ch := Channel{ID: 1, Status: StatusActive, GroupIDs: []int64{key.Group.ID}, BillingModelSource: BillingModelSourceUpstream}
			gw, oai := canvasServices(key, tc.accounts, ch)
			snapshot := &inflightSnapshotCacheStub{byBucket: map[string][]Account{}}
			for _, a := range tc.accounts {
				bucket := inflightBucketKey(key.Group.ID, a.Platform)
				snapshot.byBucket[bucket] = append(snapshot.byBucket[bucket], a)
			}
			oai.schedulerSnapshot = NewSchedulerSnapshotService(snapshot, nil, nil, nil, nil)
			ctx := WithResolvedTargetPlatform(context.Background(), PlatformOpenAI)
			req := InflightEstimateRequest{Kind: InflightEstimateImage, Model: model, Units: 1}
			locked, bundle, err := oai.PrepareRequestBilling(ctx, key, req)
			require.NoError(t, err)
			upstream, err := bundle.UpstreamModelFor(key.Group.ID, good.ID)
			require.NoError(t, err)
			require.Equal(t, target, upstream)
			err = oai.ValidateRequestPricing(locked, key, req)
			if tc.visible {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, ErrModelPricingUnavailable)
			}
			got, err := gw.CanvasModels(context.Background(), key, oai)
			require.NoError(t, err)
			if !tc.visible {
				require.Empty(t, got)
				return
			}
			require.Len(t, got, 1)
			require.Equal(t, model, got[0].Name)
			require.Equal(t, .21, *got[0].Pricing.Intervals[0].PerRequestPrice)
		})
	}
}

func TestCanvasModelsOpenAIRejectsAmbiguousImageQuotesInEitherOrder(t *testing.T) {
	const model, image, token = "gpt-image-studio-x7", "gpt-image-artwork-x7", "gpt-image-token-x7"
	key := canvasKey(PlatformOpenAI)
	key.Group.ModelAllowlist = GroupModelAllowlist{Enabled: true, Models: []string{model}}
	key.Group.ModelPricing = []ChannelModelPricing{
		{Platform: PlatformOpenAI, Models: []string{image}, BillingMode: BillingModeImage, PerRequestPrice: testPtrFloat64(.21)},
		{Platform: PlatformOpenAI, Models: []string{token}, BillingMode: BillingModeToken, InputPrice: testPtrFloat64(.02), OutputPrice: testPtrFloat64(.03)},
	}
	ch := Channel{ID: 1, Status: StatusActive, GroupIDs: []int64{key.Group.ID}, BillingModelSource: BillingModelSourceUpstream}
	first := canvasAccount(PlatformOpenAI, map[string]any{model: image})
	second := canvasAccount(PlatformOpenAI, map[string]any{model: token})
	second.ID = 2
	for _, accounts := range [][]Account{{first, second}, {second, first}, {first}} {
		gw, oai := canvasServices(key, accounts, ch)
		got, err := gw.CanvasModels(context.Background(), key, oai)
		require.NoError(t, err)
		if len(accounts) == 1 {
			require.Len(t, got, 1)
		} else {
			require.Empty(t, got)
		}
	}
}

func TestCanvasModelsOpenAICountBillingRequiresValidFrozenBaseCard(t *testing.T) {
	const model = "gpt-image-studio-x7"
	key := canvasKey(PlatformOpenAI)
	key.Group.ImageCountBilling = true
	key.Group.ImagePrice1K = testPtrFloat64(.21)
	for _, complete := range []bool{false, true} {
		card := ChannelModelPricing{Platform: PlatformOpenAI, Models: []string{model}, BillingMode: BillingModeToken, InputPrice: testPtrFloat64(.02)}
		if complete {
			card.OutputPrice = testPtrFloat64(.03)
			card.CacheReadPrice = testPtrFloat64(0)
			card.CacheWritePrice = testPtrFloat64(0)
		}
		key.Group.ModelPricing = []ChannelModelPricing{card}
		gw, oai := canvasServices(key, []Account{canvasAccount(PlatformOpenAI, map[string]any{model: "gpt-image-2"})})
		req := InflightEstimateRequest{Kind: InflightEstimateImage, Model: model, Units: 1}
		locked, bundle, err := oai.PrepareRequestBilling(context.Background(), key, req)
		require.NoError(t, err)
		err = oai.ValidateRequestPricing(locked, key, req)
		if complete {
			require.NoError(t, err)
			scope, err := bundle.ScopeFor(key.Group.ID, model, "")
			require.NoError(t, err)
			require.NoError(t, bundle.ValidateSharedImagePricing(scope, ImageBillingSize1K))
		} else {
			require.ErrorIs(t, err, ErrModelPricingUnavailable)
		}
		got, err := gw.CanvasModels(context.Background(), key, oai)
		require.NoError(t, err)
		if complete {
			require.Len(t, got, 1)
			require.Equal(t, .21, *got[0].Pricing.Intervals[0].PerRequestPrice)
		} else {
			require.Empty(t, got)
		}
	}
}
