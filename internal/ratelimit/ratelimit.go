// Package ratelimit is a Redis token bucket. The bucket update is one Lua
// script, so parallel callers (and parallel API instances) cannot overspend,
// and it uses Redis TIME so instance clocks do not matter.
package ratelimit

import (
	"context"
	"log"
	"math"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/shoonya0/tomatolive/internal/auth"
	"github.com/shoonya0/tomatolive/internal/httpx"
)

// KEYS[1]=bucket, ARGV=capacity, refill/sec. Returns {allowed, retry_ms}.
var script = redis.NewScript(`
local t = redis.call('TIME')
local now = t[1] * 1000 + math.floor(t[2] / 1000)
local cap = tonumber(ARGV[1])
local rate = tonumber(ARGV[2]) / 1000
local b = redis.call('HMGET', KEYS[1], 'tokens', 'ts')
local tokens = tonumber(b[1])
local ts = tonumber(b[2])
if tokens == nil then tokens = cap; ts = now end
tokens = math.min(cap, tokens + math.max(0, now - ts) * rate)
local allowed = 0
local retry = 0
if tokens >= 1 then
  tokens = tokens - 1
  allowed = 1
else
  retry = math.ceil((1 - tokens) / rate)
end
redis.call('HSET', KEYS[1], 'tokens', tokens, 'ts', now)
redis.call('PEXPIRE', KEYS[1], math.ceil(cap / rate) + 1000)
return {allowed, retry}
`)

type Limiter struct {
	rdb    redis.Scripter
	prefix string
}

func New(rdb redis.Scripter, prefix string) *Limiter { return &Limiter{rdb: rdb, prefix: prefix} }

// Allow spends one token from bucket key (capacity burst, refilled at perSec).
func (l *Limiter) Allow(ctx context.Context, key string, capacity int, perSec float64) (bool, time.Duration, error) {
	res, err := script.Run(ctx, l.rdb, []string{l.prefix + "rl:" + key}, capacity, strconv.FormatFloat(perSec, 'f', -1, 64)).Int64Slice()
	if err != nil {
		return false, 0, err
	}
	return res[0] == 1, time.Duration(res[1]) * time.Millisecond, nil
}

// Middleware limits each caller (user id after auth, else client IP) per
// named bucket. It fails open: a Redis outage must not take the API down.
func (l *Limiter) Middleware(name string, capacity int, perSec float64) gin.HandlerFunc {
	return func(c *gin.Context) {
		who := c.ClientIP()
		if p := auth.From(c); p != nil {
			who = p.ID
		}
		ok, retry, err := l.Allow(c.Request.Context(), name+":"+who, capacity, perSec)
		if err != nil {
			log.Printf("ratelimit %s: %v (allowing)", name, err)
			c.Next()
			return
		}
		if ok {
			c.Next()
			return
		}
		c.Header("Retry-After", strconv.Itoa(int(math.Ceil(retry.Seconds()))))
		httpx.Fail(c, httpx.TooMany("too many requests, slow down"))
	}
}
