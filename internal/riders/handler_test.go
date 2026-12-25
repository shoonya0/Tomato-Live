package riders_test

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shoonya0/tomatolive/internal/auth"
	"github.com/shoonya0/tomatolive/internal/httpx"
	"github.com/shoonya0/tomatolive/internal/riders"
	"github.com/shoonya0/tomatolive/internal/testutil"
	"github.com/stretchr/testify/require"
)

const secret = "s"

type env struct {
	r    *gin.Engine
	pool *pgxpool.Pool
	loc  *riders.Locations
	svc  *riders.Service
}

func newEnv(t *testing.T) *env {
	gin.SetMode(gin.TestMode)
	pool := testutil.NewDB(t)
	testutil.SeedRider(t, pool, "rider1", 2)
	testutil.SeedRider(t, pool, "rider2", 2)
	loc := newLoc(t)
	svc := riders.NewService(pool, loc)
	r := gin.New()
	r.Use(httpx.RequestID(), httpx.ErrorHandler())
	riders.Register(r.Group("/api", auth.Authenticate(secret, false)), svc)
	return &env{r, pool, loc, svc}
}

func (e *env) post(id, tokID, role, body string) *httptest.ResponseRecorder {
	tok, _ := auth.Issue(secret, tokID, role, time.Hour)
	req := httptest.NewRequest("POST", "/api/riders/"+id+"/location", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	e.r.ServeHTTP(w, req)
	return w
}

func (e *env) online(t *testing.T, id string) bool {
	var on bool
	require.NoError(t, e.pool.QueryRow(context.Background(), `SELECT online FROM riders WHERE id=$1`, id).Scan(&on))
	return on
}

const ping = `{"lat":35.01,"lng":139.01}`

func TestPingStoresLocation(t *testing.T) {
	e := newEnv(t)
	w := e.post("rider1", "rider1", "rider", ping)
	require.Equal(t, 204, w.Code, w.Body.String())
	p, ok, _ := e.loc.Last(context.Background(), "rider1")
	require.True(t, ok)
	require.InDelta(t, 35.01, p.Lat, 1e-4)
}

func TestPingOtherRiderForbidden(t *testing.T) {
	e := newEnv(t)
	require.Equal(t, 403, e.post("rider2", "rider1", "rider", ping).Code)
	_, ok, _ := e.loc.Last(context.Background(), "rider2")
	require.False(t, ok)
}

func TestPingWrongRoleForbidden(t *testing.T) {
	e := newEnv(t)
	require.Equal(t, 403, e.post("rider1", "rider1", "customer", ping).Code)
}

func TestPingValidation(t *testing.T) {
	e := newEnv(t)
	for _, b := range []string{`{}`, `{"lat":91,"lng":0}`, `{"lat":0,"lng":181}`, `{"lat":"x","lng":0}`, `nope`} {
		require.Equal(t, 400, e.post("rider1", "rider1", "rider", b).Code, b)
	}
}

func TestPingUnknownRiderRowIs404AndNotTracked(t *testing.T) {
	e := newEnv(t)
	testutil.SeedUser(t, e.pool, "ghost", "rider") // user without a riders row
	require.Equal(t, 404, e.post("ghost", "ghost", "rider", ping).Code)
	_, ok, _ := e.loc.Last(context.Background(), "ghost")
	require.False(t, ok)
}

func TestSweepMarksOfflineAndPingBringsBack(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	_, err := e.loc.Update(ctx, "rider1", 35, 139, time.Now().Add(-2*time.Minute))
	require.NoError(t, err)
	n, err := e.svc.SweepOnce(ctx, 60*time.Second, time.Now())
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.False(t, e.online(t, "rider1"))
	require.Equal(t, 204, e.post("rider1", "rider1", "rider", ping).Code)
	require.True(t, e.online(t, "rider1"))
}

// A ping that lands between the sweep's Redis claim and its SQL update must not leave
// the rider offline: the ping already counted as "first", so nothing would fix it later.
func TestPingBetweenSweepClaimAndOfflineUpdateStaysOnline(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	_, err := e.loc.Update(ctx, "rider1", 35, 139, time.Now().Add(-2*time.Minute))
	require.NoError(t, err)
	gone, err := e.loc.Sweep(ctx, 60*time.Second, time.Now())
	require.NoError(t, err)
	require.Equal(t, []string{"rider1"}, gone)

	require.Equal(t, 204, e.post("rider1", "rider1", "rider", ping).Code) // races in here
	require.True(t, e.online(t, "rider1"))
	require.NoError(t, e.svc.MarkOffline(ctx, gone))
	require.True(t, e.online(t, "rider1"), "rider is present in Redis again, so it stays online")
}

func TestPingLatitudeBeyondGeoLimitIs400(t *testing.T) {
	e := newEnv(t)
	require.Equal(t, 400, e.post("rider1", "rider1", "rider", `{"lat":89,"lng":0}`).Code)
	_, ok, _ := e.loc.Last(context.Background(), "rider1")
	require.False(t, ok)
}
