package service

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/Wei-Shaw/sub2api/internal/domain"
)

// CanvasModels builds a read-only catalog from this key's group. Unlike /v1/models,
// an unrestricted account or a wildcard can serve a declared name but cannot
// introduce a built-in model into the catalog. No scheduler slot or probe is used.
func (s *GatewayService) CanvasModels(ctx context.Context, key *APIKey, openAI *OpenAIGatewayService) ([]PlazaModel, error) {
	models := []PlazaModel{}
	if key == nil || key.GroupID == nil || key.Group == nil || key.Group.ID <= 0 || *key.GroupID != key.Group.ID ||
		!key.IsActive() || key.IsExpired() || key.IsQuotaExhausted() || !key.Group.IsActive() || !GroupAllowsImageGeneration(key.Group) {
		return models, nil
	}
	g := key.Group
	var accounts []Account
	var err error
	if g.Platform == PlatformComposite {
		// Ownership is configuration-scoped. A cooling account still owns its name,
		// but the ordinary scheduler gates below exclude it from all advertised tiers.
		accounts, err = s.accountRepo.ListModelAvailabilityCandidates(ctx, key.GroupID, compositeOwnershipQueryPlatforms(), false)
	} else {
		accounts, err = s.listModelCatalogAccounts(ctx, key.GroupID)
	}
	if err != nil {
		return nil, fmt.Errorf("list canvas group accounts: %w", err)
	}
	if len(accounts) == 0 {
		return models, nil
	}
	var channel *Channel
	if s.channelService != nil {
		channel, err = s.channelService.GetChannelForGroup(ctx, g.ID)
		if err != nil {
			return nil, fmt.Errorf("load canvas channel: %w", err)
		}
	}
	var routes []CompositeModelRoute
	if g.Platform == PlatformComposite && s.compositeResolver != nil && s.compositeResolver.repo != nil {
		routes, err = s.compositeResolver.repo.ListByGroup(ctx, g.ID, false)
		if err != nil {
			return nil, fmt.Errorf("list canvas routes: %w", err)
		}
	}
	for _, candidate := range canvasModelNames(g, accounts, channel, routes) {
		name := candidate.name
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		platform, model, endpoint := g.Platform, name, CompositeRouteEndpointAny
		targetCtx := ctx
		if platform == PlatformComposite {
			decision := canvasCompositeTarget(g.ID, name, accounts, routes)
			if !decision.Matched || isCompositePoolDecision(decision) {
				continue
			}
			platform, model, endpoint = decision.TargetPlatform, decision.UpstreamModel, decision.Endpoint
			targetCtx = WithCompositeRouteDecision(ctx, decision)
		}
		switch platform {
		case PlatformOpenAI:
		case PlatformGemini:
			if !IsSafeGeminiModelPathSegment(name) {
				continue
			}
		case PlatformGrok:
			// The Grok media handler retains the platform but clears composite claims.
			if g.Platform == PlatformComposite {
				targetCtx = WithResolvedTargetPlatform(WithoutCompositeRouteContext(targetCtx), platform)
			}
		default:
			continue
		}
		pricing := s.canvasModelPricing(targetCtx, key, openAI, accounts, platform, model)
		if pricing == nil || (candidate.videoOnly && pricing.BillingMode != BillingModeVideo) {
			continue
		}
		if pricing.BillingMode == BillingModeVideo && endpoint != CompositeRouteEndpointAny {
			continue
		}
		pricing.Platform, pricing.Models = platform, []string{name}
		models = append(models, PlazaModel{Name: name, Platform: platform, Pricing: pricing})
	}
	return models, nil
}

type canvasModelCandidate struct {
	name      string
	videoOnly bool
}

func canvasModelNames(g *Group, accounts []Account, channel *Channel, routes []CompositeModelRoute) []canvasModelCandidate {
	names := map[string]canvasModelCandidate{}
	add := func(name string, videoOnly bool) {
		name = strings.TrimSpace(name)
		if name != "" && !strings.Contains(name, "*") && strings.IndexFunc(name, unicode.IsControl) < 0 && g.ModelAllowlist.Allows(name) {
			names[name] = canvasModelCandidate{name: name, videoOnly: videoOnly}
		}
	}
	// A family slot alone does not declare a callable model. Concrete custom
	// keys can supply video names when an account only exposes a wildcard.
	if g.Platform == PlatformGrok || g.Platform == PlatformComposite {
		for name := range g.VideoPricePlans {
			if CanonicalVideoPriceFamily(name) == "" {
				add(name, true)
			}
		}
		for name := range g.VideoModelPrices {
			if CanonicalVideoPriceFamily(name) == "" {
				add(name, true)
			}
		}
	}
	if g.ModelAllowlistEnabled() {
		for _, name := range g.ModelAllowlist.Models {
			add(name, false)
		}
	}
	for i := range accounts {
		a := &accounts[i]
		if !a.IsSchedulable() {
			continue
		}
		if g.Platform != PlatformComposite && a.Platform != g.Platform && !mixedListingAccountAllowed(g.Platform, a) {
			continue
		}
		if a.IsOpenAIPassthroughEnabled() && !a.IsOpenAIPassthroughModelFilterEnabled() {
			continue
		}
		for name, mapped := range stringMappingFromRaw(a.Credentials["model_mapping"]) {
			if strings.TrimSpace(mapped) != "" {
				add(name, false)
			}
		}
	}
	for _, card := range g.ModelPricing {
		if card.Platform == "" || card.Platform == g.Platform || g.Platform == PlatformComposite {
			for _, name := range card.Models {
				add(name, false)
			}
		}
	}
	for _, item := range channel.SupportedModels() {
		if item.Platform == g.Platform || g.Platform == PlatformComposite {
			add(item.Name, false)
		}
	}
	for _, route := range routes {
		if route.Enabled && route.MatchType == CompositeRouteMatchExact {
			add(route.PublicModel, false)
		}
	}
	result := make([]canvasModelCandidate, 0, len(names))
	for _, candidate := range names {
		result = append(result, candidate)
	}
	slices.SortFunc(result, func(a, b canvasModelCandidate) int { return strings.Compare(a.name, b.name) })
	return result
}

// Use the same route priority and account claims as the gateway, with one group
// snapshot. A cross-platform pool has no single platform/quote to publish.
func canvasCompositeTarget(groupID int64, name string, accounts []Account, routes []CompositeModelRoute) CompositeRouteDecision {
	decision := CompositeRouteDecision{GroupID: groupID, PublicModel: name, UpstreamModel: name, Endpoint: CompositeRouteEndpointAny}
	for _, endpoint := range []string{CompositeRouteEndpointImages, CompositeRouteEndpointGemini} {
		if r, ok := matchCompositeRoute(routes, name, endpoint); ok {
			if (endpoint == CompositeRouteEndpointGemini) != (r.TargetPlatform == PlatformGemini) {
				continue
			}
			if model := strings.TrimSpace(r.UpstreamModel); model != "" {
				decision.UpstreamModel = model
			}
			decision.Matched, decision.Source = true, CompositeRouteSourceExplicit
			decision.TargetPlatform, decision.Endpoint, decision.Route = r.TargetPlatform, r.Endpoint, &r
			return decision
		}
	}
	ownership := compositeModelOwnershipFromAccounts(accounts, name)
	if ownership.Matched {
		decision.Matched, decision.Source = true, CompositeRouteSourceAccount
		decision.TargetPlatform = ownership.TargetPlatform
		decision.RequiredClaimStrength = ownership.RequiredClaimStrength
		if len(ownership.CandidatePlatforms) > 0 {
			decision.Source, decision.CandidatePlatforms = CompositeRouteSourceAccountPool, ownership.CandidatePlatforms
			decision.UpstreamModel = ""
		}
		return decision
	}
	decision.Source = CompositeRouteSourceDetector
	decision.TargetPlatform, decision.Matched = DetectModelPlatform(name)
	return decision
}

func (s *GatewayService) canvasModelPricing(ctx context.Context, key *APIKey, openAI *OpenAIGatewayService, accounts []Account, platform, model string) *ChannelModelPricing {
	g := key.Group
	if platform == PlatformOpenAI {
		if validateCompatibleImagesModel(model) != nil {
			return nil
		}
		ctx = WithOpenAIImagesEndpoint(WithOpenAIImageGenerationIntent(ctx))
	}
	requested := model
	if platform == PlatformGrok {
		requested = NormalizeGrokMediaModelForEndpoint(GrokMediaEndpointImagesGenerations, model, false)
	}
	mapping, _ := s.ResolveChannelMappingAndRestrict(ctx, key.GroupID, requested)
	billingName := billingModelForRestriction(mapping.BillingModelSource, requested, mapping.MappedModel)
	// Gemini passes the channel target to the scheduler. Its preflight quote
	// still uses the billing source selected for the original request.
	if platform == PlatformGemini {
		if s.checkChannelPricingRestriction(ctx, key.GroupID, mapping.MappedModel) {
			return nil
		}
	} else if billingName != "" && s.IsModelRestricted(ctx, g.ID, billingName) {
		return nil
	}
	if mapping.BillingModelSource == BillingModelSourceUpstream && canvasLocksImagePricing(g, platform) &&
		!s.canvasUpstreamsPriced(ctx, key, accounts, platform, mapping.MappedModel) {
		return nil
	}
	// Grok normalizes the request and forwards through its account mapping directly.
	forward := mapping.MappedModel
	if platform == PlatformGrok {
		forward = requested
	}
	var card *ChannelModelPricing
	var grokMode BillingMode
	pricedModel := ""
	tiers := map[string]bool{}
	for i := range accounts {
		a := &accounts[i]
		upstream, ok := s.canvasAccountTarget(ctx, a, g, platform, requested, forward)
		if !ok {
			continue
		}
		bill := billingName
		if mapping.BillingModelSource == BillingModelSourceUpstream {
			bill = upstream
			if s.IsModelRestricted(ctx, g.ID, bill) {
				continue
			}
		}
		if platform == PlatformGrok {
			bill = requested
			mode := s.canvasGrokMediaMode(ctx, key, bill, upstream)
			// The scheduler may pick any eligible account. A single public name
			// cannot alternate between image, text-to-video and image-to-video.
			if mode == "" || (grokMode != "" && grokMode != mode) {
				return nil
			}
			grokMode = mode
			if mode == BillingModeVideo {
				continue
			}
		}
		// A single model entry cannot quote different account-dependent prices.
		if pricedModel != "" && bill != pricedModel {
			return nil
		}
		if card == nil {
			card = s.canvasImagePricing(ctx, key, bill, platform, upstream)
			if card == nil {
				// An eligible account without an image quote cannot be skipped:
				// the scheduler could still select it instead of a priced account.
				return nil
			}
			pricedModel = bill
		}
		for _, tier := range openAIImageSizeTierOrder {
			if platform == PlatformOpenAI && !a.SupportsOpenAIImageSizeTier(tier) || platform == PlatformGrok && tier != ImageBillingSize1K {
				continue
			}
			tiers[tier] = true
		}
	}
	if grokMode == BillingModeVideo {
		return canvasVideoPricing(ctx, openAI, key, model)
	}
	if card == nil {
		return nil
	}
	result := &ChannelModelPricing{BillingMode: BillingModeImage, Currency: card.Currency}
	for _, tier := range openAIImageSizeTierOrder {
		if tiers[tier] {
			canvasAddTier(result, tier, canvasTierPrice(card, tier))
		}
	}
	if len(result.Intervals) == 0 {
		return nil
	}
	return result
}

func canvasLocksImagePricing(g *Group, platform string) bool {
	return g.Platform == PlatformGemini || (platform == PlatformOpenAI && g.ImageCountBilling)
}

// Native Gemini and count-billed OpenAI images validate the entire platform
// snapshot before selecting an account, including accounts without a mapping
// for this request. Resolve each distinct upstream once from the same group.
func (s *GatewayService) canvasUpstreamsPriced(ctx context.Context, key *APIKey, accounts []Account, platform, forward string) bool {
	if s.resolver == nil {
		return false
	}
	seen := map[string]bool{}
	for i := range accounts {
		a := &accounts[i]
		if !a.IsSchedulable() || (a.Platform != platform && !mixedListingAccountAllowed(platform, a)) {
			continue
		}
		var model string
		if platform == PlatformOpenAI {
			// Match inflightEstimateDeps for InflightEstimateImage, including passthrough accounts.
			model = strings.TrimSpace(a.GetMappedModel(forward))
		} else {
			model = resolveGatewayRequestAccountUpstreamModel(ctx, a, forward)
		}
		if seen[model] {
			continue
		}
		seen[model] = true
		resolved := s.resolver.Resolve(ctx, PricingInput{Model: model, GroupID: key.GroupID, Group: key.Group})
		if requestResolvedPricingAvailability(s.billingService, model, resolved) != nil {
			return false
		}
	}
	return true
}

func (s *GatewayService) canvasGrokMediaMode(ctx context.Context, key *APIKey, requested, upstream string) BillingMode {
	if family := CanonicalGrokImagineVideoPriceFamily(upstream); family != "" {
		if family == VideoPriceFamilyGrokImagineVideo15 { // requires an input image
			return ""
		}
		return BillingModeVideo
	}
	if isGrokImageGenerationModel(upstream) {
		return BillingModeImage
	}
	if configured := s.resolveChannelPricing(ctx, requested, key); configured != nil && (configured.Mode == BillingModeImage || configured.Mode == BillingModeVideo) {
		return configured.Mode
	}
	return ""
}

func (s *GatewayService) canvasAccountTarget(ctx context.Context, a *Account, g *Group, platform, requested, forward string) (string, bool) {
	if a.Platform != platform && (!mixedListingAccountAllowed(platform, a) || !mixedListingModelAllowed(platform, forward)) {
		return "", false
	}
	if g.RequirePrivacySet && !a.IsPrivacySet() {
		return "", false
	}
	if platform == PlatformGemini {
		if !a.IsSchedulableForModelWithContext(ctx, forward) || !s.isModelSupportedByAccountWithContext(ctx, a, forward) {
			return "", false
		}
		upstream := resolveGatewayRequestAccountUpstreamModel(ctx, a, forward)
		return upstream, IsSafeGeminiModelPathSegment(upstream)
	}
	if !isOpenAICompatibleAccountEligibleForRequestBeforeProfit(ctx, a, platform, requested, false, "") {
		return "", false
	}
	upstream := a.GetMappedModel(forward)
	switch platform {
	case PlatformOpenAI:
		req := OpenAIImagesRequest{Model: requested, ExplicitModel: true}
		req.RequiredCapability = classifyOpenAIImagesCapability(&req)
		if !a.SupportsOpenAIImageCapability(req.RequiredCapabilityForModel(forward)) {
			return "", false
		}
		validate := validateCompatibleImagesModel
		if a.IsOAuth() {
			validate = validateOpenAIImagesModel
		}
		if validate(forward) != nil || validate(upstream) != nil {
			return "", false
		}
	case PlatformGrok:
		if ok, _ := a.GrokMediaGenerationEligibility(); !ok {
			return "", false
		}
	}
	return upstream, upstream != ""
}

func (s *GatewayService) canvasImagePricing(ctx context.Context, key *APIKey, model, platform, upstream string) *ChannelModelPricing {
	g := key.Group
	var resolved *ResolvedPricing
	locked := canvasLocksImagePricing(g, platform)
	if locked {
		// A group size slot cannot bypass preflight on an incomplete token card.
		if s.resolver == nil {
			return nil
		}
		resolved = s.resolver.Resolve(ctx, PricingInput{Model: model, GroupID: key.GroupID, Group: g})
	} else {
		resolved = s.resolveChannelPricing(ctx, model, key)
	}
	if locked || (resolved != nil && resolved.Mode == BillingModeImage) {
		if requestResolvedPricingAvailability(s.billingService, model, resolved) != nil {
			return nil
		}
	}
	if resolved != nil {
		if resolved.Mode == BillingModeImage {
			card := resolved.channelPricing
			if isPlatformMatch(platform, card.Platform) || card.Platform == g.Platform {
				return card
			}
			return nil
		}
		if !g.ImageCountBilling || resolved.Mode != BillingModeToken {
			return nil
		}
	}
	// The dedicated image endpoints also bill explicit group size slots for
	// account aliases that the general model-name detector cannot classify.
	if validateCompatibleImagesModel(upstream) != nil && validateCompatibleImagesModel(model) != nil {
		return nil
	}
	return groupImagePricing(&ChannelModelPricing{BillingMode: BillingModeImage}, g)
}

func canvasTierPrice(card *ChannelModelPricing, tier string) *float64 {
	// BillingService.calculatePerRequestCost uses exact, case-sensitive labels.
	for _, interval := range card.Intervals {
		if interval.TierLabel == tier {
			if interval.PerRequestPrice != nil {
				return interval.PerRequestPrice
			}
			break
		}
	}
	return card.PerRequestPrice
}

func canvasAddTier(card *ChannelModelPricing, label string, price *float64) {
	if price == nil || validRequestPrice(*price) != nil {
		return
	}
	unit := *price
	card.Intervals = append(card.Intervals, PricingInterval{TierLabel: label, PerRequestPrice: &unit, SortOrder: len(card.Intervals)})
}

func canvasVideoPricing(ctx context.Context, openAI *OpenAIGatewayService, key *APIKey, model string) *ChannelModelPricing {
	if openAI == nil {
		return nil
	}
	const tier = VideoBillingResolution480P
	plan, quote, source, err := openAI.resolveVideoTariff(ctx, key, model, tier)
	if err != nil {
		return nil
	}
	result := &ChannelModelPricing{BillingMode: BillingModeVideo}
	switch {
	case (source == "plan" || source == "legacy_slot") && plan != nil && plan.Mode == domain.VideoBillingModePerSecond:
		if price, ok := plan.PerSecondPrices[tier]; ok {
			canvasAddTier(result, tier, &price)
		}
	case quote != nil && quote.Mode == BillingModeVideo && quote.Card != nil:
		if !isPlatformMatch(PlatformGrok, quote.Card.Platform) && quote.Card.Platform != key.Group.Platform {
			return nil
		}
		result.Currency = quote.Card.Currency
		canvasAddTier(result, tier, canvasTierPrice(quote.Card, tier))
	}
	if len(result.Intervals) == 0 {
		return nil
	}
	return result
}
