package repository

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/redis/go-redis/v9"
)

// Only the redacted snapshot and decision live for 24h. Binding has its own
// short TTL; neither review nor polling extends it. All keys share a hash slot.
const localCaptchaRecordKeys = `
local index = KEYS[1] .. 'index:'
local records = KEYS[1] .. 'record:'
local bindings = KEYS[1] .. 'binding:'
local clock = redis.call('TIME')
local now = clock[1] * 1000 + math.floor(clock[2] / 1000)
local retention = 86400000
local function trim(key)
  redis.call('ZREMRANGEBYSCORE', key, '-inf', now - retention)
end
local function add(key, score, id)
  redis.call('ZADD', key, score, id)
  -- A late decision must neither extend retention past the newest creation
  -- time nor shorten an index containing newer records.
  local ttl = tonumber(score) + retention - now
  if redis.call('PTTL', key) < ttl then redis.call('PEXPIRE', key, ttl) end
end
`

var localCaptchaSave = redis.NewScript(localCaptchaRecordKeys + `
local id, status, data, binding = ARGV[1], ARGV[2], ARGV[3], ARGV[4]
local created = math.min(now, tonumber(ARGV[5]))
local deadline = tonumber(ARGV[6])
local pool, cap = KEYS[1] .. ARGV[7], tonumber(ARGV[8])
local item = records .. id
if created <= now - retention or (status == 'pending' and deadline <= now) then
  return redis.error_reply('expired local captcha record')
end
if redis.call('EXISTS', item, bindings .. id) > 0 then
  return redis.error_reply('duplicate local captcha record')
end
trim(pool)
trim(index)
trim(index .. status)
if redis.call('ZCARD', pool) >= cap then
  local oldest = redis.call('ZRANGE', pool, 0, 0)[1]
  if redis.call('EXISTS', bindings .. oldest) == 1 then
    return redis.error_reply('active local captcha assistance queue full')
  end
  local previous = redis.call('HGET', records .. oldest, 'status')
  if previous then redis.call('ZREM', index .. previous, oldest) end
  redis.call('ZREM', pool, oldest)
  redis.call('ZREM', index, oldest)
  redis.call('DEL', records .. oldest)
end
redis.call('HSET', item, 'data', data, 'status', status)
redis.call('PEXPIRE', item, created + retention - now)
if status == 'pending' then redis.call('SET', bindings .. id, binding, 'PX', deadline - now) end
add(pool, created, id)
add(index, created, id)
add(index .. status, created, id)
return 1
`)

func (s *localCaptchaStore) SaveRecord(ctx context.Context, rec service.LocalCaptchaRecord) error {
	pool, capacity := "events", s.maxEvents
	var deadline int64
	if rec.Status == "pending" {
		if rec.Binding == "" || rec.ExpiresAt == nil {
			return errors.New("missing local captcha assistance binding or expiry")
		}
		pool, capacity = "assistance", s.maxAssists
		deadline = rec.ExpiresAt.UnixMilli()
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return localCaptchaSave.Run(ctx, s.rdb, []string{localCaptchaPrefix}, rec.ID, rec.Status, data, rec.Binding, rec.CreatedAt.UnixMilli(), deadline, pool, capacity).Err()
}

// Status is indexed at the original creation time. Keep decisions as small
// patches to the immutable snapshot so Lua never parses user data or IDs.
var localCaptchaDecide = redis.NewScript(localCaptchaRecordKeys + `
local id, status, patch = ARGV[1], ARGV[2], ARGV[3]
local score = redis.call('ZSCORE', index .. 'pending', id)
if not score or redis.call('PTTL', bindings .. id) <= 0 or redis.call('HGET', records .. id, 'status') ~= 'pending' then
  return 0
end
redis.call('HSET', records .. id, 'status', status, 'patch', patch)
redis.call('ZREM', index .. 'pending', id)
trim(index .. status)
add(index .. status, score, id)
return 1
`)

func (s *localCaptchaStore) Decide(ctx context.Context, id string, approve bool, reviewer int64, reason string) (bool, error) {
	status, decision := "rejected", "manual_rejection"
	if approve {
		status, decision = "approved", "manual_approval"
	}
	patch, err := json.Marshal(map[string]any{"status": status, "reason": decision, "reviewed_by": reviewer, "review_note": reason})
	if err != nil {
		return false, err
	}
	return localCaptchaDecide.Run(ctx, s.rdb, []string{localCaptchaPrefix}, id, status, patch).Bool()
}

var localCaptchaClaim = redis.NewScript(`
local left = redis.call('PTTL', KEYS[1])
if left <= 0 or redis.call('GET', KEYS[1]) ~= ARGV[1] then return {} end
local status = redis.call('HGET', KEYS[2], 'status')
if not status then return {} end
if status == 'approved' then
  -- A failed SET must leave the approval available for another poll.
  if not redis.call('SET', KEYS[3], '1', 'PX', ARGV[2], 'NX') then
    return redis.error_reply('local captcha proof already exists')
  end
  redis.call('DEL', KEYS[1])
end
return {status, tostring(left)}
`)

func (s *localCaptchaStore) Claim(ctx context.Context, id, binding, proofKey string, proofTTL time.Duration) (string, time.Duration, error) {
	keys := []string{localCaptchaPrefix + "binding:" + id, localCaptchaPrefix + "record:" + id, localCaptchaPrefix + "state:" + proofKey}
	result, err := localCaptchaClaim.Run(ctx, s.rdb, keys, binding, proofTTL.Milliseconds()).StringSlice()
	if err != nil || len(result) == 0 {
		return "", 0, err
	}
	ms, err := strconv.ParseInt(result[1], 10, 64)
	if err != nil {
		return "", 0, err
	}
	return result[0], time.Duration(ms) * time.Millisecond, nil
}

// Refresh the bounded assistance queue on admin reads only. The TTL is the
// authority for Decide and Claim even when nobody has opened this page.
var localCaptchaList = redis.NewScript(localCaptchaRecordKeys + `
local filter, offset, size = ARGV[1], tonumber(ARGV[2]), tonumber(ARGV[3])
local selected = index .. filter
trim(selected)
if filter == '' or filter == 'pending' or filter == 'expired' then
  trim(index .. 'expired')
  local pending = redis.call('ZRANGE', index .. 'pending', 0, -1, 'WITHSCORES')
  for i=1,#pending,2 do
    local id = pending[i]
    if redis.call('PTTL', bindings .. id) <= 0 then
      redis.call('ZREM', index .. 'pending', id)
      if redis.call('HGET', records .. id, 'status') == 'pending' then
        redis.call('HSET', records .. id, 'status', 'expired', 'patch', '{"status":"expired","reason":"expired"}')
        add(index .. 'expired', pending[i+1], id)
      end
    end
  end
end
local out = {''}
for _,id in ipairs(redis.call('ZREVRANGE', selected, offset, offset + size - 1)) do
  local item = redis.call('HMGET', records .. id, 'data', 'patch')
  if item[1] then
    out[#out+1] = item[1]
    out[#out+1] = item[2] or ''
  else
    redis.call('ZREM', selected, id)
  end
end
out[1] = tostring(redis.call('ZCARD', selected))
return out
`)

func (s *localCaptchaStore) Records(ctx context.Context, status string, page, size int) ([]service.LocalCaptchaRecord, int64, error) {
	offset := (page - 1) * size
	result, err := localCaptchaList.Run(ctx, s.rdb, []string{localCaptchaPrefix}, status, offset, size).StringSlice()
	if err != nil {
		return nil, 0, err
	}
	total, err := strconv.ParseInt(result[0], 10, 64)
	if err != nil {
		return nil, 0, err
	}
	entries := make([]service.LocalCaptchaRecord, 0, len(result)/2)
	for i := 1; i < len(result); i += 2 {
		var rec service.LocalCaptchaRecord
		if err := json.Unmarshal([]byte(result[i]), &rec); err != nil {
			return nil, 0, err
		}
		if result[i+1] != "" {
			if err := json.Unmarshal([]byte(result[i+1]), &rec); err != nil {
				return nil, 0, err
			}
		}
		entries = append(entries, rec)
	}
	return entries, total, nil
}
