package docs_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/goccy/go-yaml"
	"github.com/shoonya0/tomatolive/internal/docs"
	"github.com/stretchr/testify/require"
)

func serve(path string) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	docs.Register(r)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}

func TestDocsPageAndSpecAreServed(t *testing.T) {
	w := serve("/docs")
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Header().Get("Content-Type"), "text/html")
	require.Contains(t, w.Body.String(), "/docs/openapi.yaml")

	w = serve("/docs/openapi.yaml")
	require.Equal(t, 200, w.Code)
	var spec struct {
		OpenAPI string                    `yaml:"openapi"`
		Paths   map[string]map[string]any `yaml:"paths"`
	}
	require.NoError(t, yaml.Unmarshal(w.Body.Bytes(), &spec))
	require.Equal(t, "3.0.3", spec.OpenAPI)

	// Every route the server registers must be documented.
	for path, method := range map[string]string{
		"/api/orders":                              "post",
		"/api/orders/{id}":                         "get",
		"/api/orders/{id}/status":                  "post",
		"/api/orders/{id}/track":                   "get",
		"/api/riders/{id}/location":                "post",
		"/api/riders/{id}/offers":                  "get",
		"/api/riders/{id}/offers/{offerId}/accept": "post",
		"/api/payments/webhook":                    "post",
		"/api/support/ask":                         "post",
		"/api/admin/delays":                        "get",
		"/api/eval/actors":                         "post",
		"/healthz":                                 "get",
	} {
		require.Contains(t, spec.Paths, path)
		require.Contains(t, spec.Paths[path], method, path)
	}
}
