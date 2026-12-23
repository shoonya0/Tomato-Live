package offers_test

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shoonya0/tomatolive/internal/auth"
	"github.com/shoonya0/tomatolive/internal/httpx"
	"github.com/shoonya0/tomatolive/internal/offers"
	"github.com/stretchr/testify/require"
)

const secret = "s"

func call(t *testing.T, svc *offers.Service, method, path, id, role string) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(httpx.RequestID(), httpx.ErrorHandler())
	offers.Register(r.Group("/api", auth.Authenticate(secret, false)), svc)
	tok, _ := auth.Issue(secret, id, role, time.Hour)
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestListOffersShape(t *testing.T) {
	_, svc := setup(t, 1, 1, 2)
	id, _ := svc.Offer(ctx, "o0", "r0")
	w := call(t, svc, "GET", "/api/riders/r0/offers", "r0", "rider")
	require.Equal(t, 200, w.Code)
	require.JSONEq(t, `{"offers":[{"offer_id":"`+id+`","order_id":"o0"}]}`, w.Body.String())
}

func TestListOffersEmptyIsArray(t *testing.T) {
	_, svc := setup(t, 1, 0, 2)
	w := call(t, svc, "GET", "/api/riders/r0/offers", "r0", "rider")
	require.JSONEq(t, `{"offers":[]}`, w.Body.String())
}

func TestListOffersOtherRiderForbidden(t *testing.T) {
	_, svc := setup(t, 2, 0, 2)
	require.Equal(t, 403, call(t, svc, "GET", "/api/riders/r0/offers", "r1", "rider").Code)
	require.Equal(t, 403, call(t, svc, "GET", "/api/riders/r0/offers", "r0", "customer").Code)
}

func TestAcceptEndpoint(t *testing.T) {
	_, svc := setup(t, 1, 1, 2)
	id, _ := svc.Offer(ctx, "o0", "r0")
	w := call(t, svc, "POST", "/api/riders/r0/offers/"+id+"/accept", "r0", "rider")
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"order_id":"o0"`)
}

func TestAcceptEndpointLateIs409(t *testing.T) {
	pool, svc := setup(t, 1, 1, 2)
	id, _ := svc.Offer(ctx, "o0", "r0")
	_, _ = pool.Exec(ctx, `UPDATE offers SET expires_at = now() - interval '1 second'`)
	w := call(t, svc, "POST", "/api/riders/r0/offers/"+id+"/accept", "r0", "rider")
	require.Equal(t, 409, w.Code)
	require.Contains(t, w.Body.String(), "OFFER_EXPIRED")
}

func TestAcceptUnknownOffer404(t *testing.T) {
	_, svc := setup(t, 1, 0, 2)
	require.Equal(t, 404, call(t, svc, "POST", "/api/riders/r0/offers/nope/accept", "r0", "rider").Code)
}
