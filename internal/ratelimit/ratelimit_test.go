package ratelimit_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shoonya0/tomatolive/internal/auth"
	"github.com/shoonya0/tomatolive/internal/httpx"
	"github.com/shoonya0/tomatolive/internal/ratelimit"
	"github.com/shoonya0/tomatolive/internal/testutil"
	"github.com/stretchr/testify/require"
)

func TestBurstThenDeny(t *testing.T) {
	rdb, prefix := testutil.NewRedis(t)
	l := ratelimit.New(rdb, prefix)
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		ok, _, err := l.Allow(ctx, "k", 5, 1)
		require.NoError(t, err)
		require.True(t, ok, "request %d within burst", i)
	}
	ok, retry, err := l.Allow(ctx, "k", 5, 1)
	require.NoError(t, err)
	require.False(t, ok)
	require.Greater(t, retry, time.Duration(0))
	require.LessOrEqual(t, retry, time.Second+100*time.Millisecond)
}

func TestRefills(t *testing.T) {
	rdb, prefix := testutil.NewRedis(t)
	l := ratelimit.New(rdb, prefix)
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		_, _, _ = l.Allow(ctx, "k", 2, 20)
	}
	ok, _, _ := l.Allow(ctx, "k", 2, 20)
	require.False(t, ok)
	time.Sleep(120 * time.Millisecond) // 20/s refills >1 token
	ok, _, _ = l.Allow(ctx, "k", 2, 20)
	require.True(t, ok)
}

func TestKeysAreIndependent(t *testing.T) {
	rdb, prefix := testutil.NewRedis(t)
	l := ratelimit.New(rdb, prefix)
	ctx := context.Background()
	ok, _, _ := l.Allow(ctx, "a", 1, 0.01)
	require.True(t, ok)
	ok, _, _ = l.Allow(ctx, "a", 1, 0.01)
	require.False(t, ok)
	ok, _, _ = l.Allow(ctx, "b", 1, 0.01)
	require.True(t, ok)
}

// Parallel callers share one bucket: never more than capacity get through.
func TestParallelNeverExceedsCapacity(t *testing.T) {
	rdb, prefix := testutil.NewRedis(t)
	l := ratelimit.New(rdb, prefix)
	var allowed atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if ok, _, err := l.Allow(context.Background(), "k", 10, 0.01); err == nil && ok {
				allowed.Add(1)
			}
		}()
	}
	wg.Wait()
	require.Equal(t, int32(10), allowed.Load())
}

func newRouter(l *ratelimit.Limiter, burst int) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(httpx.RequestID(), httpx.ErrorHandler())
	g := r.Group("", auth.Authenticate("s", false), l.Middleware("t", burst, 0.01))
	g.GET("/x", func(c *gin.Context) { c.Status(200) })
	return r
}

func call(r *gin.Engine, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestMiddlewareLimitsPerUserWithStandardError(t *testing.T) {
	rdb, prefix := testutil.NewRedis(t)
	r := newRouter(ratelimit.New(rdb, prefix), 2)
	a, _ := auth.Issue("s", "u1", auth.RoleCustomer, time.Minute)
	b, _ := auth.Issue("s", "u2", auth.RoleCustomer, time.Minute)
	require.Equal(t, 200, call(r, a).Code)
	require.Equal(t, 200, call(r, a).Code)
	w := call(r, a)
	require.Equal(t, 429, w.Code)
	require.Contains(t, w.Body.String(), `"RATE_LIMITED"`)
	require.NotEmpty(t, w.Header().Get("Retry-After"))
	require.Equal(t, 200, call(r, b).Code, "another user is unaffected")
}

func TestMiddlewareFailsOpenWhenRedisDown(t *testing.T) {
	rdb, prefix := testutil.NewRedis(t)
	l := ratelimit.New(rdb, prefix)
	r := newRouter(l, 1)
	tok, _ := auth.Issue("s", "u1", auth.RoleCustomer, time.Minute)
	require.NoError(t, rdb.Close())
	require.Equal(t, 200, call(r, tok).Code)
	require.Equal(t, 200, call(r, tok).Code)
}
