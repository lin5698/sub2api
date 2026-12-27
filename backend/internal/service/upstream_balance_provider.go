package service

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/claude"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/util/urlvalidator"
	"github.com/tidwall/gjson"
)

// Only the read-only HTTP transport is shared with account testing. In particular,
// no model test, credential refresh, scheduling change or Extra write runs here.
type upstreamBalanceProvider struct{ test *AccountTestService }

func newUpstreamBalanceProvider(test *AccountTestService) *upstreamBalanceProvider {
	return &upstreamBalanceProvider{test: test}
}

func upstreamBalanceTemplates(a *Account) []string {
	if a == nil || a.IsShadow() {
		return nil
	}
	if upstreamBalanceBaseURL(a, "native") != "" {
		return []string{"native"}
	}
	if upstreamBalanceBaseURL(a, "sub2api") != "" {
		return []string{"sub2api", "newapi"}
	}
	return nil
}

// Normalize the same address for identity checks and network access. The only
// variable request path is a validated account ID from the same Cline host.
func upstreamBalanceBaseURL(a *Account, template string) string {
	if a == nil || a.IsShadow() {
		return ""
	}
	raw := strings.TrimSpace(a.GetCredential("base_url"))
	if a.RoutesProtocolByInbound() && a.IsAdaptiveAPIProtocol() {
		raw = a.GetCNProtocolBaseURL(APIProtocolChatCompletions)
	}
	if template == "native" {
		switch a.Type {
		case AccountTypeOAuth:
			if a.IsCustomBaseURLEnabled() || a.IsOpenAIAgentIdentity() {
				return ""
			}
			switch a.Platform {
			case PlatformAnthropic:
				if raw == "" || upstreamBalanceOfficialHost(raw, "api.anthropic.com") {
					return "https://api.anthropic.com"
				}
			case PlatformOpenAI:
				if raw == "" || upstreamBalanceOfficialHost(raw, "chatgpt.com") || upstreamBalanceOfficialHost(raw, "api.openai.com") {
					return "https://chatgpt.com"
				}
			}
		case AccountTypeAPIKey:
			if validatePayGAccount(a) != nil {
				return ""
			}
			switch a.Platform {
			case PlatformKimi:
				if upstreamBalanceOfficialHost(a.GetOpenAIBaseURL(), "api.moonshot.cn") {
					return "https://api.moonshot.cn"
				}
			case PlatformDeepseek:
				if upstreamBalanceOfficialHost(a.GetOpenAIBaseURL(), "api.deepseek.com") {
					return "https://api.deepseek.com"
				}
			case PlatformCline:
				if upstreamBalanceOfficialHost(a.GetOpenAIBaseURL(), clineAPIHost) {
					return clineAPIBase
				}
			case PlatformCommandCode:
				if upstreamBalanceOfficialHost(a.GetOpenAIBaseURL(), "api.commandcode.ai") {
					return commandCodeAPIBase
				}
			}
		}
		return ""
	}
	if (template != "sub2api" && template != "newapi") || (a.Type != AccountTypeAPIKey && a.Type != AccountTypeUpstream) || upstreamBillingProbeTargetIsOfficialAPI(raw) {
		return ""
	}
	u, ok := upstreamBalanceURL(raw)
	if !ok || upstreamBalanceOfficialOnly(u.Hostname()) {
		return ""
	}
	u.Path = strings.TrimSuffix(strings.TrimRight(u.Path, "/"), "/v1")
	u.Host = strings.ToLower(strings.TrimSuffix(u.Host, ":443"))
	return u.String()
}

// The older billing probe list predates these built-in provider endpoints.
// No relay management token should be sent to their official API domains.
func upstreamBalanceOfficialOnly(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	for _, domain := range []string{"chatgpt.com", "moonshot.ai", "kimi.ai", "z.ai", "minimaxi.com", "minimax.io", "minimax.com"} {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	return false
}

func upstreamBalanceOfficialHost(raw, host string) bool {
	u, ok := upstreamBalanceURL(raw)
	return ok && strings.EqualFold(u.Hostname(), host) && (u.Port() == "" || u.Port() == "443")
}

func upstreamBalanceURL(raw string) (*url.URL, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") || u.RawPath != "" || strings.Contains(u.Path, "\\") {
		return nil, false
	}
	for _, part := range strings.Split(u.Path, "/") {
		if part == "." || part == ".." {
			return nil, false
		}
	}
	if _, err = urlvalidator.ValidateHTTPSURL(raw, urlvalidator.ValidationOptions{}); err != nil {
		return nil, false
	}
	return u, true
}

func (p *upstreamBalanceProvider) Fetch(ctx context.Context, a *Account, cfg UpstreamBalanceSettings) (*UpstreamBalanceReading, error) {
	base := upstreamBalanceBaseURL(a, cfg.Template)
	if base == "" {
		if a != nil && (a.Type == AccountTypeAPIKey || a.Type == AccountTypeUpstream) && (cfg.Template == "sub2api" || cfg.Template == "newapi") && !upstreamBillingProbeTargetIsOfficialAPI(a.GetCredential("base_url")) {
			return nil, &UpstreamBalanceProbeError{Code: "invalid_source"}
		}
		return nil, &UpstreamBalanceProbeError{Code: "unsupported"}
	}
	if p == nil || p.test == nil || p.test.httpUpstream == nil || p.test.cfg == nil {
		return nil, &UpstreamBalanceProbeError{Code: "unavailable"}
	}
	if _, err := p.test.validateUpstreamBaseURL(base); err != nil {
		return nil, &UpstreamBalanceProbeError{Code: "invalid_source"}
	}
	proxyURL := ""
	if a.ProxyID != nil {
		proxy := a.Proxy
		if proxy == nil || proxy.ID != *a.ProxyID || !proxy.IsActive() || proxy.IsExpired(time.Now()) || strings.TrimSpace(proxy.Host) == "" || proxy.Port < 1 || proxy.Port > 65535 || !slices.Contains([]string{"http", "https", "socks5", "socks5h"}, proxy.Protocol) {
			return nil, &UpstreamBalanceProbeError{Code: "proxy_unavailable"}
		}
		proxyURL = proxy.URL()
	}
	token := strings.TrimSpace(a.GetCredential("api_key"))
	headers := make(http.Header)
	headers.Set("Accept", "application/json")
	switch {
	case cfg.Template == "newapi":
		if cfg.UserID <= 0 {
			return nil, &UpstreamBalanceProbeError{Code: "missing_credentials"}
		}
		token = strings.TrimSpace(cfg.AccessToken)
		headers.Set("New-Api-User", strconv.FormatInt(cfg.UserID, 10))
	case a.Type == AccountTypeOAuth:
		token = strings.TrimSpace(a.GetCredential("access_token"))
		if a.Platform == PlatformAnthropic {
			if scopes := strings.Fields(a.GetCredential("scope")); len(scopes) > 0 && !slices.Contains(scopes, "user:profile") {
				return nil, &UpstreamBalanceProbeError{Code: "unauthorized"}
			}
			headers.Set("anthropic-beta", "oauth-2025-04-20")
			headers.Set("Content-Type", "application/json")
			headers.Set("User-Agent", claude.DefaultUserAgent())
		} else {
			id := strings.TrimSpace(a.GetChatGPTAccountID())
			if id == "" {
				id = strings.TrimSpace(a.GetOpenAIOrganizationID())
			}
			if id == "" || strings.ContainsAny(id, "\r\n") {
				return nil, &UpstreamBalanceProbeError{Code: "missing_credentials"}
			}
			for k, v := range buildCodexCommonHeaders(token, id, a.IsChatGPTAccountFedRAMP()) {
				headers.Set(k, v)
			}
		}
	}
	if token == "" || strings.ContainsAny(token, "\r\n") {
		return nil, &UpstreamBalanceProbeError{Code: "missing_credentials"}
	}
	// Never inherit the inference request's authorization or user-controlled
	// overrides, especially when using the separate New API management token.
	headers.Set("Authorization", "Bearer "+token)
	ctx, cancel := context.WithTimeout(ctx, cnBalanceUpstreamTimeout)
	defer cancel()
	if a.Platform == PlatformOpenAI {
		ctx = WithHTTPUpstreamProfile(ctx, HTTPUpstreamProfileOpenAI)
	}
	ctx = WithHTTPUpstreamPublicHostsOnly(WithHTTPUpstreamRedirectsDisabled(ctx))
	var profile *tlsfingerprint.Profile
	if p.test.tlsFPProfileService != nil {
		profile = p.test.tlsFPProfileService.ResolveTLSProfile(a)
	}
	get := func(target string) (gjson.Result, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return gjson.Result{}, &UpstreamBalanceProbeError{Code: "invalid_source"}
		}
		req.Header = headers.Clone()
		resp, err := p.test.httpUpstream.DoWithTLS(req, proxyURL, a.ID, max(a.Concurrency, 1), profile)
		if err != nil {
			return gjson.Result{}, upstreamBalanceTransportError(ctx, err)
		}
		return upstreamBalanceResponse(ctx, resp)
	}
	var target string
	switch cfg.Template {
	case "newapi":
		target = base + "/api/user/self"
	case "sub2api":
		target = buildOpenAIEndpointURL(base, "/v1/usage")
	case "native":
		switch a.Platform {
		case PlatformKimi:
			target = base + "/v1/users/me/balance"
		case PlatformDeepseek:
			target = base + "/user/balance"
		case PlatformAnthropic:
			target = base + "/api/oauth/usage"
		case PlatformOpenAI:
			target = chatGPTUsageURL
		case PlatformCline, PlatformCommandCode:
			return upstreamBalanceCredits(a.Platform, base, get)
		}
	}
	data, err := get(target)
	if err != nil {
		return nil, err
	}
	return parseUpstreamBalance(data, a.Platform, cfg, headers.Get("ChatGPT-Account-Id"))
}

func upstreamBalanceTransportError(ctx context.Context, err error) error {
	var network net.Error
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) || errors.As(err, &network) && network.Timeout() {
		return &UpstreamBalanceProbeError{Code: "timeout"}
	}
	return &UpstreamBalanceProbeError{Code: "unavailable"}
}

func upstreamBalanceResponse(ctx context.Context, resp *http.Response) (gjson.Result, error) {
	if resp == nil || resp.Body == nil {
		return gjson.Result{}, &UpstreamBalanceProbeError{Code: "unavailable"}
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return gjson.Result{}, &UpstreamBalanceProbeError{Code: "unauthorized"}
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return gjson.Result{}, &UpstreamBalanceProbeError{Code: "unsupported"}
	case http.StatusTooManyRequests:
		return gjson.Result{}, &UpstreamBalanceProbeError{Code: "rate_limited", RetryAfter: retryAfter(resp.Header, time.Now())}
	case http.StatusRequestTimeout, http.StatusGatewayTimeout:
		return gjson.Result{}, &UpstreamBalanceProbeError{Code: "timeout"}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return gjson.Result{}, &UpstreamBalanceProbeError{Code: "unavailable"}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, cnBalanceMaxBodyBytes+1))
	if err != nil {
		return gjson.Result{}, upstreamBalanceTransportError(ctx, err)
	}
	if len(body) > cnBalanceMaxBodyBytes || !gjson.ValidBytes(body) {
		return gjson.Result{}, &UpstreamBalanceProbeError{Code: "invalid_response"}
	}
	data := gjson.ParseBytes(body)
	reportedError, success := data.Get("error"), data.Get("success")
	hasError := reportedError.Type != gjson.Null && reportedError.Type != gjson.False && reportedError.String() != ""
	if !data.IsObject() || hasError || (success.Exists() && success.Type != gjson.True) {
		return gjson.Result{}, &UpstreamBalanceProbeError{Code: "invalid_response"}
	}
	return data, nil
}
