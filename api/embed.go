// Package api embeds the OpenAPI contract so the API can serve it verbatim.
package api

import _ "embed"

//go:embed openapi.yaml
var openAPIYAML []byte

// OpenAPIYAML returns a copy of api/openapi.yaml.
func OpenAPIYAML() []byte {
	return append([]byte(nil), openAPIYAML...)
}
