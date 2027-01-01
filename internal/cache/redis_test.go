package cache

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"weather-service-be/internal/domain"
)

func newTestRedis(t *testing.T) (*miniredis.Miniredis, *redis.Client) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	return mr, rdb
}

func TestRiskCache_HitMissExpireAndDelete(t *testing.T) {
	mr, rdb := newTestRedis(t)
	ctx := context.Background()
	c := NewRiskCache(rdb, 5*time.Minute)

	// Miss
	got, status, err := c.Get(ctx, "loc-1")
	if err != nil || got != nil || status != domain.CacheMiss {
		t.Fatalf("miss: got=%v status=%s err=%v", got, status, err)
	}

	// Set + Hit
	temp := 34.5
	payload := domain.LocationRiskResponse{
		LocationID:  "loc-1",
		Source:      "stub",
		FetchedAt:   time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC),
		RuleVersion: "v1",
		CacheStatus: domain.CacheMiss,
		Current: domain.RiskReading{
			LocationID: "loc-1",
			TempC:      &temp,
			Level:      domain.RiskModerate,
		},
	}
	if err := c.Set(ctx, payload); err != nil {
		t.Fatalf("set: %v", err)
	}
	if ttl := mr.TTL(RiskKey("loc-1")); ttl != 5*time.Minute {
		t.Errorf("ttl = %v, want 5m", ttl)
	}

	got, status, err = c.Get(ctx, "loc-1")
	if err != nil || status != domain.CacheHit || got == nil {
		t.Fatalf("hit: got=%v status=%s err=%v", got, status, err)
	}
	if got.CacheStatus != domain.CacheHit || got.Current.Level != domain.RiskModerate {
		t.Errorf("unexpected payload: %+v", got)
	}

	// Expiry
	mr.FastForward(5*time.Minute + time.Second)
	if _, status, err := c.Get(ctx, "loc-1"); err != nil || status != domain.CacheMiss {
		t.Fatalf("after ttl: status=%s err=%v", status, err)
	}

	// Delete
	if err := c.Set(ctx, payload); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(ctx, "loc-1"); err != nil {
		t.Fatal(err)
	}
	if _, status, err := c.Get(ctx, "loc-1"); err != nil || status != domain.CacheMiss {
		t.Fatalf("after delete: status=%s err=%v", status, err)
	}
}

func TestRiskCache_UnavailableAndCorrupt(t *testing.T) {
	mr, rdb := newTestRedis(t)
	ctx := context.Background()
	c := NewRiskCache(rdb, time.Minute)

	// Corrupt JSON
	_ = mr.Set(RiskKey("bad"), "{not-json")
	if _, status, err := c.Get(ctx, "bad"); err == nil || status != domain.CacheUnavailable {
		t.Errorf("corrupt: status=%s err=%v", status, err)
	}

	// Missing location ID on Set
	if err := c.Set(ctx, domain.LocationRiskResponse{}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Errorf("empty id: want ErrInvalidInput, got %v", err)
	}

	// Redis down
	mr.Close()
	if _, status, err := c.Get(ctx, "loc-1"); err == nil || status != domain.CacheUnavailable {
		t.Errorf("redis down: status=%s err=%v", status, err)
	}
}

func TestRateLimiter_AllowAndReset(t *testing.T) {
	mr, rdb := newTestRedis(t)
	ctx := context.Background()

	fixed := time.Date(2027, 1, 1, 12, 0, 15, 0, time.UTC)
	rl := NewRateLimiter(rdb, 2, time.Minute)
	rl.now = func() time.Time { return fixed }

	ok, retry, err := rl.Allow(ctx, "user-1")
	if err != nil || !ok || retry != 45*time.Second {
		t.Fatalf("req 1: ok=%v retry=%v err=%v", ok, retry, err)
	}
	ok, _, err = rl.Allow(ctx, "user-1")
	if err != nil || !ok {
		t.Fatalf("req 2: ok=%v err=%v", ok, err)
	}
	ok, _, err = rl.Allow(ctx, "user-1")
	if err != nil || ok {
		t.Fatalf("req 3 should be limited: ok=%v err=%v", ok, err)
	}

	// Next window resets.
	rl.now = func() time.Time { return fixed.Add(time.Minute) }
	mr.FastForward(time.Minute)
	ok, _, err = rl.Allow(ctx, "user-1")
	if err != nil || !ok {
		t.Fatalf("next window: ok=%v err=%v", ok, err)
	}
}
