package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Implement only the reads used by the service. An accidental billing,
// scheduling or account update through the embedded interface will panic.
type balanceTestAccounts struct {
	AccountRepository
	rows map[int64]*Account
}

func (r *balanceTestAccounts) GetByID(_ context.Context, id int64) (*Account, error) {
	a := r.rows[id]
	if a == nil {
		return nil, ErrAccountNotFound
	}
	clone := *a
	clone.Credentials = maps.Clone(a.Credentials)
	clone.Extra = maps.Clone(a.Extra)
	return &clone, nil
}
func (r *balanceTestAccounts) GetByIDs(ctx context.Context, ids []int64) ([]*Account, error) {
	var rows []*Account
	for _, id := range ids {
		if a, err := r.GetByID(ctx, id); err == nil {
			rows = append(rows, a)
		}
	}
	return rows, nil
}

type balanceTestStore struct {
	mu      sync.Mutex
	configs map[int64]UpstreamBalanceConfig
	snaps   map[string]UpstreamBalanceSnapshot
	due     []int64
}

func (s *balanceTestStore) Configs(context.Context, []int64) (map[int64]UpstreamBalanceConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.configs), nil
}
func (s *balanceTestStore) Snapshots(context.Context, []string) (map[string]UpstreamBalanceSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.snaps), nil
}
func (s *balanceTestStore) SaveConfig(_ context.Context, cfg UpstreamBalanceConfig, expected int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.configs[cfg.AccountID].Version != expected {
		return ErrUpstreamBalanceChanged
	}
	cfg.Version = expected + 1
	s.configs[cfg.AccountID] = cfg
	return nil
}
func (s *balanceTestStore) SaveSnapshot(_ context.Context, id, version int64, snap UpstreamBalanceSnapshot) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.configs[id].Version != version {
		return ErrUpstreamBalanceChanged
	}
	s.snaps[snap.SourceKey] = snap
	return nil
}
func (s *balanceTestStore) ClaimDue(context.Context, time.Time, int) ([]int64, error) {
	return s.due, nil
}

type balanceTestCipher struct{ decrypts atomic.Int32 }

func (*balanceTestCipher) Encrypt(value string) (string, error) {
	if value != "synthetic-management" {
		return "", errors.New("unexpected token")
	}
	return "fixture-ciphertext", nil
}
func (c *balanceTestCipher) Decrypt(value string) (string, error) {
	c.decrypts.Add(1)
	if value != "fixture-ciphertext" {
		return "", errors.New("fixture failure")
	}
	return "synthetic-management", nil
}

type balanceFetchFunc func(context.Context, *Account, UpstreamBalanceSettings) (*UpstreamBalanceReading, error)

func (f balanceFetchFunc) Fetch(ctx context.Context, a *Account, req UpstreamBalanceSettings) (*UpstreamBalanceReading, error) {
	return f(ctx, a, req)
}
func balanceTestValue(amount float64) *UpstreamBalanceReading {
	return &UpstreamBalanceReading{Kind: "wallet", Unit: "USD", Amount: &amount}
}
func balanceTestSetup(n int) (*UpstreamBalanceService, *balanceTestAccounts, *balanceTestStore) {
	accounts := &balanceTestAccounts{rows: make(map[int64]*Account)}
	for id := int64(1); id <= int64(n); id++ {
		accounts.rows[id] = &Account{ID: id, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": "https://Relay.example:443/a/v1/", "api_key": fmt.Sprintf("synthetic-account-%d", id)}}
	}
	repo := &balanceTestStore{configs: make(map[int64]UpstreamBalanceConfig), snaps: make(map[string]UpstreamBalanceSnapshot)}
	return NewUpstreamBalanceService(accounts, repo, nil, &balanceTestCipher{}), accounts, repo
}

func TestUpstreamBalanceDraftTargetChange(t *testing.T) {
	s, accounts, repo := balanceTestSetup(1)
	var calls atomic.Int32
	s.provider = balanceFetchFunc(func(context.Context, *Account, UpstreamBalanceSettings) (*UpstreamBalanceReading, error) {
		calls.Add(1)
		return balanceTestValue(12), nil
	})
	ctx := t.Context()
	list, err := s.List(ctx, []Account{*accounts.rows[1]})
	require.NoError(t, err)
	item := list.Items[0]
	require.Equal(t, "relay.example", item.Source)
	req := UpstreamBalanceSettings{Template: "newapi", UserID: 7, AccessToken: "synthetic-management", ExpectedSource: item.Source, TargetRevision: item.TargetRevision}
	accounts.rows[1].Credentials["base_url"] = "https://relay.example/b/v1"
	_, err = s.Test(ctx, 1, req)
	require.ErrorIs(t, err, ErrUpstreamBalanceChanged)
	require.ErrorIs(t, s.Save(ctx, 1, req), ErrUpstreamBalanceChanged)
	require.Zero(t, calls.Load())
	require.Empty(t, repo.configs)
	require.NotEmpty(t, item.TargetRevision)
}

func TestUpstreamBalanceProviderIdentityRotation(t *testing.T) {
	t.Run("Claude stable Extra identity", func(t *testing.T) {
		a := &Account{ID: 2, Type: AccountTypeOAuth, Platform: PlatformAnthropic, Credentials: map[string]any{"access_token": "old"}, Extra: map[string]any{"account_uuid": "user-A", "org_uuid": "org-A"}}
		before := upstreamBalanceBinding(a, "native")
		require.NotEmpty(t, before)
		a.Credentials["access_token"] = "fresh"
		require.Equal(t, before, upstreamBalanceBinding(a, "native"))
		a.Extra["org_uuid"] = "org-B"
		require.NotEqual(t, before, upstreamBalanceBinding(a, "native"))
		a.Extra["org_uuid"] = "org-A"
		a.Extra["account_uuid"] = "user-B"
		require.NotEqual(t, before, upstreamBalanceBinding(a, "native"))
	})
	t.Run("Codex user in the same workspace", func(t *testing.T) {
		a := &Account{ID: 3, Type: AccountTypeOAuth, Platform: PlatformOpenAI, Credentials: map[string]any{"access_token": "old", "chatgpt_account_id": "team", "chatgpt_user_id": "person-A"}}
		before := upstreamBalanceBinding(a, "native")
		require.NotEmpty(t, before)
		a.Credentials["access_token"] = "fresh"
		require.Equal(t, before, upstreamBalanceBinding(a, "native"))
		a.Credentials["chatgpt_user_id"] = "person-B"
		require.NotEqual(t, before, upstreamBalanceBinding(a, "native"))
	})
}

func TestUpstreamBalanceQueuedDisable(t *testing.T) {
	s, _, repo := balanceTestSetup(5)
	ctx := t.Context()
	for id := int64(1); id <= 5; id++ {
		require.NoError(t, s.Save(ctx, id, UpstreamBalanceSettings{Template: "sub2api", IntervalMinutes: 5}))
		repo.due = append(repo.due, id)
	}
	var calls atomic.Int32
	gate := make(chan struct{})
	entered := make(chan struct{}, 5)
	s.provider = balanceFetchFunc(func(ctx context.Context, a *Account, _ UpstreamBalanceSettings) (*UpstreamBalanceReading, error) {
		calls.Add(1)
		entered <- struct{}{}
		select {
		case <-gate:
			return balanceTestValue(1), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	done := make(chan error, 1)
	go func() { done <- s.runDue(ctx) }()
	for range 4 {
		select {
		case <-entered:
		case <-time.After(3 * time.Second):
			t.Fatal("worker did not enter")
		}
	}
	require.NoError(t, s.Save(ctx, 5, UpstreamBalanceSettings{Version: 1}))
	close(gate)
	require.NoError(t, <-done)
	require.Equal(t, int32(4), calls.Load(), "a disabled queued source must not send a request")
	require.Len(t, repo.snaps, 4)
}

func TestUpstreamBalanceTokenPrivacyAndBinding(t *testing.T) {
	s, accounts, repo := balanceTestSetup(1)
	ctx := t.Context()
	a := accounts.rows[1]
	list, err := s.List(ctx, []Account{*a})
	require.NoError(t, err)
	req := UpstreamBalanceSettings{Template: "newapi", AccessToken: "synthetic-management", UserID: 17, ExpectedSource: "relay.example", TargetRevision: list.Items[0].TargetRevision}
	require.NoError(t, s.Save(ctx, 1, req))
	cfg := repo.configs[1]
	require.Equal(t, "fixture-ciphertext", cfg.EncryptedToken)
	require.Zero(t, cfg.IntervalMinutes)
	require.ErrorIs(t, s.Save(ctx, 1, req), ErrUpstreamBalanceChanged)
	list, err = s.List(ctx, []Account{*a})
	require.NoError(t, err)
	require.True(t, list.Items[0].HasAccessToken)
	require.Equal(t, "pending", list.Items[0].State)
	require.Nil(t, list.WalletTotal)
	data, err := json.Marshal(list)
	require.NoError(t, err)
	for _, private := range []string{cfg.SourceKey, cfg.Binding, "fixture-ciphertext", "synthetic-management", "synthetic-account", "/a/v1"} {
		require.NotContains(t, string(data), private)
	}
	cipher, ok := s.cipher.(*balanceTestCipher)
	require.True(t, ok, "expected the balance test cipher, got %T", s.cipher)
	require.Zero(t, cipher.decrypts.Load())
	req = UpstreamBalanceSettings{Template: "newapi", Version: 1, UserID: 18}
	require.ErrorIs(t, s.Save(ctx, 1, req), ErrUpstreamBalanceChanged)
	req.UserID = 17
	req.Threshold = 2
	require.NoError(t, s.Save(ctx, 1, req))
	require.Equal(t, int32(1), cipher.decrypts.Load())
	req.Version = 2
	a.Credentials["api_key"] = "changed-principal"
	_, err = s.Test(ctx, 1, req)
	require.ErrorIs(t, err, ErrUpstreamBalanceChanged)
	require.ErrorIs(t, s.Save(ctx, 1, req), ErrUpstreamBalanceChanged)
	result, err := s.Refresh(ctx, []int64{1})
	require.NoError(t, err)
	require.Equal(t, 1, result.Skipped)
	require.Equal(t, int32(1), cipher.decrypts.Load())
	list, err = s.List(ctx, []Account{*a})
	require.NoError(t, err)
	require.False(t, list.Items[0].HasAccessToken)
	require.Equal(t, "source_changed", list.Items[0].ErrorCode)
	require.NoError(t, s.Save(ctx, 1, UpstreamBalanceSettings{Version: 2}))
	require.Empty(t, repo.configs[1].EncryptedToken)
}

func TestUpstreamBalanceSettingsBounds(t *testing.T) {
	s, accounts, _ := balanceTestSetup(1)
	ctx := t.Context()
	// A valid six-decimal threshold must survive the UI's JSON round trip
	// even when scaling it to millionths would lose integer precision.
	require.NoError(t, validateBalanceSettings(accounts.rows[1], UpstreamBalanceSettings{Template: "sub2api", Threshold: 10000000000.000021}))
	for _, req := range []UpstreamBalanceSettings{
		{Template: "other"}, {Template: "native"}, {Template: "sub2api", Threshold: math.NaN()},
		{Template: "sub2api", Threshold: math.Inf(1)}, {Template: "sub2api", Threshold: 1.0000001},
		{Template: "sub2api", Threshold: -1}, {Template: "sub2api", Threshold: 1e12 + 1}, {Template: "sub2api", IntervalMinutes: 1},
		{Template: "sub2api", AccessToken: "other"}, {Template: "newapi", UserID: 1 << 53, AccessToken: "x"},
		{Template: "newapi", UserID: 4, AccessToken: "a b"}, {Template: "newapi", UserID: 4, AccessToken: strings.Repeat("a", 4097)},
		{Template: "", IntervalMinutes: 5}, {Template: "", Threshold: 3},
	} {
		require.ErrorIs(t, s.Save(ctx, 1, req), errInvalidBalanceSettings)
	}
	require.NoError(t, s.Save(ctx, 1, UpstreamBalanceSettings{Template: "sub2api", Threshold: 5.123456, IntervalMinutes: 60}))
	accounts.rows[1] = &Account{ID: 1, Type: AccountTypeOAuth, Platform: PlatformAnthropic}
	require.ErrorIs(t, s.Save(ctx, 1, UpstreamBalanceSettings{Version: 1, Template: "native", Threshold: 100.000001}), errInvalidBalanceSettings)
	require.NoError(t, s.Save(ctx, 1, UpstreamBalanceSettings{Version: 1, Template: "native", Threshold: 100}))
	for _, ids := range [][]int64{nil, {-1}, make([]int64, 13)} {
		_, err := s.Refresh(ctx, ids)
		require.ErrorIs(t, err, errInvalidBalanceSettings)
	}
}

func TestUpstreamBalanceTotalsAndStates(t *testing.T) {
	s, accounts, repo := balanceTestSetup(10)
	ctx := t.Context()
	accounts.rows[2].Credentials["api_key"] = accounts.rows[1].GetCredential("api_key")
	accounts.rows[2].Platform = PlatformOpenAI
	accounts.rows[2].Credentials["base_url"] = "https://relay.example/a"
	accounts.rows[10].Type = "unknown"
	rows := make([]Account, 0, 10)
	for id := int64(1); id <= 10; id++ {
		rows = append(rows, *accounts.rows[id])
		if id > 8 {
			continue
		}
		threshold := 10.0
		if id == 2 {
			threshold = 140
		}
		require.NoError(t, s.Save(ctx, id, UpstreamBalanceSettings{Template: "sub2api", Threshold: threshold}))
	}
	// Same host with a different credential is not sufficient for sharing.
	require.Equal(t, repo.configs[1].SourceKey, repo.configs[2].SourceKey)
	require.NotEqual(t, repo.configs[1].SourceKey, repo.configs[3].SourceKey)
	now := time.Now()
	set := func(id int64, kind, unit string, value float64, code string) {
		key := repo.configs[id].SourceKey
		repo.snaps[key] = UpstreamBalanceSnapshot{SourceKey: key, Reading: &UpstreamBalanceReading{Kind: kind, Unit: unit, Amount: &value}, CheckedAt: now, SuccessAt: &now, ErrorCode: code}
	}
	set(1, "wallet", "USD", 128.6, "")
	set(3, "wallet", "quota", 6.28, "")
	set(4, "wallet", "CNY", 386.5, "")
	set(5, "wallet", "USD", 46.2, "timeout")
	set(6, "key", "USD", 0, "")
	set(7, "credits", "credits", 999, "")
	result, err := s.List(ctx, rows)
	require.NoError(t, err)
	require.Equal(t, 3, result.WalletCount)
	require.Equal(t, 1, result.ExcludedCount)
	require.InDelta(t, 521.38, *result.WalletTotal, 1e-8)
	for i, state := range []string{"ok", "low", "low", "ok", "failed", "empty", "ok", "pending", "off", "unsupported"} {
		require.Equal(t, state, result.Items[i].State)
	}
	require.Equal(t, int64(1), result.Items[1].SourceID)
	require.Equal(t, 2, result.Items[0].Shared)
	require.NotNil(t, result.Items[9].Templates)
	require.Equal(t, 46.2, *result.Items[4].Reading.Amount)
	restricted, err := s.List(ctx, rows[1:2])
	require.NoError(t, err)
	require.Equal(t, 1, restricted.Items[0].Shared)
	require.Equal(t, int64(2), restricted.Items[0].SourceID)
	historical, err := s.List(ctx, rows[4:])
	require.NoError(t, err)
	require.Nil(t, historical.WalletTotal)
	set(5, "wallet", "USD", 0, "")
	zero, err := s.List(ctx, rows[4:])
	require.NoError(t, err)
	require.Equal(t, 0.0, *zero.WalletTotal)
	require.Equal(t, 1, zero.WalletCount)
	empty, err := s.List(ctx, nil)
	require.NoError(t, err)
	require.NotNil(t, empty.Items)
	require.Nil(t, empty.WalletTotal)
}

func TestUpstreamBalanceRetryAndSchedule(t *testing.T) {
	s, _, repo := balanceTestSetup(2)
	ctx := t.Context()
	now := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	require.NoError(t, s.Save(ctx, 1, UpstreamBalanceSettings{Template: "sub2api", IntervalMinutes: 5}))
	require.NoError(t, s.Save(ctx, 2, UpstreamBalanceSettings{Template: "sub2api"}))
	repo.due = []int64{1, 2}
	var calls atomic.Int32
	s.provider = balanceFetchFunc(func(context.Context, *Account, UpstreamBalanceSettings) (*UpstreamBalanceReading, error) {
		if calls.Add(1) == 1 {
			return nil, &UpstreamBalanceProbeError{Code: "rate_limited", RetryAfter: 7 * time.Minute}
		}
		return balanceTestValue(1), nil
	})
	require.NoError(t, s.runDue(ctx))
	require.Equal(t, int32(1), calls.Load())
	snap := repo.snaps[repo.configs[1].SourceKey]
	require.Equal(t, "rate_limited", snap.ErrorCode)
	require.Equal(t, now.Add(7*time.Minute), *snap.RetryAt)
	now = now.Add(6 * time.Minute)
	require.NoError(t, s.runDue(ctx))
	require.Equal(t, int32(1), calls.Load())
	batch, err := s.Refresh(ctx, []int64{1})
	require.NoError(t, err)
	require.Equal(t, 1, batch.Skipped)
	_, err = s.Test(ctx, 1, UpstreamBalanceSettings{Template: "sub2api", Version: 1})
	var rate *UpstreamBalanceProbeError
	require.ErrorAs(t, err, &rate)
	require.Equal(t, time.Minute, rate.RetryAfter)
	now = now.Add(time.Minute)
	require.NoError(t, s.runDue(ctx))
	require.Equal(t, int32(2), calls.Load())
	require.Nil(t, repo.snaps[repo.configs[1].SourceKey].RetryAt)
	require.NoError(t, s.runDue(ctx))
	require.Equal(t, int32(2), calls.Load(), "recent shared snapshots suppress repeated automatic checks")
	batch, err = s.Refresh(ctx, []int64{2, 2, 99})
	require.NoError(t, err)
	require.Equal(t, 1, batch.Updated)
	require.Equal(t, 2, batch.Skipped)
}

func TestUpstreamBalanceLateResultsAndCancellation(t *testing.T) {
	s, accounts, repo := balanceTestSetup(1)
	ctx := t.Context()
	require.NoError(t, s.Save(ctx, 1, UpstreamBalanceSettings{Template: "sub2api"}))
	s.provider = balanceFetchFunc(func(context.Context, *Account, UpstreamBalanceSettings) (*UpstreamBalanceReading, error) {
		accounts.rows[1].Credentials["base_url"] = "https://another.example"
		return balanceTestValue(4), nil
	})
	batch, err := s.Refresh(ctx, []int64{1})
	require.NoError(t, err)
	require.Equal(t, 1, batch.Skipped)
	require.Empty(t, repo.snaps)
	accounts.rows[1].Credentials["base_url"] = "https://relay.example/a"
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	s.provider = balanceFetchFunc(func(context.Context, *Account, UpstreamBalanceSettings) (*UpstreamBalanceReading, error) {
		cancel()
		return nil, errors.New("private")
	})
	_, err = s.Refresh(child, []int64{1})
	require.ErrorIs(t, err, context.Canceled)
	require.Empty(t, repo.snaps)
	s.provider = balanceFetchFunc(func(context.Context, *Account, UpstreamBalanceSettings) (*UpstreamBalanceReading, error) {
		return nil, errors.New("private")
	})
	batch, err = s.Refresh(ctx, []int64{1})
	require.NoError(t, err)
	require.Equal(t, 1, batch.Failed)
	require.Equal(t, "unavailable", repo.snaps[repo.configs[1].SourceKey].ErrorCode)
}

func TestUpstreamBalanceConcurrentSameSource(t *testing.T) {
	s, accounts, repo := balanceTestSetup(2)
	ctx := t.Context()
	accounts.rows[2].Credentials["api_key"] = accounts.rows[1].Credentials["api_key"]
	for _, id := range []int64{1, 2} {
		require.NoError(t, s.Save(ctx, id, UpstreamBalanceSettings{Template: "sub2api"}))
	}
	started := make(chan struct{}, 2)
	gate := make(chan struct{})
	s.provider = balanceFetchFunc(func(ctx context.Context, _ *Account, _ UpstreamBalanceSettings) (*UpstreamBalanceReading, error) {
		started <- struct{}{}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-gate:
			return balanceTestValue(4), nil
		}
	})
	done := make(chan error, 1)
	go func() { _, err := s.Refresh(ctx, []int64{1}); done <- err }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("probe did not start")
	}
	second, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	batch, err := s.Refresh(second, []int64{2})
	close(gate)
	require.NoError(t, <-done)
	require.NoError(t, err)
	require.Equal(t, 1, batch.Skipped)
	require.Len(t, repo.snaps, 1)
	running := ProvideUpstreamBalanceService(accounts, repo, nil, nil)
	running.Stop()
	running.Stop()
}
