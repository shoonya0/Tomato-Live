// Package api embeds the hand-written OpenAPI contract so the binary serves it at /docs.
package api

import _ "embed"

//go:embed openapi.yaml
var Spec []byte
