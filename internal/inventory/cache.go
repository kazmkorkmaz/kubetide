package inventory

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// Cache stores entries. The in-memory implementation serves a single Kubetide replica;
// RedisCache (Redis or Dragonfly) is shared by several replicas.
type Cache interface {
	Get(clusterID string) (Entry, bool)
	GetMany(clusterIDs []string) map[string]Entry
	Set(e Entry)
	Delete(clusterID string)
	Shared() bool
}

// ── memory ──

type memCache struct {
	mu sync.RWMutex
	m  map[string]Entry
}

func NewMemoryCache() Cache { return &memCache{m: map[string]Entry{}} }

func (c *memCache) Get(id string) (Entry, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	e, ok := c.m[id]
	return e, ok
}

func (c *memCache) GetMany(ids []string) map[string]Entry {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make(map[string]Entry, len(ids))
	for _, id := range ids {
		if e, ok := c.m[id]; ok {
			out[id] = e
		}
	}
	return out
}

func (c *memCache) Set(e Entry) {
	c.mu.Lock()
	c.m[e.ClusterID] = e
	c.mu.Unlock()
}

func (c *memCache) Delete(id string) {
	c.mu.Lock()
	delete(c.m, id)
	c.mu.Unlock()
}

func (c *memCache) Shared() bool { return false }

// ── Redis / Dragonfly ──

const redisPrefix = "kubetide:inventory:"

type RedisCache struct {
	rdb *redis.Client
	ttl time.Duration
}

// NewRedisCache connects to a Redis-protocol server (Redis, Dragonfly, Valkey) given as
// redis://[user:pass@]host:port[/db].
func NewRedisCache(url string) (*RedisCache, error) {
	opt, err := redis.ParseURL(url)
	if err != nil {
		return nil, fmt.Errorf("cache url: %w", err)
	}
	rdb := redis.NewClient(opt)
	var pingErr error
	for attempt := 0; attempt < 15; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		pingErr = rdb.Ping(ctx).Err()
		cancel()
		if pingErr == nil {
			break
		}
		time.Sleep(2 * time.Second)
	}
	if pingErr != nil {
		return nil, fmt.Errorf("cache %s: %w", opt.Addr, pingErr)
	}
	return &RedisCache{rdb: rdb, ttl: 24 * time.Hour}, nil
}

func (c *RedisCache) ctx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 3*time.Second)
}

func (c *RedisCache) Get(id string) (Entry, bool) {
	ctx, cancel := c.ctx()
	defer cancel()
	b, err := c.rdb.Get(ctx, redisPrefix+id).Bytes()
	if err != nil {
		return Entry{}, false
	}
	var e Entry
	if json.Unmarshal(b, &e) != nil {
		return Entry{}, false
	}
	return e, true
}

func (c *RedisCache) GetMany(ids []string) map[string]Entry {
	out := make(map[string]Entry, len(ids))
	if len(ids) == 0 {
		return out
	}
	keys := make([]string, len(ids))
	for i, id := range ids {
		keys[i] = redisPrefix + id
	}
	ctx, cancel := c.ctx()
	defer cancel()
	vals, err := c.rdb.MGet(ctx, keys...).Result()
	if err != nil {
		return out
	}
	for i, v := range vals {
		s, ok := v.(string)
		if !ok {
			continue
		}
		var e Entry
		if json.Unmarshal([]byte(s), &e) == nil {
			out[ids[i]] = e
		}
	}
	return out
}

func (c *RedisCache) Set(e Entry) {
	b, err := json.Marshal(e)
	if err != nil {
		return
	}
	ctx, cancel := c.ctx()
	defer cancel()
	c.rdb.Set(ctx, redisPrefix+e.ClusterID, b, c.ttl)
}

func (c *RedisCache) Delete(id string) {
	ctx, cancel := c.ctx()
	defer cancel()
	c.rdb.Del(ctx, redisPrefix+id)
}

func (c *RedisCache) Shared() bool { return true }
