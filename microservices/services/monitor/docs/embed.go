package docs

import _ "embed"

// OpenAPIJSON holds the compiled full-platform OpenAPI 3.1 specification.
//
//go:embed openapi.json
var OpenAPIJSON []byte
