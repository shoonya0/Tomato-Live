// Package docs serves the OpenAPI spec and a Swagger UI page at /docs.
package docs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/shoonya0/tomatolive/api"
)

const page = `<!doctype html>
<html><head><meta charset="utf-8"><title>Tomato API</title>
<link rel="stylesheet" href="https://unpkg.com/swagger-ui-dist@5/swagger-ui.css"></head>
<body><div id="ui"></div>
<script src="https://unpkg.com/swagger-ui-dist@5/swagger-ui-bundle.js"></script>
<script>SwaggerUIBundle({url: "/docs/openapi.yaml", dom_id: "#ui"})</script>
<noscript>Spec: <a href="/docs/openapi.yaml">/docs/openapi.yaml</a></noscript>
</body></html>`

// Register mounts GET /docs and GET /docs/openapi.yaml (no auth, no database).
func Register(r gin.IRouter) {
	r.GET("/docs", func(c *gin.Context) { c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(page)) })
	r.GET("/docs/openapi.yaml", func(c *gin.Context) { c.Data(http.StatusOK, "application/yaml", api.Spec) })
}
