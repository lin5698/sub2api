package service

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"
)

type upstreamBalanceFetcher interface {
	Fetch(context.Context, *Account, UpstreamBalanceSettings) (*UpstreamBalanceReading, error)
}

// All callers share the same concurrency limit, including draft checks. There
// is no dependency on the gateway's scheduler, accounting or quota writers.
type UpstreamBalanceService struct {
	accounts AccountRepository
	repo     UpstreamBalanceRepository
	provider upstreamBalanceFetcher
	cipher   SecretEncryptor
	slots    chan struct{}
	active   sync.Map
	now      func() time.Time
	stop     context.CancelFunc
	wg       sync.WaitGroup
}

func NewUpstreamBalanceService(accounts AccountRepository, repo UpstreamBalanceRepository, test *AccountTestService, cipher SecretEncryptor) *UpstreamBalanceService {
	return &UpstreamBalanceService{accounts: accounts, repo: repo, provider: newUpstreamBalanceProvider(test), cipher: cipher, slots: make(chan struct{}, 4), now: time.Now}
}

func ProvideUpstreamBalanceService(accounts AccountRepository, repo UpstreamBalanceRepository, test *AccountTestService, cipher SecretEncryptor) *UpstreamBalanceService {
	s := NewUpstreamBalanceService(accounts, repo, test, cipher)
	ctx, cancel := context.WithCancel(context.Background())
	s.stop = cancel
	s.wg.Go(func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := s.runDue(ctx); err != nil && ctx.Err() == nil {
					// Provider errors are per-source snapshots. Neither request
					// details nor database error strings belong in this log.
					slog.Warn("[UpstreamBalance] scheduled balance refresh failed")
				}
			}
		}
	})
	return s
}

func (s *UpstreamBalanceService) Stop() {
	if s != nil && s.stop != nil {
		s.stop()
		s.wg.Wait()
	}
}

func (s *UpstreamBalanceService) runDue(parent context.Context) error {
	// Leave time for cancellation before the repository's one-minute lease.
	ctx, cancel := context.WithTimeout(parent, 55*time.Second)
	defer cancel()
	ids, err := s.repo.ClaimDue(ctx, s.now(), UpstreamBalanceBatchLimit)
	if err != nil || len(ids) == 0 {
		return err
	}
	_, err = s.refresh(ctx, ids, true)
	return err
}

func (s *UpstreamBalanceService) checkRetry(ctx context.Context, key string) error {
	snapshots, err := s.repo.Snapshots(ctx, []string{key})
	if err != nil {
		return err
	}
	if at := snapshots[key].RetryAt; at != nil {
		if delay := at.Sub(s.now()); delay > 0 {
			return &UpstreamBalanceProbeError{Code: "rate_limited", RetryAfter: delay}
		}
	}
	return nil
}

func (s *UpstreamBalanceService) acquire(ctx context.Context) error {
	select {
	case s.slots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *UpstreamBalanceService) release() { <-s.slots }

func (s *UpstreamBalanceService) fetch(ctx context.Context, a *Account, req UpstreamBalanceSettings) (*UpstreamBalanceReading, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	reading, err := s.provider.Fetch(ctx, a, req)
	if err == nil && reading == nil {
		return invalidUpstreamBalance()
	}
	return reading, err
}

func (s *UpstreamBalanceService) Refresh(ctx context.Context, ids []int64) (*UpstreamBalanceBatch, error) {
	if len(ids) == 0 || len(ids) > UpstreamBalanceBatchLimit {
		return nil, errInvalidBalanceSettings
	}
	for _, id := range ids {
		if id <= 0 {
			return nil, errInvalidBalanceSettings
		}
	}
	return s.refresh(ctx, ids, false)
}

func (s *UpstreamBalanceService) refresh(ctx context.Context, ids []int64, automatic bool) (*UpstreamBalanceBatch, error) {
	accounts, err := s.accounts.GetByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	configs, err := s.repo.Configs(ctx, ids)
	if err != nil {
		return nil, err
	}
	targets := make([]*Account, 0, len(accounts))
	seen := make(map[string]bool)
	for _, a := range accounts {
		cfg := configs[a.ID]
		if automatic && cfg.IntervalMinutes == 0 || seen[cfg.SourceKey] || !balanceConfigMatches(a, cfg) {
			continue
		}
		targets = append(targets, a)
		seen[cfg.SourceKey] = true
	}
	// Use a slot per result so one account's failure cannot cancel its peers.
	outcomes := make([]string, len(targets))
	var group errgroup.Group
	group.SetLimit(cap(s.slots))
	for i, a := range targets {
		cfg := configs[a.ID]
		group.Go(func() error {
			if _, busy := s.active.LoadOrStore(cfg.SourceKey, struct{}{}); busy {
				return nil
			}
			defer s.active.Delete(cfg.SourceKey)
			var err error
			outcomes[i], err = s.refreshSource(ctx, cfg, automatic)
			return err
		})
	}
	if err := group.Wait(); err != nil {
		return nil, err
	}
	result := &UpstreamBalanceBatch{}
	for _, outcome := range outcomes {
		switch outcome {
		case "updated":
			result.Updated++
		case "failed":
			result.Failed++
		}
	}
	result.Queried = result.Updated + result.Failed
	result.Skipped = len(ids) - result.Queried
	return result, nil
}

func (s *UpstreamBalanceService) refreshSource(ctx context.Context, cfg UpstreamBalanceConfig, automatic bool) (string, error) {
	if err := s.acquire(ctx); err != nil {
		return "", err
	}
	defer s.release()
	// Re-read after queueing. An operator may have changed the destination,
	// disabled checks or rotated the token while another batch held the slot.
	a, err := s.accounts.GetByID(ctx, cfg.AccountID)
	if errors.Is(err, ErrAccountNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if a == nil || !balanceConfigMatches(a, cfg) {
		return "", nil
	}
	configs, err := s.repo.Configs(ctx, []int64{cfg.AccountID})
	if err != nil {
		return "", err
	}
	live := configs[cfg.AccountID]
	if live.Version != cfg.Version || live.SourceKey != cfg.SourceKey || !balanceConfigMatches(a, live) || automatic && live.IntervalMinutes == 0 {
		return "", nil
	}
	snapshots, err := s.repo.Snapshots(ctx, []string{cfg.SourceKey})
	if err != nil {
		return "", err
	}
	last := snapshots[cfg.SourceKey]
	start := s.now()
	if last.RetryAt != nil && last.RetryAt.After(start) || automatic && last.CheckedAt.Add(time.Duration(live.IntervalMinutes)*time.Minute).After(start) {
		return "", nil
	}
	req := UpstreamBalanceSettings{Template: cfg.Template, UserID: cfg.UserID}
	// Compare attempt start times, so a slow old request cannot overwrite a
	// newer result. Use the completion time for success and Retry-After.
	snap := UpstreamBalanceSnapshot{SourceKey: cfg.SourceKey, CheckedAt: start}
	if cfg.Template == "newapi" {
		req.AccessToken, err = s.savedToken(a, cfg)
	}
	if errors.Is(err, ErrUpstreamBalanceChanged) {
		return "", nil
	}
	if err == nil {
		snap.Reading, err = s.fetch(ctx, a, req)
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	now := s.now()
	outcome := "updated"
	if err != nil {
		outcome = "failed"
		snap.Reading, snap.ErrorCode = nil, "unavailable"
		var probe *UpstreamBalanceProbeError
		if errors.As(err, &probe) {
			switch probe.Code {
			case "unsupported", "invalid_source", "proxy_unavailable", "unauthorized", "timeout", "invalid_response", "missing_credentials":
				snap.ErrorCode = probe.Code
			case "rate_limited":
				snap.ErrorCode = probe.Code
				delay := probe.RetryAfter
				if delay <= 0 {
					delay = time.Minute
				}
				retry := now.Add(min(delay, 24*time.Hour))
				snap.RetryAt = &retry
			}
		}
	} else {
		snap.SuccessAt = &now
	}
	// An account can be edited or deleted while the upstream is answering.
	// The repository independently checks the config version at write time.
	current, err := s.accounts.GetByID(ctx, a.ID)
	if errors.Is(err, ErrAccountNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if current == nil || !balanceConfigMatches(current, cfg) {
		return "", nil
	}
	err = s.repo.SaveSnapshot(ctx, a.ID, cfg.Version, snap)
	if errors.Is(err, ErrUpstreamBalanceChanged) {
		return "", nil
	}
	return outcome, err
}
