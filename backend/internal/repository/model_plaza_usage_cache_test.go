//go:build unit

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestPlazaUsageCache(t *testing.T) {
	require.Nil(t, NewPlazaUsageCache(nil))
	store := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: store.Addr()})
	t.Cleanup(func() { require.NoError(t, rdb.Close()) })
	cache := NewPlazaUsageCache(rdb)
	ctx := context.Background()
	const key = `model-plaza:usage:v1:"openai":"alias":map[1:0 2:0]`
	data := []byte(`{"1":{},"2":{}}`)
	require.NoError(t, cache.SetPlazaUsage(ctx, key, data, 3*time.Minute))
	require.Equal(t, []string{key}, store.Keys())
	require.Equal(t, 3*time.Minute, store.TTL(key))
	got, err := cache.GetPlazaUsage(ctx, key)
	require.NoError(t, err)
	require.Equal(t, data, got)

	store.FastForward(3 * time.Minute)
	got, err = cache.GetPlazaUsage(ctx, key)
	require.NoError(t, err)
	require.Nil(t, got)

	store.SetError("ERR unavailable")
	_, err = cache.GetPlazaUsage(ctx, key)
	require.ErrorContains(t, err, "unavailable")
	require.ErrorContains(t, cache.SetPlazaUsage(ctx, key, data, 3*time.Minute), "unavailable")
}
