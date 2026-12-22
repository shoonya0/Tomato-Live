package orders_test

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shoonya0/tomatolive/internal/auth"
	"github.com/shoonya0/tomatolive/internal/httpx"
	"github.com/shoonya0/tomatolive/internal/orders"
	"github.com/shoonya0/tomatolive/internal/testutil"
	"github.com/stretchr/testify/require"
)

const secret = "s"

type env struct {
	r   *gin.Engine
	tok func(id, role string) string
}

func newEnv(t *testing.T) *env {
	gin.SetMode(gin.TestMode)
	pool := testutil.NewDB(t)
	testutil.SeedUser(t, pool, "c1", "customer")
	testutil.SeedUser(t, pool, "c2", "customer")
	testutil.SeedRestaurant(t, pool, "r1", false)
	r := gin.New()
	r.Use(httpx.RequestID(), httpx.ErrorHandler())
	orders.Register(r.Group("/api", auth.Authenticate(secret, false)), orders.NewService(pool))
	return &env{r: r, tok: func(id, role string) string {
		tk, _ := auth.Issue(secret, id, role, time.Hour)
		return tk
	}}
}

func (e *env) call(method, path, token, key, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	w := httptest.NewRecorder()
	e.r.ServeHTTP(w, req)
	return w
}

func idOf(t *testing.T, w *httptest.ResponseRecorder) string {
	var o map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &o))
	return o["id"].(string)
}

func TestCreateOrderReturnsIdStatusTotal(t *testing.T) {
	e := newEnv(t)
	w := e.call("POST", "/api/orders", e.tok("c1", "customer"), "k1", `{"restaurant_id":"r1","total":25.5}`)
	require.Equal(t, 201, w.Code, w.Body.String())
	var o map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &o))
	require.NotEmpty(t, o["id"])
	require.Equal(t, "PLACED", o["status"])
	require.Equal(t, 25.5, o["total"])
}

func TestCreateFromItemsSumsTotal(t *testing.T) {
	e := newEnv(t)
	w := e.call("POST", "/api/orders", e.tok("c1", "customer"), "k1",
		`{"restaurant_id":"r1","items":[{"name":"a","quantity":2,"price":10},{"name":"b","quantity":1,"price":5.5}]}`)
	require.Equal(t, 201, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"total":25.5`)
}

func TestCreateValidation(t *testing.T) {
	e := newEnv(t)
	c := e.tok("c1", "customer")
	require.Equal(t, 400, e.call("POST", "/api/orders", c, "", `{"restaurant_id":"r1","total":1}`).Code)   // no key
	require.Equal(t, 400, e.call("POST", "/api/orders", c, "k", `{"total":1}`).Code)                       // no restaurant
	require.Equal(t, 400, e.call("POST", "/api/orders", c, "k", `{"restaurant_id":"r1"}`).Code)            // no total or items
	require.Equal(t, 400, e.call("POST", "/api/orders", c, "k", `{"restaurant_id":"r1","total":-5}`).Code) // negative
	require.Equal(t, 400, e.call("POST", "/api/orders", c, "k", `{"restaurant_id":"r1","total":1,"lat":999,"lng":1}`).Code)
	require.Equal(t, 400, e.call("POST", "/api/orders", c, "k", `not json`).Code)
	// items: bad quantity, too many, trailing junk, oversize body
	require.Equal(t, 400, e.call("POST", "/api/orders", c, "k", `{"restaurant_id":"r1","items":[{"quantity":0,"price":1}]}`).Code)
	require.Equal(t, 400, e.call("POST", "/api/orders", c, "k", `{"restaurant_id":"r1","items":[{"quantity":-1,"price":10}]}`).Code)
	require.Equal(t, 400, e.call("POST", "/api/orders", c, "k", `{"restaurant_id":"r1","items":[{"quantity":1001,"price":1}]}`).Code)
	require.Equal(t, 400, e.call("POST", "/api/orders", c, "k", `{"restaurant_id":"r1","total":5} junk`).Code)
	require.Equal(t, 413, e.call("POST", "/api/orders", c, "k", `{"restaurant_id":"`+strings.Repeat("a", 1<<20)+`"}`).Code)
	require.Equal(t, 401, e.call("POST", "/api/orders", "", "k", `{}`).Code)
	require.Equal(t, 403, e.call("POST", "/api/orders", e.tok("r1", "restaurant"), "k", `{"restaurant_id":"r1","total":1}`).Code)
}

func TestReplayReturnsSameOrder(t *testing.T) {
	e := newEnv(t)
	c := e.tok("c1", "customer")
	a := e.call("POST", "/api/orders", c, "k1", `{"restaurant_id":"r1","total":10}`)
	b := e.call("POST", "/api/orders", c, "k1", `{"restaurant_id":"r1","total":10}`)
	require.Equal(t, a.Code, b.Code)
	require.Equal(t, idOf(t, a), idOf(t, b))
	d := e.call("POST", "/api/orders", c, "k1", `{"restaurant_id":"r1","total":11}`)
	require.Equal(t, 422, d.Code)
	require.Contains(t, d.Body.String(), "IDEMPOTENCY_MISMATCH")
}

func TestGetOrderOwnership(t *testing.T) {
	e := newEnv(t)
	id := idOf(t, e.call("POST", "/api/orders", e.tok("c1", "customer"), "k1", `{"restaurant_id":"r1","total":10}`))
	require.Equal(t, 200, e.call("GET", "/api/orders/"+id, e.tok("c1", "customer"), "", "").Code)
	require.Equal(t, 200, e.call("GET", "/api/orders/"+id, e.tok("r1", "restaurant"), "", "").Code)
	require.Equal(t, 200, e.call("GET", "/api/orders/"+id, e.tok("a", "admin"), "", "").Code)
	require.Equal(t, 404, e.call("GET", "/api/orders/"+id, e.tok("c2", "customer"), "", "").Code)
	require.Equal(t, 404, e.call("GET", "/api/orders/missing", e.tok("a", "admin"), "", "").Code)
}

func TestStatusEndpoint(t *testing.T) {
	e := newEnv(t)
	id := idOf(t, e.call("POST", "/api/orders", e.tok("c1", "customer"), "k1", `{"restaurant_id":"r1","total":10}`))
	rest := e.tok("r1", "restaurant")
	require.Equal(t, 409, e.call("POST", "/api/orders/"+id+"/status", rest, "", `{"status":"ACCEPTED"}`).Code) // unpaid
	require.Equal(t, 400, e.call("POST", "/api/orders/"+id+"/status", rest, "", `{}`).Code)
	require.Equal(t, 400, e.call("POST", "/api/orders/"+id+"/status", rest, "", `{"status":"NOPE"}`).Code)
	w := e.call("POST", "/api/orders/"+id+"/status", e.tok("c1", "customer"), "", `{"status":"CANCELLED"}`)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"status":"CANCELLED"`)
}
