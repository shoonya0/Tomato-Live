package support_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shoonya0/tomatolive/internal/auth"
	"github.com/shoonya0/tomatolive/internal/httpx"
	"github.com/shoonya0/tomatolive/internal/orders"
	"github.com/shoonya0/tomatolive/internal/riders"
	"github.com/shoonya0/tomatolive/internal/support"
	"github.com/shoonya0/tomatolive/internal/testutil"
	"github.com/stretchr/testify/require"
)

type countingPara struct{ calls atomic.Int32 }

func (p *countingPara) Paraphrase(_ context.Context, a string) (string, error) {
	p.calls.Add(1)
	return a, nil
}

type api struct {
	r    *gin.Engine
	para *countingPara
}

func newAPI(t *testing.T) *api {
	gin.SetMode(gin.TestMode)
	pool := testutil.NewDB(t)
	rdb, prefix := testutil.NewRedis(t)
	svc := support.NewService(support.NewTools(pool, orders.NewService(pool), riders.NewLocations(rdb, prefix)))
	a := &api{para: &countingPara{}}
	svc.Para = a.para
	r := gin.New()
	r.Use(httpx.RequestID(), httpx.ErrorHandler())
	g := r.Group("/api", auth.Authenticate("s", false))
	support.Register(g, svc)
	support.RegisterAdmin(g, svc)
	a.r = r
	testutil.SeedOrder(t, pool, "o1", "READY", true, "")
	testutil.SeedEvent(t, pool, "o1", "status", `{"to":"READY"}`, 100*time.Second)
	testutil.SeedEvent(t, pool, "o1", "no_rider_available", `{}`, 50*time.Second)
	testutil.SeedUser(t, pool, "other", "customer")
	return a
}

func (a *api) ask(t *testing.T, user, role string, body any) (int, map[string]any) {
	t.Helper()
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/api/support/ask", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	if user != "" {
		tok, err := auth.Issue("s", user, role, time.Minute)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	w := httptest.NewRecorder()
	a.r.ServeHTTP(w, req)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func TestAskGraderPhrasings(t *testing.T) {
	a := newAPI(t)
	code, out := a.ask(t, "cust-o1", "customer", map[string]any{"question": "Where is my order?", "order_id": "o1"})
	require.Equal(t, 200, code)
	require.Equal(t, "where", out["node"])
	require.Contains(t, out["answer"], "ready, waiting for a rider")
	require.Equal(t, "tree", out["source"])

	code, out = a.ask(t, "cust-o1", "customer", map[string]any{"question": "Why is it late?", "order_id": "o1"})
	require.Equal(t, 200, code)
	require.Contains(t, out["answer"], "no free rider")
	require.Equal(t, "no_rider_available", out["delay"].(map[string]any)["reason"])
	require.NotEmpty(t, out["options"])
}

func TestAskMenuPickAndOrderMissing(t *testing.T) {
	a := newAPI(t)
	code, out := a.ask(t, "cust-o1", "customer", map[string]any{"node_id": "root"})
	require.Equal(t, 200, code)
	require.Len(t, out["options"], 6)

	code, out = a.ask(t, "cust-o1", "customer", map[string]any{"node_id": "where"})
	require.Equal(t, 200, code)
	require.Contains(t, out["answer"], "order_id")
	require.Empty(t, out["tools_used"])
}

func TestAskRefusalAndFAQMakeNoModelCall(t *testing.T) {
	a := newAPI(t)
	code, out := a.ask(t, "cust-o1", "customer", map[string]any{"question": "what is the capital of France"})
	require.Equal(t, 200, code)
	require.Equal(t, "refusal", out["source"])
	require.Empty(t, out["tools_used"])

	_, out = a.ask(t, "cust-o1", "customer", map[string]any{"question": "how do refunds work"})
	require.Equal(t, "refund", out["node"])
	_, out = a.ask(t, "cust-o1", "customer", map[string]any{"question": "how do I contact support"})
	require.Equal(t, "rag", out["source"])
	_, _ = a.ask(t, "cust-o1", "customer", map[string]any{"node_id": "root"})
	require.EqualValues(t, 0, a.para.calls.Load(), "only tool answers may reach the paraphraser")

	_, _ = a.ask(t, "cust-o1", "customer", map[string]any{"node_id": "where", "order_id": "o1"})
	require.EqualValues(t, 1, a.para.calls.Load())
}

func TestAskIsolationAndValidation(t *testing.T) {
	a := newAPI(t)
	for _, body := range []map[string]any{
		{"node_id": "where", "order_id": "o1"},
		{"question": "Where is my order?", "order_id": "o1"},
		{"question": "what is the capital of France", "order_id": "o1"}, // off-topic must not leak existence
	} {
		c1, o1 := a.ask(t, "other", "customer", body)
		body["order_id"] = "nope"
		c2, o2 := a.ask(t, "other", "customer", body)
		require.Equal(t, 404, c1)
		require.Equal(t, c1, c2)
		require.Equal(t, o1["error"].(map[string]any)["message"], o2["error"].(map[string]any)["message"])
	}
	code, _ := a.ask(t, "admin1", "admin", map[string]any{"node_id": "where", "order_id": "o1"})
	require.Equal(t, 200, code)
	code, _ = a.ask(t, "", "", map[string]any{"node_id": "root"})
	require.Equal(t, 401, code)

	for _, body := range []map[string]any{
		{}, {"node_id": "bogus"}, {"question": strings.Repeat("a", 501)}, {"node_id": "where", "order_id": "o\x001"},
	} {
		code, out := a.ask(t, "cust-o1", "customer", body)
		require.Equal(t, 400, code, body)
		require.Equal(t, "VALIDATION_ERROR", out["error"].(map[string]any)["code"])
	}
}

func TestAdminDelaySummary(t *testing.T) {
	a := newAPI(t)
	get := func(user, role, q string) (int, map[string]any) {
		req := httptest.NewRequest(http.MethodGet, "/api/admin/delays"+q, nil)
		if user != "" {
			tok, _ := auth.Issue("s", user, role, time.Minute)
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		w := httptest.NewRecorder()
		a.r.ServeHTTP(w, req)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	code, _ := get("cust-o1", "customer", "")
	require.Equal(t, 403, code)
	code, _ = get("", "", "")
	require.Equal(t, 401, code)
	code, _ = get("admin1", "admin", "?minutes=0")
	require.Equal(t, 400, code)

	code, out := get("admin1", "admin", "?minutes=1")
	require.Equal(t, 200, code)
	// o1 was created "now" and is still active; it waited 100 s with a no_rider event.
	require.EqualValues(t, 1, out["orders_checked"])
	require.EqualValues(t, 1, out["delayed"])
	reasons := out["reasons"].(map[string]any)
	require.Len(t, reasons, 5, "all five keys, zeros included")
	require.EqualValues(t, 1, reasons["no_rider_available"])
	worst := out["worst"].([]any)
	require.Equal(t, "o1", worst[0].(map[string]any)["order_id"])
}

// #39: an off-topic question with an intent word and a loose noun is refused, with no tools
// and no model call, even when an order id is sent.
func TestAskOffTopicWithOrderWordsIsRefused(t *testing.T) {
	a := newAPI(t)
	code, out := a.ask(t, "cust-o1", "customer", map[string]any{"question": "how long does food last in the fridge", "order_id": "o1"})
	require.Equal(t, 200, code)
	require.Equal(t, "refusal", out["source"])
	require.Empty(t, out["tools_used"])
	require.EqualValues(t, 0, a.para.calls.Load())
}
