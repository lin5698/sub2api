package repository

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func newLocalCaptchaFixture(t *testing.T) (service.LocalCaptchaStore, *miniredis.Miniredis, *redis.Client) {
	t.Helper()
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr(), MaxRetries: -1})
	t.Cleanup(func() { _ = client.Close() })
	return NewLocalCaptchaStore(client), mr, client
}

func concurrentCaptchaCalls(t *testing.T, want int32, f func() (bool, error)) {
	t.Helper()
	var wins atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 24 {
		wg.Go(func() {
			<-start
			if ok, err := f(); err != nil {
				t.Errorf("captcha operation: %v", err)
			} else if ok {
				wins.Add(1)
			}
		})
	}
	close(start)
	wg.Wait()
	require.Equal(t, want, wins.Load())
}

func TestLocalCaptchaStoreAtomicBudgetsAndProofs(t *testing.T) {
	store, _, _ := newLocalCaptchaFixture(t)
	checkLocalCaptchaAtomicBudgetsAndProofs(t, store)
}

func checkLocalCaptchaAtomicBudgetsAndProofs(t *testing.T, store service.LocalCaptchaStore) {
	t.Helper()
	ctx := context.Background()
	limits := []service.LocalCaptchaLimit{{Key: "global", Max: 5, Window: time.Hour}, {Key: "browser:A", Max: 3, Window: time.Minute}}
	concurrentCaptchaCalls(t, 3, func() (bool, error) { return store.Allow(ctx, limits) })
	// Denials for A must not use up the last two global slots.
	limits[1].Key = "browser:B"
	concurrentCaptchaCalls(t, 2, func() (bool, error) { return store.Allow(ctx, limits) })
	require.NoError(t, store.Put(ctx, "proof-digest", "bound", time.Minute))
	got, err := store.Get(ctx, "proof-digest")
	require.NoError(t, err)
	require.Equal(t, "bound", got)
	concurrentCaptchaCalls(t, 1, func() (bool, error) { v, err := store.Take(ctx, "proof-digest"); return v == "bound", err })
	got, err = store.Get(ctx, "proof-digest")
	require.NoError(t, err)
	require.Empty(t, got)
}

func TestLocalCaptchaStoreTimeBoundsAndErrors(t *testing.T) {
	store, mr, client := newLocalCaptchaFixture(t)
	ctx := context.Background()
	limits := []service.LocalCaptchaLimit{{Key: "browser", Max: 2, Window: time.Minute}}
	require.NoError(t, store.Put(ctx, "challenge", "private-solution", time.Minute))
	require.Error(t, store.Put(ctx, "invalid", "persistent", 0))
	for _, want := range []bool{true, true, false, true} {
		ok, err := store.Allow(ctx, limits)
		require.NoError(t, err)
		require.Equal(t, want, ok)
		mr.FastForward(20 * time.Second)
	}
	got, err := store.Take(ctx, "challenge")
	require.NoError(t, err)
	require.Empty(t, got)
	require.NoError(t, client.Close())
	ok, err := store.Allow(ctx, limits)
	require.Error(t, err)
	require.False(t, ok)
	_, err = store.Get(ctx, "missing")
	require.Error(t, err)
	_, err = store.Take(ctx, "missing")
	require.Error(t, err)
	_, _, err = store.Claim(ctx, "missing", "binding", "unused", time.Minute)
	require.Error(t, err)
}

func pendingLocalCaptcha(id string, created time.Time) service.LocalCaptchaRecord {
	expires := created.Add(15 * time.Minute)
	return service.LocalCaptchaRecord{ID: id, CreatedAt: created, ExpiresAt: &expires, Status: "pending", Kind: "assist", Action: "login", Reason: "assistance", Binding: "browser-target-action-digest"}
}

func TestLocalCaptchaStoreReviewAndClaim(t *testing.T) {
	store, _, _ := newLocalCaptchaFixture(t)
	checkLocalCaptchaReviewAndClaim(t, store)
}

func checkLocalCaptchaReviewAndClaim(t *testing.T, store service.LocalCaptchaStore) {
	t.Helper()
	ctx := context.Background()
	pending := pendingLocalCaptcha("request", time.Now().UTC())
	require.NoError(t, store.SaveRecord(ctx, pending))
	status, left, err := store.Claim(ctx, pending.ID, pending.Binding, "unused", time.Minute)
	require.NoError(t, err)
	require.Equal(t, "pending", status)
	require.Positive(t, left)
	require.LessOrEqual(t, left, 15*time.Minute)
	concurrentCaptchaCalls(t, 1, func() (bool, error) { return store.Decide(ctx, pending.ID, true, 42, "核实通过") })
	require.Error(t, store.SaveRecord(ctx, pending), "replaying a save must not undo the decision")
	status, _, err = store.Claim(ctx, pending.ID, "other-binding", "unused", time.Minute)
	require.NoError(t, err)
	require.Empty(t, status)
	// An unsuccessful proof write must not consume the approval.
	require.NoError(t, store.Put(ctx, "occupied", "existing", time.Minute))
	_, _, err = store.Claim(ctx, pending.ID, pending.Binding, "occupied", time.Minute)
	require.Error(t, err)
	previous, err := store.Get(ctx, "occupied")
	require.NoError(t, err)
	require.Equal(t, "existing", previous)
	var seq atomic.Int32
	concurrentCaptchaCalls(t, 1, func() (bool, error) {
		status, _, err := store.Claim(ctx, pending.ID, pending.Binding, fmt.Sprintf("proof-%d", seq.Add(1)), time.Minute)
		return status == "approved", err
	})
	var issued int
	for i := int32(1); i <= seq.Load(); i++ {
		value, err := store.Get(ctx, fmt.Sprintf("proof-%d", i))
		require.NoError(t, err)
		if value != "" {
			require.Equal(t, "1", value)
			issued++
		}
	}
	require.Equal(t, 1, issued)
	records, n, err := store.Records(ctx, "approved", 1, 20)
	require.NoError(t, err)
	require.Equal(t, int64(1), n)
	require.Len(t, records, 1)
	require.Empty(t, records[0].Binding)
	require.Equal(t, "approved", records[0].Status)
	require.Equal(t, "manual_approval", records[0].Reason)
	require.Equal(t, int64(42), records[0].ReviewedBy)
	require.Equal(t, "核实通过", records[0].ReviewNote)
	require.Equal(t, pending.ExpiresAt, records[0].ExpiresAt)
	_, n, err = store.Records(ctx, "pending", 1, 20)
	require.NoError(t, err)
	require.Zero(t, n)
	rejected := pendingLocalCaptcha("rejected", time.Now().UTC())
	require.NoError(t, store.SaveRecord(ctx, rejected))
	ok, err := store.Decide(ctx, rejected.ID, false, 1, "未通过")
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = store.Decide(ctx, rejected.ID, true, 2, "重复处理")
	require.NoError(t, err)
	require.False(t, ok)
	status, _, err = store.Claim(ctx, rejected.ID, rejected.Binding, "unused", time.Minute)
	require.NoError(t, err)
	require.Equal(t, "rejected", status)
	unused, err := store.Get(ctx, "unused")
	require.NoError(t, err)
	require.Empty(t, unused)
}

func TestLocalCaptchaStoreReviewExpiryAndRetention(t *testing.T) {
	store, mr, _ := newLocalCaptchaFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	mr.SetTime(now)
	for _, id := range []string{"pending", "approved"} {
		require.NoError(t, store.SaveRecord(ctx, pendingLocalCaptcha(id, now)))
	}
	mr.FastForward(14 * time.Minute)
	mr.SetTime(now.Add(14 * time.Minute))
	ok, err := store.Decide(ctx, "approved", true, 7, "ok")
	require.NoError(t, err)
	require.True(t, ok)
	mr.FastForward(2 * time.Minute)
	mr.SetTime(now.Add(16 * time.Minute))
	ok, err = store.Decide(ctx, "pending", true, 7, "too late")
	require.NoError(t, err)
	require.False(t, ok)
	for _, id := range []string{"pending", "approved"} {
		status, left, err := store.Claim(ctx, id, "browser-target-action-digest", "unused", time.Minute)
		require.NoError(t, err)
		require.Empty(t, status)
		require.Zero(t, left)
	}
	records, n, err := store.Records(ctx, "expired", 1, 20)
	require.NoError(t, err)
	require.Equal(t, int64(1), n)
	require.Len(t, records, 1)
	require.Equal(t, "pending", records[0].ID)
	require.Equal(t, "expired", records[0].Status)
	require.Equal(t, "expired", records[0].Reason)
	mr.FastForward(24*time.Hour - 16*time.Minute + time.Second)
	mr.SetTime(now.Add(24*time.Hour + time.Second))
	require.Empty(t, mr.Keys(), "late reviews and expiry reconciliation must not extend index retention")
	records, n, err = store.Records(ctx, "", 1, 20)
	require.NoError(t, err)
	require.Empty(t, records)
	require.Zero(t, n)
}

func TestLocalCaptchaStoreRecordsBoundedAndOrdered(t *testing.T) {
	_, mr, client := newLocalCaptchaFixture(t)
	store := &localCaptchaStore{rdb: client, maxEvents: 3, maxAssists: 1}
	ctx := context.Background()
	now := time.Now().UTC().Add(-time.Minute)
	pending := pendingLocalCaptcha("assist", now)
	require.NoError(t, store.SaveRecord(ctx, pending))
	require.Error(t, store.SaveRecord(ctx, pendingLocalCaptcha("overflow", now.Add(time.Second))))
	for i := 1; i <= 5; i++ {
		require.NoError(t, store.SaveRecord(ctx, service.LocalCaptchaRecord{ID: fmt.Sprint(i), Status: "failed", Kind: "slide", CreatedAt: now.Add(time.Duration(i) * time.Second)}))
	}
	records, n, err := store.Records(ctx, "", 2, 2)
	require.NoError(t, err)
	require.Equal(t, int64(4), n)
	require.Len(t, records, 2)
	require.Equal(t, "3", records[0].ID)
	require.Equal(t, "assist", records[1].ID)
	records, n, err = store.Records(ctx, "failed", 1, 2)
	require.NoError(t, err)
	require.Equal(t, int64(3), n)
	require.Len(t, records, 2)
	require.Equal(t, "5", records[0].ID)
	require.Equal(t, "4", records[1].ID)
	ok, err := store.Decide(ctx, pending.ID, true, 2, "still pending")
	require.NoError(t, err)
	require.True(t, ok)
	status, _, err := store.Claim(ctx, pending.ID, pending.Binding, "short-proof", 4*time.Second)
	require.NoError(t, err)
	require.Equal(t, "approved", status)
	mr.FastForward(5 * time.Second)
	value, err := store.Get(ctx, "short-proof")
	require.NoError(t, err)
	require.Empty(t, value)
}
