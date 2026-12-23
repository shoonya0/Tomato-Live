package payments

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shoonya0/tomatolive/internal/httpx"
	"github.com/shoonya0/tomatolive/internal/money"
	"github.com/shoonya0/tomatolive/internal/payments/signature"
)

type event struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	Data struct {
		OrderID string       `json:"order_id"`
		Amount  money.Amount `json:"amount"`
	} `json:"data"`
}

// Register mounts the webhook. It is not behind JWT auth: the HMAC signature is the credential.
func Register(rg *gin.RouterGroup, svc *Service, secret string) {
	rg.POST("/payments/webhook", func(c *gin.Context) {
		// Raw body first: the signature covers the exact bytes.
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
		raw, err := io.ReadAll(c.Request.Body)
		if err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				httpx.Fail(c, httpx.TooLarge("body too large"))
			} else {
				httpx.Fail(c, httpx.BadRequest("VALIDATION_ERROR", "cannot read body"))
			}
			return
		}
		if err := signature.Verify(secret, c.GetHeader("X-Signature"), raw, time.Now()); err != nil {
			httpx.Fail(c, &httpx.APIError{Status: http.StatusUnauthorized, Code: "INVALID_SIGNATURE", Message: "invalid signature"})
			return
		}
		var ev event
		if err := json.Unmarshal(raw, &ev); err != nil {
			httpx.Fail(c, httpx.BadRequest("VALIDATION_ERROR", "malformed JSON"))
			return
		}
		if ev.Type != "payment.succeeded" {
			c.JSON(http.StatusOK, gin.H{"status": "ignored"})
			return
		}
		if ev.ID == "" || ev.Data.OrderID == "" {
			httpx.Fail(c, httpx.BadRequest("VALIDATION_ERROR", "id and data.order_id are required"))
			return
		}
		applied, err := svc.Apply(c.Request.Context(), ev.ID, ev.Data.OrderID, ev.Data.Amount)
		if err != nil {
			httpx.Fail(c, err)
			return
		}
		status := "duplicate"
		if applied {
			status = "processed"
		}
		c.JSON(http.StatusOK, gin.H{"status": status})
	})
}
