// Package httpx holds the one consistent error format and shared middleware.
package httpx

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
)

const requestIDKey = "request_id"

// APIError is the only error type that reaches clients.
type APIError struct {
	Status  int
	Code    string
	Message string
	Details any
}

func (e *APIError) Error() string { return e.Code + ": " + e.Message }

func newErr(status int, code, msg string) *APIError {
	return &APIError{Status: status, Code: code, Message: msg}
}

func BadRequest(code, msg string) *APIError { return newErr(http.StatusBadRequest, code, msg) }
func Unauthorized(msg string) *APIError     { return newErr(http.StatusUnauthorized, "UNAUTHORIZED", msg) }
func Forbidden(msg string) *APIError        { return newErr(http.StatusForbidden, "FORBIDDEN", msg) }
func NotFound(msg string) *APIError         { return newErr(http.StatusNotFound, "NOT_FOUND", msg) }
func Conflict(code, msg string) *APIError   { return newErr(http.StatusConflict, code, msg) }
func Unprocessable(code, msg string) *APIError {
	return newErr(http.StatusUnprocessableEntity, code, msg)
}
func TooLarge(msg string) *APIError {
	return newErr(http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", msg)
}
func TooMany(msg string) *APIError { return newErr(http.StatusTooManyRequests, "RATE_LIMITED", msg) }

// Validation wraps a binding error as a 400 with details.
func Validation(err error) *APIError {
	e := newErr(http.StatusBadRequest, "VALIDATION_ERROR", "request validation failed")
	e.Details = err.Error()
	return e
}

// Fail records err; ErrorHandler renders it after the handler returns.
func Fail(c *gin.Context, err error) {
	_ = c.Error(err)
	c.Abort()
}

// RequestID attaches an id (or honours X-Request-ID) to every request.
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := c.GetHeader("X-Request-ID")
		if id == "" {
			b := make([]byte, 8)
			_, _ = rand.Read(b)
			id = hex.EncodeToString(b)
		}
		c.Set(requestIDKey, id)
		c.Header("X-Request-ID", id)
		c.Next()
	}
}

// ErrorHandler renders the first recorded error in the standard shape.
// Unknown errors become a generic 500 so internals never leak.
func ErrorHandler() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()
		if len(c.Errors) == 0 || c.Writer.Written() {
			return
		}
		var ae *APIError
		if !errors.As(c.Errors[0].Err, &ae) {
			ae = newErr(http.StatusInternalServerError, "INTERNAL", "internal error")
		}
		rid, _ := c.Get(requestIDKey)
		body := gin.H{"code": ae.Code, "message": ae.Message, "request_id": rid}
		if ae.Details != nil {
			body["details"] = ae.Details
		}
		c.AbortWithStatusJSON(ae.Status, gin.H{"error": body})
	}
}
