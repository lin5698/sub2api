package service

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type nativeSyncFeed struct {
	controlsPricingClient
	target, supplement string
	retirementOnly     bool
	timeoutSupplement  bool
	onFetch            func()
	calls              int
}

func (f *nativeSyncFeed) FetchPricingJSON(_ context.Context, address string) ([]byte, error) {
	f.calls++
	if f.onFetch != nil {
		hook := f.onFetch
		f.onFetch = nil
		hook()
	}
	if f.retirementOnly && address != nativeCNYSupplementDefaultURL {
		return []byte(`{"minimax-cn":{"models":{"MiniMax-M4":{"retired":true}}}}`), nil
	}
	if address == nativeCNYSupplementDefaultURL {
		if f.timeoutSupplement {
			time.Sleep(31 * time.Second)
			return nil, context.DeadlineExceeded
		}
		return []byte(`{"models":[{"id":"kimi-control","billing_currency":"CNY","input_price_orig_per_m":1,"output_price_orig_per_m":4}` + f.supplement + `]}`), nil
	}
	return []byte(`{"minimax-cn":{"models":{"MiniMax-M3":{"cost":{"currency":"CNY","input":3,"output":6}}` + f.target + `}}}`), nil
}

const nativeSyncGood = `,"MiniMax-M4":{"cost":{"currency":"CNY","input":5,"output":20,"cache_read":0.3}}`

func newNativeSyncService(t *testing.T, f *nativeSyncFeed) *PricingService {
	t.Helper()
	cfg := &config.Config{}
	cfg.Pricing.DataDir = t.TempDir()
	s := NewPricingService(cfg, f)
	require.NoError(t, s.UpdateControls(context.Background(), PricingControls{RemoteEnabled: true, NativeCNYEnabled: true}))
	require.NoError(t, s.syncNativeCNY(true))
	return s
}

func TestNativeCNYSyncPartial(t *testing.T) {
	for name, row := range map[string]string{
		"USD":       `,"MiniMax-M4":{"cost":{"currency":"USD","input":1,"output":4}}`,
		"implicit":  `,"MiniMax-M4":{"cost":{"input":1,"output":4}}`,
		"invalid":   `,"MiniMax-M4":{"cost":{"currency":"CNY","input":-1,"output":4}}`,
		"missing":   "",
		"cache":     `,"MiniMax-M4":{"cost":{"currency":"CNY","input":1,"output":4}}`,
		"malformed": `,"MiniMax-M4":{"cost":{"currency":"CNY","input":"bad","output":4}}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := &nativeSyncFeed{target: nativeSyncGood}
			s := newNativeSyncService(t, f)
			spy := &pricingAlertSpy{}
			s.settingsRepo, s.alertSender = alertTestSettings(), spy
			old := s.nativeCNYCards["minimaxm4"]
			before := s.nativeCNYCards["minimaxm3"].FetchedAt
			f.target = row
			if name == "USD" {
				f.supplement = `,{"id":"MiniMax-M4","billing_currency":"CNY","input_price_orig_per_m":2,"output_price_orig_per_m":4}`
			}
			err := s.syncNativeCNY(true)
			require.ErrorIs(t, err, errNativeCNYPartial)
			require.Contains(t, s.GetPricingControlStatus()["cny_error"], "MiniMax-M4")
			fresh := NewPricingService(s.cfg, f)
			fresh.loadNativeCNYCache()
			for _, svc := range []*PricingService{s, fresh} {
				card := svc.nativeCNYCards["minimaxm4"]
				require.NotNil(t, card)
				require.True(t, card.Retained)
				require.Contains(t, svc.nativeCNYError, "MiniMax-M4")
				require.Equal(t, 5.0, *card.Input)
				require.Equal(t, 0.3, *card.CacheRead)
				require.Equal(t, old.Source, card.Source)
				require.True(t, card.FetchedAt.Equal(old.FetchedAt))
				require.True(t, svc.nativeCNYCards["minimaxm3"].FetchedAt.After(before))
			}
			calls := f.calls
			require.NoError(t, s.syncNativeCNY(false))
			require.Equal(t, calls, f.calls)
			require.Error(t, s.syncNativeCNY(true))
			require.Equal(t, []string{"CNY"}, spy.calls)
			f.target = `,"MiniMax-M4":{"cost":{"currency":"CNY","input":6,"output":20,"cache_read":0}}`
			require.NoError(t, s.syncNativeCNY(true))
			require.Zero(t, *s.nativeCNYCards["minimaxm4"].CacheRead)
			require.Empty(t, s.GetPricingControlStatus()["cny_error"])
			require.False(t, s.nativeCNYCards["minimaxm4"].Retained)
		})
	}
}

func TestNativeCNYSyncRetirement(t *testing.T) {
	for _, primary := range []bool{true, false} {
		const extra = `,{"id":"MiniMax-M4","billing_currency":"CNY","input_price_orig_per_m":2,"output_price_orig_per_m":4}`
		f := &nativeSyncFeed{supplement: extra}
		if primary {
			f.target = nativeSyncGood
		}
		s := newNativeSyncService(t, f)
		if primary {
			f.target = `,"MiniMax-M4":{"retired":true}`
		} else {
			f.supplement = `,{"id":"MiniMax-M4","retired":true}`
		}
		require.NoError(t, s.syncNativeCNY(true))
		fresh := NewPricingService(s.cfg, f)
		fresh.loadNativeCNYCache()
		for _, svc := range []*PricingService{s, fresh} {
			card, required := svc.nativeCardForModel("MiniMax-M4")
			require.True(t, required)
			require.Nil(t, card)
		}
		f.target = ""
		f.supplement = ""
		require.NoError(t, s.syncNativeCNY(true))
		require.True(t, s.nativeCNYCards["minimaxm4"].Retired)
		f.supplement = extra
		require.NoError(t, s.syncNativeCNY(true))
		require.Equal(t, primary, s.nativeCNYCards["minimaxm4"].Retired)
		f.target = nativeSyncGood
		require.NoError(t, s.syncNativeCNY(true))
		require.Equal(t, 5.0, *s.nativeCNYCards["minimaxm4"].Input)
	}
}

func TestNativeCNYSyncDiscardInvalidHistory(t *testing.T) {
	f := &nativeSyncFeed{target: nativeSyncGood}
	s := newNativeSyncService(t, f)
	s.nativeCNYCards["minimaxm4"].Input = nil
	s.nativeCNYCards["minimaxwrong"] = s.nativeCNYCards["minimaxm3"]
	s.nativeCNYCards["minimaxnil"] = nil
	f.target = ""
	require.NoError(t, s.syncNativeCNY(true))
	require.Len(t, s.nativeCNYCards, 2)
}

func TestNativeCNYSyncOnlyRetirement(t *testing.T) {
	f := &nativeSyncFeed{retirementOnly: true}
	s := newNativeSyncService(t, f)
	card, required := s.nativeCardForModel("MiniMax-M4")
	require.True(t, required)
	require.Nil(t, card)
	f.retirementOnly = false
	f.target = nativeSyncGood
	require.NoError(t, s.syncNativeCNY(true))
	require.Equal(t, 5.0, *s.nativeCNYCards["minimaxm4"].Input)
}

func TestNativeCNYSyncLateResponse(t *testing.T) {
	f := &nativeSyncFeed{target: nativeSyncGood}
	s := newNativeSyncService(t, f)
	f.onFetch = func() {
		f.target = `,"MiniMax-M4":{"retired":true}`
		require.NoError(t, s.syncNativeCNY(true))
		f.target = nativeSyncGood
	}
	require.NoError(t, s.syncNativeCNY(true))
	require.True(t, s.nativeCNYCards["minimaxm4"].Retired)
	fresh := NewPricingService(s.cfg, f)
	fresh.loadNativeCNYCache()
	require.True(t, fresh.nativeCNYCards["minimaxm4"].Retired)
}

func TestNativeCNYSyncSupplementTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &nativeSyncFeed{target: nativeSyncGood, supplement: `,{"id":"spark-x2-5","billing_currency":"CNY","input_price_orig_per_m":1.6,"output_price_orig_per_m":6}`}
		s := newNativeSyncService(t, f)
		require.Contains(t, s.nativeCNYCards, "sparkx25")
		f.timeoutSupplement = true
		f.target = `,"MiniMax-M4":{"cost":{"currency":"CNY","input":6,"output":20,"cache_read":0.3}}`
		require.NoError(t, s.syncNativeCNY(true))
		require.Equal(t, 6.0, *s.nativeCNYCards["minimaxm4"].Input)
		require.True(t, s.nativeCNYCards["sparkx25"].Retained)
		require.Contains(t, s.nativeCNYError, context.DeadlineExceeded.Error())
	})
}
