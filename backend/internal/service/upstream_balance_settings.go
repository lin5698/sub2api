package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var errInvalidBalanceSettings = infraerrors.BadRequest("UPSTREAM_BALANCE_INVALID", "Invalid upstream balance settings")

// Fingerprints stay in the database. Length framing avoids ambiguous joins
// when a credential, address or identity contains a separator.
func balanceFingerprint(fields ...string) string {
	h := sha256.New()
	for _, field := range fields {
		_, _ = fmt.Fprintf(h, "%d:%s", len(field), field)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func balanceSourceHost(base string) string {
	u, err := url.Parse(base)
	if err != nil {
		return ""
	}
	return u.Host
}

// A draft may outlive an edit to the relay's tenant path. This revision
// covers the visible account and destination, never API keys or proxy secrets.
func balanceTargetRevision(a *Account, base string) string {
	proxyID := int64(0)
	if a.ProxyID != nil {
		proxyID = *a.ProxyID
	}
	return balanceFingerprint("balance-target-v1", strconv.FormatInt(a.ID, 10), a.Platform, a.Type, base, strconv.FormatInt(proxyID, 10))
}

func balanceProxyIdentity(a *Account) string {
	if a.ProxyID == nil {
		return ""
	}
	id := strconv.FormatInt(*a.ProxyID, 10)
	if a.Proxy == nil || a.Proxy.ID != *a.ProxyID {
		return id
	}
	return balanceFingerprint(id, a.Proxy.URL())
}

// A binding protects the saved account, including the inference key on a relay
// using a separate management token. A source describes the actual read-only
// request and can be shared across platforms using the same relay wallet.
func upstreamBalanceBinding(a *Account, template string) string {
	base := upstreamBalanceBaseURL(a, template)
	if base == "" {
		return ""
	}
	identity := strings.TrimSpace(a.GetCredential("api_key"))
	if a.Type == AccountTypeOAuth {
		user := firstNonEmpty(a.GetExtraString("account_uuid"), a.GetCredential("account_uuid"), a.GetClaudeUserID())
		organization := firstNonEmpty(a.GetExtraString("org_uuid"), a.GetCredential("org_uuid"), a.GetCredential("organization_uuid"))
		if a.Platform == PlatformOpenAI {
			user = firstNonEmpty(a.GetChatGPTUserID(), a.GetChatGPTAccountID(), a.GetOpenAIOrganizationID())
			organization = balanceFingerprint(a.GetChatGPTAccountID(), a.GetOpenAIOrganizationID(), strconv.FormatBool(a.IsChatGPTAccountFedRAMP()))
		}
		// Token rotation must not invalidate a stable provider identity. In
		// its absence, never share a reading across empty-key OAuth accounts.
		if user == "" {
			user = strings.TrimSpace(a.GetCredential("access_token"))
		}
		identity = balanceFingerprint(strconv.FormatInt(a.ID, 10), user, organization)
	}
	return balanceFingerprint(template, base, a.Platform, a.Type, identity, balanceProxyIdentity(a))
}

func upstreamBalanceSource(a *Account, req UpstreamBalanceSettings, binding string) string {
	if req.Template == "native" {
		return binding
	}
	key := strings.TrimSpace(a.GetCredential("api_key"))
	if req.Template == "newapi" {
		key = req.AccessToken
	}
	return balanceFingerprint(req.Template, upstreamBalanceBaseURL(a, req.Template), balanceProxyIdentity(a), strconv.FormatInt(req.UserID, 10), key)
}

func balanceConfigMatches(a *Account, cfg UpstreamBalanceConfig) bool {
	return cfg.Template != "" && cfg.AccountID == a.ID && cfg.SourceKey != "" && cfg.Binding != "" && cfg.Binding == upstreamBalanceBinding(a, cfg.Template)
}

func validBalanceToken(token string) bool {
	if len(token) == 0 || len(token) > 4096 {
		return false
	}
	for i := 0; i < len(token); i++ {
		if token[i] < '!' || token[i] > '~' {
			return false
		}
	}
	return true
}

func validateBalanceSettings(a *Account, req UpstreamBalanceSettings) error {
	// Count decimal places without scaling large balances past float64's
	// exact integer range. The UI accepts at most six decimal places.
	_, fraction, _ := strings.Cut(strconv.FormatFloat(req.Threshold, 'f', -1, 64), ".")
	if req.Version < 0 || req.Threshold < 0 || req.Threshold > 1e12 || math.IsNaN(req.Threshold) ||
		len(fraction) > 6 || !slices.Contains([]int{0, 5, 15, 30, 60}, req.IntervalMinutes) {
		return errInvalidBalanceSettings
	}
	if req.Template != "newapi" && (req.UserID != 0 || req.AccessToken != "" || req.ExpectedSource != "" || req.TargetRevision != "") {
		return errInvalidBalanceSettings
	}
	if req.Template == "" {
		if req.IntervalMinutes != 0 || req.Threshold != 0 {
			return errInvalidBalanceSettings
		}
		return nil
	}
	if !slices.Contains(upstreamBalanceTemplates(a), req.Template) {
		return errInvalidBalanceSettings
	}
	if req.Template == "native" && a.Type == AccountTypeOAuth && req.Threshold > 100 {
		return errInvalidBalanceSettings
	}
	if req.Template == "newapi" {
		if req.UserID <= 0 || req.UserID > 1<<53-1 || req.AccessToken != "" && !validBalanceToken(req.AccessToken) {
			return errInvalidBalanceSettings
		}
		// Never accept an endpoint from the client. Only compare the source the
		// operator saw before typing a new token with the server-owned target.
		if req.AccessToken != "" || req.ExpectedSource != "" || req.TargetRevision != "" {
			base := upstreamBalanceBaseURL(a, req.Template)
			if req.ExpectedSource != balanceSourceHost(base) || req.TargetRevision != balanceTargetRevision(a, base) {
				return ErrUpstreamBalanceChanged
			}
		}
	} else if a.Type != AccountTypeOAuth && strings.TrimSpace(a.GetCredential("api_key")) == "" {
		return &UpstreamBalanceProbeError{Code: "missing_credentials"}
	}
	return nil
}

func (s *UpstreamBalanceService) savedToken(a *Account, cfg UpstreamBalanceConfig) (string, error) {
	if cfg.Template != "newapi" || cfg.EncryptedToken == "" || !balanceConfigMatches(a, cfg) {
		return "", ErrUpstreamBalanceChanged
	}
	if s.cipher == nil {
		return "", ErrUpstreamBalanceUnavailable
	}
	token, err := s.cipher.Decrypt(cfg.EncryptedToken)
	if err != nil || !validBalanceToken(token) {
		return "", &UpstreamBalanceProbeError{Code: "missing_credentials"}
	}
	req := UpstreamBalanceSettings{Template: cfg.Template, UserID: cfg.UserID, AccessToken: token}
	if upstreamBalanceSource(a, req, cfg.Binding) != cfg.SourceKey {
		return "", ErrUpstreamBalanceChanged
	}
	return token, nil
}

func (s *UpstreamBalanceService) prepare(ctx context.Context, id int64, req *UpstreamBalanceSettings) (*Account, UpstreamBalanceConfig, error) {
	var empty UpstreamBalanceConfig
	if id <= 0 {
		return nil, empty, errInvalidBalanceSettings
	}
	a, err := s.accounts.GetByID(ctx, id)
	if err != nil {
		return nil, empty, err
	}
	if a == nil {
		return nil, empty, ErrAccountNotFound
	}
	configs, err := s.repo.Configs(ctx, []int64{id})
	if err != nil {
		return nil, empty, err
	}
	old := configs[id]
	if req.Version != old.Version {
		return nil, empty, ErrUpstreamBalanceChanged
	}
	if err := validateBalanceSettings(a, *req); err != nil {
		return nil, empty, err
	}
	cfg := UpstreamBalanceConfig{AccountID: id, Template: req.Template, Threshold: req.Threshold, IntervalMinutes: req.IntervalMinutes, UserID: req.UserID}
	if req.Template == "" {
		return a, cfg, nil
	}
	cfg.Binding = upstreamBalanceBinding(a, req.Template)
	if req.Template == "newapi" && req.AccessToken == "" {
		if old.UserID != req.UserID {
			return nil, empty, ErrUpstreamBalanceChanged
		}
		req.AccessToken, err = s.savedToken(a, old)
		if err != nil {
			return nil, empty, err
		}
		cfg.EncryptedToken = old.EncryptedToken
	}
	cfg.SourceKey = upstreamBalanceSource(a, *req, cfg.Binding)
	return a, cfg, nil
}

// Save never issues an upstream request. Disabling a check clears its token.
func (s *UpstreamBalanceService) Save(ctx context.Context, id int64, req UpstreamBalanceSettings) error {
	_, cfg, err := s.prepare(ctx, id, &req)
	if err != nil {
		return err
	}
	if req.Template == "newapi" && cfg.EncryptedToken == "" {
		if s.cipher == nil {
			return ErrUpstreamBalanceUnavailable
		}
		cfg.EncryptedToken, err = s.cipher.Encrypt(req.AccessToken)
		if err != nil || cfg.EncryptedToken == "" {
			return ErrUpstreamBalanceUnavailable
		}
	}
	return s.repo.SaveConfig(ctx, cfg, req.Version)
}

// Test uses draft credentials once. No configuration or snapshot is written.
func (s *UpstreamBalanceService) Test(ctx context.Context, id int64, req UpstreamBalanceSettings) (*UpstreamBalanceReading, error) {
	if req.Template == "" {
		return nil, errInvalidBalanceSettings
	}
	if err := s.acquire(ctx); err != nil {
		return nil, err
	}
	defer s.release()
	account, cfg, err := s.prepare(ctx, id, &req)
	if err != nil {
		return nil, err
	}
	if err := s.checkRetry(ctx, cfg.SourceKey); err != nil {
		return nil, err
	}
	return s.fetch(ctx, account, req)
}
