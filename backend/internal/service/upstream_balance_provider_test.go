package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/stretchr/testify/require"
)

type balanceProviderTransport struct {
	HTTPUpstream
	t        *testing.T
	bodies   []string
	status   int
	err      error
	requests []*http.Request
	proxy    string
}

func (m *balanceProviderTransport) DoWithTLS(r *http.Request, proxy string, id int64, concurrency int, profile *tlsfingerprint.Profile) (*http.Response, error) {
	m.t.Helper()
	require.Equal(m.t, http.MethodGet, r.Method)
	require.Equal(m.t, "https", r.URL.Scheme)
	require.Nil(m.t, r.Body)
	require.True(m.t, HTTPUpstreamPublicHostsOnly(r.Context()))
	require.True(m.t, HTTPUpstreamRedirectsDisabled(r.Context()))
	_, hasDeadline := r.Context().Deadline()
	require.True(m.t, hasDeadline)
	require.Equal(m.t, int64(17), id)
	require.Positive(m.t, concurrency)
	m.requests = append(m.requests, r)
	m.proxy = proxy
	if m.err != nil {
		return nil, m.err
	}
	require.NotEmpty(m.t, m.bodies, "unexpected balance request")
	body := m.bodies[0]
	m.bodies = m.bodies[1:]
	return &http.Response{StatusCode: m.status, Header: http.Header{"Retry-After": []string{"121"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func balanceProviderFixture(t *testing.T, bodies ...string) (*upstreamBalanceProvider, *balanceProviderTransport, *Account) {
	t.Helper()
	transport := &balanceProviderTransport{t: t, bodies: bodies, status: http.StatusOK}
	provider := newUpstreamBalanceProvider(&AccountTestService{cfg: &config.Config{}, httpUpstream: transport})
	a := &Account{ID: 17, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{
		"base_url": "https://Relay.example:443/tenant/v1/", "api_key": "synthetic-inference", "header_overrides": map[string]any{"X-Foreign": "unrelated"},
	}}
	return provider, transport, a
}

func expectBalanceError(t *testing.T, reading *UpstreamBalanceReading, err error, code string) time.Duration {
	t.Helper()
	require.Nil(t, reading)
	var probeErr *UpstreamBalanceProbeError
	require.ErrorAs(t, err, &probeErr)
	require.Equal(t, code, probeErr.Code)
	require.EqualError(t, err, code)
	return probeErr.RetryAfter
}

func TestUpstreamBalanceProviderSub2API(t *testing.T) {
	for _, tc := range []struct {
		name, body, kind, unit, window string
		amount                         float64
	}{
		{"wallet", `{"mode":"unrestricted","isValid":true,"balance":"128.6","remaining":128.6,"unit":"USD"}`, "wallet", "USD", "", 128.6},
		{"real zero", `{"mode":"unrestricted","balance":0,"unit":"CNY"}`, "wallet", "CNY", "", 0},
		{"debt", `{"mode":"unrestricted","balance":-2.5}`, "wallet", "USD", "", -2.5},
		{"key exhausted", `{"mode":"quota_limited","quota":{"remaining":0,"limit":50,"used":50,"unit":"USD"}}`, "key", "USD", "", 0},
		{"rate limited", `{"mode":"quota_limited","rate_limits":[{"window":"5h","limit":10,"remaining":8},{"window":"1d","limit":20,"remaining":3,"reset_at":"2027-01-11T00:00:00Z"}]}`, "key", "USD", "1d", 3},
		{"subscription", `{"mode":"unrestricted","remaining":19,"subscription":{"daily_limit_usd":20}}`, "subscription", "USD", "", 19},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, transport, a := balanceProviderFixture(t, tc.body)
			require.Equal(t, []string{"sub2api", "newapi"}, upstreamBalanceTemplates(a))
			v, err := p.Fetch(t.Context(), a, UpstreamBalanceSettings{Template: "sub2api"})
			require.NoError(t, err)
			require.Equal(t, tc.kind, v.Kind)
			require.Equal(t, tc.unit, v.Unit)
			require.Equal(t, tc.window, v.Window)
			require.NotNil(t, v.Amount)
			require.InDelta(t, tc.amount, *v.Amount, 1e-8)
			if tc.window != "" {
				require.NotNil(t, v.ResetAt)
				require.Equal(t, 20.0, *v.Limit)
			}
			require.Len(t, transport.requests, 1)
			req := transport.requests[0]
			require.Equal(t, "https://relay.example/tenant/v1/usage", req.URL.String())
			require.Equal(t, "Bearer synthetic-inference", req.Header.Get("Authorization"))
			require.Empty(t, req.Header.Get("New-Api-User"))
			require.Equal(t, HTTPUpstreamProfileOpenAI, HTTPUpstreamProfileFromContext(req.Context()))
			require.Nil(t, a.Extra)
		})
	}
	p, _, a := balanceProviderFixture(t, `{"mode":"unrestricted","remaining":-1,"subscription":{"daily_limit_usd":null}}`)
	v, err := p.Fetch(t.Context(), a, UpstreamBalanceSettings{Template: "sub2api"})
	require.NoError(t, err)
	require.True(t, v.Unlimited)
	require.Nil(t, v.Amount)
	require.Equal(t, "subscription", v.Kind)
}

func TestUpstreamBalanceProviderNewAPI(t *testing.T) {
	p, m, a := balanceProviderFixture(t, `{"success":true,"data":{"id":12,"quota":3140000,"used_quota":2500000}}`)
	cfg := UpstreamBalanceSettings{Template: "newapi", UserID: 12, AccessToken: "synthetic-management"}
	a.Type = AccountTypeUpstream
	a.Proxy = &Proxy{ID: 99, Protocol: "socks5", Host: "proxy.example", Port: 1080, Status: StatusActive}
	a.ProxyID = &a.Proxy.ID
	v, err := p.Fetch(t.Context(), a, cfg)
	require.NoError(t, err)
	require.Equal(t, "wallet", v.Kind)
	require.InDelta(t, 6.28, *v.Amount, 1e-8)
	require.Equal(t, "socks5://proxy.example:1080", m.proxy)
	require.Len(t, m.requests, 1)
	r := m.requests[0]
	require.Equal(t, "https://relay.example/tenant/api/user/self", r.URL.String())
	require.Equal(t, "Bearer synthetic-management", r.Header.Get("Authorization"))
	require.Equal(t, "12", r.Header.Get("New-Api-User"))
	require.Empty(t, r.Header.Get("X-Foreign"))
	for _, bad := range []UpstreamBalanceSettings{{Template: "newapi", UserID: 12}, {Template: "newapi", AccessToken: "synthetic-management"}} {
		value, e := p.Fetch(t.Context(), a, bad)
		expectBalanceError(t, value, e, "missing_credentials")
	}
	require.Len(t, m.requests, 1)
	for _, body := range []string{`{"success":true,"data":{"id":4,"quota":1}}`, `{"success":true,"data":{"id":12}}`, `{"success":false,"data":{"id":12,"quota":0}}`, `{"success":true,"data":{"id":12,"quota":"NaN"}}`} {
		m.bodies = []string{body}
		value, e := p.Fetch(t.Context(), a, cfg)
		expectBalanceError(t, value, e, "invalid_response")
	}
}

func TestUpstreamBalanceProviderWallets(t *testing.T) {
	for _, tc := range []struct {
		platform, body, endpoint, unit string
		amount                         float64
	}{
		{PlatformDeepseek, `{"is_available":true,"balance_infos":[{"currency":"USD","total_balance":"0.15"},{"currency":"CNY","total_balance":"9.99"}]}`, "https://api.deepseek.com/user/balance", "quota", 10.14},
		{PlatformDeepseek, `{"is_available":false,"balance_infos":[{"currency":"CNY","total_balance":0}]}`, "https://api.deepseek.com/user/balance", "CNY", 0},
		{PlatformKimi, `{"code":0,"data":{"available_balance":"1.23"}}`, "https://api.moonshot.cn/v1/users/me/balance", "CNY", 1.23},
	} {
		p, m, a := balanceProviderFixture(t, tc.body)
		a.Platform = tc.platform
		delete(a.Credentials, "base_url")
		require.Equal(t, []string{"native"}, upstreamBalanceTemplates(a))
		v, err := p.Fetch(t.Context(), a, UpstreamBalanceSettings{Template: "native"})
		require.NoError(t, err)
		require.Equal(t, "wallet", v.Kind)
		require.Equal(t, tc.unit, v.Unit)
		require.InDelta(t, tc.amount, *v.Amount, 1e-8)
		require.Equal(t, tc.endpoint, m.requests[0].URL.String())
		require.Nil(t, a.Extra)
	}
}

func TestUpstreamBalanceProviderOAuth(t *testing.T) {
	p, m, a := balanceProviderFixture(t, `{"five_hour":{"utilization":10},"seven_day":{"utilization":85.5,"resets_at":"2026-12-29T11:00:00Z"}}`, `{"account_id":"team","rate_limit":{"primary_window":{"used_percent":100,"limit_window_seconds":18000,"reset_at":1800000000},"secondary_window":null}}`)
	a.Platform, a.Type = PlatformAnthropic, AccountTypeOAuth
	a.Credentials = map[string]any{"scope": "user:profile user:inference", "access_token": "synthetic-oauth"}
	cfg := UpstreamBalanceSettings{Template: "native"}
	v, err := p.Fetch(t.Context(), a, cfg)
	require.NoError(t, err)
	require.Equal(t, "subscription", v.Kind)
	require.Equal(t, "%", v.Unit)
	require.Equal(t, 14.5, *v.Amount)
	require.Equal(t, 100.0, *v.Limit)
	require.Equal(t, "7d", v.Window)
	require.NotNil(t, v.ResetAt)
	require.Equal(t, "https://api.anthropic.com/api/oauth/usage", m.requests[0].URL.String())
	require.Equal(t, "oauth-2025-04-20", m.requests[0].Header.Get("anthropic-beta"))
	require.Equal(t, "Bearer synthetic-oauth", m.requests[0].Header.Get("Authorization"))
	a.Credentials["scope"] = "user:inference"
	v, err = p.Fetch(t.Context(), a, cfg)
	expectBalanceError(t, v, err, "unauthorized")
	a.Platform = PlatformOpenAI
	v, err = p.Fetch(t.Context(), a, cfg)
	expectBalanceError(t, v, err, "missing_credentials")
	a.Credentials["organization_id"] = "team"
	a.Credentials["chatgpt_account_is_fedramp"] = true
	v, err = p.Fetch(t.Context(), a, cfg)
	require.NoError(t, err)
	require.Equal(t, "5h", v.Window)
	require.Equal(t, 0.0, *v.Amount)
	require.Equal(t, int64(1800000000), v.ResetAt.Unix())
	require.Len(t, m.requests, 2)
	require.Equal(t, chatGPTUsageURL, m.requests[1].URL.String())
	require.Equal(t, "team", m.requests[1].Header.Get("chatgpt-account-id"))
	require.Equal(t, "true", m.requests[1].Header.Get("x-openai-fedramp"))
	require.Nil(t, a.Extra)
}

func TestUpstreamBalanceProviderCredits(t *testing.T) {
	for _, tc := range []struct {
		platform, me, body, endpoint string
		amount                       float64
	}{
		{PlatformCline, `{"success":true,"data":{"id":"user-1"}}`, `{"success":true,"data":{"balance":1250065,"userId":"user-1"}}`, clineAPIBase + "/api/v1/users/user-1/balance", 1.2501},
		{PlatformCommandCode, `{"org":{"id":"team+1"}}`, `{"credits":{"monthlyCredits":5,"purchasedCredits":"2.2","freeCredits":1}}`, commandCodeAPIBase + "/alpha/billing/credits?orgId=team%2B1", 8.2},
		{PlatformCommandCode, `{"org":null}`, `{"credits":{"monthlyCredits":0,"purchasedCredits":0,"freeCredits":0}}`, commandCodeAPIBase + "/alpha/billing/credits", 0},
	} {
		p, m, a := balanceProviderFixture(t, tc.me, tc.body)
		a.Platform = tc.platform
		delete(a.Credentials, "base_url")
		v, err := p.Fetch(t.Context(), a, UpstreamBalanceSettings{Template: "native"})
		require.NoError(t, err)
		require.Equal(t, "credits", v.Kind)
		require.Equal(t, "credits", v.Unit)
		require.InDelta(t, tc.amount, *v.Amount, 1e-8)
		require.Len(t, m.requests, 2)
		require.Equal(t, tc.endpoint, m.requests[1].URL.String())
		require.Nil(t, a.Extra)
	}
}

func TestUpstreamBalanceProviderInvalidResponse(t *testing.T) {
	for _, body := range []string{
		`not-json`, `{}`, `null`, `{"mode":"unrestricted","balance":null}`, `{"mode":"unrestricted","balance":"NaN"}`,
		`{"mode":"unrestricted","balance":"+Inf"}`, `{"mode":"unrestricted","balance":1e999}`, `{"mode":"unrestricted","remaining":0,"planName":"wallet"}`,
		`{"mode":"unrestricted","balance":0,"error":"synthetic response secret"}`, `{"mode":"unrestricted","balance":0,"unit":"some arbitrary raw text"}`,
		`{"mode":"quota_limited","quota":{"remaining":0}}`, `{"mode":"quota_limited","rate_limits":[]}`, `{"mode":"unrestricted","remaining":0,"subscription":null}`,
		`{"mode":"unrestricted","balance":10}` + strings.Repeat(" ", cnBalanceMaxBodyBytes),
	} {
		p, _, a := balanceProviderFixture(t, body)
		v, err := p.Fetch(t.Context(), a, UpstreamBalanceSettings{Template: "sub2api"})
		expectBalanceError(t, v, err, "invalid_response")
	}
	for _, tc := range []struct {
		platform string
		bodies   []string
	}{
		{PlatformDeepseek, []string{`{"balance_infos":[]}`}},
		{PlatformDeepseek, []string{`{"balance_infos":[{"currency":"USD","total_balance":1},{"currency":"CNY","total_balance":null}]}`}},
		{PlatformKimi, []string{`{"code":1,"data":{"available_balance":0}}`}},
		{PlatformCline, []string{`{"success":true,"data":{"id":"../admin"}}`}},
		{PlatformCommandCode, []string{`{"org":{}}`}},
		{PlatformCommandCode, []string{`{"org":null}`, `{"credits":{}}`}},
		{PlatformAnthropic, []string{`{"five_hour":{"resets_at":null}}`}},
		{PlatformOpenAI, []string{`{"rate_limit":{"primary_window":{"used_percent":101}}}`}},
		{PlatformOpenAI, []string{`{"account_id":"other","rate_limit":{"primary_window":{"used_percent":1}}}`}},
	} {
		p, _, a := balanceProviderFixture(t, tc.bodies...)
		a.Platform = tc.platform
		delete(a.Credentials, "base_url")
		if a.Platform == PlatformAnthropic || a.Platform == PlatformOpenAI {
			a.Type = AccountTypeOAuth
			a.Credentials["access_token"] = "synthetic-oauth"
			a.Credentials["chatgpt_account_id"] = "team"
		}
		v, err := p.Fetch(t.Context(), a, UpstreamBalanceSettings{Template: "native"})
		expectBalanceError(t, v, err, "invalid_response")
	}
}

func TestUpstreamBalanceProviderSafeErrors(t *testing.T) {
	for status, code := range map[int]string{301: "unavailable", 401: "unauthorized", 403: "unauthorized", 404: "unsupported", 405: "unsupported", 408: "timeout", 429: "rate_limited", 500: "unavailable", 504: "timeout"} {
		p, m, a := balanceProviderFixture(t, "synthetic response secret")
		m.status = status
		v, err := p.Fetch(t.Context(), a, UpstreamBalanceSettings{Template: "sub2api"})
		retryAfter := expectBalanceError(t, v, err, code)
		if status == 429 {
			require.Equal(t, 121*time.Second, retryAfter)
		}
	}
	p, m, a := balanceProviderFixture(t)
	m.err = errors.New("synthetic transport secret")
	v, err := p.Fetch(t.Context(), a, UpstreamBalanceSettings{Template: "sub2api"})
	expectBalanceError(t, v, err, "unavailable")
	m.err = context.DeadlineExceeded
	v, err = p.Fetch(t.Context(), a, UpstreamBalanceSettings{Template: "sub2api"})
	expectBalanceError(t, v, err, "timeout")
}

func TestUpstreamBalanceProviderNoUnsafeOutbound(t *testing.T) {
	p, m, a := balanceProviderFixture(t)
	cfg := UpstreamBalanceSettings{Template: "sub2api"}
	p.test.cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	p.test.cfg.Security.URLAllowlist.AllowPrivateHosts = true
	for _, raw := range []string{"http://relay.example", "https://localhost", "https://10.0.0.1", "https://[::1]", "https://relay.example/a/../b", "https://user@relay.example", "https://relay.example?secret=1", "https://relay.example/#secret", "https://relay.example/%2frelative"} {
		a.Credentials["base_url"] = raw
		require.Empty(t, upstreamBalanceTemplates(a), raw)
		v, err := p.Fetch(t.Context(), a, cfg)
		expectBalanceError(t, v, err, "invalid_source")
	}
	for _, official := range []string{DefaultMiniMaxBaseURL, "https://api.moonshot.ai/v1", "https://api.kimi.ai/coding", "https://chatgpt.com"} {
		a.Credentials["base_url"] = official
		require.Empty(t, upstreamBalanceTemplates(a), official)
	}
	a.Credentials["base_url"] = "https://api.openai.com"
	v, err := p.Fetch(t.Context(), a, cfg)
	expectBalanceError(t, v, err, "unsupported")
	a.Credentials["base_url"] = "https://relay.example"
	p.test.cfg.Security.URLAllowlist.Enabled = true
	p.test.cfg.Security.URLAllowlist.UpstreamHosts = []string{"different.example"}
	v, err = p.Fetch(t.Context(), a, cfg)
	expectBalanceError(t, v, err, "invalid_source")
	p.test.cfg.Security.URLAllowlist.Enabled = false
	id := int64(10)
	a.ProxyID = &id
	v, err = p.Fetch(t.Context(), a, cfg)
	expectBalanceError(t, v, err, "proxy_unavailable")
	a.Proxy = &Proxy{ID: 11, Host: "proxy.example", Protocol: "http", Port: 3128, Status: StatusActive}
	v, err = p.Fetch(t.Context(), a, cfg)
	expectBalanceError(t, v, err, "proxy_unavailable")
	expired := time.Now().Add(-1 * time.Minute)
	a.Proxy.ID = id
	a.Proxy.ExpiresAt = &expired
	v, err = p.Fetch(t.Context(), a, cfg)
	expectBalanceError(t, v, err, "proxy_unavailable")
	a.ProxyID, a.Proxy = nil, nil
	for _, platform := range []string{PlatformKimi, PlatformDeepseek, PlatformCommandCode, PlatformCline} {
		a.Platform = platform
		v, err = p.Fetch(t.Context(), a, UpstreamBalanceSettings{Template: "native"})
		expectBalanceError(t, v, err, "unsupported")
	}
	a.Type, a.Platform = AccountTypeOAuth, PlatformOpenAI
	require.Empty(t, upstreamBalanceTemplates(a))
	delete(a.Credentials, "base_url")
	a.ParentAccountID = &id
	require.Empty(t, upstreamBalanceTemplates(a))
	a.ParentAccountID = nil
	a.Credentials[openAIAuthModeCredentialKey] = OpenAIAuthModeAgentIdentity
	require.Empty(t, upstreamBalanceTemplates(a))
	require.Empty(t, m.requests)
}
