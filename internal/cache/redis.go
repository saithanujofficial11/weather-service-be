package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"

	"weather-service-be/internal/config"
	"weather-service-be/internal/domain"
)

// NewClient constructs a Redis client from config and verifies connectivity with PING.
func NewClient(ctx context.Context, cfg config.RedisConfig) (*redis.Client, error) {
	rdb := redis.NewClient(&redis.Options{
		Addr:     cfg.Addr,
		Password: cfg.Password,
		DB:       cfg.DB,
	})
	pingCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := rdb.Ping(pingCtx).Err(); err != nil {
		_ = rdb.Close()
		return nil, fmt.Errorf("ping redis: %w", err)
	}
	return rdb, nil
}

// RiskKey returns the versioned Redis key for a location's risk payload.
func RiskKey(locationID string) string {
	return "risk:v1:" + locationID
}

// RateLimitKey returns the fixed-window counter key for a subject and window start.
func RateLimitKey(subject string, windowStart time.Time) string {
	return fmt.Sprintf("rl:v1:%s:%d", subject, windowStart.Unix())
}

// RiskCache stores and retrieves LocationRiskResponse payloads in Redis.
// Callers should treat Redis errors as CacheUnavailable and fall back to Postgres/provider.
type RiskCache struct {
	client *redis.Client
	ttl    time.Duration
}

// NewRiskCache returns a RiskCache using client and ttl.
func NewRiskCache(client *redis.Client, ttl time.Duration) *RiskCache {
	return &RiskCache{client: client, ttl: ttl}
}

// Get looks up the cached risk response for locationID.
// Returns (resp, CacheHit, nil) on hit, (nil, CacheMiss, nil) on miss,
// and (nil, CacheUnavailable, err) when Redis is unreachable or data is corrupt.
func (c *RiskCache) Get(ctx context.Context, locationID string) (*domain.LocationRiskResponse, domain.CacheStatus, error) {
	if c == nil || c.client == nil {
		return nil, domain.CacheUnavailable, errors.New("redis client is nil")
	}
	raw, err := c.client.Get(ctx, RiskKey(locationID)).Bytes()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return nil, domain.CacheMiss, nil
		}
		return nil, domain.CacheUnavailable, fmt.Errorf("redis get %s: %w", locationID, err)
	}
	var resp domain.LocationRiskResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, domain.CacheUnavailable, fmt.Errorf("decode cached risk %s: %w", locationID, err)
	}
	resp.CacheStatus = domain.CacheHit
	return &resp, domain.CacheHit, nil
}

// Set caches resp under risk:v1:{locationID} using the configured TTL.
func (c *RiskCache) Set(ctx context.Context, resp domain.LocationRiskResponse) error {
	if c == nil || c.client == nil {
		return errors.New("redis client is nil")
	}
	if resp.LocationID == "" {
		return fmt.Errorf("%w: missing location_id", domain.ErrInvalidInput)
	}
	data, err := json.Marshal(resp)
	if err != nil {
		return fmt.Errorf("encode cached risk %s: %w", resp.LocationID, err)
	}
	if err := c.client.Set(ctx, RiskKey(resp.LocationID), data, c.ttl).Err(); err != nil {
		return fmt.Errorf("redis set %s: %w", resp.LocationID, err)
	}
	return nil
}

// Delete removes the cached risk payload for locationID.
func (c *RiskCache) Delete(ctx context.Context, locationID string) error {
	if c == nil || c.client == nil {
		return errors.New("redis client is nil")
	}
	if err := c.client.Del(ctx, RiskKey(locationID)).Err(); err != nil {
		return fmt.Errorf("redis del %s: %w", locationID, err)
	}
	return nil
}

// fixedWindowScript increments a counter and ensures its TTL is set atomically.
var fixedWindowScript = redis.NewScript(`
local count = redis.call('INCR', KEYS[1])
if count == 1 then
  redis.call('PEXPIRE', KEYS[1], ARGV[1])
end
return count
`)

// RateLimiter implements a fixed-window counter backed by Redis.
type RateLimiter struct {
	client *redis.Client
	limit  int
	window time.Duration
	now    func() time.Time
}

// NewRateLimiter returns a RateLimiter allowing limit requests per window.
func NewRateLimiter(client *redis.Client, limit int, window time.Duration) *RateLimiter {
	return &RateLimiter{
		client: client,
		limit:  limit,
		window: window,
		now:    time.Now,
	}
}

// Allow increments subject's counter for the current window and reports whether
// the request is permitted, along with the time until the window resets.
func (l *RateLimiter) Allow(ctx context.Context, subject string) (bool, time.Duration, error) {
	if l == nil || l.client == nil {
		return false, 0, errors.New("redis client is nil")
	}
	now := l.now().UTC()
	windowStart := now.Truncate(l.window)
	retryAfter := windowStart.Add(l.window).Sub(now)
	key := RateLimitKey(subject, windowStart)

	count, err := fixedWindowScript.Run(ctx, l.client, []string{key}, l.window.Milliseconds()).Int64()
	if err != nil {
		return false, 0, fmt.Errorf("rate limit script: %w", err)
	}
	return count <= int64(l.limit), retryAfter, nil
}
