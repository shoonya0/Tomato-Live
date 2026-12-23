package payments_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shoonya0/tomatolive/internal/httpx"
	"github.com/shoonya0/tomatolive/internal/payments"
	"github.com/stretchr/testify/require"
)

const whsec = "whsec_aiopen_r2_test"

func hdr(ts int64, body string) string {
	m := hmac.New(sha256.New, []byte(whsec))
	fmt.Fprintf(m, "%d.%s", ts, body)
	return fmt.Sprintf("t=%d,v1=%s", ts, hex.EncodeToString(m.Sum(nil)))
}

func post(t *testing.T, body, sig string) (*httptest.ResponseRecorder, *gin.Engine) {
	gin.SetMode(gin.TestMode)
	_, svc := seed(t, "PLACED", true)
	r := gin.New()
	r.Use(httpx.RequestID(), httpx.ErrorHandler())
	payments.Register(r.Group("/api"), svc, whsec)
	req := httptest.NewRequest("POST", "/api/payments/webhook", strings.NewReader(body))
	req.Header.Set("X-Signature", sig)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w, r
}

const good = `{"id":"evt_1","type":"payment.succeeded","data":{"order_id":"o1","amount":10}}`

func TestWebhookValid(t *testing.T) {
	w, _ := post(t, good, hdr(time.Now().Unix(), good))
	require.Equal(t, 200, w.Code, w.Body.String())
}

func TestWebhookBadSignature(t *testing.T) {
	w, _ := post(t, good, hdr(time.Now().Unix(), good+" "))
	require.Equal(t, 401, w.Code)
	require.Contains(t, w.Body.String(), "INVALID_SIGNATURE")
}

func TestWebhookStaleTimestamp(t *testing.T) {
	w, _ := post(t, good, hdr(time.Now().Unix()-3600, good))
	require.Equal(t, 401, w.Code)
}

func TestWebhookMissingHeader(t *testing.T) {
	w, _ := post(t, good, "")
	require.Equal(t, 401, w.Code)
}

func TestWebhookOtherEventTypeIgnored(t *testing.T) {
	b := `{"id":"evt_2","type":"payment.failed","data":{"order_id":"o1","amount":10}}`
	w, _ := post(t, b, hdr(time.Now().Unix(), b))
	require.Equal(t, 200, w.Code)
}

func TestWebhookMissingFields(t *testing.T) {
	b := `{"id":"","type":"payment.succeeded","data":{"order_id":"o1","amount":10}}`
	w, _ := post(t, b, hdr(time.Now().Unix(), b))
	require.Equal(t, 400, w.Code)
}

func TestWebhookAmountMismatch(t *testing.T) {
	b := `{"id":"evt_3","type":"payment.succeeded","data":{"order_id":"o1","amount":11}}`
	w, _ := post(t, b, hdr(time.Now().Unix(), b))
	require.Equal(t, 422, w.Code)
}
