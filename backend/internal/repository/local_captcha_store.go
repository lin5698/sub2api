package repository

import (
	"context"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/redis/go-redis/v9"
)

const localCaptchaPrefix = "{local-captcha}:"

type localCaptchaStore struct {
	rdb                   *redis.Client
	maxEvents, maxAssists int
}

func NewLocalCaptchaStore(rdb *redis.Client) service.LocalCaptchaStore {
	// Keep assistance requests independent of puzzle traffic and rejected attempts.
	return &localCaptchaStore{rdb: rdb, maxEvents: 9000, maxAssists: 1000}
}

// Check every budget before incrementing any. In particular a throttled browser
// cannot drain the global budget, nor can retries restart the fixed window.
var localCaptchaAllow = redis.NewScript(`
for i, key in ipairs(KEYS) do
  if tonumber(redis.call('GET', key) or '0') >= tonumber(ARGV[2*i-1]) then return 0 end
end
for i, key in ipairs(KEYS) do
  if redis.call('INCR', key) == 1 then redis.call('PEXPIRE', key, ARGV[2*i]) end
end
return 1
`)

func (s *localCaptchaStore) Allow(ctx context.Context, limits []service.LocalCaptchaLimit) (bool, error) {
	keys := make([]string, 0, len(limits))
	args := make([]any, 0, len(limits)*2)
	for _, limit := range limits {
		if limit.Key == "" || limit.Max < 1 || limit.Window.Milliseconds() < 1 {
			return false, errors.New("invalid local captcha budget")
		}
		keys = append(keys, localCaptchaPrefix+"budget:"+limit.Key)
		args = append(args, limit.Max, limit.Window.Milliseconds())
	}
	return localCaptchaAllow.Run(ctx, s.rdb, keys, args...).Bool()
}

func (s *localCaptchaStore) Put(ctx context.Context, key, value string, ttl time.Duration) error {
	if ttl.Milliseconds() < 1 {
		return errors.New("invalid local captcha TTL")
	}
	return s.rdb.Set(ctx, localCaptchaPrefix+"state:"+key, value, ttl).Err()
}

func (s *localCaptchaStore) Get(ctx context.Context, key string) (string, error) {
	return localCaptchaResult(s.rdb.Get(ctx, localCaptchaPrefix+"state:"+key))
}

func (s *localCaptchaStore) Take(ctx context.Context, key string) (string, error) {
	return localCaptchaResult(s.rdb.GetDel(ctx, localCaptchaPrefix+"state:"+key))
}

func localCaptchaResult(cmd *redis.StringCmd) (string, error) {
	value, err := cmd.Result()
	if err == redis.Nil {
		return "", nil
	}
	return value, err
}
