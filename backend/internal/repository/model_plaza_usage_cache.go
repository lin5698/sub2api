package repository

import (
	"context"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/redis/go-redis/v9"
)

type plazaUsageCache struct{ rdb *redis.Client }

func NewPlazaUsageCache(rdb *redis.Client) service.PlazaUsageCache {
	if rdb == nil {
		return nil
	}
	return &plazaUsageCache{rdb: rdb}
}

func (c *plazaUsageCache) GetPlazaUsage(ctx context.Context, key string) ([]byte, error) {
	data, err := c.rdb.Get(ctx, key).Bytes()
	if err == redis.Nil {
		return nil, nil
	}
	return data, err
}

func (c *plazaUsageCache) SetPlazaUsage(ctx context.Context, key string, data []byte, ttl time.Duration) error {
	return c.rdb.Set(ctx, key, data, ttl).Err()
}
