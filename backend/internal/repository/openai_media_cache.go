package repository

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/redis/go-redis/v9"
)

const mediaHandlePrefix = "openai:media:file:"

var _ service.OpenAIMediaFileCache = (*gatewayCache)(nil)

func (c *gatewayCache) SaveMediaFile(ctx context.Context, f *service.OpenAIMediaFile, ttl time.Duration) error {
	data, err := json.Marshal(f)
	if err != nil {
		return err
	}
	return c.rdb.Set(ctx, mediaHandlePrefix+f.ID, data, ttl).Err()
}
func (c *gatewayCache) LoadMediaFile(ctx context.Context, id string) (*service.OpenAIMediaFile, error) {
	data, err := c.rdb.Get(ctx, mediaHandlePrefix+id).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var f service.OpenAIMediaFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, err
	}
	return &f, nil
}
func (c *gatewayCache) DeleteMediaFile(ctx context.Context, id string) error {
	return c.rdb.Del(ctx, mediaHandlePrefix+id).Err()
}

func (c *gatewayCache) SaveMediaResponseFiles(ctx context.Context, key string, files service.OpenAIMediaResponseFiles, ttl time.Duration) error {
	data, err := json.Marshal(files)
	if err != nil {
		return err
	}
	return c.rdb.Set(ctx, key, data, ttl).Err()
}

func (c *gatewayCache) LoadMediaResponseFiles(ctx context.Context, key string) (*service.OpenAIMediaResponseFiles, error) {
	data, err := c.rdb.Get(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var files service.OpenAIMediaResponseFiles
	if err := json.Unmarshal(data, &files); err != nil {
		return nil, err
	}
	return &files, nil
}
