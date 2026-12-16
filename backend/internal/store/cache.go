package store

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

type memItem struct {
	val       string
	expiresAt time.Time
}

type counterItem struct {
	count     int64
	expiresAt time.Time
}

// StateStore abstracts Redis (production) with a concurrency-safe TTL in-memory fallback (local zero-dependency development).
// Used for:
// 1. Ephemeral AES-256-GCM encrypted session vault (auto-purged after 15 mins or order completion)
// 2. IP + Device token-bucket rate limiting
// 3. Batch redemption short-lived tickets
// 4. Sliding-window card platform decline-rate circuit breaker
type StateStore struct {
	rdb      *redis.Client
	useRedis bool

	mu       sync.RWMutex
	kv       map[string]memItem
	counters map[string]counterItem
	lists    map[string][]string
}

func NewStateStore(redisAddr, redisPassword string) *StateStore {
	s := &StateStore{
		kv:       make(map[string]memItem),
		counters: make(map[string]counterItem),
		lists:    make(map[string][]string),
	}

	if redisAddr != "" {
		rdb := redis.NewClient(&redis.Options{
			Addr:     redisAddr,
			Password: redisPassword,
			DB:       0,
		})
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := rdb.Ping(ctx).Err(); err == nil {
			s.rdb = rdb
			s.useRedis = true
			log.Printf("[STORE] Connected to Redis at %s", redisAddr)
		} else {
			log.Printf("[STORE] Redis %s unreachable (%v), falling back to built-in TTL memory engine", redisAddr, err)
		}
	} else {
		log.Printf("[STORE] REDIS_ADDR not set; running with built-in concurrency-safe TTL memory engine")
	}

	go s.gcLoop()
	return s
}

func (s *StateStore) gcLoop() {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		now := time.Now()
		s.mu.Lock()
		for k, v := range s.kv {
			if !v.expiresAt.IsZero() && now.After(v.expiresAt) {
				delete(s.kv, k)
			}
		}
		for k, c := range s.counters {
			if !c.expiresAt.IsZero() && now.After(c.expiresAt) {
				delete(s.counters, k)
			}
		}
		s.mu.Unlock()
	}
}

const maxInMemoryKeys = 100000

func (s *StateStore) Set(ctx context.Context, key, val string, ttl time.Duration) error {
	if s.useRedis {
		return s.rdb.Set(ctx, key, val, ttl).Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.kv) >= maxInMemoryKeys {
		s.evictExpiredLocked()
		if len(s.kv) >= maxInMemoryKeys {
			for k := range s.kv {
				delete(s.kv, k)
				break
			}
		}
	}
	var exp time.Time
	if ttl > 0 {
		exp = time.Now().Add(ttl)
	}
	s.kv[key] = memItem{val: val, expiresAt: exp}
	return nil
}

func (s *StateStore) evictExpiredLocked() {
	now := time.Now()
	for k, v := range s.kv {
		if !v.expiresAt.IsZero() && now.After(v.expiresAt) {
			delete(s.kv, k)
		}
	}
	for k, c := range s.counters {
		if !c.expiresAt.IsZero() && now.After(c.expiresAt) {
			delete(s.counters, k)
		}
	}
}

func (s *StateStore) Get(ctx context.Context, key string) (string, bool) {
	if s.useRedis {
		v, err := s.rdb.Get(ctx, key).Result()
		if err != nil {
			return "", false
		}
		return v, true
	}
	s.mu.RLock()
	item, ok := s.kv[key]
	s.mu.RUnlock()
	if !ok {
		return "", false
	}
	if !item.expiresAt.IsZero() && time.Now().After(item.expiresAt) {
		s.Del(ctx, key)
		return "", false
	}
	return item.val, true
}

func (s *StateStore) Del(ctx context.Context, keys ...string) {
	if s.useRedis {
		_ = s.rdb.Del(ctx, keys...).Err()
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range keys {
		delete(s.kv, k)
		delete(s.counters, k)
		delete(s.lists, k)
	}
}

// IncrWindow increments a rate-limit / abuse counter within a fixed TTL window and returns the new count.
// Falls back to the concurrency-safe in-memory counter if Redis experiences a transient error so rate limits never fail open to 0.
func (s *StateStore) IncrWindow(ctx context.Context, key string, window time.Duration) int64 {
	if s.useRedis {
		pipe := s.rdb.Pipeline()
		incr := pipe.Incr(ctx, key)
		pipe.ExpireNX(ctx, key, window)
		if _, err := pipe.Exec(ctx); err == nil {
			return incr.Val()
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.counters) >= maxInMemoryKeys {
		s.evictExpiredLocked()
		if len(s.counters) >= maxInMemoryKeys {
			for k := range s.counters {
				delete(s.counters, k)
				break
			}
		}
	}
	now := time.Now()
	c, ok := s.counters[key]
	if !ok || (!c.expiresAt.IsZero() && now.After(c.expiresAt)) {
		c = counterItem{count: 0, expiresAt: now.Add(window)}
	}
	c.count++
	s.counters[key] = c
	return c.count
}

// PushBoundedWindow appends outcome ("ok" or "decline") into a ring/bounded list of maxLen for sliding-window circuit breaking.
func (s *StateStore) PushBoundedWindow(ctx context.Context, key, val string, maxLen int) []string {
	if s.useRedis {
		pipe := s.rdb.Pipeline()
		pipe.LPush(ctx, key, val)
		pipe.LTrim(ctx, key, 0, int64(maxLen-1))
		pipe.Expire(ctx, key, 24*time.Hour)
		lrange := pipe.LRange(ctx, key, 0, int64(maxLen-1))
		if _, err := pipe.Exec(ctx); err == nil {
			return lrange.Val()
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := append([]string{val}, s.lists[key]...)
	if len(cur) > maxLen {
		cur = cur[:maxLen]
	}
	s.lists[key] = cur
	out := make([]string, len(cur))
	copy(out, cur)
	return out
}

func (s *StateStore) GetBoundedWindow(ctx context.Context, key string, maxLen int) []string {
	if s.useRedis {
		res, err := s.rdb.LRange(ctx, key, 0, int64(maxLen-1)).Result()
		if err != nil {
			return nil
		}
		return res
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	cur := s.lists[key]
	out := make([]string, len(cur))
	copy(out, cur)
	return out
}
