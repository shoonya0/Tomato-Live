package httpx_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/shoonya0/tomatolive/internal/httpx"
	"github.com/stretchr/testify/require"
)

func newRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(httpx.RequestID(), httpx.ErrorHandler())
	return r
}

func decode(t *testing.T, w *httptest.ResponseRecorder) map[string]map[string]any {
	t.Helper()
	var body map[string]map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	return body
}

func TestAPIErrorUsesStandardShape(t *testing.T) {
	r := newRouter()
	r.GET("/x", func(c *gin.Context) {
		httpx.Fail(c, httpx.Conflict("OFFER_EXPIRED", "offer expired"))
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/x", nil))

	require.Equal(t, http.StatusConflict, w.Code)
	e := decode(t, w)["error"]
	require.Equal(t, "OFFER_EXPIRED", e["code"])
	require.Equal(t, "offer expired", e["message"])
	require.NotEmpty(t, e["request_id"])
}

func TestUnknownErrorBecomes500WithoutLeak(t *testing.T) {
	r := newRouter()
	r.GET("/x", func(c *gin.Context) {
		_ = c.Error(http.ErrAbortHandler)
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/x", nil))

	require.Equal(t, http.StatusInternalServerError, w.Code)
	e := decode(t, w)["error"]
	require.Equal(t, "INTERNAL", e["code"])
	require.NotContains(t, w.Body.String(), "abort")
}

func TestValidationErrorHasDetails(t *testing.T) {
	r := newRouter()
	r.POST("/x", func(c *gin.Context) {
		var in struct {
			Name string `json:"name" binding:"required"`
		}
		if err := c.ShouldBindJSON(&in); err != nil {
			httpx.Fail(c, httpx.Validation(err))
			return
		}
	})
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/x", nil)
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusBadRequest, w.Code)
	require.Equal(t, "VALIDATION_ERROR", decode(t, w)["error"]["code"])
}
