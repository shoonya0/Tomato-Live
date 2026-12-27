package evalhooks_test

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/redis/go-redis/v9"
	"github.com/shoonya0/tomatolive/internal/auth"
	"github.com/shoonya0/tomatolive/internal/evalhooks"
	"github.com/shoonya0/tomatolive/internal/httpx"
	"github.com/shoonya0/tomatolive/internal/riders"
	"github.com/shoonya0/tomatolive/internal/testutil"
	"github.com/stretchr/testify/require"
)

func engine(t *testing.T, enabled bool) (*gin.Engine, func(string) int, *riders.Locations) {
	gin.SetMode(gin.TestMode)
	pool := testutil.NewDB(t)
	r := gin.New()
	r.Use(httpx.RequestID(), httpx.ErrorHandler())
	rdb, prefix := testutil.NewRedis(t)
	loc := riders.NewLocations(rdb, prefix)
	evalhooks.Register(r.Group("/api"), pool, loc, "s", enabled)
	return r, func(q string) int {
		var n int
		require.NoError(t, pool.QueryRow(t.Context(), q).Scan(&n))
		return n
	}, loc
}

const body = `{"riders":3,"restaurants":2,"customers":2,"near":{"lat":35.68,"lng":139.76},"rider_capacity":2}`

func post(r *gin.Engine, b string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("POST", "/api/eval/actors", strings.NewReader(b)))
	return w
}

// If placing riders in Redis fails, the call fails whole: no users are left behind to
// pile up as orphans when the caller retries.
func TestRedisFailureLeavesNoActors(t *testing.T) {
	gin.SetMode(gin.TestMode)
	pool := testutil.NewDB(t)
	r := gin.New()
	r.Use(httpx.RequestID(), httpx.ErrorHandler())
	dead := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: -1})
	t.Cleanup(func() { _ = dead.Close() })
	evalhooks.Register(r.Group("/api"), pool, riders.NewLocations(dead, "x:"), "s", true)

	require.Equal(t, 500, post(r, body).Code)
	var n int
	require.NoError(t, pool.QueryRow(t.Context(), `SELECT count(*) FROM users`).Scan(&n))
	require.Zero(t, n)
}

func TestDisabledIs404(t *testing.T) {
	r, _, _ := engine(t, false)
	require.Equal(t, 404, post(r, body).Code)
}

func TestCreatesActorsWithUsableTokens(t *testing.T) {
	r, count, _ := engine(t, true)
	w := post(r, body)
	require.Equal(t, 200, w.Code, w.Body.String())
	var out struct {
		Riders []struct {
			ID, Token string
			Capacity  int
		} `json:"riders"`
		Restaurants []struct{ ID, Token string } `json:"restaurants"`
		Customers   []struct{ ID, Token string } `json:"customers"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
	require.Len(t, out.Riders, 3)
	require.Len(t, out.Restaurants, 2)
	require.Len(t, out.Customers, 2)
	require.Equal(t, 2, out.Riders[0].Capacity)
	require.Equal(t, 2, count(`SELECT count(*) FROM restaurants WHERE auto_accept = false`))
	require.Equal(t, 3, count(`SELECT count(*) FROM riders WHERE capacity = 2`))
	// tokens carry the id and role
	gin.SetMode(gin.TestMode)
	probe := gin.New()
	probe.GET("/", auth.Authenticate("s", false), func(c *gin.Context) { c.String(200, auth.From(c).Role+":"+auth.From(c).ID) })
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("Authorization", "Bearer "+out.Riders[0].Token)
	pw := httptest.NewRecorder()
	probe.ServeHTTP(pw, req)
	require.Equal(t, "rider:"+out.Riders[0].ID, pw.Body.String())
}

func TestValidation(t *testing.T) {
	r, _, _ := engine(t, true)
	require.Equal(t, 400, post(r, `{"riders":-1}`).Code)
	require.Equal(t, 400, post(r, `{"riders":100000,"near":{"lat":1,"lng":1}}`).Code)
	require.Equal(t, 400, post(r, `nope`).Code)
}

func TestRidersAreDispatchableImmediately(t *testing.T) {
	r, _, loc := engine(t, true)
	require.Equal(t, 200, post(r, body).Code)
	got, err := loc.Nearest(t.Context(), 35.68, 139.76, 2000, 10)
	require.NoError(t, err)
	require.Len(t, got, 3)
}

func TestReturnsOneAdminToken(t *testing.T) {
	r, count, _ := engine(t, true)
	w := post(r, body)
	require.Equal(t, 200, w.Code, w.Body.String())
	var out struct {
		Admin struct{ ID, Token string } `json:"admin"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
	require.NotEmpty(t, out.Admin.Token)
	claims := jwt.MapClaims{}
	_, err := jwt.ParseWithClaims(out.Admin.Token, claims, func(*jwt.Token) (any, error) { return []byte("s"), nil })
	require.NoError(t, err)
	require.Equal(t, auth.RoleAdmin, claims["role"])
	require.Equal(t, 1, count(`SELECT count(*) FROM users WHERE role='admin'`))
}
