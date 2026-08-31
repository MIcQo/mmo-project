// Package cache wraps Redis. Everything in here is disposable by design: if
// Redis is flushed the worst outcome is that players must log in again. No
// game state that must survive a restart is stored here -- that is Postgres.
package cache

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

const SessionTTL = 12 * time.Hour

type Cache struct {
	rdb *redis.Client
}

func Open(ctx context.Context, addr string) (*Cache, error) {
	rdb := redis.NewClient(&redis.Options{Addr: addr})
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := rdb.Ping(pingCtx).Err(); err != nil {
		return nil, fmt.Errorf("ping redis: %w", err)
	}
	return &Cache{rdb: rdb}, nil
}

func (c *Cache) Close() error { return c.rdb.Close() }

func sessionKey(token string) string { return "sess:" + token }

func (c *Cache) PutSession(ctx context.Context, token string, accountID int64) error {
	return c.rdb.Set(ctx, sessionKey(token), strconv.FormatInt(accountID, 10), SessionTTL).Err()
}

// LookupSession returns the account for a token, or ok=false if the token is
// unknown or expired.
func (c *Cache) LookupSession(ctx context.Context, token string) (accountID int64, ok bool, err error) {
	v, err := c.rdb.Get(ctx, sessionKey(token)).Result()
	if err == redis.Nil {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	id, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0, false, err
	}
	return id, true, nil
}

func (c *Cache) DropSession(ctx context.Context, token string) error {
	return c.rdb.Del(ctx, sessionKey(token)).Err()
}

const onlineKey = "online:characters"

func (c *Cache) MarkOnline(ctx context.Context, charID int64) error {
	return c.rdb.SAdd(ctx, onlineKey, charID).Err()
}

func (c *Cache) MarkOffline(ctx context.Context, charID int64) error {
	return c.rdb.SRem(ctx, onlineKey, charID).Err()
}

// ClearOnline is called at boot: any character Redis still lists as online is
// a leftover from a previous process, since no one can be connected yet.
func (c *Cache) ClearOnline(ctx context.Context) error {
	return c.rdb.Del(ctx, onlineKey).Err()
}
